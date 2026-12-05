//go:build windows

package xboxdns

import (
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"zpui/internal/config"
	"zpui/internal/executil"
)

// Управление системным DNS Windows. Два режима:
//   - proxy (основной): в систему прописывается 127.0.0.1 (и ::1 в v6-стек),
//     запросы обслуживает локальный резолвер internal/dnsproxy с апстримами
//     plain/DoT/DoH; список m.servers хранит plain-адреса для fallback
//     (Shutdown/zsvc — DNS без прокси).
//   - plain (fallback): адреса включённых серверов прописываются напрямую
//     (прежнее поведение, только IPv4).
//
// Применение — ПЕРВИЧНЫЙ физический адаптер (лучший маршрут по умолчанию, не
// виртуальный). Чтение состояния — реестр, применение — dnsapi с
// netsh-фолбэком, PowerShell не используется.

// LoopbackV4 / LoopbackV6 — адреса прокси в системе.
const (
	LoopbackV4 = "127.0.0.1"
	LoopbackV6 = "::1"
)

// AdapterDNS — текущие системные DNS одного адаптера (IPv4 и IPv6 вместе).
type AdapterDNS struct {
	Name string   `json:"name"`
	DNS  []string `json:"dns"`
}

// ServerHealth — результат проверки одного DNS-сервера.
type ServerHealth struct {
	Server string `json:"server"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
}

// Health — снимок проверки доступности серверов. OK = отвечает хотя бы один.
type Health struct {
	Servers   []ServerHealth `json:"servers"`
	OK        bool           `json:"ok"`
	CheckedAt time.Time      `json:"checked_at"`
}

// FailText — перечень несработавших серверов одной строкой (для причин).
func (h *Health) FailText() string {
	var parts []string
	for _, s := range h.Servers {
		if !s.OK {
			parts = append(parts, s.Server+": "+s.Error)
		}
	}
	return strings.Join(parts, "; ")
}

// Log — минимальный лог-интерфейс менеджера: приложение передаёт свой
// slog-логгер, служба ZPUI — адаптер над служебным журналом.
type Log interface {
	Info(category, msg string)
	Warn(category, msg string)
}

type Manager struct {
	mu         sync.RWMutex
	enabled    bool
	proxyMode  bool            // proxy — в системе loopback; plain — адреса напрямую
	servers    []string        // plain-адреса источников (fallback/probe/RepairPlain)
	original   []string        // снимок "adapter|family|значение" до первого применения
	knownOurs  map[string]bool // все адреса, которые продукт вообще может прописать
	lastHealth *Health
	log        Log
}

func NewManager(log Log) *Manager {
	return &Manager{log: log}
}

// logInfo / logWarn — nil-безопасное логирование (Manager создаётся и с nil
// логгером — тесты, служба без журнала).
func (m *Manager) logInfo(category, msg string) {
	if m.log != nil {
		m.log.Info(category, msg)
	}
}

func (m *Manager) logWarn(category, msg string) {
	if m.log != nil {
		m.log.Warn(category, msg)
	}
}

// Configure задаёт список plain-адресов источников (fallback для Shutdown/zsvc).
func (m *Manager) Configure(servers []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.servers = append([]string(nil), servers...)
}

// SetProxyMode переключает режим применения: proxy (loopback) / plain.
func (m *Manager) SetProxyMode(on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.proxyMode = on
}

// ProxyMode — текущий режим применения.
func (m *Manager) ProxyMode() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.proxyMode
}

// SetKnownOurs задаёт полную вселенную «наших» адресов: пресет сервиса,
// легаси-адреса, все базовые провайдеры и пользовательские записи — даже
// выключенные. Снимок предыдущих адресов и чистка остатков сверяются с ней:
// адрес, попавший в снимок как «предыдущий», при выключении вернулся бы
// в систему и жил там вечно.
func (m *Manager) SetKnownOurs(ips []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.knownOurs = make(map[string]bool, len(ips))
	for _, ip := range ips {
		m.knownOurs[strings.ToLower(strings.TrimSpace(ip))] = true
	}
}

// isOursLocked — адрес принадлежит продукту (серверы, вселенная, loopback).
func (m *Manager) isOursLocked(v string) bool {
	if v == LoopbackV4 || v == LoopbackV6 {
		return true
	}
	if m.knownOurs[strings.ToLower(strings.TrimSpace(v))] {
		return true
	}
	for _, o := range m.servers {
		if strings.EqualFold(v, o) {
			return true
		}
	}
	return false
}

func (m *Manager) IsEnabled() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.enabled
}

// SetPrevious загружает снимок DNS из config.json (при старте приложения).
func (m *Manager) SetPrevious(entries []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(entries) == 0 {
		m.original = nil
		return
	}
	m.original = append([]string(nil), entries...)
}

// Previous — текущий снимок для персистенции в config.json.
func (m *Manager) Previous() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]string(nil), m.original...)
}

// SystemDNS — текущие DNS поднятых адаптеров (IPv4+IPv6, без дублей).
// Читается из реестра, без внешних процессов.
func SystemDNS() []AdapterDNS {
	var out []AdapterDNS
	for _, a := range listAdapters() {
		if !a.Up {
			continue
		}
		ips := adapterDNSIPs(a.GUID)
		if ips == nil {
			ips = []string{}
		}
		out = append(out, AdapterDNS{Name: a.Name, DNS: ips})
	}
	return out
}

// SystemDNSFlat — плоские списки системных DNS всех поднятых адаптеров
// (IPv4 и IPv6 раздельно, без дублей) для панели «Сейчас в системе».
func SystemDNSFlat() (v4, v6 []string) {
	seen := map[string]bool{}
	for _, a := range listAdapters() {
		if !a.Up {
			continue
		}
		v4s, v4d := registryDNSValues(tcpipKeyFmt, a.GUID)
		v6s, v6d := registryDNSValues(tcpip6Fmt, a.GUID)
		all := make([]string, 0, len(v4s)+len(v4d)+len(v6s)+len(v6d))
		all = append(all, v4s...)
		all = append(all, v4d...)
		all = append(all, v6s...)
		all = append(all, v6d...)
		for _, ip := range all {
			if seen[ip] {
				continue
			}
			p := net.ParseIP(ip)
			if p == nil {
				continue
			}
			seen[ip] = true
			if p.To4() != nil {
				v4 = append(v4, ip)
			} else {
				v6 = append(v6, ip)
			}
		}
	}
	return v4, v6
}

// CheckAvailable — доступен ли сервис xbox-dns.ru (TCP:443 до его адреса).
func (m *Manager) CheckAvailable() bool {
	ips, err := net.LookupHost("xbox-dns.ru")
	if err != nil || len(ips) == 0 {
		return false
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(ips[0], "443"), 4*time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// CheckServers проверяет, что сконфигурированные адреса реально отвечают
// (тестовый резолв UDP:53 на каждый, 2 попытки). Жив — хотя бы один.
func (m *Manager) CheckServers() *Health {
	m.mu.RLock()
	servers := append([]string(nil), m.servers...)
	m.mu.RUnlock()
	return m.CheckServersOf(servers)
}

// CheckServersOf проверяет произвольный список адресов — не только
// сконфигурированные: вкладка DNS показывает живость каждого провайдера,
// включая выключенные. Снимок сохраняется в lastHealth.
func (m *Manager) CheckServersOf(servers []string) *Health {
	h := m.probeServers(servers)
	m.mu.Lock()
	m.lastHealth = h
	m.mu.Unlock()
	return h
}

// probeServers — сама проверка без записи в lastHealth. Служебные проверки
// (pre-flight включения, сторож) не должны затирать полный снимок доступности:
// он после них терял выключенных провайдеров, и индикаторы вкладки гасли.
// Серверы проверяются параллельно (как и резолвер — все соединения сразу),
// порядок результатов следует порядку входного списка.
func (m *Manager) probeServers(servers []string) *Health {
	h := &Health{CheckedAt: time.Now()}
	if len(servers) == 0 {
		h.Servers = append(h.Servers, ServerHealth{Server: "", Error: "no DNS servers configured"})
		return h
	}
	results := make([]ServerHealth, len(servers))
	var wg sync.WaitGroup
	for i, server := range servers {
		wg.Add(1)
		go func(i int, server string) {
			defer wg.Done()
			if err := dnsProbe(server); err != nil {
				results[i] = ServerHealth{Server: server, Error: err.Error()}
				return
			}
			results[i] = ServerHealth{Server: server, OK: true}
		}(i, server)
	}
	wg.Wait()
	for _, r := range results {
		h.Servers = append(h.Servers, r)
		if r.OK {
			h.OK = true
		}
	}
	return h
}

// CachedHealth — последний снимок CheckServers (nil — ещё не проверяли).
func (m *Manager) CachedHealth() *Health {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.lastHealth
}

// VerifyServers — проверка «хотя бы один отвечает» с ошибкой-причиной.
// Результат в lastHealth не пишется: вызывается сторожем и при старте,
// полный снимок доступности ведёт только фоновый цикл.
func (m *Manager) VerifyServers() error {
	m.mu.RLock()
	servers := append([]string(nil), m.servers...)
	m.mu.RUnlock()
	if h := m.probeServers(servers); !h.OK {
		return fmt.Errorf("dns servers do not respond: %s", h.FailText())
	}
	return nil
}

// testNoSystem — тестовый режим (ZPUI_TEST_NO_SYSTEM=1): go test на живой
// машине не должен трогать DNS реального адаптера, поэтому включённый
// менеджер в тестах всегда уходит в тихий ранний выход Enable.
func testNoSystem() bool { return os.Getenv("ZPUI_TEST_NO_SYSTEM") == "1" }

// IsSetInSystem — фактическая активность с учётом режима: proxy — на
// первичном адаптере стоит наш loopback; plain — статический DNS совпадает
// с одним из сконфигурированных адресов.
func (m *Manager) IsSetInSystem() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.isAppliedLocked()
}

// isAppliedLocked — IsSetInSystem без захвата mu: текущий режим применён
// на первичном адаптере (proxy — loopback, plain — один из серверов).
func (m *Manager) isAppliedLocked() bool {
	name := PrimaryAdapterName()
	if name == "" {
		return false
	}
	guid := adapterGUID(name)
	if guid == "" {
		return false
	}
	want := m.servers
	if m.proxyMode {
		want = []string{LoopbackV4}
	}
	for _, ip := range adapterStaticDNS(guid) {
		for _, s := range want {
			if strings.EqualFold(ip, s) {
				return true
			}
		}
	}
	return false
}

// HasLoopbackDNS — на адаптере стоит 127.0.0.1/::1: артефакт удалённого
// encrypted-режима, наш локальный резолвер больше не существует никогда.
func HasLoopbackDNS(name string) bool {
	guid := adapterGUID(name)
	if guid == "" {
		return false
	}
	for _, ip := range adapterStaticDNS(guid) {
		if ip == "127.0.0.1" || ip == "::1" {
			return true
		}
	}
	return false
}

// Enable включает DNS в режиме proxy: в первичный адаптер прописывается
// 127.0.0.1 (v4) и ::1 (v6-стек), обслуживание — локальный резолвер.
// Pre-flight (живость апстримов) делает вызывающий код прокси.Probe() —
// Manager применяет loopback и сохраняет снимок предыдущих DNS.
// Уже включено и loopback реально на адаптере — тихий nil: сторож каждые
// 5 минут не должен дёргать netsh и «Enabling...»; снимок не освежается.
func (m *Manager) Enable() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.servers) == 0 {
		return fmt.Errorf("нет ни одного источника DNS (включите провайдера или добавьте запись)")
	}

	if m.enabled && (m.isAppliedLocked() || testNoSystem()) {
		return nil
	}

	primary, guid, err := primaryAdapter()
	if err != nil {
		return err
	}

	// Снимок берётся только при первом применении: перерименение при
	// переключении провайдеров не должно записать наш же прошлый набор
	// (или адреса пользователя, живущие до нас) как «предыдущие».
	if len(m.original) == 0 {
		m.original = m.snapshotAdapter(primary, guid)
	}
	m.logInfo("xboxdns", fmt.Sprintf("Enabling DNS (proxy) on %s: loopback (previous=%v)", primary, m.original))

	if err := setStaticDNS(primary, guid, []string{LoopbackV4}, []string{LoopbackV6}); err != nil {
		return fmt.Errorf("system dns: %w", err)
	}

	m.cleanupForeignLocked(primary, nil)
	m.enabled = true
	m.logInfo("xboxdns", "DNS enabled (proxy mode)")
	return nil
}

// EnablePlain — fallback-режим: прописать plain-адреса напрямую (прежнее
// поведение). Pre-flight живости серверов здесь обязателен — иначе система
// останется без работающего DNS.
func (m *Manager) EnablePlain() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.servers) == 0 {
		return fmt.Errorf("в таблице нет IP-адресов DNS-серверов (добавьте сервер или включите пресет)")
	}

	// Pre-flight: применять можно только живые серверы.
	if h := m.probeServers(m.servers); !h.OK {
		return fmt.Errorf("DNS-серверы недоступны (%s)", h.FailText())
	}

	primary, guid, err := primaryAdapter()
	if err != nil {
		return err
	}

	if len(m.original) == 0 {
		m.original = m.snapshotAdapter(primary, guid)
	}
	m.logInfo("xboxdns", fmt.Sprintf("Enabling DNS (plain) on %s: v4=%v (previous=%v)", primary, m.servers, m.original))

	if err := setStaticDNS(primary, guid, m.servers, nil); err != nil {
		return fmt.Errorf("system dns: %w", err)
	}
	m.healLeakedV6(primary, guid)

	m.cleanupForeignLocked(primary, m.servers)
	m.enabled = true
	m.logInfo("xboxdns", "DNS enabled (plain mode)")
	return nil
}

// primaryAdapter — первичный адаптер + GUID (общая часть Enable*).
func primaryAdapter() (name, guid string, err error) {
	name = PrimaryAdapterName()
	if name == "" {
		return "", "", fmt.Errorf("не найден физический адаптер с маршрутом по умолчанию")
	}
	guid = adapterGUID(name)
	if guid == "" {
		return "", "", fmt.Errorf("не найден GUID адаптера %q", name)
	}
	return name, guid, nil
}

// Repair — сверка/починка применённого набора с учётом режима: proxy —
// перепрописывает loopback (127.0.0.1/::1), plain — текущий список серверов.
// БЕЗ pre-flight и нового снимка (DNS уже включён — snapshot делать нельзя,
// чтобы не записать наш набор как «предыдущий»). Полная перезапись списка
// добавляет недостающие и убирает лишние наши адреса за один вызов.
func (m *Manager) Repair() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.proxyMode {
		if len(m.servers) == 0 {
			return nil
		}
		primary, guid, err := primaryAdapter()
		if err != nil {
			return err
		}
		if err := setStaticDNS(primary, guid, []string{LoopbackV4}, []string{LoopbackV6}); err != nil {
			return err
		}
		m.cleanupForeignLocked(primary, nil)
		return nil
	}

	if len(m.servers) == 0 {
		return nil
	}
	primary, guid, err := primaryAdapter()
	if err != nil {
		return err
	}
	if err := setStaticDNS(primary, guid, m.servers, nil); err != nil {
		return err
	}
	m.healLeakedV6(primary, guid)
	m.cleanupForeignLocked(primary, m.servers)
	return nil
}

// RepairPlain — переключить применённый набор на plain-адреса (мостик
// Shutdown и службы: прокси гасится, в адаптере остаются прямые адреса
// источников, DNS работает без приложения). Наш v6-loopback снимается —
// без прокси он мёртв. Снимок не трогается — он нужен следующему Disable
// для восстановления исходных адресов. Plain-адресов нет (все источники
// шифрованные) — безопасный остаток: сброс первичного адаптера в DHCP.
func (m *Manager) RepairPlain() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.proxyMode = false

	primary, guid, err := primaryAdapter()
	if err != nil {
		return err
	}
	// Наш v6 (loopback/известные адреса) без прокси не живёт; чужие
	// v6-DNS пользователя не трогаются.
	if err := m.clearOursV6(primary, guid); err != nil {
		m.logWarn("xboxdns", "clear our IPv6 on plain switch: "+err.Error())
	}

	if len(m.servers) == 0 {
		if err := resetDNSToDHCP(primary, guid); err != nil {
			return err
		}
		m.logInfo("xboxdns", "DNS switched to DHCP (no plain addresses — all sources encrypted)")
		return nil
	}
	if err := setStaticDNS(primary, guid, m.servers, nil); err != nil {
		return err
	}
	m.healLeakedV6(primary, guid)
	m.cleanupForeignLocked(primary, m.servers)
	m.logInfo("xboxdns", fmt.Sprintf("DNS switched to plain fallback on %s: v4=%v", primary, m.servers))
	return nil
}

// clearOursV6 — снять статический v6-DNS, если на адаптере стоят наши адреса
// (loopback, легаси-пресет). Вызывается под m.mu.
func (m *Manager) clearOursV6(name, guid string) error {
	v6, _ := registryDNSValues(tcpip6Fmt, guid)
	ours := false
	for _, a := range v6 {
		if m.isOursLocked(a) {
			ours = true
			break
		}
	}
	if !ours {
		return nil
	}
	return clearStaticDNS(name, guid, "6")
}

// snapshotAdapter — снимок DNS адаптера в формате "adapter|family|значение"
// (значение — IP или "dhcp"). Обе семьи: статические v4 и статические v6
// (v6 появился вместе с proxy-режимом — ::1 пишется и снимается). Статический
// адрес, принадлежащий продукту (включённые серверы, вселенная knownOurs,
// loopback), снимком не считается: восстанавливать его после выключения
// нельзя — он вернулся бы в систему и жил там вечно. Хранятся ВСЕ статические
// адреса адаптера: раньше брали только первый — остальные терялись при
// восстановлении. Нет статических v6 — семья 6 в снимок не попадает (нечего
// восстанавливать, чужой DHCP/RDNSS не трогаем).
func (m *Manager) snapshotAdapter(name, guid string) []string {
	v4s, _ := registryDNSValues(tcpipKeyFmt, guid)
	v6s, _ := registryDNSValues(tcpip6Fmt, guid)
	out := []string{}
	found := false
	for _, v := range v4s {
		if m.isOursLocked(v) {
			continue
		}
		out = append(out, name+"|4|"+v)
		found = true
	}
	if !found {
		out = append(out, name+"|4|dhcp")
	}
	for _, v := range v6s {
		if m.isOursLocked(v) {
			continue
		}
		out = append(out, name+"|6|"+v)
	}
	return out
}

// healLeakedV6 — самолечение сборок до-fix: старая SetInterfaceDnsSettings
// писала наши IPv4-адреса и в IPv6-стек адаптера (Tcpip6\...\NameServer).
// Если там стоит ровно наш набор (каждый адрес — из вселенной продукта) —
// снимаем v6 в DHCP; если среди адресов есть чужие (свои v6-DNS пользователя)
// — не трогаем. Loopback (::1) пропускает проверку: в proxy-режиме он наш
// НАМЕРЕННЫЙ v6-DNS, а не утечка. Вызывается под m.mu.
func (m *Manager) healLeakedV6(name, guid string) {
	v6, _ := registryDNSValues(tcpip6Fmt, guid)
	if len(v6) == 0 {
		return
	}
	for _, a := range v6 {
		if a == LoopbackV4 || a == LoopbackV6 {
			return // loopback в v6-стеке — наша работа, не утечка
		}
		if !m.isOursLocked(a) {
			return
		}
	}
	if err := clearStaticDNS(name, guid, "6"); err != nil {
		m.logWarn("xboxdns", "clean leaked IPv6 DNS on "+name+": "+err.Error())
		return
	}
	m.logInfo("xboxdns", "cleaned IPv6 DNS leaked by older builds on "+name)
}

// Disable — выключение: вернуть сохранённые адреса, а если снимка нет, но
// наш DNS ещё стоит в системе — сбросить первичный адаптер на DHCP. Значения
// снимка, принадлежащие продукту (остатки старых багов в снимке), не
// восстанавливаются; если после восстановления на адаптере всё ещё остались
// наши адреса — адаптер сбрасывается на DHCP.
func (m *Manager) Disable() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.logInfo("xboxdns", "Disabling DNS, restoring original addresses")

	if len(m.original) == 0 {
		if m.isSetInSystemLocked() {
			if err := m.resetPrimaryDHCP(); err != nil {
				m.logWarn("xboxdns", "reset primary to DHCP: "+err.Error())
			}
		}
		m.enabled = false
		m.logInfo("xboxdns", "DNS disabled (no previous snapshot)")
		return nil
	}

	var errs []string
	for _, entry := range m.original {
		parts := strings.SplitN(entry, "|", 3)
		if len(parts) != 3 {
			continue
		}
		adapter, family, value := parts[0], parts[1], parts[2]
		if family != "4" && family != "6" {
			continue
		}
		if value != "" && value != "dhcp" && m.isOursLocked(value) {
			m.logWarn("xboxdns", fmt.Sprintf("snapshot value %q is ours, skipping (stale snapshot)", value))
			continue
		}
		guid := adapterGUID(adapter)
		if guid == "" {
			m.logWarn("xboxdns", fmt.Sprintf("adapter %q not found for restore", adapter))
			continue
		}
		var err error
		if value == "" || value == "dhcp" {
			err = clearStaticDNS(adapter, guid, family)
			if err == nil {
				m.logInfo("xboxdns", fmt.Sprintf("Restored %s DNS (family %s) to DHCP", adapter, family))
			}
		} else {
			if family == "4" {
				err = setStaticDNS(adapter, guid, []string{value}, nil)
			} else {
				err = setStaticDNS(adapter, guid, nil, []string{value})
			}
			if err == nil {
				m.logInfo("xboxdns", fmt.Sprintf("Restored %s DNS (family %s) to %s", adapter, family, value))
			}
		}
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", adapter, err))
		}
	}

	m.original = nil
	m.enabled = false

	// Контрольная зачистка: наши адреса не должны пережить выключение (обе
	// семьи). Сюда попадают снятые вручную пользователем адреса пары, мусор
	// в снимке и частично провалившееся восстановление. Чужие адреса
	// (пользовательские v4/v6) не трогаются — семьи чистятся раздельно.
	if name := PrimaryAdapterName(); name != "" {
		if guid := adapterGUID(name); guid != "" {
			v4s, _ := registryDNSValues(tcpipKeyFmt, guid)
			v6s, _ := registryDNSValues(tcpip6Fmt, guid)
			left4, left6 := false, false
			for _, ip := range v4s {
				if m.isOursLocked(ip) {
					left4 = true
				}
			}
			for _, ip := range v6s {
				if m.isOursLocked(ip) {
					left6 = true
				}
			}
			if left4 {
				m.logWarn("xboxdns", "our addresses survived restore on "+name+", resetting to DHCP")
				if err := resetDNSToDHCP(name, guid); err != nil {
					errs = append(errs, "leftover reset: "+err.Error())
				}
			}
			if left6 {
				m.logWarn("xboxdns", "our IPv6 addresses survived restore on "+name+", resetting to DHCP")
				if err := clearStaticDNS(name, guid, "6"); err != nil {
					errs = append(errs, "leftover v6 reset: "+err.Error())
				}
			}
		}
	}

	m.logInfo("xboxdns", "DNS disabled")
	if len(errs) > 0 {
		return fmt.Errorf("partial restore errors: %s", strings.Join(errs, "; "))
	}
	return nil
}

// RestoreDHCP сбрасывает DNS первичного адаптера на DHCP и снимок предыдущих
// адресов (настройки персистентны, вызывается и при старте).
func (m *Manager) RestoreDHCP() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.resetPrimaryDHCP(); err != nil {
		return err
	}
	m.original = nil
	m.enabled = false
	return nil
}

func (m *Manager) resetPrimaryDHCP() error {
	primary := PrimaryAdapterName()
	if primary == "" {
		return fmt.Errorf("no primary adapter found")
	}
	guid := adapterGUID(primary)
	if guid == "" {
		return fmt.Errorf("no GUID for adapter %q", primary)
	}
	m.logInfo("xboxdns", "Restoring DHCP on "+primary)
	return resetDNSToDHCP(primary, guid)
}

// isSetInSystemLocked — IsSetInSystem без захвата mu.
func (m *Manager) isSetInSystemLocked() bool {
	name := PrimaryAdapterName()
	if name == "" {
		return false
	}
	guid := adapterGUID(name)
	if guid == "" {
		return false
	}
	for _, ip := range adapterStaticDNS(guid) {
		if m.isOursLocked(ip) {
			return true
		}
		if ip == "::1" {
			return true
		}
	}
	return false
}

// HasOurDNSInSystem — на первичном адаптере остались адреса продукта, хотя
// применение выключено (остаток сбоя/старой версии). Чистится при старте.
func (m *Manager) HasOurDNSInSystem() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	name := PrimaryAdapterName()
	if name == "" {
		return false
	}
	guid := adapterGUID(name)
	if guid == "" {
		return false
	}
	for _, ip := range adapterStaticDNS(guid) {
		if m.isOursLocked(ip) {
			return true
		}
	}
	return false
}

// CleanupForeignAdapters снимает наш пресет (и остатки encrypted-режима)
// с виртуальных адаптеров: keep — адаптер, который не трогаем.
func (m *Manager) CleanupForeignAdapters(keep string) {
	m.mu.RLock()
	servers := append([]string(nil), m.servers...)
	m.mu.RUnlock()
	m.cleanupForeign(keep, servers)
}

func (m *Manager) cleanupForeign(keep string, servers []string) {
	m.mu.RLock()
	ours := append([]string(nil), servers...)
	for ip := range m.knownOurs {
		ours = append(ours, ip)
	}
	m.mu.RUnlock()
	m.cleanupForeignLocked(keep, ours)
}

// cleanupForeignLocked — обход виртуальных адаптеров БЕЗ взятия m.mu:
// вызывается из Enable/Repair, которые уже держат write-лок (RLock под
// своим Lock — гарантированный самодедлок, он и вешал весь запуск).
func (m *Manager) cleanupForeignLocked(keep string, ours []string) {
	ours = append(ours, config.LegacyDnsServiceIPv4...)
	ours = append(ours,
		config.DnsServiceIPv6Primary, config.DnsServiceIPv6Secondary, // v6-остатки прежних версий
		LoopbackV4, LoopbackV6)
	for _, a := range listAdapters() {
		if !a.Up || a.Name == keep || !a.Virtual {
			continue
		}
		static := adapterStaticDNS(a.GUID)
		hit := false
		for _, ip := range static {
			for _, o := range ours {
				if strings.EqualFold(ip, o) {
					hit = true
					break
				}
			}
			if hit {
				break
			}
		}
		if !hit {
			continue
		}
		if err := resetDNSToDHCP(a.Name, a.GUID); err != nil {
			m.logWarn("xboxdns", fmt.Sprintf("cleanup virtual %s: %v", a.Name, err))
			continue
		}
		m.logInfo("xboxdns", fmt.Sprintf("Cleaned our DNS preset from virtual adapter %s (reset to DHCP)", a.Name))
	}
}

func runNetsh(args ...string) error {
	_, err := executil.RunWithTimeout(15*time.Second, "netsh", args...)
	return err
}

// SetDoHServer регистрирует пару «IP + DoH-шаблон» в Windows
// (netsh dns add encryption). На системах без поддержки DoH (Windows 10 без
// соответствующих обновлений) netsh вернёт ошибку — вызывающий решает сам.
func SetDoHServer(server, template string) error {
	return runNetsh("dns", "add", "encryption",
		"server="+strings.TrimSpace(server),
		"dohtemplate="+strings.TrimSpace(template),
		"autoupgrade=yes", "udpfallback=no")
}

// DeleteDoHServer снимает DoH-регистрацию адреса (лучший результат — не ошибка).
func DeleteDoHServer(server string) {
	_ = runNetsh("dns", "delete", "encryption", "server="+strings.TrimSpace(server))
}
