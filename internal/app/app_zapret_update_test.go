package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zpui/internal/zapret"
)

// A4: ok:true только если установленная версия не старее цели; иначе итог
// честный (ok:false) с фактической и ожидаемой версиями.
func TestZapretInstallOutcomeHonest(t *testing.T) {
	a := newTickTestApp(t)
	t.Cleanup(func() { a.clearZapretUpdateFailed("2.0.0") })

	if ok, msg := a.recordZapretInstallOutcome("2.0.0", "2.0.0"); !ok {
		t.Fatalf("same version must be ok, got %q", msg)
	}
	if ok, _ := a.recordZapretInstallOutcome("2.0.0", "2.0.1"); !ok {
		t.Fatal("newer actual version must be ok")
	}

	a.setZapretUpdateAvailable("1.10.4", "2.0.0", "server", "", "")
	ok, msg := a.recordZapretInstallOutcome("2.0.0", "1.10.4")
	if ok {
		t.Fatal("older actual version must not be reported as ok")
	}
	if !strings.Contains(msg, "1.10.4") || !strings.Contains(msg, "2.0.0") {
		t.Fatalf("message must name actual and expected versions: %q", msg)
	}
	if a.HasZapretUpdateAvailable() {
		t.Fatal("update offer must be cleared after a failed pin")
	}
}

// A5: не закрепившаяся версия не предлагается и не скачивается до конца
// сеанса; другая версия проходит.
func TestZapretDownloadSuppressedForSession(t *testing.T) {
	a := newTickTestApp(t)
	t.Cleanup(func() { a.clearZapretUpdateFailed("2.0.0") })

	a.markZapretUpdateFailed("2.0.0")

	proceed, resp := a.zapretDownloadVerdict(&zapret.UpdateInfo{LatestVersion: "2.0.0", UpdateNeeded: true})
	if proceed {
		t.Fatal("suppressed version must not be downloadable")
	}
	if resp["status"] != "no_update" {
		t.Fatalf("response = %v, want no_update", resp)
	}

	// Повторный запрос в том же сеансе — тот же отказ.
	if proceed, _ := a.zapretDownloadVerdict(&zapret.UpdateInfo{LatestVersion: "2.0.0", UpdateNeeded: true}); proceed {
		t.Fatal("suppression must last for the session")
	}

	if proceed, _ := a.zapretDownloadVerdict(&zapret.UpdateInfo{LatestVersion: "2.0.1", UpdateNeeded: true}); !proceed {
		t.Fatal("another version must still be downloadable")
	}
}

// A7: после установки архива с заглушечным ipset-all.txt реальный список
// остаётся, и migrateIpsetMode не меняет режим фильтра.
func TestMigrateIpsetModeKeepsRealList(t *testing.T) {
	a := newTickTestApp(t)
	if err := os.MkdirAll(a.cfg.ListsDir(), 0755); err != nil {
		t.Fatal(err)
	}
	ipsetPath := filepath.Join(a.cfg.ListsDir(), "ipset-all.txt")
	if err := os.WriteFile(ipsetPath, []byte("1.2.3.4/32\n5.6.7.8/32\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := a.cfg.SetIpsetMode(zapret.IpsetModeLoaded); err != nil {
		t.Fatal(err)
	}

	a.migrateIpsetMode()

	if got := a.cfg.GetIpsetMode(); got != zapret.IpsetModeLoaded {
		t.Fatalf("ipset mode = %q, want loaded (real list must not be migrated)", got)
	}
}
