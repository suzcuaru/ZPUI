//go:build windows

package dnsproxy

// Локальный DNS-прокси: при включении DNS-функции в системе прописывается
// 127.0.0.1 (и ::1 для IPv6-стека), а прокси форвардит запросы в пул
// апстримов — plain/DoT/DoH. Два режима:
//   - multi (дефолт): запрос уходит ВСЕМ живым апстримам параллельно; DoH-ответ
//     выигрывает сразу, иначе первый валидный с коротким окном ожидания DoH;
//     остальные ответы доигрывают в фоне и попадают в кэш. Никакого «активного»
//     апстрима и переключений — живость ведётся по пулу (пробы + cooldown).
//   - single (легаси, флаг конфига single_upstream): один активный апстрим
//     (быстрейший по пробам) с failover-обходом по списку.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Log — тот же минимальный интерфейс, что у xboxdns.Manager.
type Log interface {
	Info(category, msg string)
	Warn(category, msg string)
}

// UpstreamStatus — снимок состояния одного апстрима (для UI).
type UpstreamStatus struct {
	ID        string `json:"id"`
	Addr      string `json:"addr"`
	Type      string `json:"type"`
	Alive     bool   `json:"alive"`
	RTTms     int64  `json:"rtt_ms"`
	LastError string `json:"last_error,omitempty"`
	Active    bool   `json:"active"`
}

// PoolStatus — упрощённая запись пула для UI: адрес, шифрованный ли
// транспорт (DoH), жив ли сейчас и последний замер RTT.
type PoolStatus struct {
	Server string `json:"server"`
	Doh    bool   `json:"doh"`
	OK     bool   `json:"ok"`
	LastMs int64  `json:"last_ms"`
}

// Режимы резолвера (поле Status.Mode).
const (
	modeMulti  = "multi"
	modeSingle = "single"
)

// Status — состояние прокси целиком.
type Status struct {
	Running   bool             `json:"running"`
	ListenV4  bool             `json:"listen_v4"`
	ListenV6  bool             `json:"listen_v6"`
	Mode      string           `json:"mode"`
	Active    *UpstreamStatus  `json:"active,omitempty"`
	Upstreams []UpstreamStatus `json:"upstreams"`
	Pool      []PoolStatus     `json:"pool"`
	Queries   uint64           `json:"queries"`
	Failures  uint64           `json:"failures"`
	Cached    int              `json:"cached"`
}

// OnSwitch — колбэк приложения: сменился активный апстрим (событие в UI).
// Срабатывает только в легаси-режиме single; в multi переключений нет.
type OnSwitch func(from, to Upstream, reason string)

const (
	dohGraceWindow   = 150 * time.Millisecond // ожидание DoH-ответа после первого plain/dot
	dohGraceWarm     = 600 * time.Millisecond // то же в режиме warm_grace (прогрев медленнее, окно больше)
	activeCooldown   = 30 * time.Second       // провалившийся активный не выбирается (single)
	reprobeInterval  = 5 * time.Minute        // фоновые перепробы всех апстримов
	warmInterval     = 60 * time.Second       // прогрев DoH-соединений (антиподмена warm_grace)
	switchHysteresis = 2                      // переход на быстрейший только если он в 2 раза быстрее текущего
	maxFailoverTry   = 3                      // апстримов на один запрос (single)
	inflightLimit    = 128                    // потолок одновременных обработок пакетов
)

// Режимы DNS-антиподмена (Proxy.SetAntipoison; значения из config.XboxDns).
const (
	AntipoisonOff       = "off"
	AntipoisonNXWait    = "nxdomain_wait"
	AntipoisonSuffixDoh = "suffix_doh"
	AntipoisonWarmGrace = "warm_grace"
)

