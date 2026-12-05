//go:build windows

package dnsproxy

// Тесты локального резолвера: разбор проводки, кэш по TTL, failover между
// апстримами и обмен по всем трём типам (фейковые UDP/TLS/HTTP-серверы).

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type nilLog struct{}

func (nilLog) Info(string, string) {}
func (nilLog) Warn(string, string) {}

// buildTestQuery — A-запрос с заданным именем и ID.
func buildTestQuery(id uint16, name string) []byte {
	head := make([]byte, 12)
	binary.BigEndian.PutUint16(head[0:], id)
	binary.BigEndian.PutUint16(head[2:], 0x0100)
	binary.BigEndian.PutUint16(head[4:], 1)
	buf := append([]byte{}, head...)
	for _, label := range strings.Split(name, ".") {
		if label == "" {
			continue
		}
		buf = append(buf, byte(len(label)))
		buf = append(buf, label...)
	}
	buf = append(buf, 0)
	tail := make([]byte, 4)
	binary.BigEndian.PutUint16(tail[0:], 1) // QTYPE=A
	binary.BigEndian.PutUint16(tail[2:], 1) // QCLASS=IN
	return append(buf, tail...)
}

// buildTestResponse — ответ на запрос с фиксированным TTL и адресом.
func buildTestResponse(query []byte, ttl uint32, a string) []byte {
	resp := append([]byte{}, query...)
	resp[2] |= 0x80                          // QR
	resp[3] |= 0x80                          // RA
	binary.BigEndian.PutUint16(resp[6:8], 1) // ANCOUNT=1
	resp = append(resp,
		0xC0, 0x0C, // имя: указатель на вопрос
		0x00, 0x01, // TYPE=A
		0x00, 0x01, // CLASS=IN
		byte(ttl>>24), byte(ttl>>16), byte(ttl>>8), byte(ttl),
		0x00, 0x04, // RDLENGTH
	)
	for _, b := range strings.Split(a, ".") {
		n := 0
		for i := 0; i < len(b); i++ {
			n = n*10 + int(b[i]-'0')
		}
		resp = append(resp, byte(n))
	}
	return resp
}

// ---------- parse ----------

func TestParseQueryAndCacheKey(t *testing.T) {
	q := buildTestQuery(0x1234, "example.com")
	if !validQuery(q) {
		t.Fatal("valid query rejected")
	}
	end, err := questionEnd(q)
	if err != nil || end != len(q) {
		t.Fatalf("questionEnd=%d err=%v len=%d", end, err, len(q))
	}
	if cacheKey(buildTestQuery(0x9999, "example.com")) != cacheKey(q) {
		t.Fatal("cache key must ignore query ID")
	}
	if cacheKey(buildTestQuery(1, "other.com")) == cacheKey(q) {
		t.Fatal("different names must not share cache key")
	}
	if !isQuery(q) {
		t.Fatal("query flagged as response")
	}
}

func TestResponseMinTTL(t *testing.T) {
	q := buildTestQuery(1, "example.com")
	resp := buildTestResponse(q, 120, "1.2.3.4")
	if got := responseMinTTL(resp); got != 120 {
		t.Fatalf("ttl=%d want 120", got)
	}
	if clampTTL(0) != cacheMinTTL || clampTTL(999999) != cacheMaxTTL {
		t.Fatal("clamp bounds broken")
	}
}

func TestServfailReply(t *testing.T) {
	q := buildTestQuery(0xABCD, "example.com")
	resp := servfailReply(q)
	if resp == nil || len(resp) < 12 {
		t.Fatal("no servfail reply")
	}
	if binary.BigEndian.Uint16(resp[0:2]) != 0xABCD {
		t.Fatal("id not echoed")
	}
	if resp[2]&0x80 == 0 || resp[3]&0x0F != 2 {
		t.Fatal("flags: QR/RCODE not set")
	}
}

// ---------- кэш ----------

func TestCachePutGetExpire(t *testing.T) {
	c := newDNSCache()
	q := buildTestQuery(1, "example.com")
	key := cacheKey(q)
	resp := buildTestResponse(q, 60, "1.2.3.4")
	if c.get(key) != nil {
		t.Fatal("empty cache returned hit")
	}
	c.put(key, resp)
	if got := c.get(key); got == nil || binary.BigEndian.Uint16(got[0:2]) != 1 {
		t.Fatal("cache miss on fresh entry")
	}
	if c.size() != 1 {
		t.Fatalf("cache size=%d", c.size())
	}
	// SERVFAIL кэшировать нельзя
	servfail := servfailReply(q)
	c.put(cacheKey(buildTestQuery(2, "example.com")), servfail)
	if c.size() != 1 {
		t.Fatal("servfail cached")
	}
	// просрочка: запись с TTL=0 клампится в cacheMinTTL — симулируем время
	c.entries[key] = cacheEntry{resp: resp, expire: time.Now().Add(-time.Second)}
	if c.get(key) != nil {
		t.Fatal("expired entry served")
	}
	if c.size() != 0 {
		t.Fatal("expired entry not evicted")
	}
}

// ---------- фейковые апстримы ----------

// fakeUDPUpstream — UDP-сервер, отвечающий фиксированным ответом.
// Возвращает сокет (тест может «убить» сервер) и адрес.
func fakeUDPUpstream(t *testing.T, ttl uint32, a string) (net.PacketConn, string) {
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
			conn.WriteTo(buildTestResponse(q, ttl, a), addr)
		}
	}()
	return conn, conn.LocalAddr().String()
}

