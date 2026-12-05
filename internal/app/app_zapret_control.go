package app

import (
	"zpui/internal/updater"
	"zpui/internal/zapret"
)

// ============================================================
// ZAPRET CONTROL
// ============================================================

// ZapretStart запускает движок асинхронно: если за 5 секунд он не ожил —
// автоматически запускается механизм восстановления (окно с этапами).
func (a *App) ZapretStart() map[string]interface{} {
	if a.zapret.IsAutoTestRunning() {
		return errResp("strategy test in progress")
	}
	if a.isRecoveryRunning() {
		return map[string]interface{}{"status": "recovering", "reason": "recovery already in progress"}
	}

	a.safeGo(func() {
		if err := a.zapretStartAndVerify(); err != nil {
			a.log.Warn("zapret", "Manual start failed, recovering: "+err.Error())
			a.startZapretRecovery("manual_start_failed: " + err.Error())
			return
		}
		a.zapretExpected.Store(true)
		// Персистим сразу: SaveComponentStates сработает только при выходе,
		// а крах приложения до него не должен «забыть» ручной запуск.
		if err := a.cfg.SetLastZapretState(true); err != nil {
			a.log.Warn("zapret", "persist last_zapret_state=true: "+err.Error())
		}
	})
	return map[string]interface{}{"status": "starting"}
}

func (a *App) ZapretStop() map[string]interface{} {
	if a.zapret.IsAutoTestRunning() {
		return errResp("strategy test in progress")
	}
	// Деструктивная операция: отменяет идущие попытки запуска/восстановления.
	a.opGen.Add(1)
	// Явная остановка пользователем — авто-восстановление не поднимает движок.
	a.zapretExpected.Store(false)
	// Персистим сразу: иначе крах приложения до SaveComponentStates оставил бы
	// в конфиге «должен работать», и следующий старт заново поднял движок.
	if err := a.cfg.SetLastZapretState(false); err != nil {
		a.log.Warn("zapret", "persist last_zapret_state=false: "+err.Error())
	}
	a.zapret.Stop()
	return okResp()
}

// ZapretRestart перезапускает движок с текущей стратегией (async: статус "restarting").
func (a *App) ZapretRestart() map[string]interface{} {
	if a.zapret.IsAutoTestRunning() {
		return errResp("strategy test in progress")
	}
	a.safeGo(func() {
		a.opGen.Add(1)
		if err := a.zapret.Restart(); err != nil {
			a.log.Warn("zapret", "restart failed: "+err.Error())
			a.startZapretRecovery("restart_failed: " + err.Error())
		}
	})
	return okRespWithData(map[string]interface{}{"status": "restarting"})
}

// DefaultStrategy — стратегия по умолчанию (первый general* ALT).
func (a *App) DefaultStrategy() map[string]interface{} {
	return map[string]interface{}{"strategy": a.zapret.DefaultStrategyName()}
}

// ============================================================
// UPDATES
// ============================================================

// zapretEngineCheck — проверка обновлений запрета (Flowseal-цепочка
// CheckForUpdates: server → yandex → github по updates_source).
// Единая точка для биндинга и фонового цикла — иначе разные каналы
// перезаписывают флаги версий друг друга. На 32-бит LatestVersion —
// совместимая 1.x, Blocked* объясняют, почему последняя не предлагается.
func (a *App) zapretEngineCheck() (*zapret.UpdateInfo, error) {
	info, err := a.zapret.CheckForUpdates()
	if err != nil {
		return nil, err
	}
	if !info.UpdateNeeded {
		info.UpdateNeeded = updater.IsNewer(info.CurrentVersion, info.LatestVersion)
	}
	return info, nil
}

func (a *App) CheckForUpdates() interface{} {
	info, err := a.zapretEngineCheck()
	if err != nil {
		return map[string]interface{}{"error": err.Error()}
	}
	return map[string]interface{}{
		"current_version": info.CurrentVersion,
		"latest_version":  info.LatestVersion,
		"update_needed":   info.UpdateNeeded,
		"source":          info.Source,
		"arch32":          zapret.ProcessIs32Bit(),
		"blocked_version": info.BlockedVersion,
		"blocked_reason":  info.BlockedReason,
	}
}