// Proxy — локальный резолвер: слушатели + пул апстримов + кэш.
type Proxy struct {
	log Log

	mu        sync.RWMutex
	upstreams []*upstreamClient
	activeIdx int
	single    bool // легаси-режим «один активный + failover» (дефолт — multi)

	cache   *dnsCache
	running bool

	udp4, udp6 *net.UDPConn
	tcp4, tcp6 net.Listener
	stopCh     chan struct{}
	wg         sync.WaitGroup

	queries  atomic.Uint64
	failures atomic.Uint64

	// singleflight: одинаковые запросы в полёте сливаются в один обмен.
	sfMu     sync.Mutex
	inflight map[string]*inflightCall

	// DNS-антиподмена (SetAntipoison): подмена ответов UDP 53 на лету —
	// отравленный NXDOMAIN приходит быстрее честного DoH и выигрывал гонку.
	antiNXWait   bool     // негатив от plain при живом DoH не выигрывает гонку
	antiSuffixes []string // суффикс-лист: эти имена резолвятся только через DoH
	antiWarm     bool     // прогрев DoH-соединений + удвоенное окно ожидания

	OnSwitch OnSwitch
}

type inflightCall struct {
	done chan struct{}
	resp []byte
	err  error
}

// New — создать прокси (не запущен). Режим по умолчанию — multi.
func New(log Log) *Proxy {
	return &Proxy{
		log:      log,
		cache:    newDNSCache(),
		stopCh:   make(chan struct{}),
		inflight: make(map[string]*inflightCall),
	}
}

// SetSingleMode — включить легаси-режим «один активный апстрим + failover»
// (флаг конфига single_upstream). Применяется к следующим запросам,
// пересборки апстримов не требует.
func (p *Proxy) SetSingleMode(on bool) {
	p.mu.Lock()
	p.single = on
	p.mu.Unlock()
}

func (p *Proxy) isSingle() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.single
}

// SetAntipoison — режим DNS-антиподмена: off | nxdomain_wait | suffix_doh |
// warm_grace; suffixes — суффикс-лист подменяемых доменов (пустой или
// suffixEnabled=false — фильтра нет; вызывающий передаёт пользовательский
// список или встроенный). Применяется к следующим запросам, пересборка
// апстримов не нужна.
func (p *Proxy) SetAntipoison(mode string, suffixEnabled bool, suffixes []string) {
	p.mu.Lock()
	switch mode {
	case AntipoisonNXWait, AntipoisonSuffixDoh, AntipoisonWarmGrace:
		p.antiNXWait = true
		p.antiWarm = mode == AntipoisonWarmGrace
	case AntipoisonOff:
		p.antiNXWait = false
		p.antiWarm = false
	}
	p.antiSuffixes = nil
	if suffixEnabled {
		for _, s := range suffixes {
			if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
				p.antiSuffixes = append(p.antiSuffixes, s)
			}
		}
	}
	p.mu.Unlock()
	p.log.Info("dnsproxy", fmt.Sprintf("antipoison: mode=%s suffixes=%d", mode, len(p.antiSuffixes)))
}

// antiNXWaitActive — негатив от plain должен ждать DoH.
func (p *Proxy) antiNXWaitActive() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.antiNXWait
}

// antiGraceDur — окно ожидания DoH (warm_grace — удвоенное).
func (p *Proxy) antiGraceDur() time.Duration {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.antiWarm {
		return dohGraceWarm
	}
	return dohGraceWindow
}

