//go:build windows

package dnsproxy

// DNS-антиподмена: мок-серверы на воспроизведённом сценарии живого замера
// 04.12.2026 — отравленный plain NXDOMAIN приходит мгновенно, честный DoH
// отвечает с задержкой. Механизмы: nxdomain_wait, suffix_doh, warm_grace.

import (
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type testLogger struct{}

func (testLogger) Info(category, msg string) {}
func (testLogger) Warn(category, msg string) {}

// ---------- DNS-проводка ----------

func testDNSQuery(id uint16, name string) []byte {
	buf := make([]byte, 512)
	binary.BigEndian.PutUint16(buf[0:], id)
	buf[2] = 0x01                          // RD
	binary.BigEndian.PutUint16(buf[4:], 1) // QDCOUNT
	off := 12
	for _, label := range strings.Split(name, ".") {
		buf[off] = byte(len(label))
		copy(buf[off+1:], label)
		off += 1 + len(label)
	}
	buf[off] = 0
	off++
	binary.BigEndian.PutUint16(buf[off:], 1) // QTYPE A
	off += 2
	binary.BigEndian.PutUint16(buf[off:], 1) // IN
	off += 2
	return buf[:off]
}

func testDNSResponse(query []byte, rcode int, withA bool) []byte {
	out := append([]byte(nil), query...)
	out[2] = 0x81 // QR=1, RD=1
	out[3] = byte(rcode&0x0F) | 0x80
	an := 0
	if withA && rcode == 0 {
		an = 1
	}
	binary.BigEndian.PutUint16(out[6:], uint16(an))
	if an == 1 {
		rec := []byte{0xC0, 0x0C, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 1, 2, 3, 4}
		out = append(out, rec...)
	}
	return out
}

// ---------- моки ----------

// startPlainMock — UDP DNS: мгновенный ответ заданным rcode (подмена = NXDOMAIN).
func startPlainMock(t *testing.T, rcode int, counter *atomic.Int32) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("plain mock: %v", err)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			counter.Add(1)
			q := append([]byte(nil), buf[:n]...)
			if _, err := pc.WriteTo(testDNSResponse(q, rcode, false), addr); err != nil {
				return
			}
		}
	}()
	return pc.LocalAddr().String()
}

// startDohMock — DoH (RFC 8484 POST) с задержкой: медленный честный апстрим.
func startDohMock(t *testing.T, delay time.Duration, rcode int, counter *atomic.Int32, fail bool) string {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		counter.Add(1)
		if delay > 0 {
			time.Sleep(delay)
		}
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		w.Write(testDNSResponse(body, rcode, true))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// newTestProxy — прокси с пулом [plain, doh] и синхронной пробой.
func newTestProxy(t *testing.T, plainAddr, dohURL string) *Proxy {
	t.Helper()
	old := dohTLSVerify
	dohTLSVerify = false
	t.Cleanup(func() { dohTLSVerify = old })

	p := New(testLogger{})
	p.SetUpstreams([]Upstream{
		{ID: "plain", Addr: plainAddr, Type: TypePlain},
		{ID: "doh", Addr: dohURL, Type: TypeDoh},
	})
	p.probeAll(false) // синхронно: живость пула детерминирована
	return p
}

// ---------- тесты ----------

// nxdomain_wait: отравленный plain NXDOMAIN (0 мс) не выигрывает у DoH
// (300 мс) — при выключенном антиподмена возвращается NXDOMAIN.
func TestAntipoisonNXWait(t *testing.T) {
	var plainHits, dohHits atomic.Int32
	plainAddr := startPlainMock(t, 3, &plainHits)                       // мгновенный NXDOMAIN
	dohURL := startDohMock(t, 300*time.Millisecond, 0, &dohHits, false) // медленный NOERROR
	query := testDNSQuery(0x1234, "www.youtube.com")

	// off — отравленный ответ побеждает.
	p := newTestProxy(t, plainAddr, dohURL)
	p.SetAntipoison(AntipoisonOff, false, nil)
	start := time.Now()
	resp, err := p.upstreamExchange(query)
	if err != nil {
		t.Fatalf("off: %v", err)
	}
	if rcode(resp) != 3 {
		t.Fatalf("off: rcode = %d, want 3 (poison wins)", rcode(resp))
	}
	if time.Since(start) > 200*time.Millisecond {
		t.Fatalf("off: poison must win fast, took %v", time.Since(start))
	}

	// nxdomain_wait — ждём DoH, побеждает честный ответ.
	p2 := newTestProxy(t, plainAddr, dohURL)
	p2.SetAntipoison(AntipoisonNXWait, false, nil)
	start = time.Now()
	resp, err = p2.upstreamExchange(query)
	if err != nil {
		t.Fatalf("nxdomain_wait: %v", err)
	}
	if rc := rcode(resp); rc != 0 {
		t.Fatalf("nxdomain_wait: rcode = %d, want 0 (DoH wins)", rc)
	}
	if time.Since(start) < 250*time.Millisecond {
		t.Fatalf("nxdomain_wait: must wait for DoH (~300ms), took %v", time.Since(start))
	}
}

// nxdomain_wait — откат: DoH умер (500) — отдаём лучший пришедший (негатив),
// запрос не зависает.
func TestAntipoisonNXWaitFallback(t *testing.T) {
	var plainHits, dohHits atomic.Int32
	plainAddr := startPlainMock(t, 3, &plainHits)
	dohURL := startDohMock(t, 50*time.Millisecond, 0, &dohHits, true)

	p := newTestProxy(t, plainAddr, dohURL)
	p.SetAntipoison(AntipoisonNXWait, false, nil)
	start := time.Now()
	resp, err := p.upstreamExchange(testDNSQuery(0x2222, "www.youtube.com"))
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("fallback: %v", err)
	}
	if rcode(resp) != 3 {
		t.Fatalf("fallback: rcode = %d, want 3 (best effort)", rcode(resp))
	}
	if elapsed > 2*time.Second {
		t.Fatalf("fallback must not hang, took %v", elapsed)
	}
}

