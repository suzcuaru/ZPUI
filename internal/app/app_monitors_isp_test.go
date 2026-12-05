package app

import (
	"os"
	"path/filepath"
	"testing"

	"zpui/internal/config"
	"zpui/internal/database"
	"zpui/internal/isp"
	"zpui/internal/logger"
	"zpui/internal/zapret"
)

type ispEvent struct {
	name string
	data interface{}
}

// newISPTestApp — App с работающим флагом «движок должен работать» (полный
// путь обработчика смены оператора), перехватом Wails-событий и автоподбора.
func newISPTestApp(t *testing.T) (*App, *[]ispEvent, *int) {
	t.Helper()
	t.Setenv("ZPUI_TEST_NO_SYSTEM", "1")
	dir := t.TempDir()
	cfg := config.Load(filepath.Join(dir, "c.json"), filepath.Join(dir, "zapret"))
	_ = cfg.SetNotificationsEnabled(false)
	// logdb держит файл открытым дольше жизни теста — вне t.TempDir().
	logDir, err := os.MkdirTemp("", "zpui-test-logdb")
	if err != nil {
		t.Fatalf("logdb dir: %v", err)
	}
	logMgr, err := logger.New(dir, logDir)
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	t.Cleanup(func() { logMgr.Close() })
	a := &App{cfg: cfg, log: logMgr, zapret: zapret.NewManager(cfg, logMgr)}
	a.zapretExpected.Store(true)

	var events []ispEvent
	ispEventSink = func(name string, data interface{}) {
		events = append(events, ispEvent{name, data})
	}
	t.Cleanup(func() { ispEventSink = nil })

	calls := 0
	origStart := autoSelectStartFn
	autoSelectStartFn = func(ap *App, key, name string) { calls++ }
	t.Cleanup(func() { autoSelectStartFn = origStart })

	t.Cleanup(func() {
		_, _ = database.DB().Exec(`DELETE FROM current_operator`)
	})
	return a, &events, &calls
}

func eventNames(events *[]ispEvent) []string {
	names := make([]string, 0, len(*events))
	for _, e := range *events {
		names = append(names, e.name)
	}
	return names
}

// real→unknown→real (тот же оператор): ни одного события, ни одного запуска
// автоподбора, БД не тронута. Unknown — «не смогли определить», а не смена.
func TestOnOperatorChange_RealUnknownReal_Quiet(t *testing.T) {
	a, events, calls := newISPTestApp(t)
	if err := database.SetCurrentOperator("alpha", "Alpha", ""); err != nil {
		t.Fatalf("seed current: %v", err)
	}

	a.onOperatorChange(isp.OperatorChange{OldKey: "alpha", OldName: "Alpha", NewKey: "unknown", NewName: "Неизвестно"})
	if n := len(*events); n != 0 {
		t.Fatalf("unknown transition emitted events: %v", eventNames(events))
	}
	if *calls != 0 {
		t.Fatalf("unknown transition must not start auto-select, got %d calls", *calls)
	}
	cur, _ := database.GetCurrentOperator()
	if cur == nil || cur.OperatorKey != "alpha" {
		t.Fatalf("unknown must not touch DB, got %+v", cur)
	}

	a.onOperatorChange(isp.OperatorChange{OldKey: "unknown", OldName: "Неизвестно", NewKey: "alpha", NewName: "Alpha"})
	if n := len(*events); n != 0 {
		t.Fatalf("return to the same operator emitted events: %v", eventNames(events))
	}
	if *calls != 0 {
		t.Fatalf("return to the same operator must not start auto-select, got %d calls", *calls)
	}
	if got := a.lastRealOp.get(); got != "alpha" {
		t.Fatalf("lastRealOp = %q, want alpha", got)
	}
}

// После beta-смены флаппи-цикл beta→unknown→beta тоже молчит.
func TestOnOperatorChange_FlappingUnknownAfterChange_Quiet(t *testing.T) {
	a, events, calls := newISPTestApp(t)
	if err := database.SetCurrentOperator("alpha", "Alpha", ""); err != nil {
		t.Fatalf("seed current: %v", err)
	}

	a.onOperatorChange(isp.OperatorChange{OldKey: "alpha", OldName: "Alpha", NewKey: "beta", NewName: "Beta"})
	if len(*events) == 0 || *calls != 1 {
		t.Fatalf("confirmed real change must emit and start auto-select, got events %v, calls %d", eventNames(events), *calls)
	}

	*events = nil
	*calls = 0
	a.onOperatorChange(isp.OperatorChange{OldKey: "beta", OldName: "Beta", NewKey: "unknown", NewName: "Неизвестно"})
	a.onOperatorChange(isp.OperatorChange{OldKey: "unknown", OldName: "Неизвестно", NewKey: "beta", NewName: "Beta"})
	if n := len(*events); n != 0 {
		t.Fatalf("beta→unknown→beta emitted events: %v", eventNames(events))
	}
	if *calls != 0 {
		t.Fatalf("beta→unknown→beta must not start auto-select, got %d calls", *calls)
	}
}

// unknown→real на чистой системе (первый реальный) — полноценное событие
// operator:changed и запуск автоподбора.
func TestOnOperatorChange_FirstRealAfterUnknown_Emits(t *testing.T) {
	a, events, calls := newISPTestApp(t)
	if err := database.SetCurrentOperator("unknown", "Неизвестно", ""); err != nil {
		t.Fatalf("seed current: %v", err)
	}

	a.onOperatorChange(isp.OperatorChange{OldKey: "unknown", OldName: "Неизвестно", NewKey: "beta", NewName: "Beta"})

	names := eventNames(events)
	sawChanged, sawNeeded := false, false
	for _, n := range names {
		if n == "operator:changed" {
			sawChanged = true
		}
		if n == "operator:auto_select_needed" {
			sawNeeded = true
		}
	}
	if !sawChanged {
		t.Fatalf("first real detection must emit operator:changed, got %v", names)
	}
	if !sawNeeded {
		t.Fatalf("operator without saved strategy must emit auto_select_needed, got %v", names)
	}
	if *calls != 1 {
		t.Fatalf("first real detection must start auto-select once, got %d", *calls)
	}
	if got := a.lastRealOp.get(); got != "beta" {
		t.Fatalf("lastRealOp = %q, want beta", got)
	}
}