// antiSuffixMatch — имя запроса попадает в суффикс-лист подменяемых
// (точное совпадение или поддомен).
func (p *Proxy) antiSuffixMatch(name string) bool {
	if name == "" {
		return false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, s := range p.antiSuffixes {
		if name == s || strings.HasSuffix(name, "."+s) {
			return true
		}
	}
	return false
}

// Start — привязать UDP/TCP сокеты на 127.0.0.1 и [::1]:53 и запустить циклы.
// IPv6 не обязателен: нет v6-стека — работает v4-часть.
func (p *Proxy) Start() error {
	p.mu.Lock()
	if p.running {
		p.mu.Unlock()
		return nil
	}
	var errs []string
	if c, err := bindUDP("127.0.0.1:53"); err != nil {
		errs = append(errs, "udp4: "+err.Error())
	} else {
		p.udp4 = c
	}
	if c, err := bindUDP("[::1]:53"); err != nil {
		errs = append(errs, "udp6: "+err.Error())
	} else {
		p.udp6 = c
	}
	if l, err := net.Listen("tcp", "127.0.0.1:53"); err != nil {
		errs = append(errs, "tcp4: "+err.Error())
	} else {
		p.tcp4 = l
	}
	if l, err := net.Listen("tcp", "[::1]:53"); err != nil {
		errs = append(errs, "tcp6: "+err.Error())
	} else {
		p.tcp6 = l
	}
	if p.udp4 == nil && p.tcp4 == nil {
		p.mu.Unlock()
		return fmt.Errorf("proxy bind failed: %s", joinErrs(errs))
	}
	p.running = true
	p.mu.Unlock()

	for _, e := range errs {
		p.log.Warn("dnsproxy", e)
	}
	if p.udp4 != nil {
		p.spawn(func() { p.serveUDP(p.udp4) })
	}
	if p.udp6 != nil {
		p.spawn(func() { p.serveUDP(p.udp6) })
	}
	if p.tcp4 != nil {
		p.spawn(func() { p.serveTCP(p.tcp4) })
	}
	if p.tcp6 != nil {
		p.spawn(func() { p.serveTCP(p.tcp6) })
	}
	p.spawn(p.reprobeLoop)
	p.log.Info("dnsproxy", fmt.Sprintf("listening on 127.0.0.1:53 (v4=%v v6=%v), %d upstreams",
		p.udp4 != nil, p.udp6 != nil, len(p.upstreams)))
	return nil
}

// Stop — остановить слушатели и закрыть соединения апстримов.
func (p *Proxy) Stop() {
	p.mu.Lock()
	if !p.running {
		p.mu.Unlock()
		return
	}
	p.running = false
	udp4, udp6, tcp4, tcp6 := p.udp4, p.udp6, p.tcp4, p.tcp6
	p.udp4, p.udp6, p.tcp4, p.tcp6 = nil, nil, nil, nil
	ups := append([]*upstreamClient(nil), p.upstreams...)
	p.mu.Unlock()

	close(p.stopCh)
	for _, c := range []*net.UDPConn{udp4, udp6} {
		if c != nil {
			c.Close()
		}
	}
	for _, l := range []net.Listener{tcp4, tcp6} {
		if l != nil {
			l.Close()
		}
	}
	for _, u := range ups {
		u.closeDot()
	}
	p.wg.Wait()
	p.log.Info("dnsproxy", "stopped")
}

// Running — прокси запущен.
func (p *Proxy) Running() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.running
}

// SetUpstreams — заменить набор апстримов (пересборка при смене источников
// в конфиге). Дубликаты (тип+адрес) снимаются. Пробы запускаются фоном:
// в single-режиме активным становится быстрейший живой, в multi — просто
// обновляется живость пула. Запросы в момент пересборки идут по старому
// набору до замены указателя. Набор совпал с текущим — пересборки и
// повторных проб нет: dnsReconfigure дёргается каждым опросом статуса,
// пробы на тик недопустимы.
func (p *Proxy) SetUpstreams(list []Upstream) {
	dedup := make([]Upstream, 0, len(list))
	seen := map[string]bool{}
	for _, u := range list {
		if u.Addr == "" || !validUpstreamType(u.Type) {
			continue
		}
		key := u.Type + "|" + strings.ToLower(u.Addr)
		if seen[key] {
			continue
		}
		seen[key] = true
		dedup = append(dedup, u)
	}

	p.mu.RLock()
	same := len(dedup) == len(p.upstreams)
	if same {
		for i := range dedup {
			if p.upstreams[i].Addr != dedup[i].Addr || p.upstreams[i].Type != dedup[i].Type {
				same = false
				break
			}
		}
	}
	p.mu.RUnlock()
	if same {
		return
	}

	clients := make([]*upstreamClient, len(dedup))
	for i, u := range dedup {
		clients[i] = newUpstreamClient(u)
	}
	p.mu.Lock()
	old := p.upstreams
	p.upstreams = clients
	p.activeIdx = 0
	p.mu.Unlock()
	for _, o := range old {
		o.closeDot()
	}

	if len(dedup) > 0 {
		p.spawn(func() { p.probeAll(!p.isSingle()) })
	}
	p.log.Info("dnsproxy", fmt.Sprintf("upstreams set: %d (mode %s, probing)", len(dedup), p.modeName()))
}

