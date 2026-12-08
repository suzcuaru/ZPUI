package app

import (
	"fmt"
	"os"
	"time"

	"zpui/internal/database"
)

// Установка/обновление движка запрета (zapret, Flowseal): приложение скачивает
// дистрибутив по updates_source (авто: сервер → Яндекс → GitHub) и ставит его.
// Прогресс — события engine:progress/engine:done с component "zapret".

func (a *App) GetZapretEngine() map[string]interface{} {
	version := a.zapret.GetVersion()
	vr := a.zapret.VerifyFiles()
	updateState.mu.RLock()
	busy := updateState.engineActive
	phase := updateState.enginePhase
	updateState.mu.RUnlock()
	return okRespWithData(map[string]interface{}{
		"installed":  vr.AllPresent || (version != "" && version != "unknown"),
		"engine":     "zapret",
		"version":    version,
		"installing": busy,
		"phase":      phase,
	})
}

// InstallZapretEngine — установка/обновление запрета: скачивание + распаковка
// + служба. Прогресс — события engine:progress / engine:done с
// component "zapret".
func (a *App) InstallZapretEngine() map[string]interface{} {
	if !downloadMu.TryLock() {
		return errResp("Загрузка уже идёт")
	}

	a.safeGo(func() {
		defer downloadMu.Unlock()
		updateState.mu.Lock()
		updateState.engineActive = true
		updateState.mu.Unlock()

		err := a.installEngineFlow()

		updateState.mu.Lock()
		updateState.engineActive = false
		updateState.mu.Unlock()
		if err != nil {
			a.log.Error("zapret", "engine install failed: "+err.Error())
			emitEngineDone(a, "zapret", map[string]interface{}{"ok": false, "error": err.Error()})
			return
		}
		emitEngineDone(a, "zapret", map[string]interface{}{"ok": true, "engine": "zapret"})
	})

	return okRespWithData(map[string]interface{}{"status": "downloading", "engine": "zapret"})
}

// pauseEngineWatchdogDuring — ставит watchdog службы ZPUI на паузу, пока идёт
// замена каталога движка: служба иначе поднимет winws (SCM-recovery или
// своё слежение) под руку установщику, и тот упадёт на залоченных файлах.
func (a *App) pauseEngineWatchdogDuring(fn func() error) error {
	a.svcUpdating(svcUpdateTTL)
	pauseDone := make(chan struct{})
	defer close(pauseDone)
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-pauseDone:
				return
			case <-t.C:
				a.svcUpdating(svcUpdateTTL)
			}
		}
	}()
	return fn()
}

// installEngineFlow — скачивание запрета (events downloading) и установка
// (events installing) с паузой watchdog службы на время замены каталога.
func (a *App) installEngineFlow() error {
	emitEngineProgress(a, "zapret", "starting", "", 0, 0, 0)
	info, err := a.zapret.CheckForUpdatesVia(a.cfg.GetUpdatesSource())
	if err != nil {
		return err
	}
	a.log.Info("zapret", "zapret "+info.LatestVersion+" (source "+info.Source+")")

	dest, err := a.zapret.DownloadUpdateInfo(info, func(downloaded, total int64) {
		pct := 0
		if total > 0 {
			pct = int(downloaded * 100 / total)
		}
		emitEngineProgress(a, "zapret", "downloading", "", pct, downloaded, total)
	})
	if err != nil {
		return err
	}
	defer os.Remove(dest)

	err = a.pauseEngineWatchdogDuring(func() error {
		return a.zapret.InstallFromZip(dest, func(step string, pct int) {
			emitEngineProgress(a, "zapret", "installing", step, pct, 0, 0)
		})
	})
	if err != nil {
		return err
	}

	a.finishEngineInstall(info.LatestVersion)
	return nil
}

// finishEngineInstall — общие шаги после установки движка: пользовательские
// списки, версия, служба (если была установлена), пересканирование инвентаря
// файлов (R8: после установки/обновления движка состав файлов меняется).
func (a *App) finishEngineInstall(version string) {
	_ = a.zapret.EnsureUserLists()
	a.zapret.RefreshVersion()

	a.safeGo(func() {
		time.Sleep(3 * time.Second)
		inv := a.zapret.ScanInventory()
		c := inv.Counts()
		a.log.Info("smart", fmt.Sprintf("инвентарь файлов движка после установки: %d blob, %d lua, %d списков, %d стратегий", c["blob"], c["lua"], c["list"], c["strategy"]))
	})

	a.log.Info("zapret", "движок запрета установлен: "+version)
	database.InsertActionLog(&database.ActionLog{
		Category: "zapret",
		Action:   "engine_installed",
		Details:  "Движок запрета установлен: " + version,
	})
	// Службу уже вернул RestoreState внутри InstallFromZip (если она была
	// установлена): вторая установка здесь только дёргала службу (T5).
}
