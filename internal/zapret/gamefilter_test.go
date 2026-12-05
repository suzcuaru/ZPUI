package zapret

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zpui/internal/config"
)

// TestApplyModeRoute — таблица маршрутов применения смены режима (ipset,
// игровой фильтр): выключенный движок не трогается, служба переустанавливается,
// без службы — рестарт ребёнка.
func TestApplyModeRoute(t *testing.T) {
	cases := []struct {
		name             string
		serviceInstalled bool
		wasRunning       bool
		want             string
	}{
		{"службы нет, работал — рестарт ребёнка", false, true, modeRouteChild},
		{"службы нет, не работал — не трогаем", false, false, modeRouteNone},
		{"служба установлена, работал — переустановка", true, true, modeRouteService},
		{"служба установлена, не работал — переустановка аргументов", true, false, modeRouteService},
	}
	for _, c := range cases {
		if got := applyModeRoute(c.serviceInstalled, c.wasRunning); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// gfTestStrategy — пресет с макросами игрового фильтра и ipset (как реальные
// пресеты дистрибутива Flowseal).
func gfTestStrategy(t *testing.T, cfg *config.Config, name string) string {
	t.Helper()
	path := cfg.StrategyPath(name)
	writeStrategyFile(t, path,
		"@echo off\n"+
			"start \"zapret\" /min \"%~dp0bin\\winws.exe\" --filter-tcp=%GameFilterTCP% --filter-udp=%GameFilterUDP% ^\n"+
			"--ipset=\"%LISTS%ipset-all.txt\"\n")
	return path
}

// TestSetGameFilter_ParseStrategyArgs — смена игрового режима/портов доходит
// до аргументов движка: поля Manager обновляются SetGameFilter, макросы
// %GameFilterTCP/UDP% подставляются parseStrategyArgs.
func TestSetGameFilter_ParseStrategyArgs(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	name := "general (GF).bat"
	gfTestStrategy(t, cfg, name)
	if err := cfg.SetCurrentStrategy(name); err != nil {
		t.Fatal(err)
	}

	// all: дефолтные порты 1024-65535 в обоих протоколах.
	if err := m.SetGameFilter("all"); err != nil {
		t.Fatalf("SetGameFilter(all): %v", err)
	}
	args, err := parseStrategyArgs(cfg.StrategyPath(name), cfg.BinDir(), cfg.ListsDir(), m.gameFilterTCP, m.gameFilterUDP, cfg.GetIpsetMode())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(args, "--filter-tcp 1024-65535") || !strings.Contains(args, "--filter-udp 1024-65535") {
		t.Errorf("default ports missing: %q", args)
	}

	// Пользовательские порты: SetGameFilter перечитывает config и подставляет их.
	if err := cfg.SetGameFilterPorts("1024-2000", "5000-6000"); err != nil {
		t.Fatalf("SetGameFilterPorts: %v", err)
	}
	if err := m.SetGameFilter("all"); err != nil {
		t.Fatalf("SetGameFilter(all) after ports: %v", err)
	}
	args, err = parseStrategyArgs(cfg.StrategyPath(name), cfg.BinDir(), cfg.ListsDir(), m.gameFilterTCP, m.gameFilterUDP, cfg.GetIpsetMode())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(args, "--filter-tcp 1024-2000") || !strings.Contains(args, "--filter-udp 5000-6000") {
		t.Errorf("custom ports missing: %q", args)
	}

	// tcp-only: UDP-диапазон схлопывается в служебный 12.
	if err := m.SetGameFilter("tcp"); err != nil {
		t.Fatalf("SetGameFilter(tcp): %v", err)
	}
	args, err = parseStrategyArgs(cfg.StrategyPath(name), cfg.BinDir(), cfg.ListsDir(), m.gameFilterTCP, m.gameFilterUDP, cfg.GetIpsetMode())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(args, "--filter-tcp 1024-2000") || !strings.Contains(args, "--filter-udp 12") {
		t.Errorf("tcp-only mode wrong: %q", args)
	}

	// disabled: поля сбрасываются в 12, повторный вызов (файла нет) — не ошибка.
	for i := 0; i < 2; i++ {
		if err := m.SetGameFilter("disabled"); err != nil {
			t.Fatalf("SetGameFilter(disabled) #%d: %v", i+1, err)
		}
	}
	args, err = parseStrategyArgs(cfg.StrategyPath(name), cfg.BinDir(), cfg.ListsDir(), m.gameFilterTCP, m.gameFilterUDP, cfg.GetIpsetMode())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(args, "--filter-tcp 12") || !strings.Contains(args, "--filter-udp 12") {
		t.Errorf("disabled mode wrong: %q", args)
	}
	if _, err := os.Stat(filepath.Join(cfg.GetZapretPath(), "utils", "game_filter.enabled")); !os.IsNotExist(err) {
		t.Errorf("flag file must be removed, stat err: %v", err)
	}
}