// probeAll — параллельные пробы всех апстримов; в single-режиме после проб
// перевыбирается активный (choose).
func (p *Proxy) probeAll(choose bool) {
	p.mu.RLock()
	ups := append([]*upstreamClient(nil), p.upstreams...)
	p.mu.RUnlock()
	if len(ups) == 0 {
		return
	}
	var wg sync.WaitGroup
	for _, u := range ups {
		wg.Add(1)
		go func(u *upstreamClient) {
			defer wg.Done()
			_ = u.probe()
		}(u)
	}
	wg.Wait()
	if choose && p.isSingle() {
		p.selectActive(false)
	}
}

// selectActive — single-режим: выбрать активный апстрим — быстрейший живой
// вне cooldown; гистерезис — переход с живого текущего только при двукратном
// преимуществе. В multi-режиме не вызывается.
func (p *Proxy) selectActive(force bool) {
	p.mu.RLock()
	if len(p.upstreams) == 0 || !p.single {
		p.mu.RUnlock()
		return
	}
	if p.activeIdx >= len(p.upstreams) {
		p.activeIdx = 0
	}
	cur := p.upstreams[p.activeIdx]
	bestIdx := -1
	bestRTT := int64(-1)
	for i, u := range p.upstreams {
		u.mu.RLock()
		alive, rtt, cd := u.alive, u.rttMs, u.cooldown
		u.mu.RUnlock()
		if !alive || time.Now().Before(cd) {
			continue
		}
		if bestIdx < 0 || rtt < bestRTT || (rtt == bestRTT && bestRTT == 0) {
			bestIdx, bestRTT = i, rtt
		}
	}
	p.mu.RUnlock()
	if bestIdx < 0 {
		// никто жив: остаёмся на текущем (возможно ответит) — провал запроса
		// всё равно уведёт failover по списку.
		return
	}
	best := p.upstreams[bestIdx]
	if best == cur {
		return
	}
	cur.mu.RLock()
	curAlive := cur.alive && !time.Now().Before(cur.cooldown)
	curRTT := cur.rttMs
	cur.mu.RUnlock()
	if !force && curAlive {
		// гистерезис: быстрейший должен быть ощутимо быстрее
		if curRTT > 0 && bestRTT >= curRTT/switchHysteresis {
			return
		}
	}
	p.setActive(best, "probe")
}

// order — single-режим: порядок обхода апстримов для запроса: активный
// (если он вне cooldown), затем остальные живые по RTT; мёртвые и остывающие —
// в конце (последняя надежда).
func (p *Proxy) order() []*upstreamClient {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.upstreams) == 0 {
		return nil
	}
	idx := p.activeIdx
	if idx >= len(p.upstreams) {
		idx = 0
	}
	cur := p.upstreams[idx]
	rest := make([]*upstreamClient, 0, len(p.upstreams)-1)
	for i, u := range p.upstreams {
		if i == idx {
			continue
		}
		rest = append(rest, u)
	}
	sort.SliceStable(rest, func(a, b int) bool {
		ra, rb := rankUpstream(rest[a]), rankUpstream(rest[b])
		if ra != rb {
			return ra < rb
		}
		rest[a].mu.RLock()
		rtta := rest[a].rttMs
		rest[a].mu.RUnlock()
		rest[b].mu.RLock()
		rttb := rest[b].rttMs
		rest[b].mu.RUnlock()
		return rtta < rttb
	})
	// Активный в cooldown (только что провалился) — не тратим таймаут запроса:
	// он уходит в конец списка.
	out := make([]*upstreamClient, 0, len(p.upstreams))
	if rankUpstream(cur) == 0 {
		out = append(out, cur)
		out = append(out, rest...)
	} else {
		out = append(out, rest...)
		out = append(out, cur)
	}
	return out
}

