package smarttune

// Авто-режим SMART (спека foldin 07.12, T3): авто-пилот тюнера — фоновая
// горутина приложения. Порт логики exe-компонента (ZPUI-SmartTune.exe
// cmd/smarttune, выведен): такт по правилам smart_auto, плановый ретюн раз
// в retune_interval_hours, деградация при доступности ниже порога — не
// чаще раза в час, часы тишины [from,to) через полночь, старт сразу при
// плохом первом тике, гард «уже идёт». Решение — чистая функция
// (AutoDecide, покрыта тестами), запуск — тот же путь SmartTuneStart.

import (
	"time"

	"zpui/internal/config"
)

// AutoConfig — правила авто-режима (config.json smart_auto).
type AutoConfig struct {
	CheckIntervalMin    int
	RetuneIntervalHours int
	RetuneIfBelow       int
	QuietFrom           int
	QuietTo             int
}

// AutoConfigFrom — правила из секции конфига.
func AutoConfigFrom(c config.SmartAutoConfig) AutoConfig {
	qf, qt := 1, 7
	if len(c.QuietHours) == 2 {
		qf, qt = c.QuietHours[0], c.QuietHours[1]
	}
	return AutoConfig{
		CheckIntervalMin:    c.CheckIntervalMin,
		RetuneIntervalHours: c.RetuneIntervalHours,
		RetuneIfBelow:       c.RetuneIfBelow,
		QuietFrom:           qf,
		QuietTo:             qt,
	}
}

// QuietNow — внутри часов тишины [from,to) по локальному времени;
// from==to — окна тишины нет.
func QuietNow(from, to int, now time.Time) bool {
	if from == to {
		return false
	}
	h := now.Hour()
	if from < to {
		return h >= from && h < to
	}
	return h >= from || h < to // через полночь
}

// AutoState — факты одного такта (приложение поставляет из тех же
// источников, что питают mcpTrayState: кэш доступности и движка).
type AutoState struct {
	Now           time.Time
	Avail         int  // процент доступности (-1 — данных нет)
	EngineRunning bool // движок zapret должен работать — тюним только на нём
	TuneRunning   bool // гард «уже идёт»
	Suspended     bool // фоновые прогоны запрещены (экономный режим)
	LastRetune    time.Time
	First         bool // первый такт сессии
}

// AutoDecide — решение одного такта: пора ли перетюнить и почему.
// Порядок — как у exe-компонента: первый тик при деградации → плановый
// ретюн (по интервалу, независимо от доступности) → деградация (ниже
// порога, не чаще раза в час).
func AutoDecide(cfg AutoConfig, st AutoState) (bool, string) {
	if st.TuneRunning {
		return false, "tune already running"
	}
	if st.Suspended {
		return false, "suspended"
	}
	if !st.EngineRunning {
		return false, "engine not running"
	}
	if QuietNow(cfg.QuietFrom, cfg.QuietTo, st.Now) {
		return false, "quiet hours"
	}
	degraded := st.Avail >= 0 && st.Avail < cfg.RetuneIfBelow
	if st.First && degraded {
		return true, "startup degradation"
	}
	if !st.LastRetune.IsZero() && st.Now.Sub(st.LastRetune) >= time.Duration(cfg.RetuneIntervalHours)*time.Hour {
		return true, "scheduled retune"
	}
	if degraded && (st.LastRetune.IsZero() || st.Now.Sub(st.LastRetune) >= time.Hour) {
		return true, "availability below threshold"
	}
	return false, ""
}

// AutoOptions — зависимости авто-пилота от приложения (DI вместо импорта
// app-слоя, как у Options тюнера).
type AutoOptions struct {
	Rules   func() AutoConfig
	State   func() AutoState
	Start   func(reason string) error
	Stretch func(time.Duration) time.Duration // экономный режим (power.Stretch)
	Stopped <-chan struct{}
	Logf    func(format string, args ...interface{})
}

// RunAutoPilot — цикл авто-пилота; блокирует горутину до Stopped.
func RunAutoPilot(o AutoOptions) {
	first := true
	var lastRetune time.Time
	for {
		select {
		case <-o.Stopped:
			return
		default:
		}
		cfg := o.Rules()
		st := o.State()
		st.First = first
		// Время последнего удачного ретюна ведёт сам пилот (сессии):
		// приложение его не знает.
		if st.LastRetune.IsZero() {
			st.LastRetune = lastRetune
		}
		if st.Now.IsZero() {
			st.Now = time.Now()
		}
		if due, reason := AutoDecide(cfg, st); due {
			if err := o.Start(reason); err != nil {
				o.logf("авто-режим: запуск не состоялся (%s): %v", reason, err)
			} else {
				lastRetune = st.Now
				o.logf("авто-режим: ретюн (%s, доступность %d%%)", reason, st.Avail)
			}
		}
		first = false

		wait := time.Duration(cfg.CheckIntervalMin) * time.Minute
		if o.Stretch != nil {
			wait = o.Stretch(wait)
		}
		if wait < time.Second {
			wait = time.Second
		}
		t := time.NewTimer(wait)
		select {
		case <-o.Stopped:
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// logf — логгер в опциях необязателен: nil не должен ронять фоновый цикл.
func (o AutoOptions) logf(format string, args ...interface{}) {
	if o.Logf != nil {
		o.Logf(format, args...)
	}
}
