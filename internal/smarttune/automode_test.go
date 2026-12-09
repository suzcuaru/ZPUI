package smarttune

import (
	"testing"
	"time"
)

func autoCfg() AutoConfig {
	return AutoConfig{CheckIntervalMin: 15, RetuneIntervalHours: 48, RetuneIfBelow: 70, QuietFrom: 1, QuietTo: 7}
}

func TestQuietNow(t *testing.T) {
	day := time.Date(2026, 12, 7, 14, 0, 0, 0, time.Local)
	night := time.Date(2026, 12, 7, 3, 0, 0, 0, time.Local)
	edgeFrom := time.Date(2026, 12, 7, 1, 0, 0, 0, time.Local)
	edgeTo := time.Date(2026, 12, 7, 7, 0, 0, 0, time.Local)

	if QuietNow(1, 7, day) {
		t.Fatal("day must not be quiet")
	}
	if !QuietNow(1, 7, night) {
		t.Fatal("3am must be quiet")
	}
	if !QuietNow(1, 7, edgeFrom) {
		t.Fatal("from-boundary inclusive")
	}
	if QuietNow(1, 7, edgeTo) {
		t.Fatal("to-boundary exclusive")
	}
	// Через полночь [22,6): 23 и 2 — тихо, 12 — нет.
	if !QuietNow(22, 6, time.Date(2026, 12, 7, 23, 0, 0, 0, time.Local)) ||
		!QuietNow(22, 6, time.Date(2026, 12, 7, 2, 0, 0, 0, time.Local)) {
		t.Fatal("overnight window broken")
	}
	if QuietNow(22, 6, time.Date(2026, 12, 7, 12, 0, 0, 0, time.Local)) {
		t.Fatal("noon must not be quiet in overnight window")
	}
	if QuietNow(5, 5, time.Date(2026, 12, 7, 5, 0, 0, 0, time.Local)) {
		t.Fatal("from==to means no quiet window")
	}
}

func TestAutoDecideMatrix(t *testing.T) {
	cfg := autoCfg()
	base := time.Date(2026, 12, 7, 14, 0, 0, 0, time.Local)
	// healthy — живой движок, хорошая доступность, вне тишины.
	healthy := func(avail int) AutoState {
		return AutoState{Now: base, Avail: avail, EngineRunning: true}
	}

	if due, _ := AutoDecide(cfg, healthy(90)); due {
		t.Fatal("healthy system must not retune")
	}
	if due, _ := AutoDecide(cfg, healthy(70)); due {
		t.Fatal("avail==threshold is not degradation")
	}
	if due, _ := AutoDecide(cfg, healthy(-1)); due {
		t.Fatal("no availability data must not retune")
	}

	st := healthy(90)
	st.TuneRunning = true
	if due, reason := AutoDecide(cfg, st); due || reason != "tune already running" {
		t.Fatalf("running guard: due=%v reason=%q", due, reason)
	}

	st = healthy(90)
	st.Now = time.Date(2026, 12, 7, 3, 0, 0, 0, time.Local)
	if due, reason := AutoDecide(cfg, st); due || reason != "quiet hours" {
		t.Fatalf("quiet hours: due=%v reason=%q", due, reason)
	}

	st = healthy(90)
	st.EngineRunning = false
	if due, reason := AutoDecide(cfg, st); due || reason != "engine not running" {
		t.Fatalf("engine guard: due=%v reason=%q", due, reason)
	}

	// Первый тик при деградации — сразу.
	st = healthy(50)
	st.First = true
	if due, reason := AutoDecide(cfg, st); !due || reason != "startup degradation" {
		t.Fatalf("first tick: due=%v reason=%q", due, reason)
	}
	// Деградация не на первом такте: недавно ретюнили — ждём (1ч гард).
	st = healthy(50)
	st.LastRetune = base.Add(-30 * time.Minute)
	if due, _ := AutoDecide(cfg, st); due {
		t.Fatal("degradation within an hour must wait")
	}
	// Деградация после часа — внеочередной ретюн.
	st = healthy(50)
	st.LastRetune = base.Add(-2 * time.Hour)
	if due, reason := AutoDecide(cfg, st); !due || reason != "availability below threshold" {
		t.Fatalf("degradation: due=%v reason=%q", due, reason)
	}
	// Плановый ретюн по интервалу (даже при хорошей доступности).
	st = healthy(95)
	st.LastRetune = base.Add(-48 * time.Hour)
	if due, reason := AutoDecide(cfg, st); !due || reason != "scheduled retune" {
		t.Fatalf("scheduled: due=%v reason=%q", due, reason)
	}
}

// Экономный режим: фоновые прогоны запрещены — даже деградация не запускает
// тюнер, Start не зовётся вовсе.
func TestRunAutoPilotSuspendedNeverStarts(t *testing.T) {
	for _, suspended := range []bool{false, true} {
		stopped := make(chan struct{})
		starts := 0
		RunAutoPilot(AutoOptions{
			Rules: autoCfg,
			State: func() AutoState {
				close(stopped) // один такт, затем стоп
				return AutoState{
					Now: time.Date(2026, 12, 7, 14, 0, 0, 0, time.Local),
					Avail: 30, EngineRunning: true, Suspended: suspended,
				}
			},
			Start:   func(string) error { starts++; return nil },
			Stopped: stopped,
		})
		if suspended && starts != 0 {
			t.Fatalf("suspended: тюнер запущен %d раз", starts)
		}
		if !suspended && starts != 1 {
			t.Fatalf("деградация без запрета: ожидался 1 запуск, got %d", starts)
		}
	}
}
