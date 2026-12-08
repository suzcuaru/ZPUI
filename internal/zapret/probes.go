package zapret

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"zpui/internal/power"
)

// Сетевые пробы стратегий (сигналы поверх HTTP-проверки ресурсов):
//
//	video  — фактическая доставка видео YouTube: медиа-URL из watch-страницы /
//	         youtubei/player, затем range-GET googlevideo (200/206 + непустое
//	         тело). Медиа-URL не получен, но транспорт googlevideo жив →
//	         degraded (Done=true, OK=false), не ok.
//	voice  — STUN-binding UDP до голосового эндпоинта Discord. Нет ответа или
//	         эндпоинт не задан → unknown (Done=false), не ok.
//	quic   — UDP 443 до публичного QUIC-эндпоинта: пакет с неподдерживаемой
//	         версией, ждём Version Negotiation или иной ответ сервера.
//	freeze — «замирание на 16–20 КБ» (приём из test zapret.ps1 Flowseal /
//	         dpi-checkers): TCP+TLS-сессия, POST ~18 КБ полезной нагрузки.
//	         DPI режет/замораживает сессию после порога: upload принят, ответа
//	         нет до таймаута → поражение.

const (
	// VideoProbeHost/URL — транспортный фолбэк video-пробы: report_error
	// отдаёт 404 на живом канале — это нормальный ответ, не поражение.
	VideoProbeHost = "redirector.googlevideo.com"
	videoProbeURL  = "https://redirector.googlevideo.com/report_error"

	// DefaultWatchBase/DefaultVideoID — источник медиа-URL video-пробы.
	DefaultWatchBase = "https://www.youtube.com"
	DefaultVideoID   = "aqz-KE-bpKQ"

	// QUICDefaultTarget — публичный QUIC-эндпоинт (Google обслуживает
	// HTTP/3 на UDP 443 того же хоста).
	QUICDefaultTarget = "www.google.com:443"

	probeUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/122.0 Safari/537.36"

	// FreezeProbeBytes — размер POST-нагрузки: середина окна замирания
	// 16–20 КБ (у Flowseal rangeSpec «tcp-16-20», 64КБ по умолчанию — их
	// конфиг, наше окно уже).
	FreezeProbeBytesMin = 16 * 1024
	FreezeProbeBytesMax = 20 * 1024
	FreezeProbeBytes    = 18 * 1024

	probeBaseTimeout = 5 * time.Second

	stunMagicCookie = 0x2112A442
	stunHeaderLen   = 20
	quicProbeMinLen = 1200
)

// Prober — функциональные сетевые пробы за интерфейсом: боевая реализация
// NetProber ходит в сеть, юнит-тесты подставляют фейк (без сети).
type Prober interface {
	Video(ctx context.Context, timeout time.Duration) ProbeResult
	Voice(ctx context.Context, target string, timeout time.Duration) ProbeResult
	QUIC(ctx context.Context, target string, timeout time.Duration) ProbeResult
	Freeze(ctx context.Context, host string, payloadBytes int, timeout time.Duration) ProbeResult
}

// NetProber — боевая реализация Prober поверх сети. Поля-переопределения
// нужны тестам (локальные httptest-серверы) и диагностике.
type NetProber struct {
	WatchBase    string
	VideoID      string
	TransportURL string
	HTTPClient   *http.Client
}

// DefaultProber — пробы с боевыми целями.
func DefaultProber() Prober { return NetProber{} }

func (p NetProber) Video(ctx context.Context, timeout time.Duration) ProbeResult {
	return videoDeliveryProbe(ctx, p, timeout)
}

func (p NetProber) Voice(ctx context.Context, target string, timeout time.Duration) ProbeResult {
	return stunProbe(ctx, target, timeout)
}

func (p NetProber) QUIC(ctx context.Context, target string, timeout time.Duration) ProbeResult {
	return quicProbe(ctx, target, timeout)
}

func (p NetProber) Freeze(ctx context.Context, host string, payloadBytes int, timeout time.Duration) ProbeResult {
	return freezeProbe(ctx, host, payloadBytes, timeout)
}

// SetProber подменяет реализацию проб (тесты/диагностика).
func (m *Manager) SetProber(p Prober) {
	m.mu.Lock()
	m.prober = p
	m.mu.Unlock()
}

// Prober — текущая реализация проб (nil → боевая).
func (m *Manager) Prober() Prober {
	m.mu.RLock()
	p := m.prober
	m.mu.RUnlock()
	if p == nil {
		return DefaultProber()
	}
	return p
}

