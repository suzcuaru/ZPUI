//go:build windows

package tray

import (
	"encoding/binary"
	"testing"

	"golang.org/x/sys/windows"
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

// TestMenuItems — состав и подписи нативного меню: 4 пункта + разделитель,
// «Открыть» — default, язык приложения выбирает словарь.
func TestMenuItems(t *testing.T) {
	ru := menuItems("ru")
	wantRu := []string{"Открыть ZPUI", "Перезапустить", "", "Выход", "Полный выход"}
	if len(ru) != len(wantRu) {
		t.Fatalf("ru items: %d", len(ru))
	}
	for i, it := range ru {
		if it.Label != wantRu[i] {
			t.Errorf("ru[%d] label: %q, want %q", i, it.Label, wantRu[i])
		}
	}
	if !ru[0].Default || ru[0].ID != menuCmdOpen {
		t.Fatalf("first item must be default Open: %+v", ru[0])
	}
	if ru[2].ID != 0 {
		t.Fatalf("third item must be separator: %+v", ru[2])
	}

	en := menuItems("en")
	wantEn := []string{"Open ZPUI", "Restart", "", "Quit", "Full exit"}
	for i, it := range en {
		if it.Label != wantEn[i] {
			t.Errorf("en[%d] label: %q, want %q", i, it.Label, wantEn[i])
		}
	}
	// Неизвестный язык — русский (дефолт).
	if menuItems("fr")[0].Label != wantRu[0] {
		t.Fatal("unknown lang must fall back to ru")
	}
}

// TestMenuActionMapping — маппинг id пункта меню → действие.
func TestMenuActionMapping(t *testing.T) {
	cases := map[uint32]string{
		menuCmdOpen:       "open",
		menuCmdRestart:    "restart",
		menuCmdQuitSimple: "quit_simple",
		menuCmdQuitFull:   "quit_full",
		0:                 "", // разделитель
		99:                "", // неизвестный id
	}
	for id, want := range cases {
		if got := menuAction(id); got != want {
			t.Errorf("menuAction(%d): got %q, want %q", id, got, want)
		}
	}
	// Каждому не-разделителю пунктов меню отвечает известное действие.
	for _, it := range menuItems("ru") {
		if it.ID == 0 {
			continue
		}
		if menuAction(it.ID) == "" {
			t.Errorf("menu item %q has no action", it.Label)
		}
	}
}

// TestHandoffIconState — чистая логика handoff: плагин запущен → своя иконка
// снимается; закрыт → возвращается; changed=false — Shell_NotifyIcon не
// дёргаем (не спамить при неизменном состоянии).
func TestHandoffIconState(t *testing.T) {
	cases := []struct {
		plugin, up, exe bool
		wantUp, change  bool
	}{
		{plugin: true, up: true, wantUp: false, change: true},           // плагин встал — снять свою
		{plugin: true, up: false, wantUp: false, change: false},         // уже снята — не трогать
		{plugin: false, up: true, wantUp: true, change: false},          // своя стоит — не трогать
		{plugin: false, up: false, wantUp: true, change: true},          // плагин ушёл — вернуть
		{plugin: false, up: false, exe: true, wantUp: false, change: false}, // компонента установлена — свой значок не возвращаем
		{plugin: false, up: true, exe: true, wantUp: false, change: true},   // компонента установлена — снять остаток
	}
	for i, c := range cases {
		want, changed := handoffIconState(c.plugin, c.up, c.exe)
		if want != c.wantUp || changed != c.change {
			t.Errorf("case %d (plugin=%v up=%v exe=%v): got (%v,%v), want (%v,%v)",
				i, c.plugin, c.up, c.exe, want, changed, c.wantUp, c.change)
		}
	}
}

// TestTrayInstanceRunning — детект по реальному kernel-мьютексу: создали →
// жив, закрыли последний хендл → объекта нет.
func TestTrayInstanceRunning(t *testing.T) {
	name := `Local\ZPUI-Tray-Instance-Test-5f3a`
	if trayInstanceRunning(name) {
		t.Fatal("absent mutex must not be reported running")
	}
	p, _ := windows.UTF16PtrFromString(name)
	h, err := windows.CreateMutex(nil, false, p)
	if err != nil || h == 0 {
		t.Fatalf("CreateMutex: %v", err)
	}
	if !trayInstanceRunning(name) {
		t.Error("created mutex must be detected")
	}
	windows.CloseHandle(h)
	if trayInstanceRunning(name) {
		t.Error("closed mutex must not be detected")
	}
}
