//go:build windows

package tray

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPanelHTMLFromDir(t *testing.T) {
	dir := t.TempDir()
	if got := panelHTMLFromDir(dir); got != panelHTML {
		t.Fatal("missing asset must fall back to embedded HTML")
	}

	invalid := filepath.Join(dir, "index.html")
	if err := os.WriteFile(invalid, []byte("garbage"), 0o644); err != nil {
		t.Fatalf("write invalid asset: %v", err)
	}
	if got := panelHTMLFromDir(dir); got != panelHTML {
		t.Fatal("invalid asset must fall back to embedded HTML")
	}

	if err := os.WriteFile(invalid, []byte("<html><body>disk copy</body></html>"), 0o644); err != nil {
		t.Fatalf("write valid asset: %v", err)
	}
	got := panelHTMLFromDir(dir)
	if !strings.Contains(got, "disk copy") {
		t.Fatal("valid disk asset must be used over embedded HTML")
	}
}

// TestPanelHTMLContract — встраиваемый HTML обязан уметь мгновенный показ
// (shown), фиксированные подменю (view-сообщение и guard в postResize) и
// fade-анимации с reduced-motion.
func TestPanelHTMLContract(t *testing.T) {
	marks := []string{
		"window.__panel.shown",    // apply→show без пустого кадра
		"type: 'view', name: v",   // Go знает вид (фикс-размер подменю)
		"view !== 'menu') return", // подменю не шлют resize
		"prefers-reduced-motion",  // уважение reduced-motion
		"body.shown",              // fade+slide класс
		"sp-fill",                 // заливка спарклайна
		"sparkGrad",               // градиент под линией
		`data-act="dns"`,          // тумблеры вкладки «Запрет»
		`data-act="socks"`,
		`data-act="tg"`,
		"zapretTab",  // кнопка «Запрет» в главном меню
		"manageTab",  // кнопка «Управление» в главном меню
		"lgStdP",     // легенда графика — мини-карточки (проценты)
		"smoothPath", // Catmull-Rom сглаживание линий
		"svcgrid",    // СОСТОЯНИЕ — карточки 2×2
		"grade g-",   // грейды стратегий (asm2)
	}
	for _, m := range marks {
		if !strings.Contains(panelHTML, m) {
			t.Fatalf("panel HTML missing %q", m)
		}
	}
	if strings.Contains(panelHTML, "data-act=\"open\"") {
		t.Fatal("panel HTML must not have open-navigation rows")
	}
	// Точки-маркеры на линиях убраны (фидбек владельца): только сглаженные
	// линии и заливки.
	if strings.Contains(panelHTML, "sp-pt") || strings.Contains(panelHTML, "<circle") {
		t.Fatal("chart must not render point markers")
	}
}

// TestOnMenuResizeFixedSubmenus — resize из подменю (strategies/zapret)
// размер окна не меняет; из главного меню — меняется (с капом).
func TestOnMenuResizeFixedSubmenus(t *testing.T) {
	a := New(nil, nil, sandboxController{}, "9.9.9", nil)

	a.panelMessage(`{"type":"view","name":"strategies"}`)
	a.panelMessage(`{"type":"resize","h":580}`)
	if a.menuH != menuHDefault {
		t.Fatalf("strategies resize changed menuH: %d", a.menuH)
	}

	a.panelMessage(`{"type":"view","name":"zapret"}`)
	a.panelMessage(`{"type":"resize","h":300}`)
	if a.menuH != menuHDefault {
		t.Fatalf("zapret resize changed menuH: %d", a.menuH)
	}

	a.panelMessage(`{"type":"view","name":"menu"}`)
	a.panelMessage(`{"type":"resize","h":500}`)
	if a.menuH != 500 {
		t.Fatalf("menu resize not applied: %d", a.menuH)
	}
	a.panelMessage(`{"type":"resize","h":9999}`)
	if a.menuH != menuHMax {
		t.Fatalf("menu resize cap broken: %d", a.menuH)
	}
}

// TestPendingClick — клик до готовности панели запоминается и признаётся
// свежим только в окне pendingTTL.
func TestPendingClick(t *testing.T) {
	a := New(nil, nil, sandboxController{}, "9.9.9", nil)
	a.showMenu(point{X: 10, Y: 20})
	if !a.pendingFresh() {
		t.Fatal("fresh click must be pending")
	}
	if a.pendingShow.X != 10 || a.pendingShow.Y != 20 {
		t.Fatalf("pending point: %v", a.pendingShow)
	}
	a.pendingAt = time.Now().Add(-pendingTTL - time.Second)
	if a.pendingFresh() {
		t.Fatal("stale click must not be honored")
	}
	a.clearPending()
	if a.pendingFresh() {
		t.Fatal("cleared pending must not be honored")
	}
}

// TestPanelStateRoundTrip — кэш состояния переживает запись/чтение на диск.
func TestPanelStateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st := map[string]interface{}{"version": "9.9.9", "autostart": true}
	if err := writePanelState(path, st); err != nil {
		t.Fatalf("write: %v", err)
	}
	got := loadPanelState(path)
	if got == nil || got["version"] != "9.9.9" {
		t.Fatalf("round trip: %v", got)
	}
	if loadPanelState(filepath.Join(t.TempDir(), "missing.json")) != nil {
		t.Fatal("missing file must give nil state")
	}
}

// TestPanelStaysOpenOnActions — политика закрытия (владелец, 05.12): любые
// экшены внутри панели (движок, стратегия, обновления, автозапуск, тумблеры
// «Запрета») панель НЕ закрывают — только тумблер иконки, клик вне и выход.
func TestPanelStaysOpenOnActions(t *testing.T) {
	a := New(nil, nil, sandboxController{}, "9.9.9", nil)
	a.panelMode = modeFull

	a.panelAction("engine", "")
	a.panelAction("setStrategy", "general (ALT13).bat")
	a.panelAction("autostart", "")
	a.panelAction("updateZpui", "")
	a.panelAction("updateZapret", "")
	a.panelAction("dns", "on")
	a.panelAction("socks", "off")
	a.panelAction("tg", "on")
	if a.panelMode != modeFull {
		t.Fatalf("in-panel actions must keep the panel open, mode=%d", a.panelMode)
	}

	// Выход (простой) закрывает панель естественно.
	a.panelAction("quitSimple", "")
	if a.panelMode != modeHidden {
		t.Fatalf("quit must close the panel, mode=%d", a.panelMode)
	}
}
