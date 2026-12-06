package app

import (
	"os"
	"path/filepath"
	"testing"

	"zpui/internal/config"
	"zpui/internal/logger"
	"zpui/internal/zapret"
)

// Контракт 32-бит гейта для UI: панель версий запрета отдаёт blocked_version /
// blocked_reason / arch32, latest остаётся совместимой 1.x.
func TestZapretVersionsPanelBlockedContract(t *testing.T) {
	a, _ := newTestApp(t)

	a.setZapretUpdateAvailable("1.10.4", "1.10.4", "server", "2.0.0", zapret.BlockedReason32)
	panel := a.CheckZapretVersionsPanel()

	if panel["blocked_version"] != "2.0.0" {
		t.Errorf("blocked_version = %v, want 2.0.0", panel["blocked_version"])
	}
	if panel["blocked_reason"] != zapret.BlockedReason32 {
		t.Errorf("blocked_reason = %v, want %q", panel["blocked_reason"], zapret.BlockedReason32)
	}
	if panel["latest"] != "1.10.4" {
		t.Errorf("latest = %v, want compatible 1.10.4", panel["latest"])
	}
	if panel["avail"] != false {
		t.Errorf("avail = %v, want false (1.10.4 == installed)", panel["avail"])
	}
	if _, ok := panel["arch32"]; !ok {
		t.Error("arch32 field missing")
	}

	// Сброс blocked-полей при установке совместимой версии.
	a.setZapretUpdateAvailable("1.10.4", "1.10.4", "server", "", "")
	panel = a.CheckZapretVersionsPanel()
	if panel["blocked_version"] != "" || panel["blocked_reason"] != "" {
		t.Errorf("blocked fields not cleared: %v / %v", panel["blocked_version"], panel["blocked_reason"])
	}
}

// 32-бит рекомендация winws2-семейства не должна предлагаться — гейт
// sync-канала повторяет фильтр основной проверки.
func TestVersionIsZapret2GateHelpers(t *testing.T) {
	if !zapret.VersionIsZapret2("2.0.0") || zapret.VersionIsZapret2("1.10.4") {
		t.Fatal("VersionIsZapret2 semantics broken")
	}
}

// 32-бит гард в КОМПОНЕНТНОМ статусе панели Обновлений: ряд запрета
// блокирует 2.0.0+ на 386 с человекочитаемым blocked_reason, арх-флаг —
// в каждом ответе. componentsSnapshot требует живой zapret-менеджер.
func TestComponentStatusArch32Contract(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Load(filepath.Join(dir, "c.json"), filepath.Join(dir, "zapret"))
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

	a.setZapretUpdateAvailable("1.10.4", "1.10.4", "server", "2.0.0", zapret.BlockedReason32)
	st := a.GetComponentUpdateStatus("zapret")
	if st["status"] != "ok" {
		t.Fatalf("status not ok: %v", st)
	}
	if st["blocked_version"] != "2.0.0" {
		t.Errorf("blocked_version = %v, want 2.0.0", st["blocked_version"])
	}
	if st["blocked_reason"] != zapret.BlockedReason32 {
		t.Errorf("blocked_reason = %v, want %q", st["blocked_reason"], zapret.BlockedReason32)
	}
	if _, ok := st["arch32"]; !ok {
		t.Error("arch32 field missing in component status")
	}
	if st["update_needed"] != false || st["latest"] != "1.10.4" {
		t.Errorf("update_needed/latest = %v/%v, want false/1.10.4 (совместимая)", st["update_needed"], st["latest"])
	}

	// Обычный компонент: blocked_* пустые, арх-флаг присутствует.
	st = a.GetComponentUpdateStatus("tgproxy")
	if st["blocked_version"] != "" || st["blocked_reason"] != "" {
		t.Errorf("non-zapret blocked fields must be empty: %v/%v", st["blocked_version"], st["blocked_reason"])
	}
	if _, ok := st["arch32"]; !ok {
		t.Error("arch32 field missing for regular component")
	}
	if st["source"] == nil || st["version"] == nil {
		t.Error("source/version contract fields missing")
	}
}
