package app

import (
	"testing"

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