// probeTimeout — базовый таймаут проб с учётом экономного режима:
// растяжка power.Stretch даёт фоновым/сберегающим сценариям больше времени,
// чтобы проба не «поражала» стратегию на приторможенном канале.
func probeTimeout() time.Duration {
	return power.Stretch(probeBaseTimeout)
}

// ProbeResult — исход одной пробы.
type ProbeResult struct {
	Done      bool // проба состоялась: сессия установилась и запрос ушёл
	OK        bool // транспорт жив: пришёл ответ (для video — доставлено медиа)
	Freeze    bool // замирание: upload принят, ответа нет до таймаута
	UpBytes   int
	DownBytes int
	Status    int    // HTTP-статус ответа (video-проба; 0 — ответа/разбора нет)
	Err       string // причина неудачи (для диагностики)
}

// videoDeliveryProbe — фактическая доставка видео: получить реальный
// медиа-URL (watch-страница → youtubei/player → parser player response) и
// сделать range-GET. Не удалось получить URL/разобрать ответ — degraded
// (если транспорт жив) или unknown, но никогда not ok.
func videoDeliveryProbe(ctx context.Context, p NetProber, timeout time.Duration) ProbeResult {
	client := p.HTTPClient
	if client == nil {
		client = probeHTTPClient(timeout)
	}
	id := p.VideoID
	if id == "" {
		id = DefaultVideoID
	}

	mediaURL, err := p.mediaURL(ctx, client, id)
	if err == nil && mediaURL != "" {
		return mediaRangeGet(ctx, client, mediaURL, timeout)
	}

	res := ProbeResult{}
	if err != nil {
		res.Err = "media url: " + err.Error()
	} else {
		res.Err = "media url: empty"
	}
	// Транспортный фолбэк: канал до googlevideo отвечает, но медиа-URL не
	// получен → degraded, а не ok (требование R1).
	fbURL := p.TransportURL
	if fbURL == "" {
		fbURL = videoProbeURL
	}
	if fb := videoProbeURLCheck(ctx, fbURL, timeout); fb.Done && fb.OK {
		res.Done = true
		res.Status = fb.Status
		res.Err += " (transport alive)"
	}
	return res
}

func probeHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			// Без системного прокси: проба меряет путь движка, а не
			// настройки прокси машины.
			Proxy:                 nil,
			ResponseHeaderTimeout: timeout,
		},
	}
}

// mediaURL — медиа-URL видео: через youtubei/player (ключ со страницы), а
// при недоступности API — из player response самой watch-страницы.
func (p NetProber) mediaURL(ctx context.Context, client *http.Client, id string) (string, error) {
	base := strings.TrimRight(p.WatchBase, "/")
	if base == "" {
		base = DefaultWatchBase
	}
	watchURL := base + "/watch?v=" + url.QueryEscape(id)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, watchURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", probeUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	pageBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	page := string(pageBytes)

	if key := innerTubeKey(page); key != "" {
		if u := playerMediaURL(ctx, client, base, key, id); u != "" {
			return u, nil
		}
	}
	if raw := initialPlayerResponse(page); raw != "" {
		if u := mediaURLFromPlayerJSON(raw); u != "" {
			return u, nil
		}
	}
	return "", fmt.Errorf("player response not found")
}

// innerTubeKey — ключ youtubei API со страницы.
func innerTubeKey(page string) string {
	const marker = `"INNERTUBE_API_KEY":"`
	i := strings.Index(page, marker)
	if i < 0 {
		return ""
	}
	rest := page[i+len(marker):]
	j := strings.IndexByte(rest, '"')
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// initialPlayerResponse — JSON-объект ytInitialPlayerResponse со страницы.
func initialPlayerResponse(page string) string {
	const marker = "ytInitialPlayerResponse"
	i := strings.Index(page, marker)
	if i < 0 {
		return ""
	}
	j := strings.IndexByte(page[i:], '{')
	if j < 0 {
		return ""
	}
	obj, ok := balancedObject(page, i+j)
	if !ok {
		return ""
	}
	return obj
}

// balancedObject — подстрока JSON-объекта от '{' в s[start], с учётом
// строк и экранирования.
func balancedObject(s string, start int) (string, bool) {
	if start < 0 || start >= len(s) || s[start] != '{' {
		return "", false
	}
	depth := 0
	inStr, esc := false, false
	for i := start; i < len(s); i++ {
		c := s[i]
		if inStr {
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[start : i+1], true
			}
		}
	}
	return "", false
}

