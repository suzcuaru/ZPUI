package app

// Seed-источник (app_lists_seed.go): файлы рядом с exe во главе фолбэк-цепочки.
// Сеть в тестах не трогается: mode = "server" оставляет цепочку зеркал пустой,
// поэтому без seed fetchListFile возвращает ошибку сразу (до зеркал не доходит).

import (
	"os"
	"path/filepath"
	"testing"

	"zpui/internal/config"
	"zpui/internal/database"
	"zpui/internal/dnsproxy"
	"zpui/internal/logger"
	"zpui/internal/xboxdns"
	"zpui/internal/zapret"
)

func newSeedTestApp(t *testing.T) (*App, *config.Config, string) {
	t.Helper()
	t.Setenv("ZPUI_TEST_NO_SYSTEM", "1")

	seedDir := t.TempDir()
	seedDirOverride = seedDir
	t.Cleanup(func() { seedDirOverride = "" })

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "c.json")
	// Пустой файл: Load обязан пройти полную ветку (ensureDnsFiles фиксирует
	// путь dns-system.json) — иначе SetSystemProviders тихо no-op.
	if err := os.WriteFile(cfgPath, []byte("{}"), 0o644); err != nil {
		t.Fatalf("stub config: %v", err)
	}
	cfg := config.Load(cfgPath, filepath.Join(dir, "zapret"))
	if err := cfg.SetUpdatesSource("server"); err != nil {
		t.Fatalf("set updates source: %v", err)
	}
	// Пустой набор провайдеров: disableDnsOrphans не должен найти сирот
	// (иначе пойдёт ветка переприменения источников DNS).
	c := cfg.GetXboxDnsConfig()
	c.Providers = map[string]bool{}
	c.Enabled = false
	if err := cfg.SetXboxDnsConfig(c); err != nil {
		t.Fatalf("reset providers: %v", err)
	}

	logDir, err := os.MkdirTemp("", "zpui-seed-logdb")
	if err != nil {
		t.Fatalf("logdb dir: %v", err)
	}
	logMgr, err := logger.New(dir, logDir)
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	t.Cleanup(func() { logMgr.Close() })

	a := &App{
		cfg:      cfg,
		log:      logMgr,
		dnsProxy: dnsproxy.New(logMgr),
		xboxDns:  xboxdns.NewManager(logMgr),
	}
	return a, cfg, seedDir
}

func writeSeedFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write seed %s: %v", name, err)
	}
}

func resetSeedFlags(t *testing.T) {
	t.Helper()
	for _, k := range []string{"dns_system_version", "autoselect_cfg_version", "serverlists_fallback_source", "serverlists_fallback_at"} {
		_ = database.SetFlag(k, "")
	}
}

func fallbackSourceFlag() string {
	v, _ := database.GetFlag("serverlists_fallback_source")
	return v
}

// Контракт источника: нет файла / битый JSON / блок без версии — пропуск,
// валидный блок — данные с src="seed".
func TestSeedListFileSource(t *testing.T) {
	_, _, seedDir := newSeedTestApp(t)

	if _, _, err := fetchSeedListFile(listsFileDNS); err == nil {
		t.Fatal("missing seed file must be skipped")
	}

	writeSeedFile(t, seedDir, listsFileDNS, "{not json")
	if _, _, err := fetchSeedListFile(listsFileDNS); err == nil {
		t.Fatal("broken seed JSON must be skipped")
	}

	writeSeedFile(t, seedDir, listsFileDNS, `{"items":[]}`)
	if _, _, err := fetchSeedListFile(listsFileDNS); err == nil {
		t.Fatal("seed block without version must be skipped")
	}

	writeSeedFile(t, seedDir, listsFileDNS, `{"version":301,"items":[]}`)
	b, src, err := fetchSeedListFile(listsFileDNS)
	if err != nil || src != "seed" || len(b) == 0 {
		t.Fatalf("valid seed: src=%q err=%v", src, err)
	}
}

