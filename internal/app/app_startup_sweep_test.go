package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"zpui/internal/config"
	"zpui/internal/database"
	"zpui/internal/logger"
)

// TestSweepGlobPatterns — механика sweepGlob: удаляется только совпавшее с
// шаблонами, чужие файлы и несовпавшие имена остаются на месте.
func TestSweepGlobPatterns(t *testing.T) {
	t.Setenv("ZPUI_TEST_NO_SYSTEM", "1")
	dir := t.TempDir()

	files := map[string]bool{
		"zpui-extension-1.2.3.crx":     true,
		"zpui-start-123-1.cmd":         true,
		"zpui_comp_ver.txt":            true,
		"zpui-comp-selfupdate-9.9.zip": true,
		"zpui-boot.log":                true,
		"unrelated.txt":                false,
		"zpui-note.txt":                false,
		"ZPUI-Setup-1.0.0.exe":         false,
	}
	for name := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatalf("seed %s: %v", name, err)
		}
	}

	freed, removed, skipped := sweepGlob(dir, sweepTempPatterns)
	if removed != 5 || skipped != 0 || freed <= 0 {
		t.Fatalf("freed=%d removed=%d skipped=%d, want 5 removals", freed, removed, skipped)
	}
	for name, wantGone := range files {
		_, err := os.Stat(filepath.Join(dir, name))
		gone := os.IsNotExist(err)
		if gone != wantGone {
			t.Fatalf("%s: gone=%v, want %v", name, gone, wantGone)
		}
	}

	if _, r, s := sweepGlob(filepath.Join(dir, "missing-subdir"), sweepTempPatterns); r != 0 || s != 0 {
		t.Fatalf("missing dir: removed=%d skipped=%d, want zeros", r, s)
	}
}

// TestSweepGlobBusyFile — занятый файл учитывается как skipped, не валит sweep.
func TestSweepGlobBusyFile(t *testing.T) {
	t.Setenv("ZPUI_TEST_NO_SYSTEM", "1")
	dir := t.TempDir()
	p := filepath.Join(dir, "zpui-boot.log")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	freed, removed, skipped := sweepGlob(dir, []string{"zpui-boot.log"})
	if freed != 0 || removed != 0 || skipped != 1 {
		t.Fatalf("freed=%d removed=%d skipped=%d, want one skip", freed, removed, skipped)
	}
}

// TestVersionSweepFlow — prev_version-детект и полный прогон runVersionSweep:
// первая версия (пустой флаг) -> зачистка выполняется; повторный запуск той же
// версии -> заглушка; смена версии -> зачистка снова.
func TestVersionSweepFlow(t *testing.T) {
	t.Setenv("ZPUI_TEST_NO_SYSTEM", "1")

	dataDir := t.TempDir()
	logDir, err := os.MkdirTemp("", "zpui-test-logdb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(logDir) })

	if err := database.Init(filepath.Join(dataDir, "sweep-test.db")); err != nil {
		t.Fatalf("db init: %v", err)
	}
	cfg := config.Load(filepath.Join(dataDir, "config.json"), filepath.Join(dataDir, "zapret"))
	logMgr, err := logger.New(filepath.Join(dataDir, "logs"), logDir)
	if err != nil {
		t.Fatal(err)
	}
	defer logMgr.Close()

	a := &App{cfg: cfg, log: logMgr, version: "9.9.9"}

	// Мусор в каталоге данных: config.json.tmp после краша сохранения.
	tmp := filepath.Join(dataDir, "config.json.tmp")
	if err := os.WriteFile(tmp, []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}

	if !a.versionChanged() {
		t.Fatal("first run (no prev_version flag) must count as version change")
	}

	a.runVersionSweep()

	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("config.json.tmp must be removed by sweep")
	}
	if prev, _ := database.GetFlag(prevVersionFlag); prev != "9.9.9" {
		t.Fatalf("prev_version=%q, want 9.9.9", prev)
	}

	// Тот же запуск (файл не пересоздавался) — зачистка не выполняется.
	if a.versionChanged() {
		t.Fatal("same version must not re-trigger sweep")
	}

	// Смена версии — триггер снова; конфликтующих файлов нет, прогон безопасен.
	a.version = "10.0.0"
	if !a.versionChanged() {
		t.Fatal("new version must re-trigger sweep")
	}
	a.runVersionSweep()
	if prev, _ := database.GetFlag(prevVersionFlag); prev != "10.0.0" {
		t.Fatalf("prev_version=%q, want 10.0.0", prev)
	}
}

// TestCleanOldActionLogs — лимит журнала действий: свежие записи остаются,
// старше maxAge удаляются.
func TestCleanOldActionLogs(t *testing.T) {
	t.Setenv("ZPUI_TEST_NO_SYSTEM", "1")
	if err := database.InsertActionLog(&database.ActionLog{Category: "t", Action: "old", Timestamp: time.Now().Add(-30 * 24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := database.InsertActionLog(&database.ActionLog{Category: "t", Action: "fresh"}); err != nil {
		t.Fatal(err)
	}
	if _, err := database.CleanOldActionLogs(14 * 24 * time.Hour); err != nil {
		t.Fatal(err)
	}
	logs, err := database.GetActionLogs("t", 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range logs {
		if l.Action == "old" {
			t.Fatal("old action log must be deleted")
		}
	}
}