// setActive — single-режим: назначить апстрим активным (failover/перепробы)
// и уведомить UI. В multi-режиме переключений нет — не вызывается.
func (p *Proxy) setActive(u *upstreamClient, reason string) bool {
	p.mu.Lock()
	idx := -1
	for i, c := range p.upstreams {
		if c == u {
			idx = i
			break
		}
	}
	if idx < 0 || idx == p.activeIdx {
		p.mu.Unlock()
		return false
	}
	var from Upstream
	if p.activeIdx < len(p.upstreams) {
		from = p.upstreams[p.activeIdx].Upstream
	}
	p.activeIdx = idx
	p.mu.Unlock()
	if p.OnSwitch != nil {
		p.OnSwitch(from, u.Upstream, reason)
	}
	return true
}

// rankUpstream — чем меньше, тем раньше в failover (single): живой вне cooldown < живой < мёртвый.
func rankUpstream(u *upstreamClient) int {
	u.mu.RLock()
	defer u.mu.RUnlock()
	switch {
	case u.alive && !time.Now().Before(u.cooldown):
		return 0
	case u.alive:
		return 1
	default:
		return 2
	}
}

// modeName — имя текущего режима для логов и статуса.
func (p *Proxy) modeName() string {
	if p.isSingle() {
		return modeSingle
	}
	return modeMulti
}

// exchange — один запрос через пул: кэш → singleflight → обмен с пулом.
func (p *Proxy) exchange(query []byte) ([]byte, error) {
	key := cacheKey(query)
	if resp := p.cache.get(key); resp != nil {
		return rewriteID(resp, binary.BigEndian.Uint16(query[0:2])), nil
	}
	resp, err, _ := p.doSingleflight(key, query)
	return resp, err
}

// doSingleflight — слить одинаковые запросы в один обмен с пулом.
func (p *Proxy) doSingleflight(key string, query []byte) ([]byte, error, bool) {
	p.sfMu.Lock()
	if call, ok := p.inflight[key]; ok {
		p.sfMu.Unlock()
		<-call.done
		return call.resp, call.err, true
	}
	call := &inflightCall{done: make(chan struct{})}
	p.inflight[key] = call
	p.sfMu.Unlock()

	defer func() {
		p.sfMu.Lock()
		delete(p.inflight, key)
		p.sfMu.Unlock()
		close(call.done)
	}()

	call.resp, call.err = p.upstreamExchange(query)
	return call.resp, call.err, false
}

// upstreamExchange — обмен с пулом: multi — гонка всех живых, single —
// failover-обход по списку (активный и дальше по живости, до 3 попыток).
func (p *Proxy) upstreamExchange(query []byte) ([]byte, error) {
	if !p.isSingle() {
		return p.raceExchange(query)
	}
	ups := p.order()
	if len(ups) == 0 {
		return nil, errors.New("no upstreams configured")
	}
	var lastErr error
	tried := 0
	for _, u := range ups {
		if tried >= maxFailoverTry {
			break
		}
		tried++
		ctx, cancel := context.WithTimeout(context.Background(), exchangeTimeout)
		resp, err := u.Exchange(ctx, query)
		cancel()
		if err == nil {
			// Ответил не активный — переводим его в активные (failover) и
			// уведомляем UI: последующие запросы пойдут сразу в него.
			p.setActive(u, "failover")
			return resp, nil
		}
		// каждый провал апстрима считается (failover виден в статусе)
		p.failures.Add(1)
		lastErr = err
	}
	return nil, fmt.Errorf("all upstreams failed: %w", lastErr)
}