// deadUDPAddr — адрес с закрытым портом (гарантированный отказ).
func deadUDPAddr() string {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		return "127.0.0.1:1"
	}
	addr := conn.LocalAddr().String()
	conn.Close()
	return addr
}

// fakeDotServer — TLS-сервер DoT на localhost (возвращает host:port).
func fakeDotServer(t *testing.T) string {
	t.Helper()
	cert := selfSignedCert(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tlsL := tls.NewListener(l, &tls.Config{Certificates: []tls.Certificate{cert}})
	t.Cleanup(func() { tlsL.Close() })
	go func() {
		for {
			conn, err := tlsL.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				var hdr [2]byte
				for {
					if _, err := readFull(c, hdr[:]); err != nil {
						return
					}
					n := int(binary.BigEndian.Uint16(hdr[:]))
					q := make([]byte, n)
					if _, err := readFull(c, q); err != nil {
						return
					}
					resp := buildTestResponse(q, 60, "9.9.9.9")
					binary.BigEndian.PutUint16(hdr[:], uint16(len(resp)))
					if _, err := c.Write(hdr[:]); err != nil {
						return
					}
					if _, err := c.Write(resp); err != nil {
						return
					}
				}
			}(conn)
		}
	}()
	return l.Addr().String()
}

// fakeDohServer — HTTP-сервер DoH (RFC 8484 POST).
func fakeDohServer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := make([]byte, 4096)
		n, _ := r.Body.Read(q)
		w.Header().Set("Content-Type", "application/dns-message")
		w.Write(buildTestResponse(q[:n], 30, "8.8.4.4"))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func selfSignedCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

// ---------- exchange по типам ----------

func TestExchangePlainDotDoh(t *testing.T) {
	q := buildTestQuery(0x42, "example.com")
	_, udp := fakeUDPUpstream(t, 60, "1.1.1.1")
	u := newUpstreamClient(Upstream{ID: "p", Addr: udp, Type: TypePlain})
	resp, err := u.Exchange(context.Background(), q)
	if err != nil || len(resp) < 12 {
		t.Fatalf("plain: %v", err)
	}

	oldVerify := dotTLSVerify
	dotTLSVerify = false
	defer func() { dotTLSVerify = oldVerify }()
	uDot := newUpstreamClient(Upstream{ID: "d", Addr: fakeDotServer(t), Type: TypeDot})
	if _, err = uDot.Exchange(context.Background(), q); err != nil {
		t.Fatalf("dot: %v", err)
	}
	// персистентный конн переживает второй запрос
	if _, err = uDot.Exchange(context.Background(), q); err != nil {
		t.Fatalf("dot second: %v", err)
	}
	uDot.closeDot()

	uDoh := newUpstreamClient(Upstream{ID: "h", Addr: fakeDohServer(t), Type: TypeDoh})
	if _, err = uDoh.Exchange(context.Background(), q); err != nil {
		t.Fatalf("doh: %v", err)
	}
}

// ---------- Proxy: failover и статус ----------

// waitUpstreamsProbed — ждём завершения стартовых проб (alive или ошибка у каждого).
func waitUpstreamsProbed(t *testing.T, p *Proxy, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := p.Status()
		ok := 0
		for _, u := range st.Upstreams {
			if u.Alive || u.LastError != "" {
				ok++
			}
		}
		if ok >= n {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("upstreams not probed in time")
}

func TestProxyFailover(t *testing.T) {
	p := New(nilLog{})
	p.SetSingleMode(true) // failover — механика легаси-режима single
	// два живых апстрима: активный определяется пробами, гасим его —
	// запрос обязан уйти во второй (failover) и посчитать провал.
	c1, addr1 := fakeUDPUpstream(t, 120, "1.1.1.1")
	c2, addr2 := fakeUDPUpstream(t, 120, "2.2.2.2")
	p.SetUpstreams([]Upstream{
		{ID: "one", Addr: addr1, Type: TypePlain},
		{ID: "two", Addr: addr2, Type: TypePlain},
	})
	waitUpstreamsProbed(t, p, 2)
	st := p.Status()
	if st.Active == nil {
		t.Fatal("no active upstream after probes")
	}
	// гасим активный: закрытый сокет рвёт обмен — failover уводит запрос на живой
	if st.Active.Addr == addr1 {
		c1.Close()
	} else {
		c2.Close()
	}

	q := buildTestQuery(7, "example.com")
	resp, err := p.exchange(q)
	if err != nil {
		t.Fatalf("failover exchange: %v", err)
	}
	if binary.BigEndian.Uint16(resp[0:2]) != 7 {
		t.Fatal("response id mismatch")
	}
	if p.failures.Load() == 0 {
		t.Fatal("failed upstream not counted")
	}
	if got := p.Status(); len(got.Upstreams) != 2 {
		t.Fatalf("status upstreams=%d", len(got.Upstreams))
	}
}

func TestProxyAllDeadServfail(t *testing.T) {
	p := New(nilLog{})
	p.SetUpstreams([]Upstream{
		{ID: "dead1", Addr: deadUDPAddr(), Type: TypePlain},
		{ID: "dead2", Addr: deadUDPAddr(), Type: TypePlain},
	})
	waitUpstreamsProbed(t, p, 2)
	q := buildTestQuery(9, "example.com")
	resp := p.handlePacket(q)
	if resp == nil || len(resp) < 12 {
		t.Fatal("no servfail reply for dead upstreams")
	}
	if resp[3]&0x0F != 2 {
		t.Fatal("rcode != SERVFAIL")
	}
}