// playerMediaURL — POST youtubei/player с веб-клиентом.
func playerMediaURL(ctx context.Context, client *http.Client, base, key, id string) string {
	body := fmt.Sprintf(`{"context":{"client":{"clientName":"WEB","clientVersion":"2.20240101.00.00","hl":"en","gl":"US"}},"videoId":%q}`, id)
	endpoint := base + "/youtubei/v1/player?key=" + url.QueryEscape(key)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		return ""
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", probeUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return mediaURLFromPlayerJSON(string(raw))
}

type playerFormat struct {
	URL      string `json:"url"`
	MimeType string `json:"mimeType"`
}

type playerResponse struct {
	StreamingData struct {
		AdaptiveFormats []playerFormat `json:"adaptiveFormats"`
		Formats         []playerFormat `json:"formats"`
	} `json:"streamingData"`
}

// mediaURLFromPlayerJSON — первый видео-формат с прямым URL, иначе любой.
func mediaURLFromPlayerJSON(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var pr playerResponse
	if err := json.Unmarshal([]byte(raw), &pr); err != nil {
		return ""
	}
	fallback := ""
	for _, list := range [][]playerFormat{pr.StreamingData.AdaptiveFormats, pr.StreamingData.Formats} {
		for _, f := range list {
			if f.URL == "" {
				continue
			}
			if strings.HasPrefix(f.MimeType, "video/") {
				return f.URL
			}
			if fallback == "" {
				fallback = f.URL
			}
		}
	}
	return fallback
}

// mediaRangeGet — range-GET медиа-URL: доставка подтверждена только при
// 200/206 и непустом теле.
func mediaRangeGet(ctx context.Context, client *http.Client, mediaURL string, timeout time.Duration) ProbeResult {
	res := ProbeResult{}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, mediaURL, nil)
	if err != nil {
		res.Err = err.Error()
		return res
	}
	req.Header.Set("Range", "bytes=0-1023")
	req.Header.Set("User-Agent", probeUserAgent)
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		res.Err = err.Error()
		if isTimeoutErr(err) && time.Since(start) >= timeout-time.Second {
			res.Done = true
		}
		return res
	}
	defer resp.Body.Close()
	res.Status = resp.StatusCode
	n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	res.DownBytes = int(n)
	res.Done = true
	if (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent) && n > 0 {
		res.OK = true
		return res
	}
	res.Err = fmt.Sprintf("media: http %d, %d bytes", resp.StatusCode, n)
	return res
}

// videoProbeURLCheck — транспортная проверка URL: любой HTTP-ответ значит
// «канал жив» (для транспортного фолбэка video-пробы).
func videoProbeURLCheck(ctx context.Context, targetURL string, timeout time.Duration) ProbeResult {
	res := ProbeResult{}
	body := bytes.Repeat([]byte("zpui"), 256) // 1 КБ нейтральной нагрузки
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		res.Err = err.Error()
		return res
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	client := probeHTTPClient(timeout)
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		res.Err = err.Error()
		if isTimeoutErr(err) && time.Since(start) >= timeout-time.Second {
			// Таймаут = поражение (сессия не доехала до ответа).
			res.Done = true
		}
		return res
	}
	defer resp.Body.Close()
	res.Status = resp.StatusCode
	n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	res.DownBytes = int(n)
	res.Done = true
	res.OK = true // любой статус (200/404/заглушка) — транспорт жив
	return res
}

// stunProbe — STUN-binding (RFC 5389) UDP до голосового эндпоинта Discord.
// Пустой/невалидный target, таймаут или молчание сервера → Done=false
// (честный unknown, не ok); успешный Binding Success → OK.
func stunProbe(ctx context.Context, target string, timeout time.Duration) ProbeResult {
	res := ProbeResult{}
	target = strings.TrimSpace(target)
	if target == "" {
		res.Err = "voice endpoint not configured"
		return res
	}
	if _, _, err := net.SplitHostPort(target); err != nil {
		res.Err = "voice endpoint: " + err.Error()
		return res
	}
	dialer := &net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "udp", target)
	if err != nil {
		res.Err = "dial: " + err.Error()
		return res
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	txid := make([]byte, 12)
	if _, err := rand.Read(txid); err != nil {
		res.Err = err.Error()
		return res
	}
	req := stunBindingRequest(txid)
	n, err := conn.Write(req)
	if err != nil {
		res.Err = "write: " + err.Error()
		return res
	}
	res.UpBytes = n

	buf := make([]byte, 1500)
	n, err = conn.Read(buf)
	if err != nil {
		// Нет ответа — не «работает» и не «заблокировано»: unknown.
		res.Err = "read: " + err.Error()
		return res
	}
	res.DownBytes = n
	res.Done = true
	if stunBindingSuccess(buf[:n], txid) {
		res.OK = true
		return res
	}
	res.Err = "unexpected STUN response"
	return res
}

