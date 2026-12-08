package app

import (
	"fmt"
	"strings"

	"zpui/internal/config"
	"zpui/internal/smarttune"
)

// Wails-биндинги авто-тюнера SMART и связки SMART ↔ DNS (спека
// 2026-12-06: SmartTuneStatus/Start/Cancel, SmartDnsReset; маршруты api.js —
// домен react-dev, здесь только методы App). Тот же payload у MCP
// smart_tune_start/status/cancel.

// smartTuneInit — ленивое создание тюнера (зависимости — поля App).
func (a *App) smartTuneInit() *smarttune.Tuner {
	a.smartTuneOnce.Do(func() {
		a.smartTune = smarttune.New(smarttune.Options{
			Cfg:     a.cfg,
			Mgr:     a.zapret,
			Log:     a.log,
			DataDir: a.cfg.DataDir(),
			ExeDir:  a.exeDir,
			Emit: func(event string, payload map[string]interface{}) {
				a.emitSafe(event, payload)
			},
			ApplyDns: func(ids []string) error {
				var errs []string
				for _, id := range ids {
					if res := a.toggleDnsProviderInternal(id, true, false); isErrorResp(res) {
						if msg, ok := res["error"].(string); ok {
							errs = append(errs, id+": "+msg)
						}
					}
				}
				if len(errs) > 0 {
					return fmt.Errorf("%s", strings.Join(errs, "; "))
				}
				return nil
			},
			Guard: func() error {
				if a.selectionRunning.Load() {
					return fmt.Errorf("идёт подбор стратегий — тюнер подождёт")
				}
				if a.zapret.IsAutoTestRunning() {
					return fmt.Errorf("идёт проверка/подбор движка — тюнер подождёт")
				}
				if a.zapret.IsApplying() {
					return fmt.Errorf("идёт переустановка стратегии — тюнер подождёт")
				}
				return nil
			},
		})
	})
	return a.smartTune
}

// SmartTuneStatus — статус конвейера: {status, running, phase, phase_index,
// phases_total, progress, log, last_result}.
func (a *App) SmartTuneStatus() map[string]interface{} {
	return a.smartTuneInit().Status()
}

// SmartTuneStart — запустить авто-тюнер (полностью автоматическое
// применение). Уже идёт — errResp.
func (a *App) SmartTuneStart() map[string]interface{} {
	if err := a.smartTuneInit().Start("manual"); err != nil {
		return errResp(err.Error())
	}
	return okRespWithData(map[string]interface{}{"running": true})
}

// SmartTuneCancel — отменить прогон в любой фазе.
func (a *App) SmartTuneCancel() map[string]interface{} {
	a.smartTuneInit().Cancel()
	return okResp()
}

// SmartDnsReset — вернуть режим auto и применить рекомендацию тюнера из
// профиля оператора (рекомендации нет — последний применённый набор).
func (a *App) SmartDnsReset() map[string]interface{} {
	_, operator := a.zapret.ResolveAutoOperatorKey()
	rec := smarttune.RecommendedDns(a.cfg.DataDir(), operator)
	if len(rec) == 0 {
		rec = a.cfg.GetSmartDns().Applied
	}
	if len(rec) == 0 {
		return errResp("рекомендации DNS ещё нет — запустите авто-тюнер")
	}
	if err := a.smartDnsApply(rec); err != nil {
		return errResp(err.Error())
	}
	if err := a.cfg.SetSmartDns(config.SmartDnsState{Mode: config.SmartDnsModeAuto, Applied: rec}); err != nil {
		return errResp(err.Error())
	}
	a.log.Info("smarttune", "DNS reset to auto: "+strings.Join(rec, ", "))
	return okRespWithData(map[string]interface{}{"providers": rec})
}

// smartDnsApply — включить набор провайдеров через существующий путь
// (внутренний ToggleDnsProvider, без пометки «ручное изменение»).
func (a *App) smartDnsApply(ids []string) error {
	var errs []string
	for _, id := range ids {
		if res := a.toggleDnsProviderInternal(id, true, false); isErrorResp(res) {
			if msg, ok := res["error"].(string); ok {
				errs = append(errs, id+": "+msg)
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

// smartDnsRestoreAuto — восстановление рекомендации после перезагрузки
// (R11): режим auto — недостающие провайдеры рекомендации включаются
// через существующий путь. DNS-мастер выключен (ручное действие) — не
// трогаем. Вызывается из стартовой цепочки xboxdns.
func (a *App) smartDnsRestoreAuto() {
	sd := a.cfg.GetSmartDns()
	if sd.Mode != config.SmartDnsModeAuto {
		return
	}
	_, operator := a.zapret.ResolveAutoOperatorKey()
	rec := smarttune.RecommendedDns(a.cfg.DataDir(), operator)
	if len(rec) == 0 {
		rec = sd.Applied
	}
	if len(rec) == 0 {
		return
	}
	if !a.cfg.GetXboxDnsConfig().Enabled {
		return
	}
	missing := smartDnsMissing(rec, a.cfg.GetXboxDnsConfig().Providers)
	if len(missing) == 0 {
		return
	}
	if err := a.smartDnsApply(missing); err != nil {
		a.log.Warn("smarttune", "dns restore: "+err.Error())
		return
	}
	_ = a.cfg.SetSmartDns(config.SmartDnsState{Mode: config.SmartDnsModeAuto, Applied: rec})
	a.log.Info("smarttune", "dns auto restore: "+strings.Join(missing, ", "))
}

// ——————————————————————————— стартовый хук ———————————————————————————
// autoSmartTuneHook — в app_startup.go (цепочка старта).

// smartDnsMissing — недостающие провайдеры рекомендации (для восстановления
// после перезагрузки; чистая функция — покрывается тестом логики связки).
func smartDnsMissing(rec []string, enabled map[string]bool) []string {
	var missing []string
	for _, id := range rec {
		if !enabled[id] {
			missing = append(missing, id)
		}
	}
	return missing
}
