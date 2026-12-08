package zapret

import (
	"context"
	"encoding/binary"
	"net"
	"testing"
	"time"
)

// listenUDP — локальный UDP-сокет; handler получает каждый датаграм и может
// ответить. Возвращает адрес host:port. Никакой внешней сети.
func listenUDP(t *testing.T, handler func(pc net.PacketConn, data []byte, addr net.Addr)) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if handler != nil {
				handler(pc, append([]byte(nil), buf[:n]...), addr)
			}
		}
	}()
	return pc.LocalAddr().String()
}

// fakeSTUN отвечает Binding Success с transaction ID запроса.
func fakeSTUN(pc net.PacketConn, data []byte, addr net.Addr) {
	if len(data) < stunHeaderLen {
		return
	}
	resp := make([]byte, stunHeaderLen)
	binary.BigEndian.PutUint16(resp[0:], 0x0101)
	binary.BigEndian.PutUint32(resp[4:], stunMagicCookie)
	copy(resp[8:], data[8:20])
	_, _ = pc.WriteTo(resp, addr)
}

// R2: STUN-binding с ответом → ok; молчание/пустой эндпоинт → unknown, не ok.
func TestStunProbe(t *testing.T) {
	t.Run("binding success", func(t *testing.T) {
		addr := listenUDP(t, fakeSTUN)
		res := stunProbe(context.Background(), addr, time.Second)
		if !res.Done || !res.OK {
			t.Fatalf("want done+ok, got %+v", res)
		}
		if res.UpBytes == 0 || res.DownBytes == 0 {
			t.Fatalf("up=%d down=%d", res.UpBytes, res.DownBytes)
		}
	})

	t.Run("silent endpoint is unknown", func(t *testing.T) {
		addr := listenUDP(t, nil)
		res := stunProbe(context.Background(), addr, 300*time.Millisecond)
		if res.Done || res.OK {
			t.Fatalf("silence must be unknown, got %+v", res)
		}
	})

	t.Run("no endpoint is unknown", func(t *testing.T) {
		res := stunProbe(context.Background(), "", time.Second)
		if res.Done || res.OK {
			t.Fatalf("empty target must be unknown, got %+v", res)
		}
	})
}

// R3: QUIC-проба шлёт ≥1200 байт с неподдерживаемой версией и ждёт ответа.
func TestQUICProbe(t *testing.T) {
	t.Run("server responds", func(t *testing.T) {
		addr := listenUDP(t, func(pc net.PacketConn, data []byte, addr net.Addr) {
			_, _ = pc.WriteTo([]byte("version-negotiation"), addr)
		})
		res := quicProbe(context.Background(), addr, time.Second)
		if !res.Done || !res.OK {
			t.Fatalf("want done+ok, got %+v", res)
		}
		if res.UpBytes < quicProbeMinLen {
			t.Fatalf("probe packet %d bytes, want >= %d", res.UpBytes, quicProbeMinLen)
		}
	})

	t.Run("silent endpoint is unknown", func(t *testing.T) {
		addr := listenUDP(t, nil)
		res := quicProbe(context.Background(), addr, 300*time.Millisecond)
		if res.Done || res.OK {
			t.Fatalf("silence must be unknown, got %+v", res)
		}
	})

	t.Run("no endpoint is unknown", func(t *testing.T) {
		res := quicProbe(context.Background(), "", time.Second)
		if res.Done || res.OK {
			t.Fatalf("empty target must be unknown, got %+v", res)
		}
	})
}

func TestQUICProbePacket(t *testing.T) {
	pkt := quicProbePacket([]byte{1, 2, 3, 4, 5, 6, 7, 8})
	if len(pkt) != quicProbeMinLen {
		t.Fatalf("len = %d, want %d", len(pkt), quicProbeMinLen)
	}
	if pkt[0]&0xc0 != 0xc0 {
		t.Fatalf("long header+fixed bit expected: %#x", pkt[0])
	}
	if pkt[1] != 0x1a || pkt[2] != 0x2a || pkt[3] != 0x3a || pkt[4] != 0x4a {
		t.Fatalf("reserved version expected: %#x", pkt[1:5])
	}
}
