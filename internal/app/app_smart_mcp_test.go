package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zpui/internal/config"
	"zpui/internal/logger"
	"zpui/internal/zapret"
)

// newSmartTestApp — минимальное приложение для тестов конструктора:
// временный конфиг + zapret2-движок (winws2) в папке запрета.
func newSmartTestApp(t *testing.T) (*App, *config.Config, string) {
	t.Helper()
	t.Setenv("ZPUI_TEST_NO_SYSTEM", "1")

	dir := t.TempDir()
	cfg := config.Load(filepath.Join(dir, "c.json"), filepath.Join(dir, "zapret"))
	logDir, err := os.MkdirTemp("", "zpui-smart-logdb")
	if err != nil {
		t.Fatalf("logdb dir: %v", err)
	}
	logMgr, err := logger.New(dir, logDir)
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	t.Cleanup(func() { logMgr.Close() })

	bin := filepath.Join(dir, "zapret", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "winws2.exe"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &App{cfg: cfg, log: logMgr, zapret: zapret.NewManager(cfg, logMgr)}
	return a, cfg, dir
}

// smart_get: контрактная форма снапшота.
func TestMcpSmartGet(t *testing.T) {
	a, cfg, dir := newSmartTestApp(t)
	smartPath := filepath.Join(dir, "general (ZPUI SMART).bat")
	if err := os.WriteFile(smartPath, []byte("@echo off\n:: zpui-smart2:v6\nREM ZPUI-SMART-HASH=0000000000000000000000000000000000000000\nwinws2.exe --wf-tcp-out=443\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetCurrentStrategy("general (ZPUI SMART).bat"); err != nil {
		t.Fatal(err)
	}

	res, err := a.mcpDispatch("smart_get", nil)
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	m, ok := res.(map[string]interface{})
	if !ok {
		t.Fatalf("smart_get must return a map, got %T", res)
	}
	if m["status"] != "ok" || m["available"] != true {
		t.Fatalf("status/available: %+v", m)
	}
	conf, ok := m["config"].(map[string]interface{})
	if !ok || conf["version"] != "v6" || conf["googlevideo_recipe"] != "v3" {
		t.Fatalf("config block: %+v", conf)
	}
	schema, ok := m["schema"].([]map[string]interface{})
	if !ok || len(schema) == 0 {
		t.Fatalf("schema: %+v", m["schema"])
	}
	for _, key := range []string{"applied", "applied_reason", "score", "tests"} {
		if _, ok := m[key]; !ok {
			t.Errorf("snapshot missing %q", key)
		}
	}

	// Wails-биндинг SmartGet — тот же payload в okResp-обёртке.
	bind := a.SmartGet()
	if bind["status"] != "ok" || bind["config"] == nil {
		t.Fatalf("SmartGet binding: %+v", bind)
	}
}

// smart_set: валидация — неизвестные поля и битые значения отклоняются,
// валидный конфиг сохраняется (включая freeze_probe в общий config).
func TestMcpSmartSetValidation(t *testing.T) {
	a, cfg, _ := newSmartTestApp(t)

	cases := []struct {
		name   string
		config map[string]interface{}
		fails  bool
	}{
		{"unknown field", map[string]interface{}{"youtube_recipe": "v4"}, true},
		{"bad recipe", map[string]interface{}{"youtube_web_recipe": "vX"}, true},
		{"bad repeats", map[string]interface{}{"googlevideo_repeats": 99}, true},
		{"valid full", map[string]interface{}{
			"googlevideo_recipe":  "v3",
			"youtube_web_recipe":  "vA",
			"googlevideo_repeats": 7,
			"youtube_repeats":     5,
			"disorder_positions":  "1,sld+2",
			"blob_quic_fake":      true,
			"blob_http_fake":      true,
			"blob_discord_fake":   true,
			"blob_game_fake":      false,
			"freeze_probe":        false,
		}, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := a.mcpDispatch("smart_set", map[string]interface{}{"config": c.config})
			if c.fails {
				if err == nil {
					t.Fatalf("%s must be rejected, got %+v", c.name, res)
				}
				return
			}
			if err != nil {
				t.Fatalf("%s must be accepted: %v", c.name, err)
			}
		})
	}

	got := cfg.GetSmartConfig()
	if got.YoutubeWebRecipe != "v4" { // vA нормализуется
		t.Fatalf("youtube_web_recipe = %q, want v4", got.YoutubeWebRecipe)
	}
	if got.GooglevideoRepeats != 7 || got.YoutubeRepeats != 5 || got.BlobGameFake {
		t.Fatalf("stored config: %+v", got)
	}
	if cfg.GetFreezeProbe() {
		t.Fatal("freeze_probe=false must persist into common config")
	}

	// Строковая форма конфига (JSON) тоже принимается.
	res, err := a.mcpDispatch("smart_set", map[string]interface{}{
		"config": `{"googlevideo_recipe":"off","youtube_web_recipe":"v3"}`,
	})
	if err != nil {
		t.Fatalf("string config form: %v", err)
	}
	if cfg.GetSmartConfig().GooglevideoRecipe != "off" {
		t.Fatal("string config was not saved")
	}
	_ = res
}

// smart_set без config — явная ошибка, не паника.
func TestMcpSmartSetMissingConfig(t *testing.T) {
	a, _, _ := newSmartTestApp(t)
	if _, err := a.mcpDispatch("smart_set", map[string]interface{}{}); err == nil {
		t.Fatal("missing config must fail")
	}
}

// smart_apply: файл регенерируется из конфига и содержит hash-маркер
// (установка службы в тестовом режиме не выполняется — дочерний путь вернёт
// ошибку старта, но файл обязан быть актуальным к этому моменту).
func TestMcpSmartApplyRegenerates(t *testing.T) {
	a, cfg, _ := newSmartTestApp(t)
	// минимальное ядро дистрибутива (verifyEssential в StartWithStrategy)
	zapretDir := cfg.GetZapretPath()
	for _, rel := range []string{
		"bin/WinDivert.dll", "bin/WinDivert64.sys", "service.bat", "general.bat", "bin/winws2.exe",
		// списки, на которые ссылается сгенерированный SMART (verify стратегий)
		"lists/list-google.txt", "lists/list-general.txt", "lists/list-general-user.txt",
		"lists/list-exclude.txt", "lists/list-exclude-user.txt", "lists/ipset-all.txt",
		"lists/ipset-exclude.txt", "lists/ipset-exclude-user.txt",
	} {
		full := filepath.Join(zapretDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Конструктор с "apply:true": файл обновляется до текущего конфига.
	// Тестовый режим: до установки службы регенерация уже произошла; сам
	// старт фиктивного движка невозможен (exec error) — это не ошибка кейса.
	res, err := a.mcpDispatch("smart_set", map[string]interface{}{
		"config": map[string]interface{}{"googlevideo_recipe": "off"},
		"apply":  true,
	})
	if err != nil && !strings.Contains(err.Error(), "start") && !strings.Contains(err.Error(), "winws2") {
		t.Fatalf("smart_set(apply): unexpected error: %v", err)
	}
	_ = res
	// Файл обязан быть актуальным независимо от исхода установки.
	data, rerr := os.ReadFile(filepath.Join(zapretDir, "general (ZPUI SMART).bat"))
	if rerr != nil {
		t.Fatalf("smart file not created: %v", rerr)
	}
	content := string(data)
	if !strings.Contains(content, ":: zpui-smart2:v6") {
		t.Fatalf("smart file missing version marker:\n%s", content[:min(len(content), 400)])
	}
	if strings.Contains(content, "--blob=zero4:0x00000000") {
		t.Fatal("googlevideo off must drop zero4 blob in generated file")
	}
	if !strings.Contains(content, "REM ZPUI-SMART-HASH=") {
		t.Fatal("smart file missing hash marker")
	}
}

// SmartSet Wails-биндинг: errResp на мусоре, okResp на валидном.
func TestSmartSetBinding(t *testing.T) {
	a, _, _ := newSmartTestApp(t)
	if res := a.SmartSet(nil, false); res["error"] == nil {
		t.Fatal("nil config must give errResp")
	}
	if res := a.SmartSet(map[string]interface{}{"nope": true}, false); res["error"] == nil {
		t.Fatal("unknown field must give errResp")
	}
	res := a.SmartSet(map[string]interface{}{"googlevideo_recipe": "v3", "youtube_web_recipe": "v4"}, false)
	if res["status"] != "ok" {
		t.Fatalf("valid config must be okResp, got %+v", res)
	}
}
