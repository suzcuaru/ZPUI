package app

import "testing"

// WindowShown отвечает фактом (IsWindowVisible), а не бумажным флагом:
// окно могли показать или спрятать мимо ShowWindow/HideWindow. Окна ещё
// нет — запасной ответ флагом.
func TestWindowShownFollowsRealWindow(t *testing.T) {
	orig := probeMainWindowVisible
	t.Cleanup(func() { probeMainWindowVisible = orig })

	a := &App{windowVisible: true}
	probeMainWindowVisible = func() (bool, bool) { return false, true }
	if a.WindowShown() {
		t.Fatal("окно скрыто, флаг true — ответ должен быть false")
	}

	probeMainWindowVisible = func() (bool, bool) { return true, true }
	if !a.WindowShown() {
		t.Fatal("окно показано — ответ должен быть true")
	}

	probeMainWindowVisible = func() (bool, bool) { return false, false }
	if !a.WindowShown() {
		t.Fatal("окна нет: ответ флагом (true)")
	}
	a.windowVisible = false
	if a.WindowShown() {
		t.Fatal("окна нет: ответ флагом (false)")
	}
}
