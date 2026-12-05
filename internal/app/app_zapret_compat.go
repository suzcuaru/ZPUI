package app

import (
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"zpui/internal/database"
	"zpui/internal/notify"
	"zpui/internal/zapret"
)

// Гейт 32-бит (решение владельца 05.12.2026): движок zapret2 (Flowseal 2.0+,
// winws2.exe) не содержит WinDivert32.sys и не запускается на 32-битных
// Windows. 32-битная сборка ZPUI (windows/386) остаётся на zapret1 1.10.x:
// предложения 2.0+ фильтруются в CheckForUpdates (blocked_reason для UI),
// установленный 2.0+ откатывается на последнюю совместимую 1.x при старте.

// archRollbackMessage — текст уведомления об автооткате.
const archRollbackMessage = "Движок запрета 2.0 не поддерживает 32-битные системы — выполнен откат на последнюю совместимую версию"

// zapretCompat32RollbackIfNeeded — при старте 32-битной сборки с установленным
// движком zapret2 (winws2.exe или версия 2.0+) скачивает и ставит последнюю
// совместимую 1.x с бекапом состояния и совместимой стратегией. На 64-бит —
// ничего не делает.
func (a *App) zapretCompat32RollbackIfNeeded(log *StartupLogger) {
	if !zapret.ProcessIs32Bit() {
		return
	}
	if a.zapret.IsUpdating() || installActive.Load() || a.isRecoveryRunning() {
		log.Write("ARCH32", "Откат на 1.x пропущен: идёт другая операция над движком")
		return
	}
	from := a.zapret.GetVersion()
	if !a.zapret.EngineIsNext() && !zapret.VersionIsZapret2(from) {
		return
	}
	log.Writef("ARCH32", "Установлен движок zapret2 (%s) — на 32-бит он не запустится, выполняется откат на 1.x", from)
	a.log.Warn("zapret", "32-бит: установлен движок zapret2 "+from+" — автооткат на совместимую 1.x")
	database.InsertActionLog(&database.ActionLog{
		Category: "zapret",
		Action:   "arch32_rollback_start",
		Details:  "32-бит: движок zapret2 " + from + " не поддерживается — откат на совместимую 1.x",
	})

	if !a.isNetworkAvailable() {
		log.Write("ARCH32", "Сеть недоступна — откат будет выполнен при следующем запуске")
		return
	}

	info, err := a.zapret.CheckForUpdates()
	if err != nil {
		log.Writef("ARCH32", "Совместимая версия не найдена: %v", err)
		a.emitArchRollback(false, from, "", err.Error())
		return
	}
	log.Writef("ARCH32", "Совместимая версия: %s (источник %s)", info.LatestVersion, info.Source)

	err = a.pauseEngineWatchdogDuring(func() error {
		return a.zapret.RollbackToCompat32(info, func(step string, pct int) {
			log.Writef("ARCH32", "%s (%d%%)", step, pct)
		})
	})
	if err != nil {
		log.Writef("ARCH32", "Откат не удался: %v", err)
		a.emitArchRollback(false, from, info.LatestVersion, err.Error())
		return
	}

	to := a.zapret.GetVersion()
	log.Writef("ARCH32", "Готово: движок откачен на %s, стратегия: %s", to, a.cfg.GetCurrentStrategy())
	a.emitArchRollback(true, from, to, "")
	if a.cfg.GetNotificationsEnabled() {
		notify.Show("ZPUI", archRollbackMessage+" ("+to+")")
	}
}

// emitArchRollback — событие для UI (панель обновлений/тосты react-dev).
func (a *App) emitArchRollback(ok bool, from, to, errMsg string) {
	if a.ctx == nil {
		return
	}
	runtime.EventsEmit(a.ctx, "zapret:compat32", map[string]interface{}{
		"ok":      ok,
		"from":    from,
		"to":      to,
		"error":   errMsg,
		"message": archRollbackMessage,
	})
}