// stunBindingRequest — Binding Request без атрибутов.
func stunBindingRequest(txid []byte) []byte {
	b := make([]byte, stunHeaderLen)
	binary.BigEndian.PutUint16(b[0:], 0x0001)
	binary.BigEndian.PutUint16(b[2:], 0)
	binary.BigEndian.PutUint32(b[4:], stunMagicCookie)
	copy(b[8:], txid)
	return b
}

// stunBindingSuccess — ответ Binding Success с нашим transaction ID.
func stunBindingSuccess(msg, txid []byte) bool {
	if len(msg) < stunHeaderLen {
		return false
	}
	if binary.BigEndian.Uint16(msg[0:]) != 0x0101 {
		return false
	}
	if binary.BigEndian.Uint32(msg[4:]) != stunMagicCookie {
		return false
	}
	return bytes.Equal(msg[8:20], txid)
}

// quicProbePacket — QUIC Initial-подобный пакет 1200 байт с зарезервированной
// (неподдерживаемой) версией: сервер обязан ответить Version Negotiation
// или иным пакетом.
func quicProbePacket(dcid []byte) []byte {
	b := make([]byte, 0, quicProbeMinLen)
	b = append(b, 0xC0)                   // long header + fixed bit
	b = append(b, 0x1a, 0x2a, 0x3a, 0x4a) // reserved version → Version Negotiation
	b = append(b, byte(len(dcid)))
	b = append(b, dcid...)
	b = append(b, 0) // SCID length
	pad := make([]byte, quicProbeMinLen-len(b))
	_, _ = rand.Read(pad)
	return append(b, pad...)
}

// quicProbe — UDP 443 до QUIC-эндпоинта: ответ сервера (Version Negotiation
// или иной) подтверждает прохождение UDP. Нет ответа → Done=false (unknown).
func quicProbe(ctx context.Context, target string, timeout time.Duration) ProbeResult {
	res := ProbeResult{}
	target = strings.TrimSpace(target)
	if target == "" {
		res.Err = "quic endpoint not configured"
		return res
	}
	if _, _, err := net.SplitHostPort(target); err != nil {
		res.Err = "quic endpoint: " + err.Error()
		return res
	}
	dialer := &net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "udp", target)
	if err != nil {
		res.Err = "dial: " + err.Error()
		return res
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	dcid := make([]byte, 8)
	_, _ = rand.Read(dcid)
	pkt := quicProbePacket(dcid)
	n, err := conn.Write(pkt)
	if err != nil {
		res.Err = "write: " + err.Error()
		return res
	}
	res.UpBytes = n

	buf := make([]byte, 1500)
	n, err = conn.Read(buf)
	if err != nil {
		res.Err = "read: " + err.Error()
		return res
	}
	res.DownBytes = n
	res.Done = true
	res.OK = n > 0
	if !res.OK {
		res.Err = "empty response"
	}
	return res
}

// freezeProbe — POST ~payloadBytes байт на https://host/ с чтением ответа до
// таймаута. Семантика LIKELY_BLOCKED из test zapret.ps1: upBytes>0 &&
// downBytes==0 && время >= таймаут → Freeze. Соединение порвалось раньше
// таймаута — не замирание (Done=true, Freeze=false, OK=false).
func freezeProbe(ctx context.Context, host string, payloadBytes int, timeout time.Duration) ProbeResult {
	res := ProbeResult{}
	if payloadBytes < FreezeProbeBytesMin || payloadBytes > FreezeProbeBytesMax {
		payloadBytes = FreezeProbeBytes
	}

	dialer := &net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", host)
	if err != nil {
		res.Err = "dial: " + err.Error()
		return res
	}
	defer conn.Close()
	deadline := time.Now().Add(timeout)
	_ = conn.SetDeadline(deadline)

	tlsConn := tls.Client(conn, &tls.Config{
		ServerName:         serverNameOf(host),
		InsecureSkipVerify: true, // меряем транспорт, не PKI
		MinVersion:         tls.VersionTLS12,
	})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		res.Err = "tls: " + err.Error()
		return res
	}

	payload := make([]byte, payloadBytes)
	if _, err := rand.Read(payload); err != nil {
		res.Err = "payload: " + err.Error()
		return res
	}

	hostHeader := serverNameOf(host)
	if hostHeader == "" {
		hostHeader = strings.TrimSuffix(host, ":443")
	}
	head := fmt.Sprintf("POST /report_error HTTP/1.1\r\n"+
		"Host: %s\r\n"+
		"Content-Type: application/octet-stream\r\n"+
		"Content-Length: %d\r\n"+
		"Connection: close\r\n\r\n", hostHeader, payloadBytes)

	start := time.Now()
	if _, err := tlsConn.Write([]byte(head)); err != nil {
		res.Err = "write head: " + err.Error()
		res.UpBytes = 0
		return res
	}
	sent, err := tlsConn.Write(payload)
	res.UpBytes = sent
	if err != nil && sent < payloadBytes {
		// Обрыв до отправки всей нагрузки — не «замирание после порога».
		res.Done = true
		res.Err = "write body: " + err.Error()
		return res
	}

	buf := make([]byte, 4096)
	total := 0
	readErr := error(nil)
	for {
		if ctx.Err() != nil {
			res.Err = ctx.Err().Error()
			break
		}
		n, err := tlsConn.Read(buf)
		total += n
		if n > 0 {
			continue
		}
		readErr = err
		break
	}
	res.DownBytes = total
	res.Done = true
	elapsed := time.Since(start)

	switch {
	case total > 0:
		res.OK = true
	case elapsed >= timeout-500*time.Millisecond && ctx.Err() == nil:
		// upload принят, ответа нет до таймаута — окно «замирания» DPI.
		res.Freeze = true
	default:
		if readErr != nil {
			res.Err = "read: " + readErr.Error()
		} else {
			res.Err = "no response"
		}
	}
	return res
}

