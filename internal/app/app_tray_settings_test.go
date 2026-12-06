package app

import (
	"testing"
)

// Тесты tray_settings_set (спека tray-plugin-redesign): валидные ключи
// пишут конфиг, невалидные — ошибка. Ключи autostart/start_minimized
// диспетчеризацией не покрываются: они через ToggleAutostart/
// updateAutostartRunValue трогают реальный автозапуск системы (Run-ключ,
// задача Планировщика) — не для unit-окружения (ZPUI_TEST_NO_SYSTEM).

func TestMcpTraySettingsSetValid(t *testing.T) {
	a := newTrayMcpTestApp(t)

	cases := []struct {
		key   string
		value interface{}
		check func(t *testing.T)
	}{
		{"lang", "en", func(t *testing.T) {
			if got := a.cfg.GetLanguage(); got != "en" {
				t.Errorf("lang: got %q, want en", got)
			}
		}},
		{"sound", false, func(t *testing.T) {
			if a.cfg.GetSounds().Enabled {
				t.Error("sound: want disabled")
			}
		}},
		{"sound", true, func(t *testing.T) {
			if !a.cfg.GetSounds().Enabled {
				t.Error("sound: want enabled")
			}
		}},
		{"close_to_tray", true, func(t *testing.T) {
			if !a.cfg.GetCloseToTray() {
				t.Error("close_to_tray: want enabled")
			}
		}},
		{"auto_install_updates", true, func(t *testing.T) {
			if !a.cfg.GetAutoInstallUpdates() {
				t.Error("auto_install_updates: want enabled")
			}
		}},
		{"socks_auto", false, func(t *testing.T) {
			if a.cfg.AutoStartProxy {
				t.Error("socks_auto: want disabled")
			}
		}},
		{"tg_auto", false, func(t *testing.T) {
			if a.cfg.GetTgProxyConfig().AutoStart {
				t.Error("tg_auto: want disabled")
			}
		}},
		{"power_saving", false, func(t *testing.T) {
			if a.cfg.PowerSaving {
				t.Error("power_saving: want disabled")
			}
		}},
		{"check_interval", "15m", func(t *testing.T) {
			if got := a.cfg.GetResourceCheckInterval(); got != 15 {
				t.Errorf("check_interval: got %d, want 15", got)
			}
		}},
		{"check_interval", "30m", func(t *testing.T) {
			if got := a.cfg.GetResourceCheckInterval(); got != 30 {
				t.Errorf("check_interval: got %d, want 30", got)
			}
		}},
	}
	for _, c := range cases {
		res, err := a.mcpDispatch("tray_settings_set", map[string]interface{}{
			"key":   c.key,
			"value": c.value,
		})
		if err != nil {
			t.Errorf("%s=%v: dispatch: %v", c.key, c.value, err)
			continue
		}
		if m, ok := res.(map[string]interface{}); !ok || m["status"] != "ok" {
			t.Errorf("%s=%v: resp %v", c.key, c.value, res)
			continue
		}
		c.check(t)
	}
}

func TestMcpTraySettingsSetInvalid(t *testing.T) {
	a := newTrayMcpTestApp(t)

	cases := []struct {
		name              string
		key               string
		value             interface{}
		keyMissing        bool
		valueMissing      bool
	}{
		{"empty key", "", true, false, false},
		{"unknown key", "volume", false, false, false},
		{"lang bad value", "lang", "fr", false, false},
		{"lang not string", "lang", 1, false, false},
		{"sound not bool", "sound", "yes", false, false},
		{"check_interval bad", "check_interval", "7m", false, false},
		{"check_interval not string", "check_interval", 15, false, false},
		{"value missing", "sound", nil, false, true},
	}
	for _, c := range cases {
		args := map[string]interface{}{}
		if !c.keyMissing {
			args["key"] = c.key
		}
		if !c.valueMissing {
			args["value"] = c.value
		}
		if _, err := a.mcpDispatch("tray_settings_set", args); err == nil {
			t.Errorf("%s: want error, got ok", c.name)
		}
	}
}

// TestMcpTrayStateSettings — tray_get_state отдаёт объект settings с теми же
// ключами, что принимает tray_settings_set (PROTOCOL.md).
func TestMcpTrayStateSettings(t *testing.T) {
	a := newTrayMcpTestApp(t)

	res, err := a.mcpDispatch("tray_get_state", nil)
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	m := res.(map[string]interface{})
	st, ok := m["settings"].(map[string]interface{})
	if !ok {
		t.Fatalf("settings: %T", m["settings"])
	}
	for _, k := range []string{
		"lang", "sound", "autostart", "start_minimized", "close_to_tray",
		"auto_install_updates", "socks_auto", "tg_auto", "power_saving", "check_interval",
	} {
		if _, ok := st[k]; !ok {
			t.Errorf("settings missing %q", k)
		}
	}
	if st["lang"] != a.cfg.GetLanguage() {
		t.Errorf("settings.lang: %v, want %v", st["lang"], a.cfg.GetLanguage())
	}
	if st["check_interval"] != "10m" {
		t.Errorf("settings.check_interval: %v, want 10m (дефолт)", st["check_interval"])
	}
}
