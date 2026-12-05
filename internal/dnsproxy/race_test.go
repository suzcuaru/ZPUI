//go:build windows

package dnsproxy

// Тесты мультиапстримного режима (race): приоритет DoH при близких временах,
// окно ожидания DoH, отказ одного апстрима без влияния на латентность,
// дедупликация апстримов, кэширование доигравших в фоне ответов и пул в статусе.

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeUDPUpstreamDelay — UDP-сервер с искусственной задержкой ответа.
func fakeUDPUpstreamDelay(t *testing.T, ttl uint32, a string, delay time.Duration) string {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, addr, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			q := append([]byte(nil), buf[:n]...)
			time.Sleep(delay)
			conn.WriteTo(buildTestResponse(q, ttl, a), addr)
		}
	}()
	return conn.LocalAddr().String()
}

// fakeDohServerDelay — DoH-сервер с искусственной задержкой ответа.
func fakeDohServerDelay(t *testing.T, a string, delay time.Duration) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := make([]byte, 4096)
		n, _ := r.Body.Read(q)
		time.Sleep(delay)
		w.Header().Set("Content-Type", "application/dns-message")
		w.Write(buildTestResponse(q[:n], 30, a))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// hasIP — в DNS-ответе есть A-запись с адресом ip (тестовые адреса уникальны
// своей последней парой октетов, поиск четырёх байт однозначен).
func hasIP(resp []byte, ip string) bool {
	var b [4]byte
	for i, p := range strings.Split(ip, ".") {
		n := 0
		for j := 0; j < len(p); j++ {
			n = n*10 + int(p[j]-'0')
		}
		b[i] = byte(n)
	}
	return bytes.Contains(resp, b[:])
}

// Приоритет DoH: plain отвечает мгновенно, DoH медленнее, но в пределах окна
// dohGraceWindow — победить обязан DoH (шифрованный транспорт приоритетен).
func TestRaceDohWinsOverFastPlain(t *testing.T) {
	p := New(nilLog{})
	_, plain := fakeUDPUpstream(t, 60, "1.2.3.4")
	doh := fakeDohServerDelay(t, "10.0.0.1", 60*time.Millisecond)
	p.SetUpstreams([]Upstream{
		{ID: "plain", Addr: plain, Type: TypePlain},
		{ID: "doh", Addr: doh, Type: TypeDoh},
	})
	waitUpstreamsProbed(t, p, 2)
	resp, err := p.exchange(buildTestQuery(5, "example.com"))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	if !hasIP(resp, "10.0.0.1") {
		t.Fatal("doh answer expected to win over faster plain")
	}
}

// DoH за пределами окна ожидания — побеждает быстрый plain, латентность
// ограничена окном (запрос не ждёт медленный DoH до его таймаута).
func TestRacePlainWinsWhenDohBeyondGrace(t *testing.T) {
	p := New(nilLog{})
	_, plain := fakeUDPUpstream(t, 60, "1.2.3.4")
	doh := fakeDohServerDelay(t, "10.0.0.1", 700*time.Millisecond)
	p.SetUpstreams([]Upstream{
		{ID: "plain", Addr: plain, Type: TypePlain},
		{ID: "doh", Addr: doh, Type: TypeDoh},
	})
	waitUpstreamsProbed(t, p, 2)
	start := time.Now()
	resp, err := p.exchange(buildTestQuery(6, "example.com"))
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	if !hasIP(resp, "1.2.3.4") {
		t.Fatal("plain answer expected when doh is beyond grace window")
	}
	if elapsed >= 600*time.Millisecond {
		t.Fatalf("grace window not respected: %v", elapsed)
	}
}

// Отказ апстрима во время гонки не влияет на латентность резолва: ответ
// приходит от выжившего за время ближнее к мгновенному, а не через таймаут
// мёртвого (serial-failover давал бы 2.5с+).
func TestRaceDeadUpstreamNoLatencyImpact(t *testing.T) {
	p := New(nilLog{})
	c1, f1 := fakeUDPUpstream(t, 60, "1.2.3.4")
	_, f2 := fakeUDPUpstream(t, 60, "5.6.7.8")
	p.SetUpstreams([]Upstream{
		{ID: "f1", Addr: f1, Type: TypePlain},
		{ID: "f2", Addr: f2, Type: TypePlain},
		{ID: "dead", Addr: deadUDPAddr(), Type: TypePlain},
	})
	waitUpstreamsProbed(t, p, 3)
	c1.Close() // гасим один живой прямо перед запросом
	start := time.Now()
	resp, err := p.exchange(buildTestQuery(11, "example.com"))
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	if !hasIP(resp, "5.6.7.8") {
		t.Fatal("surviving upstream answer expected")
	}
	if elapsed >= time.Second {
		t.Fatalf("dead upstream affected resolve latency: %v", elapsed)
	}
	// провал погасшего апстрима посчитан (виден в статусе): обмен с ним
	// доигрывает до своего таймаута exchangeTimeout, счётчик инкрементится тогда
	deadline := time.Now().Add(exchangeTimeout + 1*time.Second)
	for p.failures.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if p.failures.Load() == 0 {
		t.Fatal("failed upstream not counted")
	}
}

