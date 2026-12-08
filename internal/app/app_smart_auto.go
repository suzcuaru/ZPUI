package app

import (
	"fmt"

	"zpui/internal/power"
	"zpui/internal/smarttune"
)

// Авто-режим SMART на App (спека foldin 07.12, T3/R6): авто-пилот тюнера —
// фоновая горутина приложения вместо exe-компонента ZPUI-SmartTune.exe
// (выведен). Доступность/движок — из тех же источников, что питают
// mcpTrayState (кэш App); запуск — тот же SmartTuneStart-путь
// (smartTuneInit + Guard); события smart_tune:* и так идут в UI.

// startSmartAuto — точка старта авто-пилота (рядом с autoSmartTuneHook,
// который остаётся: первый прогон без профиля оператора).
func (a *App) startSmartAuto() {
	smarttune.RunAutoPilot(smarttune.AutoOptions{
		Rules: func() smarttune.AutoConfig {
			return smarttune.AutoConfigFrom(a.cfg.GetSmartAuto())
		},
		State: func() smarttune.AutoState {
			return smarttune.AutoState{
				Avail:         a.GetCachedResourcePercent(),
				EngineRunning: a.EngineState() == "running",
				TuneRunning:   a.smartTuneInit().Running(),
				// Экономный режим: фоновые прогоны с замерами не стартуем.
				Suspended: power.Active(),
			}
		},
		Start: func(reason string) error {
			return a.smartTuneInit().Start(reason)
		},
		Stretch: power.Stretch,
		Stopped: a.stopCh,
		Logf: func(format string, args ...interface{}) {
			a.log.Info("smarttune", fmt.Sprintf(format, args...))
		},
	})
}

// smartTuneRunning — идёт ли прогон тюнера SMART. Гард автосмены: замеры
// тюнера перестанавливают службу под кандидатов, и автосмена посреди
// прогона уводила рабочую стратегию на другую (эпизод 02:06 07.12).
func (a *App) smartTuneRunning() bool {
	return a.smartTuneInit().Running()
}

// smartAutoCancelAtShutdown — отмена идущего прогона при завершении
// приложения (замеры движка не должны переживать shutdown).
func (a *App) smartAutoCancelAtShutdown() {
	if a.smartTune != nil {
		a.smartTune.Cancel()
	}
}
