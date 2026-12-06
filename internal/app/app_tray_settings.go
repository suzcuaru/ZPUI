package app

import (
	"fmt"

	"zpui/internal/config"
	"zpui/internal/power"
)

// tray_settings_set и settings в tray_get_state (спека tray-plugin-redesign,
// вкладка «Управление» панели): тонкие маппинги на существующие сеттеры
// конфига. Ключи — канон протокола ZPUI-Tray (PROTOCOL.md).

// trayCheckIntervals — допустимая сетка частоты проверки доступности.
var trayCheckIntervals = map[string]int{"5m": 5, "10m": 10, "15m": 15, "30m": 30}

// mcpTraySettingsSet — обработчик инструмента tray_settings_set {key, value}.
func (a *App) mcpTraySettingsSet(args map[string]interface{}) (interface{}, error) {
	key, _ := args["key"].(string)
	if key == "" {
		return nil, fmt.Errorf("аргумент key обязателен")
	}
	value, ok := args["value"]
	if !ok {
		return nil, fmt.Errorf("аргумент value обязателен")
	}
	if err := a.setTraySetting(key, value); err != nil {
		return nil, err
	}
	a.log.Info("tray", "setting updated: "+key)
	return okResp(), nil
}

// setTraySetting — применение одного ключа. autostart идёт тем же путём, что
// tray_action autostart (ToggleAutostart); start_minimized после записи
// переписывает Run-запись автозапуска (как SetConfig).
func (a *App) setTraySetting(key string, value interface{}) error {
	switch key {
	case "lang":
		s, ok := value.(string)
		if !ok || (s != "ru" && s != "en") {
			return fmt.Errorf("lang: ru | en")
		}
		return a.cfg.Update(func(c *config.Config) { c.Language = s })
	case "sound":
		b, err := trayBoolSetting(value)
		if err != nil {
			return err
		}
		sc := a.cfg.GetSounds()
		sc.Enabled = b
		return a.cfg.SetSounds(sc)
	case "autostart":
		b, err := trayBoolSetting(value)
		if err != nil {
			return err
		}
		if a.AutostartEnabled() == b {
			return nil
		}
		return a.ToggleAutostart()
	case "start_minimized":
		b, err := trayBoolSetting(value)
		if err != nil {
			return err
		}
		if err := a.cfg.Update(func(c *config.Config) { c.StartMinimized = b }); err != nil {
			return err
		}
		a.updateAutostartRunValue()
		return nil
	case "close_to_tray":
		b, err := trayBoolSetting(value)
		if err != nil {
			return err
		}
		return a.cfg.Update(func(c *config.Config) { c.CloseToTray = b })
	case "auto_install_updates":
		b, err := trayBoolSetting(value)
		if err != nil {
			return err
		}
		return a.cfg.SetAutoInstallUpdates(b)
	case "socks_auto":
		b, err := trayBoolSetting(value)
		if err != nil {
			return err
		}
		return a.cfg.Update(func(c *config.Config) { c.AutoStartProxy = b })
	case "tg_auto":
		b, err := trayBoolSetting(value)
		if err != nil {
			return err
		}
		tc := a.cfg.GetTgProxyConfig()
		tc.AutoStart = b
		return a.cfg.SetTgProxyConfig(tc)
	case "power_saving":
		b, err := trayBoolSetting(value)
		if err != nil {
			return err
		}
		return a.cfg.Update(func(c *config.Config) {
			c.PowerSaving = b
			power.Set(c.PowerSaving, c.PowerLevel, c.PowerThreshold)
		})
	case "check_interval":
		s, ok := value.(string)
		if !ok {
			return fmt.Errorf("check_interval: 5m | 10m | 15m | 30m")
		}
		min, ok := trayCheckIntervals[s]
		if !ok {
			return fmt.Errorf("check_interval: 5m | 10m | 15m | 30m")
		}
		return a.cfg.SetResourceCheckInterval(min)
	default:
		return fmt.Errorf("неизвестный ключ: %s", key)
	}
}

func trayBoolSetting(v interface{}) (bool, error) {
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("ожидаётся boolean")
	}
	return b, nil
}

// mcpTraySettingsState — снимок настроек «Управления» для tray_get_state
// (те же ключи, что принимает tray_settings_set).
func (a *App) mcpTraySettingsState() map[string]interface{} {
	return map[string]interface{}{
		"lang":                 a.cfg.GetLanguage(),
		"sound":                a.cfg.GetSounds().Enabled,
		"autostart":            a.AutostartEnabled(),
		"start_minimized":      a.cfg.StartMinimized,
		"close_to_tray":        a.cfg.GetCloseToTray(),
		"auto_install_updates": a.cfg.GetAutoInstallUpdates(),
		"socks_auto":           a.cfg.AutoStartProxy,
		"tg_auto":              a.cfg.GetTgProxyConfig().AutoStart,
		"power_saving":         a.cfg.PowerSaving,
		"check_interval":       fmt.Sprintf("%dm", a.cfg.GetResourceCheckInterval()),
	}
}
