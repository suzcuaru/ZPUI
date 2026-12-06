package config_test

import (
	"path/filepath"
	"testing"

	"zpui/internal/config"
)

// Тумблер «Авто-установка обновлений»: дефолт false, Set через общий
// конфиг-путь переживает перезагрузку файла.
func TestAutoInstallUpdates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := config.Load(path, "zapret")

	if cfg.GetAutoInstallUpdates() {
		t.Error("auto_install_updates default must be false")
	}
	if err := cfg.SetAutoInstallUpdates(true); err != nil {
		t.Fatal(err)
	}
	reloaded := config.Load(path, "zapret")
	if !reloaded.GetAutoInstallUpdates() {
		t.Error("auto_install_updates=true not persisted")
	}
}

// Чекбокс «git-фолбэк»: дефолт включён (nil-поле), выключение persists.
func TestComponentGitFallback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := config.Load(path, "zapret")

	if !cfg.GetComponentGitFallback() {
		t.Error("git fallback default must be enabled")
	}
	if err := cfg.SetComponentGitFallback(false); err != nil {
		t.Fatal(err)
	}
	reloaded := config.Load(path, "zapret")
	if reloaded.GetComponentGitFallback() {
		t.Error("git fallback=false not persisted")
	}
}
