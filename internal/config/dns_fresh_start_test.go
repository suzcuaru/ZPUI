package config

// Регресс A4 «Конвейера веток»: свежая установка (config.json ещё нет) —
// Load обязан зафиксировать путь dns-system.json (ensureDnsFiles), иначе
// первое применение SetSystemProviders (seed поставки dns-providers.json /
// sync.pull) тихо no-op и список провайдеров не доезжает до первого старта.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestFreshLoadSetsDnsSystemPath(t *testing.T) {
	dir := t.TempDir()
	dnsSystemPathSet = "" // порядок тестов не должен маскировать регресс

	Load(filepath.Join(dir, "config.json"), filepath.Join(dir, "zapret"))
	if dnsSystemPathSet != filepath.Join(dir, "dns-system.json") {
		t.Fatalf("fresh Load must fix dns-system.json path, got %q", dnsSystemPathSet)
	}
	// Load уже создал файл из вкомпилированного сида.
	if seed, err := os.ReadFile(dnsSystemPathSet); err != nil || len(seed) == 0 {
		t.Fatalf("dns-system.json must exist after fresh Load: %v", err)
	}

	entries := []DnsProvider{{ID: "regress", Name: "Regress DNS", IPv4: []string{"192.0.2.77"}}}
	if err := SetSystemProviders(entries); err != nil {
		t.Fatalf("SetSystemProviders: %v", err)
	}
	raw, err := os.ReadFile(dnsSystemPathSet)
	if err != nil {
		t.Fatalf("read dns-system.json: %v", err)
	}
	var got []DnsProvider
	if json.Unmarshal(raw, &got) != nil || len(got) != 1 ||
		got[0].ID != "regress" || len(got[0].IPv4) != 1 || got[0].IPv4[0] != "192.0.2.77" {
		t.Fatalf("dns-system.json after SetSystemProviders: %s", raw)
	}

	// Битый config.json — та же семантика первого старта.
	dir2 := t.TempDir()
	dnsSystemPathSet = ""
	broken := filepath.Join(dir2, "config.json")
	if err := os.WriteFile(broken, []byte("{broken"), 0o644); err != nil {
		t.Fatalf("write broken config: %v", err)
	}
	Load(broken, filepath.Join(dir2, "zapret"))
	if dnsSystemPathSet != filepath.Join(dir2, "dns-system.json") {
		t.Fatalf("broken-config Load must fix dns-system.json path, got %q", dnsSystemPathSet)
	}
}
