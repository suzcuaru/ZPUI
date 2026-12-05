package zapret

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"zpui/internal/power"
)

// Сетевые пробы стратегий (сигналы поверх HTTP-проверки ресурсов):
//
//	video  — GET https://redirector.googlevideo.com/report_error (доставка
//	         видео YouTube): любой ответ (даже 404) — транспорт жив,
//	         таймаут — поражение. У Ростелекома и родственных DPI это
//	         ломается отдельно от i.ytimg.com/главных страниц.
//	freeze — «замирание на 16–20 КБ» (приём из test zapret.ps1
//	         Flowseal / dpi-checkers): TCP+TLS-сессия, POST ~18 КБ полезной
//	         нагрузки. DPI режет/замораживает сессию после порога: upload
//	         принят, ответа нет до таймаута → поражение. Мелкие HTTP-пробы
//	         этот класс блокировки не видят.

const (
	// VideoProbeHost/URL — цель video-пробы (report_error отдаёт 404 на живом
	// канале — это нормальный ответ, не поражение).
	VideoProbeHost = "redirector.googlevideo.com"
	videoProbeURL  = "https://redirector.googlevideo.com/report_error"

	// FreezeProbeBytes — размер POST-нагрузки: середина окна замирания
	// 16–20 КБ (у Flowseal rangeSpec «tcp-16-20», 64КБ по умолчанию — их
	// конфиг, наше окно уже).
	FreezeProbeBytesMin = 16 * 1024
	FreezeProbeBytesMax = 20 * 1024
	FreezeProbeBytes    = 18 * 1024

	probeBaseTimeout = 5 * time.Second
)

// probeTimeout — базовый таймаут проб с учётом экономного режима:
// растяжка power.Stretch даёт фоновым/сберегающим сценариям больше времени,
// чтобы проба не «поражала» стратегию на приторможенном канале.
func probeTimeout() time.Duration {
	return power.Stretch(probeBaseTimeout)
}

// ProbeResult — исход одной пробы.
type ProbeResult struct {
	Done      bool // проба состоялась: сессия установилась и запрос ушёл
	OK        bool // транспорт жив: пришёл ответ (для video — любой HTTP-статус)
	Freeze    bool // замирание: upload принят, ответа нет до таймаута
	UpBytes   int
	DownBytes int
	Status    int    // HTTP-статус ответа (video-проба; 0 — ответа/разбора нет)
	Err       string // причина неудачи (для диагностики)
}

// videoProbe — POST на redirector.googlevideo.com/report_error (живой канал
// отвечает 404/заглушкой, таймаут = поражение). POST, а не GET: живые замеры
// 04.12.2026 показали, что /report_error на голый GET сам рвёт соединение
// (RST ~100 мс) — ложное поражение; на POST транспорт отвечает всегда.
func videoProbe(ctx context.Context, timeout time.Duration) ProbeResult {
	return videoProbeURLCheck(ctx, videoProbeURL, timeout)
}

func videoProbeURLCheck(ctx context.Context, url string, timeout time.Duration) ProbeResult {
	res := ProbeResult{}
	body := bytes.Repeat([]byte("zpui"), 256) // 1 КБ нейтральной нагрузки
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		res.Err = err.Error()
		return res
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			// Только этот хост, без системного прокси: проба меряет путь
			// движка, а не настройки прокси машины.
			Proxy:                 nil,
			ResponseHeaderTimeout: timeout,
		},
	}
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
	if AutoSel().VerifyVideo {
		r := videoProbe(ctx, to)
		videoChecked, videoOK = r.Done, r.OK
		if !videoOK && r.Err != "" {
			m.log.Info("probes", "video probe: "+r.Err)
		}
	}
	if m.cfg.GetFreezeProbe() && AutoSel().VerifyFreeze {
		r := freezeProbe(ctx, freezeProbeTarget(), FreezeProbeBytes, to)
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

// ProbeVideo / ProbeFreeze — экспорт проб для диагностики (cmd/zliveprobe,
// MCP-инструменты): прямой сетевой замер без менеджера.
func ProbeVideo(timeout time.Duration) ProbeResult {
	return videoProbe(context.Background(), timeout)
}

func ProbeFreeze(timeout time.Duration) ProbeResult {
	return freezeProbe(context.Background(), freezeProbeTarget(), FreezeProbeBytes, timeout)
}
