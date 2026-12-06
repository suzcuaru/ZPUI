package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zpui/internal/config"
	"zpui/internal/logger"
	"zpui/internal/monitor"
	"zpui/internal/tgproxy"
	"zpui/internal/tray"
	"zpui/internal/zapret"
)

// newTrayMcpTestApp — минимальное приложение для тестов тонкого клиента
// трея: временный конфиг + zapret2-заглушка, tgproxy и monitor (их читает
// tray_get_state). Никаких системных изменений (ZPUI_TEST_NO_SYSTEM=1).
func newTrayMcpTestApp(t *testing.T) *App {
	t.Helper()
	t.Setenv("ZPUI_TEST_NO_SYSTEM", "1")

	dir := t.TempDir()
	cfg := config.Load(filepath.Join(dir, "c.json"), filepath.Join(dir, "zapret"))
	logDir, err := os.MkdirTemp("", "zpui-tray-logdb")
	if err != nil {
		t.Fatalf("logdb dir: %v", err)
	}
	logMgr, err := logger.New(dir, logDir)
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	t.Cleanup(func() {
		logMgr.Close()
		os.RemoveAll(logDir)
	})

	bin := filepath.Join(dir, "zapret", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "winws2.exe"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return &App{
		cfg:     cfg,
		log:     logMgr,
		zapret:  zapret.NewManager(cfg, logMgr),
		tgproxy: tgproxy.NewManager(cfg, logMgr),
		monitor: monitor.NewTrafficMonitor(logMgr),
	}
}

// TestMcpTrayGetState — агрегат tray_get_state: shape host-пушки панели
// (window.__panel.apply) без секретов.
func TestMcpTrayGetState(t *testing.T) {
	a := newTrayMcpTestApp(t)

	res, err := a.mcpDispatch("tray_get_state", nil)
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	m, ok := res.(map[string]interface{})
	if !ok {
		t.Fatalf("state must be a map, got %T", res)
	}
	if m["status"] != "ok" {
		t.Fatalf("status: %+v", m)
	}

	for _, k := range []string{
		"lang", "version", "theme", "engine", "updates", "autostart",
		"strategies", "availability", "speed", "dns", "socks", "tg", "dashboard",
	} {
		if _, ok := m[k]; !ok {
			t.Errorf("missing %q", k)
		}
	}

	eng, ok := m["engine"].(map[string]interface{})
	if !ok {
		t.Fatalf("engine: %v", m["engine"])
	}
	if _, ok := eng["state"]; !ok {
		t.Error("engine.state missing")
	}
	if _, ok := eng["strategy"]; !ok {
		t.Error("engine.strategy missing")
	}
	if _, ok := eng["version"]; !ok {
		t.Error("engine.version missing")
	}

	dn, ok := m["dns"].(map[string]interface{})
	if !ok {
		t.Fatalf("dns: %v", m["dns"])
	}
	if _, ok := dn["on"]; !ok {
		t.Error("dns.on missing")
	}
	if _, ok := dn["provider"]; !ok {
		t.Error("dns.provider missing")
	}

	av, ok := m["availability"].(map[string]interface{})
	if !ok {
		t.Fatalf("availability: %v", m["availability"])
	}
	if _, ok := av["percent"]; !ok {
		t.Error("availability.percent missing")
	}

	dash, ok := m["dashboard"].(tray.Dashboard)
	if !ok {
		t.Fatalf("dashboard: %T", m["dashboard"])
	}
	if len(dash.Series) != 3 {
		t.Fatalf("dashboard.series = %d, want 3 (standard/user/key)", len(dash.Series))
	}
	ids := map[string]bool{}
	for _, s := range dash.Series {
		ids[s.ID] = true
	}
	for _, want := range []string{"standard", "user", "key"} {
		if !ids[want] {
			t.Errorf("series %q missing", want)
		}
	}

	// Секреты (ключ/порт MCP, токены) наружу не отдаются.
	for k := range m {
		lk := strings.ToLower(k)
		if k == "mcp" || lk == "key" || strings.Contains(lk, "token") {
			t.Errorf("state leaks secret field %q", k)
		}
	}
}

// TestResolveTrayAction — канонизация {name, arg}: канон и имена
// host-протокола панели (setStrategy/quitSimple/openUpdates/app).
func TestResolveTrayAction(t *testing.T) {
	cases := []struct {
		name, arg string
		kind      string
		wantArg   string
		on        bool
		wantErr   bool
	}{
		{"engine", "", actEngine, "", false, false},
		{"engine", "start", actEngine, "start", false, false},
		{"engine", "stop", actEngine, "stop", false, false},
		{"engine", "bogus", "", "", false, true},
		{"dns", "on", actDns, "on", true, false},
		{"dns", "off", actDns, "off", false, false},
		{"socks", "on", actSocks, "on", true, false},
		{"tg", "", actTg, "", false, false},
		{"set_strategy", "general (ALT13).bat", actStrategy, "general (ALT13).bat", false, false},
		{"setStrategy", "x.bat", actStrategy, "x.bat", false, false},
		{"set_strategy", "", "", "", false, true},
		{"autostart", "", actAutostart, "", false, false},
		{"open", "", actOpen, "", false, false},
		{"open_updates", "", actOpenUpdates, "", false, false},
		{"openUpdates", "", actOpenUpdates, "", false, false},
		{"updateZapret", "", actOpenUpdates, "zapret", false, false},
		{"restart_app", "", actRestart, "", false, false},
		{"restartApp", "", actRestart, "", false, false},
		{"app", "restart", actRestart, "restart", false, false},
		{"app", "bogus", "", "", false, true},
		{"reinstall", "", actReinstall, "", false, false},
		{"full_reinstall", "", actFullReinstall, "", false, false},
		{"quit_simple", "", actQuitSimple, "", false, false},
		{"quitSimple", "", actQuitSimple, "", false, false},
		{"quit_full", "", actQuitFull, "", false, false},
		{"quitFull", "", actQuitFull, "", false, false},
		{"", "", "", "", false, true},
		{"unknown_action", "", "", "", false, true},
	}
	for _, c := range cases {
		got, err := resolveTrayAction(c.name, c.arg)
		if c.wantErr {
			if err == nil {
				t.Errorf("%s/%q: want error, got %+v", c.name, c.arg, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s/%q: %v", c.name, c.arg, err)
			continue
		}
		if got.kind != c.kind || got.arg != c.wantArg || got.on != c.on {
			t.Errorf("%s/%q: got %+v, want kind=%s arg=%q on=%v", c.name, c.arg, got, c.kind, c.wantArg, c.on)
		}
	}
}

// TestMcpTrayActionDispatch — прокол dispatch: плохие аргументы отдают
// ошибку, валидные — okResp (без урагана системных действий).
func TestMcpTrayActionDispatch(t *testing.T) {
	a := newTrayMcpTestApp(t)

	if _, err := a.mcpDispatch("tray_action", map[string]interface{}{}); err == nil {
		t.Fatal("missing name must error")
	}
	if _, err := a.mcpDispatch("tray_action", map[string]interface{}{"name": "set_strategy"}); err == nil {
		t.Fatal("set_strategy without arg must error")
	}
	if _, err := a.mcpDispatch("tray_action", map[string]interface{}{"name": 123.0}); err == nil {
		t.Fatal("non-string name must error (missing action)")
	}

	if res, err := a.mcpDispatch("tray_action", map[string]interface{}{"name": "open"}); err != nil {
		t.Fatalf("open: %v", err)
	} else if res.(map[string]interface{})["status"] != "ok" {
		t.Fatalf("open resp: %v", res)
	}

	// Стоп движка на незапущенном: валидный маршрут, безопасное применение.
	if res, err := a.mcpDispatch("tray_action", map[string]interface{}{"name": "engine", "arg": "stop"}); err != nil {
		t.Fatalf("engine stop: %v", err)
	} else if res.(map[string]interface{})["status"] != "ok" {
		t.Fatalf("engine stop resp: %v", res)
	}

	// Тумблеры dns/socks/tg и автозапуск применяются асинхронно (goroutine)
	// и в тесте не диспетчируются: марфрутизация покрыта TestResolveTrayAction,
	// живые применения трогают систему — не для unit-окружения.
}

// TestQuitFullConfirm — парсинг arg quit_full: панель присылает
// {confirm: true}; отсутствие arg/ключа/не-объект — подтверждения нет
// (тогда идёт нативный MessageBox — в тестах его не дождёмся, поэтому
// dispatch quit_full сюда не кладём: он запустил бы реальный FullExit).
func TestQuitFullConfirm(t *testing.T) {
	cases := []struct {
		name string
		arg  interface{}
		want bool
	}{
		{"object confirm true", map[string]interface{}{"confirm": true}, true},
		{"object confirm false", map[string]interface{}{"confirm": false}, false},
		{"object empty", map[string]interface{}{}, false},
		{"missing arg", nil, false},
		{"bool arg", true, false},
		{"string arg", "confirm", false},
		{"wrong type in field", map[string]interface{}{"confirm": "true"}, false},
	}
	for _, c := range cases {
		if got := quitFullConfirm(c.arg); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	// resolveTrayAction принимает quit_full и quitFull (канон + host-алиас).
	for _, n := range []string{"quit_full", "quitFull"} {
		got, err := resolveTrayAction(n, "")
		if err != nil || got.kind != actQuitFull {
			t.Errorf("%s: got %+v, err %v", n, got, err)
		}
	}
}
