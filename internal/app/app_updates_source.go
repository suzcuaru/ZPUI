package app

import (
	"fmt"
	"strings"

	"zpui/internal/config"
	"zpui/internal/database"
)

// Источник обновлений (панель «Обновления», один на приложение и запреты).

// GetUpdatesSource — выбранный источник обновлений.
func (a *App) GetUpdatesSource() map[string]interface{} {
	return okRespWithData(map[string]interface{}{"source": a.cfg.GetUpdatesSource()})
}

// SetUpdatesSource — источник: auto|server|yandex|github|ghproxy.
func (a *App) SetUpdatesSource(source string) map[string]interface{} {
	s := strings.ToLower(strings.TrimSpace(source))
	if !config.ValidUpdatesSource(s) {
		return errResp("неизвестный источник: " + source)
	}
	if err := a.cfg.SetUpdatesSource(s); err != nil {
		return errResp(err.Error())
	}
	a.log.Info("updater", "updates source set: "+s)
	database.InsertActionLog(&database.ActionLog{
		Category: "updater",
		Action:   "source_change",
		Details:  "Источник обновлений: " + s,
	})
	return okRespWithData(map[string]interface{}{"source": s})
}

// GetGitFallback — чекбокс «git-фолбэк» компонентных обновлений
// (цепочка «сервер → git», дефолт включён).
func (a *App) GetGitFallback() map[string]interface{} {
	return okRespWithData(map[string]interface{}{"enabled": a.cfg.GetComponentGitFallback()})
}

// SetGitFallback — переключение чекбокса «git-фолбэк».
func (a *App) SetGitFallback(enabled bool) map[string]interface{} {
	if err := a.cfg.SetComponentGitFallback(enabled); err != nil {
		return errResp(err.Error())
	}
	a.log.Info("updater", fmt.Sprintf("component git fallback: %v", enabled))
	return okRespWithData(map[string]interface{}{"enabled": enabled})
}

// GetAutoInstallUpdates — тумблер «Авто-установка обновлений»
// (проверка обновлений всегда активна; тумблер включает автоскачивание).
func (a *App) GetAutoInstallUpdates() map[string]interface{} {
	return okRespWithData(map[string]interface{}{"enabled": a.cfg.GetAutoInstallUpdates()})
}

// SetAutoInstallUpdates — переключение тумблера «Авто-установка обновлений».
func (a *App) SetAutoInstallUpdates(enabled bool) map[string]interface{} {
	if err := a.cfg.SetAutoInstallUpdates(enabled); err != nil {
		return errResp(err.Error())
	}
	a.log.Info("updater", fmt.Sprintf("auto install updates: %v", enabled))
	database.InsertActionLog(&database.ActionLog{
		Category: "updater",
		Action:   "auto_install_change",
		Details:  fmt.Sprintf("Авто-установка обновлений: %v", enabled),
	})
	return okRespWithData(map[string]interface{}{"enabled": enabled})
}