// serverNameOf — SNI-имя из "host:port" (голый host — как есть).
func serverNameOf(hostPort string) string {
	if h, _, err := net.SplitHostPort(hostPort); err == nil {
		return h
	}
	return hostPort
}

// isTimeoutErr — таймаут (net.Error.Timeout или context deadline) в ошибке.
func isTimeoutErr(err error) bool {
	if err == nil {
		return false
	}
	if ne, ok := err.(net.Error); ok && ne.Timeout() {
		return true
	}
	return strings.Contains(err.Error(), "timeout") ||
		strings.Contains(err.Error(), "deadline") ||
		strings.Contains(err.Error(), "Client.Timeout")
}

// clampScore — граница балла 0..100.
func clampScore(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		v = 100
	}
	return v
}

// freezeProbeTarget — цель freeze-пробы: redirector.googlevideo.com:443
// (крупнейшее окно замирания именно на доставке видео). DNS/Dial не удался —
// сигнал просто не состоится (Done=false), стратегию это не штрафует.
func freezeProbeTarget() string {
	return VideoProbeHost + ":443"
}

// runStrategyProbes — video- и freeze-пробы под активной стратегией.
// Возвращает значения для записи testResultData/SingleTestResult; отмена ctx
// и выключенные флаги дают «проба не состоялась» (Checked=false — без штрафа).
func (m *Manager) runStrategyProbes(ctx context.Context) (videoChecked, videoOK, freezeChecked, freezeBlocked bool) {
	to := probeTimeout()
	p := m.Prober()
	if AutoSel().VerifyVideo {
		r := p.Video(ctx, to)
		videoChecked, videoOK = r.Done, r.OK
		if !videoOK && r.Err != "" {
			m.log.Info("probes", "video probe: "+r.Err)
		}
	}
	if m.cfg.GetFreezeProbe() && AutoSel().VerifyFreeze {
		r := p.Freeze(ctx, freezeProbeTarget(), FreezeProbeBytes, to)
		freezeChecked, freezeBlocked = r.Done, r.Freeze
		switch {
		case r.Freeze:
			m.log.Info("probes", "freeze probe: замирание после порога (16-20 КБ) — DPI режет сессию")
		case r.OK:
			m.log.Info("probes", fmt.Sprintf("freeze probe: ok (%d байт ответа)", r.DownBytes))
		case r.Err != "":
			m.log.Info("probes", "freeze probe: "+r.Err)
		}
	}
	return videoChecked, videoOK, freezeChecked, freezeBlocked
}

// ProbeVideo / ProbeFreeze / ProbeVoice / ProbeQUIC — экспорт проб для
// диагностики (cmd/zliveprobe, MCP-инструменты): прямой сетевой замер без
// менеджера.
func ProbeVideo(timeout time.Duration) ProbeResult {
	return DefaultProber().Video(context.Background(), timeout)
}

func ProbeFreeze(timeout time.Duration) ProbeResult {
	return freezeProbe(context.Background(), freezeProbeTarget(), FreezeProbeBytes, timeout)
}

func ProbeVoice(target string, timeout time.Duration) ProbeResult {
	return stunProbe(context.Background(), target, timeout)
}

func ProbeQUIC(target string, timeout time.Duration) ProbeResult {
	return quicProbe(context.Background(), target, timeout)
}