// candidates — апстримы для гонки (multi): все живые вне cooldown; таких нет —
// весь пул (запрос всё равно уйдёт, провалы вернут клиенту SERVFAIL).
func (p *Proxy) candidates() []*upstreamClient {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.upstreams) == 0 {
		return nil
	}
	live := make([]*upstreamClient, 0, len(p.upstreams))
	for _, u := range p.upstreams {
		if rankUpstream(u) == 0 {
			live = append(live, u)
		}
	}
	if len(live) > 0 {
		return live
	}
	return append([]*upstreamClient(nil), p.upstreams...)
}

// raceExchange — мультиапстримный режим: запрос уходит ВСЕМ кандидатам
// параллельно. Каждый ответ сразу попадает в кэш (даже после возврата
// победителя — доигрывающие горутины кладут свои ответы). Победитель:
//   - любой DoH-ответ — шифрованный транспорт высшего приоритета, выигрывает
//     немедленно (в том числе у уже пришедшего plain);
//   - иначе первый валидный ответ, но если в пуле есть DoH — окно
//     ожидания DoH (антиподмена warm_grace удваивает); по истечении окна
//     отдаётся лучший пришедший (dot приоритетнее plain).
//
// DNS-антиподмена (SetAntipoison): суффикс-лист — имена из списка уходят
// только DoH-кандидатам; nxdomain_wait — негатив (NXDOMAIN) от plain/dot при
// живом DoH гонку не завершает: держим его и ждём DoH до исхода обменов
// (отравленный NXDOMAIN подмешивается на пути быстрее честного DoH —
// живой замер 04.12.2026). DoH так и не пришёл — отдаём лучший пришедший.
func (p *Proxy) raceExchange(query []byte) ([]byte, error) {
	cands := p.candidates()
	if len(cands) == 0 {
		return nil, errors.New("no upstreams configured")
	}
	// Антиподмена suffix-лист: подменяемые имена — только DoH-кандидатам.
	if p.antiSuffixMatch(queryName(query)) {
		var dohOnly []*upstreamClient
		for _, u := range cands {
			if u.Type == TypeDoh {
				dohOnly = append(dohOnly, u)
			}
		}
		if len(dohOnly) > 0 {
			cands = dohOnly
		}
	}
	key := cacheKey(query)
	hasDoh := false
	for _, u := range cands {
		if u.Type == TypeDoh {
			hasDoh = true
			break
		}
	}
	graceDur := p.antiGraceDur()
	nxWait := p.antiNXWaitActive()

	type raceResult struct {
		resp []byte
		pr   int // 0 plain, 1 dot, 2 doh
	}
	results := make(chan raceResult, len(cands))
	for _, u := range cands {
		go func(u *upstreamClient) {
			ctx, cancel := context.WithTimeout(context.Background(), exchangeTimeout)
			defer cancel()
			resp, err := u.Exchange(ctx, query)
			if err != nil {
				p.failures.Add(1)
				results <- raceResult{}
				return
			}
			p.cache.put(key, resp)
			pr := 0
			switch u.Type {
			case TypeDoh:
				pr = 2
			case TypeDot:
				pr = 1
			}
			results <- raceResult{resp: resp, pr: pr}
		}(u)
	}

	var best []byte
	bestPr := -1
	var graceC <-chan time.Time
	var grace *time.Timer
	received := 0
	holding := false // антиподмена: держим пришедший негатив и ждём DoH
	for received < len(cands) {
		select {
		case r := <-results:
			received++
			if r.resp == nil {
				continue
			}
			if r.pr > bestPr {
				best, bestPr = r.resp, r.pr
			}
			if r.pr == 2 || !hasDoh {
				// DoH пришёл (высший приоритет) либо DoH в пуле нет —
				// ждать больше нечего.
				if grace != nil {
					grace.Stop()
				}
				return best, nil
			}
			if graceC == nil && !holding {
				grace = time.NewTimer(graceDur)
				graceC = grace.C
			}
		case <-graceC:
			if holding {
				// Уже решено ждать DoH — новый негатив/окно не меняют решения.
				graceC = nil
				continue
			}
			if nxWait && hasDoh && best != nil && bestPr < 2 && rcode(best) == 3 {
				holding = true
				graceC = nil
				continue
			}
			return best, nil
		}
	}
	if grace != nil {
		grace.Stop()
	}
	if best != nil {
		return best, nil
	}
	return nil, fmt.Errorf("all %d upstreams failed", len(cands))
}

