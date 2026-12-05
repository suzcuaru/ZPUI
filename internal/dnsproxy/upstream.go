//go:build windows

package dnsproxy

// Апстримы локального резолвера: plain (UDP:53 с TCP-фолбэком на усечение),
// DoT (TLS:853, персистентное соединение с мьютексом) и DoH (RFC 8484 POST).
// Ответы возвращаются как есть — прокси прозрачен для системного резолвера.

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Типы апстримов (совпадают с config.DnsServer.Type).
const (
	TypePlain = "plain"
	TypeDot   = "dot"
	TypeDoh   = "doh"
)

const (
	exchangeTimeout = 2500 * time.Millisecond // один запрос к апстриму
	dialTimeout     = 3 * time.Second
	dotDefaultPort  = "853"
	maxDNSPacket    = 64 << 10 // потолок размера ответа (DoT/DoH)
)

// Upstream — описание одного апстрима (источник = id источника конфига).
type Upstream struct {
	ID   string `json:"id"`
	Addr string `json:"addr"`
	Type string `json:"type"`
}

// dotTLSVerify — проверка сертификата DoT-сервера (продuction: true;
// тесты ставят false под самоподписанный сертификат фейкового сервера).
var dotTLSVerify = true

// dohTLSVerify — то же для DoH-сервера (тесты под httptest TLS).
var dohTLSVerify = true

// upstreamClient — рабочее состояние апстрима (коннекты, health).
type upstreamClient struct {
	Upstream

	// plain: без состояния. dot: одно персистентное TLS-соединение,
	// сериализуется мьютексом (запрос-ответ строго по порядку).
	dotMu   sync.Mutex
	dotConn net.Conn

	dohURL string
	http   *http.Client

	// health
	mu        sync.RWMutex
	alive     bool
	rttMs     int64
	lastErr   string
	lastCheck time.Time
	cooldown  time.Time // до этого времени апстрим не выбирается активным
}

// newUpstreamClient — создать клиент по описанию; ошибка — описание не годится
// для своего типа (адрес/шаблон), такой апстрим помечается мёртвым.
func newUpstreamClient(u Upstream) *upstreamClient {
	c := &upstreamClient{Upstream: u}
	switch u.Type {
	case TypeDoh:
		c.dohURL = normalizeDohURL(u.Addr)
		c.http = &http.Client{
			Timeout: exchangeTimeout,
			Transport: &http.Transport{
				ForceAttemptHTTP2:   true,
				MaxIdleConnsPerHost: 4,
				IdleConnTimeout:     90 * time.Second,
				TLSHandshakeTimeout: dialTimeout,
				TLSClientConfig:     &tls.Config{InsecureSkipVerify: !dohTLSVerify},
			},
		}
	}
	return c
}

// normalizeDohURL — адрес DoH в полный URL: голый host[:port] разворачивается
// в https://host[:port]/dns-query (легаси-форма из таблицы серверов).
func normalizeDohURL(addr string) string {
	a := strings.TrimSpace(addr)
	if strings.HasPrefix(a, "https://") || strings.HasPrefix(a, "http://") {
		return a
	}
	if !strings.Contains(a, "/") {
		return "https://" + a + "/dns-query"
	}
	return "https://" + a
}

// dotHostPort — host и порт DoT (дефолт 853).
func dotHostPort(addr string) (string, string) {
	if h, p, err := net.SplitHostPort(addr); err == nil && h != "" {
		return h, p
	}
	return addr, dotDefaultPort
}

// setHealth — обновить снимок живости (для статуса и выбора активного).
func (c *upstreamClient) setHealth(alive bool, rttMs int64, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.alive = alive
	c.rttMs = rttMs
	c.lastCheck = time.Now()
	if err != nil {
		c.lastErr = err.Error()
	} else {
		c.lastErr = ""
	}
}

// inCooldown — апстрим недавно провалился и временно не выбирается активным.
func (c *upstreamClient) inCooldown() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return time.Now().Before(c.cooldown)
}

// markFail — зафиксировать провал запроса: cooldown перед следующим выбором.
func (c *upstreamClient) markFail(err error) {
	c.mu.Lock()
	c.cooldown = time.Now().Add(30 * time.Second)
	c.lastErr = err.Error()
	c.lastCheck = time.Now()
	c.mu.Unlock()
}

// Exchange — один запрос: ответ в проводке или ошибка (failover делает Proxy).
func (c *upstreamClient) Exchange(ctx context.Context, query []byte) ([]byte, error) {
	start := time.Now()
	var resp []byte
	var err error
	switch c.Type {
	case TypeDot:
		resp, err = c.exchangeDot(ctx, query)
	case TypeDoh:
		resp, err = c.exchangeDoh(ctx, query)
	default:
		resp, err = c.exchangePlain(ctx, query)
	}
	if err != nil {
		c.markFail(err)
		return nil, err
	}
	if len(resp) < 12 {
		err := errors.New("short upstream response")
		c.markFail(err)
		return nil, err
	}
	// ID запроса обязан вернуться: чужой ответ не принимается.
	if binary.BigEndian.Uint16(resp[0:2]) != binary.BigEndian.Uint16(query[0:2]) {
		err := errors.New("upstream response id mismatch")
		c.markFail(err)
		return nil, err
	}
	c.setHealth(true, time.Since(start).Milliseconds(), nil)
	return resp, nil
}

