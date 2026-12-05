package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zpui/internal/config"
)

func intPtr(v int) *int { return &v }

func contains(s, sub string) bool { return strings.Contains(s, sub) }

// Дефолт запасного порта: ключа в config.json не было → 80, материализуется
// в файл при первом Get (как secret).
func TestTgProxyFallbackPortDefault(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.json")
	cfg := config.Load(path, "zapret")

	got := cfg.GetTgProxyConfig()
	if got.FallbackPort == nil || *got.FallbackPort != 80 {
		t.Fatalf("default fallback_port = %v, want 80", got.FallbackPort)
	}

	// Ключ появился в config.json (отличили «ключа не было» от «0»).
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := `"fallback_port": 80`; !contains(string(raw), want) {
		t.Fatalf("config.json missing %s:\n%s", want, raw)
	}

	// Повторное чтение стабильно.
	if again := cfg.GetTgProxyConfig(); again.FallbackPort == nil || *again.FallbackPort != 80 {
		t.Fatalf("second read fallback_port = %v, want 80", again.FallbackPort)
	}
}

// Явный 0 (выключено пользователем) переживает Get и перезагрузку конфига —
// не подменяется дефолтом 80.
func TestTgProxyFallbackPortExplicitZero(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.json")
	cfg := config.Load(path, "zapret")

	pc := cfg.GetTgProxyConfig()
	pc.FallbackPort = intPtr(0)
	if err := cfg.SetTgProxyConfig(pc); err != nil {
		t.Fatalf("SetTgProxyConfig: %v", err)
	}
	if got := cfg.GetTgProxyConfig(); got.FallbackPort == nil || *got.FallbackPort != 0 {
		t.Fatalf("explicit 0 lost on Get: %v", got.FallbackPort)
	}
	if got := config.Load(path, "zapret").GetTgProxyConfig(); got.FallbackPort == nil || *got.FallbackPort != 0 {
		t.Fatalf("explicit 0 lost on reload: %v", got.FallbackPort)
	}
}

// Round-trip значения и нормализация мусора: nil/отрицательный/слишком
// большой → дефолт 80; валидное значение сохраняется.
func TestTgProxyFallbackPortNormalize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.json")
	cfg := config.Load(path, "zapret")

	base := cfg.GetTgProxyConfig()
	cases := []struct {
		in   *int
		want int
	}{
		{nil, 80},
		{intPtr(-5), 80},
		{intPtr(70000), 80},
		{intPtr(8080), 8080},
		{intPtr(0), 0},
	}
	for _, c := range cases {
		pc := base
		pc.FallbackPort = c.in
		if err := cfg.SetTgProxyConfig(pc); err != nil {
			t.Fatalf("SetTgProxyConfig(%v): %v", c.in, err)
		}
		got := cfg.GetTgProxyConfig()
		if got.FallbackPort == nil || *got.FallbackPort != c.want {
			t.Fatalf("fallback_port %v → %v, want %d", c.in, got.FallbackPort, c.want)
		}
	}
}

// Автоочистка кешей: дефолт false, значение переживает Update + Load.
func TestCacheAutocleanDefaultAndPersist(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.json")
	cfg := config.Load(path, "zapret")

	if cfg.GetCacheAutoclean() {
		t.Fatal("default cache_autoclean = true, want false")
	}
	if err := cfg.Update(func(c *config.Config) { c.CacheAutoclean = true }); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if !cfg.GetCacheAutoclean() {
		t.Fatal("cache_autoclean = false after Update(true)")
	}
	if got := config.Load(path, "zapret"); !got.GetCacheAutoclean() {
		t.Fatal("cache_autoclean lost after reload")
	}
}
