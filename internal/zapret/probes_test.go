package zapret

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// selfSignedCert — самоподписанный сертификат для сырого TLS-мока.
func selfSignedCert(t *testing.T) []tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "probe-mock"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IsCA:         true,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}
}

// mTLSAddr — адрес локального TLS-мока (freeze-проба сама строит TLS).
func mTLSAddr(t *testing.T, h http.Handler) string {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "https://")
}

// Нормальный ответ — транспорт жив: OK=true, Freeze=false.
func TestFreezeProbe_NormalResponse(t *testing.T) {
	addr := mTLSAddr(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("engine path is alive"))
	}))

	res := freezeProbe(context.Background(), addr, FreezeProbeBytes, 2*time.Second)
	if !res.Done || !res.OK {
		t.Fatalf("want done+ok, got %+v", res)
	}
	if res.Freeze {
		t.Fatalf("normal response must not be freeze: %+v", res)
	}
	if res.DownBytes == 0 || res.UpBytes != FreezeProbeBytes {
		t.Fatalf("up=%d down=%d, want up=%d down>0", res.UpBytes, res.DownBytes, FreezeProbeBytes)
	}
}

// Замирание: upload принят целиком, ответа нет до таймаута — Freeze=true
// (семантика LIKELY_BLOCKED из test zapret.ps1).
func TestFreezeProbe_FreezeAfterUpload(t *testing.T) {
	addr := mTLSAddr(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Держим сессию открытой заметно дольше таймаута пробы: DPI-зеркало
		// «замороженной» сессии — байты ушли, ответа нет.
		time.Sleep(4 * time.Second)
		w.WriteHeader(http.StatusOK)
	}))

	res := freezeProbe(context.Background(), addr, FreezeProbeBytes, 800*time.Millisecond)
	if !res.Done {
		t.Fatalf("probe must complete: %+v", res)
	}
	if !res.Freeze {
		t.Fatalf("want freeze, got %+v", res)
	}
	if res.OK || res.DownBytes > 0 {
		t.Fatalf("freeze must have no response: %+v", res)
	}
	if res.UpBytes != FreezeProbeBytes {
		t.Fatalf("up=%d, want full upload %d", res.UpBytes, FreezeProbeBytes)
	}
}

// Обрыв после 16 КБ — не замирание: сессия порвана раньше таймаута и порога.
// Сырой TLS-сервер: читает 16 КБ нагрузки и закрывает соединение без ответа
// (httptest тут не годится — его HTTP-машина сама отправляет заголовок 200).
func TestFreezeProbe_CutAfter16K(t *testing.T) {
	cert := selfSignedCert(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				tlsConn := tls.Server(c, &tls.Config{Certificates: cert})
				if err := tlsConn.Handshake(); err != nil {
					_ = c.Close()
					return
				}
				buf := make([]byte, 4096)
				read := 0
				for read < FreezeProbeBytesMin {
					n, err := tlsConn.Read(buf)
					read += n
					if err != nil {
						break
					}
				}
				_ = tlsConn.Close() // без ответа
			}(raw)
		}
	}()

	res := freezeProbe(context.Background(), ln.Addr().String(), FreezeProbeBytes, 2*time.Second)
	if !res.Done {
		t.Fatalf("probe must complete: %+v", res)
	}
	if res.Freeze {
		t.Fatalf("mid-upload cut must not count as freeze: %+v", res)
	}
	if res.OK {
		t.Fatalf("cut session must not be ok: %+v", res)
	}
}

// video-проба: живой 404 (report_error на живом канале) — OK=true;
// таймаут — поражение (Done=true, OK=false).
func TestVideoProbe(t *testing.T) {
	t.Run("404 is alive", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "not found", http.StatusNotFound)
		}))
		defer srv.Close()
		res := videoProbeURLCheck(context.Background(), srv.URL, 2*time.Second)
		if !res.Done || !res.OK {
			t.Fatalf("want done+ok on 404, got %+v", res)
		}
	})

	t.Run("timeout is defeat", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(3 * time.Second)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()
		res := videoProbeURLCheck(context.Background(), srv.URL, 600*time.Millisecond)
		if !res.Done || res.OK {
			t.Fatalf("timeout must be a defeat, got %+v", res)
		}
	})
}

// Штрафы проб в балле: video-поражение −12, freeze −15, нет сигнала — 0,
// ниже нуля не уходит.
func TestApplyProbePenalties(t *testing.T) {
	base := 80.0
	cases := []struct {
		name string
		d    testResultData
		want float64
	}{
		{"no probes", testResultData{}, base},
		{"video ok", testResultData{VideoChecked: true, VideoOK: true}, base},
		{"video defeated", testResultData{VideoChecked: true}, base - 12},
		{"freeze blocked", testResultData{FreezeChecked: true, FreezeBlocked: true}, base - 15},
		{"both defeated", testResultData{VideoChecked: true, FreezeChecked: true, FreezeBlocked: true}, base - 27},
		{"unchecked freeze no penalty", testResultData{FreezeBlocked: true}, base},
		{"clamped", testResultData{VideoChecked: true, FreezeChecked: true, FreezeBlocked: true}, 53},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			score := applyProbePenalties(base, c.d)
			if score != c.want {
				t.Fatalf("score = %v, want %v", score, c.want)
			}
		})
	}
	// Граница: 20 − 27 зажимается в ноль.
	if s := applyProbePenalties(20, testResultData{VideoChecked: true, FreezeChecked: true, FreezeBlocked: true}); s != 0 {
		t.Fatalf("clamp: score = %v, want 0", s)
	}
}

// Конфиг-флаг freeze-пробы: дефолт включён, явное выключение сохраняется.
func TestFreezeProbeConfigFlag(t *testing.T) {
	_, cfg, _ := newTestManager(t)
	if !cfg.GetFreezeProbe() {
		t.Fatal("default must be enabled")
	}
	if err := cfg.SetFreezeProbe(false); err != nil {
		t.Fatal(err)
	}
	if cfg.GetFreezeProbe() {
		t.Fatal("expected disabled after SetFreezeProbe(false)")
	}
}