// Дедупликация: одинаковые апстримы (тип+адрес) схлопываются в один.
func TestSetUpstreamsDedup(t *testing.T) {
	p := New(nilLog{})
	_, addr := fakeUDPUpstream(t, 60, "1.2.3.4")
	p.SetUpstreams([]Upstream{
		{ID: "a", Addr: addr, Type: TypePlain},
		{ID: "b", Addr: addr, Type: TypePlain},
		{ID: "c", Addr: addr, Type: TypePlain},
	})
	if st := p.Status(); len(st.Upstreams) != 1 {
		t.Fatalf("duplicates not removed: %d upstreams", len(st.Upstreams))
	}
}

// Статус: multi-режим — mode=multi, active нет, пул с полями server/doh/ok/last_ms;
// переключение в single меняет mode и возвращает active.
func TestStatusModeAndPool(t *testing.T) {
	p := New(nilLog{})
	_, plain := fakeUDPUpstream(t, 60, "1.2.3.4")
	doh := fakeDohServer(t)
	p.SetUpstreams([]Upstream{
		{ID: "p", Addr: plain, Type: TypePlain},
		{ID: "h", Addr: doh, Type: TypeDoh},
	})
	waitUpstreamsProbed(t, p, 2)
	st := p.Status()
	if st.Mode != modeMulti {
		t.Fatalf("mode=%q, want multi", st.Mode)
	}
	if st.Active != nil {
		t.Fatal("multi mode must not report an active upstream")
	}
	if len(st.Pool) != 2 || len(st.Upstreams) != 2 {
		t.Fatalf("pool=%d upstreams=%d, want 2/2", len(st.Pool), len(st.Upstreams))
	}
	var plainE, dohE *PoolStatus
	for i := range st.Pool {
		e := &st.Pool[i]
		if e.Doh {
			dohE = e
		} else {
			plainE = e
		}
	}
	if plainE == nil || dohE == nil {
		t.Fatalf("pool entries incomplete: %+v", st.Pool)
	}
	if plainE.Server != plain || plainE.Doh || !plainE.OK {
		t.Fatalf("plain pool entry wrong: %+v", *plainE)
	}
	if dohE.Server != doh || !dohE.OK || dohE.LastMs < 0 {
		t.Fatalf("doh pool entry wrong: %+v", *dohE)
	}
	for _, u := range st.Upstreams {
		if u.Active {
			t.Fatal("multi mode flagged an upstream active")
		}
	}

	p.SetSingleMode(true)
	if st := p.Status(); st.Mode != modeSingle {
		t.Fatalf("mode=%q after SetSingleMode, want single", st.Mode)
	}
}

// Доигравшие в фоне ответы попадают в кэш: после победы plain медленный DoH
// дописывает свой ответ в кэш (запись перезаписывается его вариантом).
func TestRaceBackgroundAnswerCached(t *testing.T) {
	p := New(nilLog{})
	_, plain := fakeUDPUpstream(t, 60, "1.2.3.4")
	doh := fakeDohServerDelay(t, "10.0.0.1", 300*time.Millisecond)
	p.SetUpstreams([]Upstream{
		{ID: "plain", Addr: plain, Type: TypePlain},
		{ID: "doh", Addr: doh, Type: TypeDoh},
	})
	waitUpstreamsProbed(t, p, 2)
	q := buildTestQuery(21, "bg.example.com")
	if _, err := p.exchange(q); err != nil {
		t.Fatalf("exchange: %v", err)
	}
	time.Sleep(600 * time.Millisecond) // DoH доигрывает в фоне
	cached := p.cache.get(cacheKey(q))
	if cached == nil || !hasIP(cached, "10.0.0.1") {
		t.Fatal("background doh answer not cached")
	}
	if st := p.Status(); st.Cached < 1 {
		t.Fatalf("cached counter=%d", st.Cached)
	}
}