// ---------- слушатели ----------

func bindUDP(addr string) (*net.UDPConn, error) {
	ua, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, err
	}
	return net.ListenUDP("udp", ua)
}

// serveUDP — цикл чтения UDP-сокета: горутина на пакет (с потолком inflight).
func (p *Proxy) serveUDP(conn *net.UDPConn) {
	buf := make([]byte, 4096)
	for {
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			p.mu.RLock()
			running := p.running
			p.mu.RUnlock()
			if !running {
				return
			}
			continue
		}
		q := append([]byte(nil), buf[:n]...)
		p.spawn(func() {
			resp := p.handlePacket(q)
			if resp == nil {
				return
			}
			if _, err := conn.WriteToUDP(resp, addr); err != nil {
				p.log.Warn("dnsproxy", "udp reply: "+err.Error())
			}
		})
	}
}

// serveTCP — приём TCP-соединений: запрос/ответ с 2-байтовым префиксом,
// несколько запросов на соединение (по порядку).
func (p *Proxy) serveTCP(l net.Listener) {
	for {
		conn, err := l.Accept()
		if err != nil {
			p.mu.RLock()
			running := p.running
			p.mu.RUnlock()
			if !running {
				return
			}
			continue
		}
		p.spawn(func() { p.handleTCPConn(conn) })
	}
}

func (p *Proxy) handleTCPConn(conn net.Conn) {
	defer conn.Close()
	var hdr [2]byte
	for {
		conn.SetDeadline(time.Now().Add(10 * time.Second))
		if _, err := readFull(conn, hdr[:]); err != nil {
			return
		}
		n := int(binary.BigEndian.Uint16(hdr[:]))
		if n == 0 {
			return
		}
		q := make([]byte, n)
		if _, err := readFull(conn, q); err != nil {
			return
		}
		resp := p.handlePacket(q)
		if resp == nil || len(resp) > 0xFFFF {
			return
		}
		binary.BigEndian.PutUint16(hdr[:], uint16(len(resp)))
		if _, err := conn.Write(hdr[:]); err != nil {
			return
		}
		if _, err := conn.Write(resp); err != nil {
			return
		}
	}
}

func readFull(conn net.Conn, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := conn.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// handlePacket — валидация, счётчики, обмен, SERVFAIL-заглушка при провале.
func (p *Proxy) handlePacket(q []byte) []byte {
	if len(q) < 12 || !validQuery(q) || !isQuery(q) {
		return nil
	}
	p.queries.Add(1)
	resp, err := p.exchange(q)
	if err != nil {
		if sf := servfailReply(q); sf != nil {
			return sf
		}
		return nil
	}
	return resp
}

// spawn — горутина воркера с ожиданием через wg.
func (p *Proxy) spawn(fn func()) {
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		fn()
	}()
}

// reprobeLoop — фоновые перепробы пула: восстановление живых (в single ещё
// и перевыбор активного) и периодический журнал состояния пула вместо
// логов переключений.
func (p *Proxy) reprobeLoop() {
	t := time.NewTicker(reprobeInterval)
	defer t.Stop()
	warm := time.NewTicker(warmInterval)
	defer warm.Stop()
	for {
		select {
		case <-p.stopCh:
			return
		case <-t.C:
			p.probeAll(!p.isSingle())
			p.logPoolState()
		case <-warm.C:
			// warm_grace: прогрев DoH-соединений — к моменту реального
			// запроса keep-alive жив и DoH отвечает в пределах grace-окна.
			if p.antiWarmActive() {
				p.warmDoh()
			}
		}
	}
}

// warmDoh — лёгкая проба всех DoH-апстримов (поддержка keep-alive).
func (p *Proxy) warmDoh() {
	p.mu.RLock()
	var ups []*upstreamClient
	for _, u := range p.upstreams {
		if u.Type == TypeDoh {
			ups = append(ups, u)
		}
	}
	p.mu.RUnlock()
	for _, u := range ups {
		go func(c *upstreamClient) { _ = c.probe() }(u)
	}
}