// exchangePlain — UDP-запрос (сокет на запрос), усечение — повтор по TCP:53.
func (c *upstreamClient) exchangePlain(ctx context.Context, query []byte) ([]byte, error) {
	host := c.Addr
	port := "53"
	if h, p, err := net.SplitHostPort(host); err == nil && h != "" {
		host, port = h, p
	}
	d := net.Dialer{Timeout: dialTimeout}
	conn, err := d.DialContext(ctx, "udp", net.JoinHostPort(host, port))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	deadline := time.Now().Add(exchangeTimeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	conn.SetDeadline(deadline)
	if _, err = conn.Write(query); err != nil {
		return nil, err
	}
	buf := make([]byte, maxDNSPacket)
	n, err := conn.Read(buf)
	if err != nil {
		return nil, err
	}
	resp := buf[:n]
	if binary.BigEndian.Uint16(resp[0:2]) != binary.BigEndian.Uint16(query[0:2]) {
		return nil, errors.New("unmatched response")
	}
	if isTC(resp) {
		return c.exchangePlainTCP(ctx, net.JoinHostPort(host, port), query)
	}
	return resp, nil
}

// exchangePlainTCP — TCP-повтор усечённого ответа (2-байтовый префикс длины).
func (c *upstreamClient) exchangePlainTCP(ctx context.Context, addr string, query []byte) ([]byte, error) {
	d := net.Dialer{Timeout: dialTimeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(exchangeTimeout))
	return exchangeStream(conn, query)
}

// exchangeStream — обмен по стрим-соединению (TCP/DoT): 2-байтовая длина + сообщение.
func exchangeStream(conn net.Conn, query []byte) ([]byte, error) {
	if len(query) > 0xFFFF {
		return nil, errors.New("query too large")
	}
	var hdr [2]byte
	binary.BigEndian.PutUint16(hdr[:], uint16(len(query)))
	if _, err := conn.Write(hdr[:]); err != nil {
		return nil, err
	}
	if _, err := conn.Write(query); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(hdr[:]))
	if n == 0 {
		return nil, errors.New("empty response")
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(conn, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// exchangeDot — персистентное TLS-соединение (RFC 7766/8310). Обрыв — переконнект
// на следующем запросе; параллельные запросы сериализуются (порядок ответов).
func (c *upstreamClient) exchangeDot(ctx context.Context, query []byte) ([]byte, error) {
	c.dotMu.Lock()
	defer c.dotMu.Unlock()

	if c.dotConn != nil {
		c.dotConn.SetDeadline(time.Now().Add(exchangeTimeout))
		resp, err := exchangeStream(c.dotConn, query)
		if err == nil {
			return resp, nil
		}
		c.dotConn.Close()
		c.dotConn = nil
		// провал на живом конне — одна попытка переконнекта здесь
		if cerr := c.dotDial(ctx); cerr != nil {
			return nil, err
		}
		c.dotConn.SetDeadline(time.Now().Add(exchangeTimeout))
		resp, err = exchangeStream(c.dotConn, query)
		if err != nil {
			c.dotConn.Close()
			c.dotConn = nil
			return nil, err
		}
		return resp, nil
	}

	if err := c.dotDial(ctx); err != nil {
		return nil, err
	}
	c.dotConn.SetDeadline(time.Now().Add(exchangeTimeout))
	resp, err := exchangeStream(c.dotConn, query)
	if err != nil {
		c.dotConn.Close()
		c.dotConn = nil
		return nil, err
	}
	return resp, nil
}

// dotDial — установка TLS-соединения DoT (ServerName = хост адреса).
func (c *upstreamClient) dotDial(ctx context.Context) error {
	host, port := dotHostPort(c.Addr)
	d := net.Dialer{Timeout: dialTimeout}
	raw, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return err
	}
	cfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: !dotTLSVerify}
	conn := tls.Client(raw, cfg)
	conn.SetDeadline(time.Now().Add(dialTimeout))
	if err := conn.HandshakeContext(ctx); err != nil {
		raw.Close()
		return fmt.Errorf("dot handshake %s: %w", host, err)
	}
	c.dotConn = conn
	return nil
}

// exchangeDoh — POST application/dns-message (RFC 8484).
func (c *upstreamClient) exchangeDoh(ctx context.Context, query []byte) ([]byte, error) {
	if c.dohURL == "" {
		return nil, errors.New("bad doh template")
	}
	u, err := url.Parse(c.dohURL)
	if err != nil || u.Host == "" {
		return nil, errors.New("bad doh template")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.dohURL, bytes.NewReader(query))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("doh status %d", resp.StatusCode)
	}
	body := make([]byte, maxDNSPacket)
	n, err := io.ReadFull(resp.Body, body)
	if err == io.ErrUnexpectedEOF || err == io.EOF {
		err = nil
	}
	if err != nil {
		return nil, err
	}
	return body[:n], nil
}

// probe — контрольный запрос апстриму (замер RTT). Любой DNS-ответ с нашим ID
// считается успехом (rcode не важен — важно, что сервер жив).
func (c *upstreamClient) probe() error {
	query := buildProbeQuery()
	ctx, cancel := context.WithTimeout(context.Background(), exchangeTimeout)
	defer cancel()
	start := time.Now()
	var err error
	switch c.Type {
	case TypeDot:
		// персистентный конн для пробы не держим: отдельный короткий обмен
		_, err = c.exchangeDot(ctx, query)
		c.closeDot()
	case TypeDoh:
		_, err = c.exchangeDoh(ctx, query)
	default:
		_, err = c.exchangePlain(ctx, query)
	}
	if err != nil {
		c.setHealth(false, 0, err)
		return err
	}
	c.setHealth(true, time.Since(start).Milliseconds(), nil)
	return nil
}

// closeDot — закрыть персистентное DoT-соединение (Stop/пересборка апстримов).
func (c *upstreamClient) closeDot() {
	c.dotMu.Lock()
	defer c.dotMu.Unlock()
	if c.dotConn != nil {
		c.dotConn.Close()
		c.dotConn = nil
	}
}
