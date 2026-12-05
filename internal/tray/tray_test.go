package tray

import (
	"encoding/binary"
	"testing"
)

// buildTestICO собирает .ico-контейнер с заданными кадрами (w,h,bpp).
func buildTestICO(t *testing.T, frames []struct {
	w, h, bpp int
}) ([]byte, map[int]int) {
	t.Helper()
	if len(frames) > 0xFFFF {
		t.Fatal("too many frames")
	}
	out := make([]byte, 6+len(frames)*16)
	binary.LittleEndian.PutUint16(out[0:2], 0)
	binary.LittleEndian.PutUint16(out[2:4], 1)
	binary.LittleEndian.PutUint16(out[4:6], uint16(len(frames)))

	sizes := map[int]int{}
	offset := len(out)
	for i, f := range frames {
		e := out[6+i*16 : 6+(i+1)*16]
		w := f.w
		if w >= 256 {
			w = 0 // 256 в ICONDIRENTRY кодируется нулём
		}
		e[0] = byte(w)
		e[1] = byte(f.h)
		binary.LittleEndian.PutUint16(e[6:8], uint16(f.bpp))
		size := f.w * f.h * 4
		binary.LittleEndian.PutUint32(e[8:12], uint32(size))
		binary.LittleEndian.PutUint32(e[12:16], uint32(offset))
		sizes[i] = size
		offset += size
	}
	// тело: нули, длина = сумма (не читается парсером, только границы)
	body := make([]byte, offset-len(out))
	return append(out, body...), sizes
}

func TestPickIconImagePrefers32(t *testing.T) {
	ico, _ := buildTestICO(t, []struct {
		w, h, bpp int
	}{
		{w: 16, h: 16, bpp: 32},
		{w: 48, h: 48, bpp: 32},
		{w: 32, h: 32, bpp: 32},
	})
	blob, ok := pickIconImage(ico)
	if !ok {
		t.Fatal("no blob chosen")
	}
	if len(blob) != 32*32*4 {
		t.Fatalf("wrong frame size: %d", len(blob))
	}
}

func TestPickIconImageBestBpp(t *testing.T) {
	ico, _ := buildTestICO(t, []struct {
		w, h, bpp int
	}{
		{w: 32, h: 32, bpp: 8},
		{w: 32, h: 32, bpp: 32},
	})
	blob, ok := pickIconImage(ico)
	if !ok {
		t.Fatal("no blob chosen")
	}
	if len(blob) != 32*32*4 {
		t.Fatalf("wrong frame size: %d", len(blob))
	}
}

func TestPickIconImageFallbackLarge(t *testing.T) {
	ico, _ := buildTestICO(t, []struct {
		w, h, bpp int
	}{
		{w: 256, h: 256, bpp: 32},
	})
	blob, ok := pickIconImage(ico)
	if !ok {
		t.Fatal("no blob chosen")
	}
	if len(blob) != 256*256*4 {
		t.Fatalf("wrong frame size: %d", len(blob))
	}
}

func TestPickIconImageRejectsGarbage(t *testing.T) {
	if _, ok := pickIconImage(nil); ok {
		t.Fatal("nil accepted")
	}
	if _, ok := pickIconImage([]byte{1, 2, 3}); ok {
		t.Fatal("short garbage accepted")
	}
	// неверная сигнатура (не ICONDIR)
	g := make([]byte, 6)
	binary.LittleEndian.PutUint16(g[0:2], 7)
	if _, ok := pickIconImage(g); ok {
		t.Fatal("bad signature accepted")
	}
}

func TestBuildStateShape(t *testing.T) {
	a := New(nil, nil, sandboxController{}, "9.9.9", nil)
	st := a.buildState()
	if st["version"] != "9.9.9" {
		t.Fatalf("version: %v", st["version"])
	}
	if st["lang"] != "ru" {
		t.Fatalf("lang default: %v", st["lang"])
	}
	if st["autostart"] != true {
		t.Fatalf("autostart: %v", st["autostart"])
	}
	av := st["availability"].(map[string]interface{})
	if av["percent"] != 87 {
		t.Fatalf("percent: %v", av["percent"])
	}
	e := st["engine"].(map[string]interface{})
	if e["state"] != "running" {
		t.Fatalf("engine state: %v", e["state"])
	}
	if e["strategy"] != "general (ALT13)" {
		t.Fatalf("engine strategy: %v", e["strategy"])
	}
	strats := st["strategies"].([]Strategy)
	if len(strats) == 0 || !strats[0].Current {
		t.Fatalf("strategies: %v", strats)
	}
	if _, ok := st["speed"].(map[string]interface{}); !ok {
		t.Fatal("speed missing")
	}
	upd := st["updates"].(map[string]interface{})
	if !upd["zapret"].(bool) || upd["zpui"].(bool) {
		t.Fatalf("updates flags: %v", upd)
	}
}

func TestEngineStateLabel(t *testing.T) {
	cases := map[string]string{
		"running":    "Работает",
		"stopped":    "Остановлен",
		"starting":   "Запускается",
		"restarting": "Перезапуск",
		"error":      "Ошибка",
		"bogus":      "Остановлен",
	}
	for state, want := range cases {
		if got := engineStateLabel(state, "ru"); got != want {
			t.Fatalf("ru %q: got %q, want %q", state, got, want)
		}
	}
	if got := engineStateLabel("running", "en"); got != "Running" {
		t.Fatalf("en running: %q", got)
	}
}