// antiWarmActive — прогрев включён (антиподмена warm_grace).
func (p *Proxy) antiWarmActive() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.antiWarm
}

// Probe — внешняя проверка готовности: параллельная проба всего пула,
// достаточно любого ответившего. Используется pre-flight'ом включения DNS.
func (p *Proxy) Probe() error {
	p.mu.RLock()
	ups := append([]*upstreamClient(nil), p.upstreams...)
	p.mu.RUnlock()
	if len(ups) == 0 {
		return errors.New("no upstreams configured")
	}
	query := buildProbeQuery()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errs := make(chan error, len(ups))
	for _, u := range ups {
		go func(u *upstreamClient) {
			cctx, ccancel := context.WithTimeout(ctx, exchangeTimeout)
			defer ccancel()
			_, err := u.Exchange(cctx, query)
			errs <- err
		}(u)
	}
	for i := 0; i < len(ups); i++ {
		if <-errs == nil {
			return nil // первый успех отменяет остальных (defer cancel)
		}
	}
	return errors.New("no upstream responds to probe")
}

// logPoolState — периодический журнал пула (замена failover-логов):
// сколько апстримов живо, кто мёртв и почему.
func (p *Proxy) logPoolState() {
	p.mu.RLock()
	total := len(p.upstreams)
	alive := 0
	var dead []string
	for _, u := range p.upstreams {
		u.mu.RLock()
		ok := u.alive && !time.Now().Before(u.cooldown)
		errStr := u.lastErr
		u.mu.RUnlock()
		if ok {
			alive++
			continue
		}
		if len(dead) < 4 {
			d := u.Addr
			if errStr != "" {
				d += " (" + errStr + ")"
			}
			dead = append(dead, d)
		}
	}
	p.mu.RUnlock()
	if total == 0 {
		return
	}
	msg := fmt.Sprintf("pool: %d/%d alive", alive, total)
	if len(dead) > 0 {
		msg += ", dead: " + strings.Join(dead, ", ")
	}
	p.log.Info("dnsproxy", msg)
}

// Status — снимок для UI/API.
func (p *Proxy) Status() Status {
	p.mu.RLock()
	defer p.mu.RUnlock()
	single := p.single
	st := Status{
		Running:  p.running,
		ListenV4: p.udp4 != nil || p.tcp4 != nil,
		ListenV6: p.udp6 != nil || p.tcp6 != nil,
		Mode:     modeMulti,
		Queries:  p.queries.Load(),
		Failures: p.failures.Load(),
		Cached:   p.cache.size(),
	}
	if single {
		st.Mode = modeSingle
	}
	now := time.Now()
	st.Upstreams = make([]UpstreamStatus, 0, len(p.upstreams))
	st.Pool = make([]PoolStatus, 0, len(p.upstreams))
	for i, u := range p.upstreams {
		u.mu.RLock()
		ok := u.alive && !now.Before(u.cooldown)
		us := UpstreamStatus{
			ID:        u.ID,
			Addr:      u.Addr,
			Type:      u.Type,
			Alive:     u.alive,
			RTTms:     u.rttMs,
			LastError: u.lastErr,
			Active:    single && i == p.activeIdx,
		}
		u.mu.RUnlock()
		st.Upstreams = append(st.Upstreams, us)
		st.Pool = append(st.Pool, PoolStatus{
			Server: u.Addr,
			Doh:    u.Type == TypeDoh,
			OK:     ok,
			LastMs: us.RTTms,
		})
		if us.Active {
			s := us
			st.Active = &s
		}
	}
	return st
}

func validUpstreamType(t string) bool {
	switch t {
	case TypePlain, TypeDot, TypeDoh:
		return true
	}
	return false
}

func joinErrs(errs []string) string {
	out := ""
	for i, e := range errs {
		if i > 0 {
			out += "; "
		}
		out += e
	}
	return out
}
