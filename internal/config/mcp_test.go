package config_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"zpui/internal/config"
)

var hex32Re = regexp.MustCompile(`^[0-9a-f]{32}$`)

// TestMcpComponentKeyGenerated — component_key генерируется при первом
// чтении (32 hex), отличается от агентского и стабилен между загрузками.
func TestMcpComponentKeyGenerated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	cfg := config.Load(path, "zapret")

	mc := cfg.GetMcpConfig()
	if !hex32Re.MatchString(mc.ComponentKey) {
		t.Fatalf("component key: want 32 hex, got %q", mc.ComponentKey)
	}
	if mc.ComponentKey == mc.Key {
		t.Fatalf("component key must differ from agent key")
	}

	if got := config.Load(path, "zapret").GetMcpComponentKey(); got != mc.ComponentKey {
		t.Fatalf("component key must be stable across reloads: %q vs %q", got, mc.ComponentKey)
	}
}

// TestMcpComponentKeyIndependentOfRotation — ротация агентского ключа
// (кнопка в модалке MCP) не должна трогать ключ компонентов.
func TestMcpComponentKeyIndependentOfRotation(t *testing.T) {
	cfg := config.Load(filepath.Join(t.TempDir(), "c.json"), "zapret")
	mc := cfg.GetMcpConfig()

	if newKey := cfg.RegenerateMcpKey(); newKey == mc.Key {
		t.Fatalf("agent key must change on rotation")
	}
	if got := cfg.GetMcpComponentKey(); got != mc.ComponentKey {
		t.Fatalf("component key must survive agent key rotation: %q vs %q", got, mc.ComponentKey)
	}
}

// TestMcpEnabledMigration — MCP работает ВСЕГДА (владелец 06.12 вечером:
// «MCP должен быть всегда включённым»): легаси enabled и disabled=true
// вычищаются из конфига, сервер включён при любом входе.
func TestMcpEnabledMigration(t *testing.T) {
	dir := t.TempDir()

	// легаси enabled=false + застрявший disabled: всё вычищается, сервер включён
	pathOff := filepath.Join(dir, "off.json")
	if err := os.WriteFile(pathOff, []byte(`{"mcp":{"enabled":false,"disabled":true,"port":8930,"key":"aa"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Load(pathOff, "zapret")
	if !cfg.GetMcpEnabled() {
		t.Fatalf("MCP must be always enabled")
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(pathOff)
	if err != nil {
		t.Fatal(err)
	}
	var probe struct {
		Mcp struct {
			Enabled  *bool `json:"enabled"`
			Disabled bool  `json:"disabled"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(b, &probe); err != nil {
		t.Fatal(err)
	}
	if probe.Mcp.Enabled != nil {
		t.Fatalf("legacy enabled field must be gone: %s", b)
	}
	if probe.Mcp.Disabled {
		t.Fatalf("disabled field must be cleared (omitempty): %s", b)
	}

	// enabled=true — работал, работает.
	if !config.Load(filepath.Join(dir, "on.json"), "zapret").GetMcpEnabled() {
		pathOn := filepath.Join(dir, "on.json")
		if err := os.WriteFile(pathOn, []byte(`{"mcp":{"enabled":true,"port":8930}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if !config.Load(pathOn, "zapret").GetMcpEnabled() {
			t.Fatalf("legacy enabled=true must stay enabled")
		}
	}

	// absent — новый дефолт «работает».
	if !config.Load(filepath.Join(dir, "absent.json"), "zapret").GetMcpEnabled() {
		t.Fatalf("absent enabled must default to enabled")
	}
}

// TestMcpEnabledRoundtrip — SetMcpEnabled больше не выключает: сервер всегда
// включён, выключения не существует.
func TestMcpEnabledRoundtrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	cfg := config.Load(path, "zapret")

	if err := cfg.SetMcpEnabled(false); err != nil {
		t.Fatal(err)
	}
	if !cfg.GetMcpEnabled() {
		t.Fatalf("MCP must be always enabled (no off exists)")
	}
	if cfg2 := config.Load(path, "zapret"); !cfg2.GetMcpEnabled() {
		t.Fatalf("enabled state lost on reload")
	}
}
