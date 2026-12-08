//go:build windows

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

type fakeWindowController struct{ shows, hides int }

func (f *fakeWindowController) GetCachedResourcePercent() int { return -1 }
func (f *fakeWindowController) EngineState() string           { return "stopped" }
func (f *fakeWindowController) ShuttingDown() bool             { return false }
func (f *fakeWindowController) ShowWindow()                    { f.shows++ }
func (f *fakeWindowController) HideWindow()                    { f.hides++ }

// Решение ЛКМ-тоггла — по фактическому состоянию окна: показанное прячется,
// скрытое и свёрнутое показывается, окна нет — ничего.
func TestWindowToggleCmd(t *testing.T) {
	cases := []struct {
		name       string
		st         mainWindowState
		show, hide bool
	}{
		{"окна нет", mainWindowState{}, false, false},
		{"показано — скрыть", mainWindowState{found: true, visible: true}, false, true},
		{"свёрнуто — показать", mainWindowState{found: true, visible: true, minimised: true}, true, false},
		{"скрыто — показать", mainWindowState{found: true}, true, false},
	}
	for _, c := range cases {
		show, hide := windowToggleCmd(c.st)
		if show != c.show || hide != c.hide {
			t.Errorf("%s: show=%v hide=%v, хотим show=%v hide=%v", c.name, show, hide, c.show, c.hide)
		}
	}
}

// Тоггл идёт через контроллер (события окна и флаг видимости остаются
// честными); нативный путь — только запасной выход без контроллера.
func TestApplyWindowToggleUsesController(t *testing.T) {
	c := &fakeWindowController{}
	native := 0
	show, hide := func() { native++ }, func() { native++ }

	applyWindowToggle(c, mainWindowState{found: true, visible: true}, show, hide)
	applyWindowToggle(c, mainWindowState{found: true}, show, hide)
	if c.hides != 1 || c.shows != 1 || native != 0 {
		t.Fatalf("контроллер: shows=%d hides=%d native=%d, хотим 1/1/0", c.shows, c.hides, native)
	}

	applyWindowToggle(nil, mainWindowState{found: true, visible: true}, show, hide)
	applyWindowToggle(nil, mainWindowState{found: true}, show, hide)
	if native != 2 {
		t.Fatalf("без контроллера нативный выход: %d, хотим 2", native)
	}

	applyWindowToggle(nil, mainWindowState{}, show, hide)
	if native != 2 {
		t.Fatalf("окна нет — ничего не делать, native=%d", native)
	}
}

// Нативное меню ПКМ и handoff-плагин выведены (спека foldin 07.12):
// тесты TestMenuItems/TestMenuActionMapping/TestHandoffIconState/
// TestTrayInstanceRunning удалены вместе с кодом. Действия панели — в
// pipe-мосте (internal/traybridge), у иконки остались ЛКМ/ПКМ-тогглы.
