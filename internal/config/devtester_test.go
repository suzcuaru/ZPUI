package config_test

import (
	"path/filepath"
	"testing"

	"zpui/internal/config"
)

// dev_tester: дефолт false; ручная правка config.json переживает перезагрузку.
func TestDevTesterDefaultAndReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.json")

	cfg := config.Load(path, "zapret")
	if cfg.GetDevTester() {
		t.Fatalf("fresh config dev_tester = true, want false")
	}

	if err := cfg.Update(func(c *config.Config) { c.DevTester = true }); err != nil {
		t.Fatalf("Update: %v", err)
	}
	cfg2 := config.Load(path, "zapret")
	if !cfg2.GetDevTester() {
		t.Fatalf("after reload dev_tester = false, want true (persisted in config.json)")
	}
}