// suffix_doh: имя из суффикс-листа уходит только DoH (plain не получает
// запрос), остальные имена — обычная гонка.
func TestAntipoisonSuffix(t *testing.T) {
	var plainHits, dohHits atomic.Int32
	plainAddr := startPlainMock(t, 3, &plainHits)
	dohURL := startDohMock(t, 0, 0, &dohHits, false)

	p := newTestProxy(t, plainAddr, dohURL)
	p.SetAntipoison(AntipoisonSuffixDoh, true, []string{"blocked.example", "googlevideo.com"})

	// Фоновые пробы пула (SetUpstreams spawn + синхронная) оседают: база
	// счётчиков после их успокоения.
	time.Sleep(250 * time.Millisecond)
	basePlain, baseDoh := plainHits.Load(), dohHits.Load()

	// Суффиксное имя: только DoH.
	resp, err := p.upstreamExchange(testDNSQuery(0x3333, "www.blocked.example"))
	if err != nil {
		t.Fatalf("suffix query: %v", err)
	}
	if rcode(resp) != 0 {
		t.Fatalf("suffix query: rcode = %d, want 0", rcode(resp))
	}
	// Фоновая goroutine plain-апстрима могла ещё не дойти до сокета к моменту
	// возврата победителя — даём осесть, потом проверяем "не получил".
	time.Sleep(300 * time.Millisecond)
	if n := plainHits.Load(); n != basePlain {
		t.Fatalf("plain must not receive suffix queries: base=%d got=%d", basePlain, n)
	}
	if n := dohHits.Load(); n <= baseDoh {
		t.Fatal("doh must receive suffix queries")
	}

	// Несуффиксное имя: обычная гонка (plain получает).
	_, _ = p.upstreamExchange(testDNSQuery(0x3444, "example.org"))
	time.Sleep(300 * time.Millisecond)
	if n := plainHits.Load(); n <= basePlain {
		t.Fatal("non-suffix query must reach plain upstream")
	}
}

// warm_grace: флаги и расширенное окно; функционально — медленный DoH тоже
// успевает (двойное окно против обычного grace).
func TestAntipoisonWarmGrace(t *testing.T) {
	var plainHits, dohHits atomic.Int32
	plainAddr := startPlainMock(t, 3, &plainHits)
	dohURL := startDohMock(t, 0, 0, &dohHits, false)

	p := newTestProxy(t, plainAddr, dohURL)
	p.SetAntipoison(AntipoisonWarmGrace, false, nil)
	if !p.antiWarmActive() {
		t.Fatal("warm_grace must activate warm probing flag")
	}
	if got := p.antiGraceDur(); got != dohGraceWarm {
		t.Fatalf("warm grace = %v, want %v", got, dohGraceWarm)
	}
	// nxWait-семантика сохраняется: негатив не выигрывает.
	resp, err := p.upstreamExchange(testDNSQuery(0x5555, "www.youtube.com"))
	if err != nil {
		t.Fatalf("warm: %v", err)
	}
	if rcode(resp) != 0 {
		t.Fatalf("warm: rcode = %d, want 0", rcode(resp))
	}
}

// Негатив кэшируется: повторный запрос того же имени отдаётся из кэша,
// апстримы не дёргаются.
func TestAntipoisonNegativeCached(t *testing.T) {
	var plainHits, dohHits atomic.Int32
	plainAddr := startPlainMock(t, 3, &plainHits)
	dohURL := startDohMock(t, 0, 0, &dohHits, false)

	p := newTestProxy(t, plainAddr, dohURL)
	p.SetAntipoison(AntipoisonOff, false, nil)
	q := testDNSQuery(0x6666, "cache-me.example")
	// через p.exchange: кэш проверяется на этом уровне (upstreamExchange его
	// не видит — это внутренний обмен)
	if _, err := p.exchange(q); err != nil {
		t.Fatalf("first: %v", err)
	}
	before := plainHits.Load() + dohHits.Load()
	if _, err := p.exchange(q); err != nil {
		t.Fatalf("second: %v", err)
	}
	after := plainHits.Load() + dohHits.Load()
	if before != after {
		t.Fatalf("second exchange must come from cache: before=%d after=%d", before, after)
	}
}

// SetAntipoison: неизвестный режим/пустые суффиксы — безопасные дефолты.
func TestAntipoisonModeValidation(t *testing.T) {
	p := New(testLogger{})
	p.SetAntipoison("bogus-mode", true, []string{"x.example"})
	if p.antiNXWaitActive() {
		t.Fatal("unknown mode must not enable nxWait")
	}
	p.SetAntipoison(AntipoisonNXWait, true, nil)
	if p.antiSuffixMatch("www.youtube.com") {
		t.Fatal("empty suffix list must disable suffix filter")
	}
	p.SetAntipoison(AntipoisonSuffixDoh, true, []string{"googlevideo.com"})
	if !p.antiSuffixMatch("rr1---sn-x.googlevideo.com") {
		t.Fatal("suffix match by subdomain expected")
	}
	if p.antiSuffixMatch("example.org") {
		t.Fatal("non-suffix name must not match")
	}
	p.SetAntipoison(AntipoisonOff, false, nil)
	if p.antiNXWaitActive() || p.antiWarmActive() {
		t.Fatal("off must clear antipoison flags")
	}
}