// Seed во главе цепочки при любом updates_source: хит по seed не зависит от
// режима; без seed файла в режиме "server" цепочка зеркал пуста — ошибка
// сразу (сеть не трогается).
func TestSeedPriorityInChain(t *testing.T) {
	a, cfg, seedDir := newSeedTestApp(t)

	writeSeedFile(t, seedDir, listsFileDNS, `{"version":301,"items":[]}`)
	b, src, err := a.fetchListFile(listsFileDNS)
	if err != nil || src != "seed" || len(b) == 0 {
		t.Fatalf("seed must be first in chain: src=%q err=%v", src, err)
	}

	// Явный режим зеркала: seed по-прежнему первый — hit без сетевых обращений.
	if err := cfg.SetUpdatesSource("yandex"); err != nil {
		t.Fatalf("set updates source: %v", err)
	}
	if _, src, err := a.fetchListFile(listsFileDNS); err != nil || src != "seed" {
		t.Fatalf("seed must serve in yandex mode too: src=%q err=%v", src, err)
	}

	if err := cfg.SetUpdatesSource("server"); err != nil {
		t.Fatalf("set updates source: %v", err)
	}
	if _, _, err := a.fetchListFile(listsFileAuto); err == nil {
		t.Fatal("missing seed with empty mirror chain must error")
	}
}

// Полный проход фолбэка: DNS и autoselect применяются из seed, версии и
// источник фиксируются; отсутствующий seed-файл исключений не роняет проход.
func TestSeedApplyViaFallback(t *testing.T) {
	a, _, seedDir := newSeedTestApp(t)
	resetSeedFlags(t)

	writeSeedFile(t, seedDir, listsFileDNS, `{"version":301,"items":[
		{"id":"seed-dns","name":"Seed DNS","ipv4":["192.0.2.10"],"doh":"https://seed.example/dns-query"},
		{"id":"seed-blocked","name":"Seed Blocked","ipv4":["192.0.2.11"],"blocked":true,"reason":"test"}]}`)
	writeSeedFile(t, seedDir, listsFileAuto, `{"version":201,"data":{"grade_s":95,"key_filter_pct":40}}`)

	if src := a.refreshListsFromFallback(); src != "seed" {
		t.Fatalf("fallback source = %q, want seed", src)
	}
	if v := dnsSystemLocalVersion(); v != 301 {
		t.Fatalf("dns version = %d, want 301", v)
	}
	if v := autoselectLocalVersion(); v != 201 {
		t.Fatalf("autoselect version = %d, want 201", v)
	}
	if fallbackSourceFlag() != "seed" {
		t.Fatalf("fallback source flag = %q", fallbackSourceFlag())
	}

	providers := config.Providers()
	if len(providers) != 2 {
		t.Fatalf("system providers = %d, want 2", len(providers))
	}
	found := false
	for _, p := range providers {
		if p.ID == "seed-dns" && len(p.IPv4) == 1 && p.IPv4[0] == "192.0.2.10" {
			found = true
		}
	}
	if !found {
		t.Fatalf("seed-dns provider missing: %+v", providers)
	}

	sel := zapret.AutoSel()
	if !zapret.AutoSelIsCustom() || sel.GradeS != 95 || sel.KeyFilterPct != 40 {
		t.Fatalf("autoselect cfg not applied from seed: custom=%v grade_s=%v key_filter_pct=%v",
			zapret.AutoSelIsCustom(), sel.GradeS, sel.KeyFilterPct)
	}
}

// Версия-гард как у зеркал: seed старее локальной версии — не применяется.
func TestSeedRollbackGuard(t *testing.T) {
	a, _, seedDir := newSeedTestApp(t)
	resetSeedFlags(t)

	_ = database.SetFlag("dns_system_version", "305")
	_ = database.SetFlag("autoselect_cfg_version", "205")
	beforeProviders := config.Providers()

	writeSeedFile(t, seedDir, listsFileDNS, `{"version":301,"items":[{"id":"seed-dns","name":"Seed","ipv4":["192.0.2.10"]}]}`)
	writeSeedFile(t, seedDir, listsFileAuto, `{"version":201,"data":{"grade_s":95}}`)

	if src := a.refreshListsFromFallback(); src != "" {
		t.Fatalf("stale seed must be skipped, fallback source = %q", src)
	}
	if v := dnsSystemLocalVersion(); v != 305 {
		t.Fatalf("dns version moved back: %d, want 305", v)
	}
	if v := autoselectLocalVersion(); v != 205 {
		t.Fatalf("autoselect version moved back: %d, want 205", v)
	}
	if fallbackSourceFlag() != "" {
		t.Fatalf("fallback source flag must stay empty, got %q", fallbackSourceFlag())
	}
	if len(config.Providers()) != len(beforeProviders) {
		t.Fatalf("stale seed replaced system providers: %d -> %d", len(beforeProviders), len(config.Providers()))
	}
}
