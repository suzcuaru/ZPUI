package smarttune

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"zpui/internal/config"
	"zpui/internal/zapret"
)

// Конвейер тюнера на точках подмены (Options.TestHooks): аудит, замер и
// применение — без движка, службы и реестра (T5.8 спеки
// 2026-12-07-smart-passport-files-redesign).

type measureCall struct {
	wave  int
	label string
	cfg   config.SmartConfig
}

type pipelineRig struct {
	mu       sync.Mutex
	audits   []map[string]bool
	measures []measureCall
	applyN   int
	applied  bool
	applyWhy string
	final    *config.SmartConfig
	done     map[string]interface{}
}

// fastRules — встроенные правила с нулевой паузой волн и двумя волнами:
// прогоны в тестах мгновенные.
func fastRules(t *testing.T, exeDir string) {
	t.Helper()
	var r Rules
	if err := json.Unmarshal(embeddedRules, &r); err != nil {
		t.Fatal(err)
	}
	r.Tuning.WavePauseSec = 0
	r.Tuning.MaxWaves = 2
	b, err := json.Marshal(&r)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exeDir, "rules.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	resetRulesCache()
	t.Cleanup(resetRulesCache)
}

// newRig — тюнер на хуках; audit получает номер вызова (0 — стартовый
// аудит, 1 — повторный на финальном конфиге).
func newRig(t *testing.T, audit func(n int) map[string]bool, measure func(wave int, label string, c config.SmartConfig) *zapret.SingleTestResult) (*pipelineRig, *Tuner, string) {
	t.Helper()
	dir := t.TempDir()
	fastRules(t, dir)
	cfg := config.Load(filepath.Join(dir, "config.json"), filepath.Join(dir, "zapret"))
	g := &pipelineRig{}
	tu := New(Options{
		Cfg:     cfg,
		Log:     testLog,
		DataDir: dir,
		ExeDir:  dir,
		Emit: func(event string, payload map[string]interface{}) {
			if event == "smart_tune:done" {
				g.mu.Lock()
				g.done = payload
				g.mu.Unlock()
			}
		},
		TestHooks: &TestHooks{
			Operator:    func() (string, string) { return "rostelecom", "AS12389" },
			EngineNext:  func() bool { return true },
			StoredScore: func() float64 { return 95 },
			Top:         func(int) []map[string]interface{} { return []map[string]interface{}{} },
			Audit: func(context.Context, *Rules) *Audit {
				g.mu.Lock()
				n := len(g.audits)
				g.audits = append(g.audits, nil)
				g.mu.Unlock()
				groups := audit(n)
				g.mu.Lock()
				g.audits[n] = groups
				g.mu.Unlock()
				return &Audit{Groups: groups}
			},
			Measure: func(c config.SmartConfig, wave int, label string) *zapret.SingleTestResult {
				g.mu.Lock()
				g.measures = append(g.measures, measureCall{wave: wave, label: label, cfg: c})
				g.mu.Unlock()
				return measure(wave, label, c)
			},
			Apply: func(final config.SmartConfig) (bool, *zapret.SmartPassport, string) {
				g.mu.Lock()
				defer g.mu.Unlock()
				g.applyN++
				f := final
				g.final = &f
				return g.applied, nil, g.applyWhy
			},
		},
	})
	return g, tu, dir
}

func runPipeline(t *testing.T, g *pipelineRig, tu *Tuner) map[string]interface{} {
	t.Helper()
	if err := tu.Start("manual"); err != nil {
		t.Fatalf("start: %v", err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for tu.Running() {
		if time.Now().After(deadline) {
			t.Fatalf("тюнер не завершился за 20 с; лог: %+v", tu.Status()["log"])
		}
		time.Sleep(5 * time.Millisecond)
	}
	res, _ := tu.Status()["last_result"].(map[string]interface{})
	if res == nil {
		t.Fatalf("нет last_result; лог: %+v", tu.Status()["log"])
	}
	return res
}

func (g *pipelineRig) measured(wave int) []measureCall {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []measureCall
	for _, m := range g.measures {
		if m.wave == wave {
			out = append(out, m)
		}
	}
	return out
}

func scored(s float64) *zapret.SingleTestResult {
	return &zapret.SingleTestResult{Passed: true, Pct: int(s), Score: s, Grade: "B"}
}

func failedMeasure() *zapret.SingleTestResult {
	return &zapret.SingleTestResult{Error: "сетевая ошибка", Score: -1}
}

func wavesOf(res map[string]interface{}) []config.SmartWaveInfo {
	raw, _ := res["waves"].([]config.SmartWaveInfo)
	return raw
}

// R13: база всегда замеряется вживую (волна 0), даже если сохранённый балл высок:
// score_before — живой замер, а не сохранённое значение.
func TestPipelineLiveBaselineBeatsStoredScore(t *testing.T) {
	g, tu, _ := newRig(t,
		func(n int) map[string]bool { return map[string]bool{} },
		func(wave int, _ string, _ config.SmartConfig) *zapret.SingleTestResult {
			if wave == 0 {
				return scored(70)
			}
			return scored(50)
		},
	)
	g.applied = true
	before := tu.o.Cfg.GetSmartConfig()
	res := runPipeline(t, g, tu)

	if calls := g.measured(0); len(calls) != 1 {
		t.Fatalf("волна 0 (живая база): замеров %d, хотим 1", len(calls))
	}
	if res["score_before"].(float64) != 70 {
		t.Fatalf("score_before = %v, хотим живой замер 70 (сохранённый 95 — только справка)", res["score_before"])
	}
	if res["improved"].(bool) || res["score_after"].(float64) != 70 {
		t.Fatalf("кандидаты хуже базы: improved=%v score_after=%v", res["improved"], res["score_after"])
	}
	// Не улучшили — применён стартовый конфиг, но применён обязательно.
	if g.applyN != 1 || g.final == nil || smartConfigKey(*g.final) != smartConfigKey(before) {
		t.Fatalf("гарантия финала: применений %d, финал %+v", g.applyN, g.final)
	}
}

// T5.1a: прогон без состоявшихся замеров не портит профиль оператора —
// лучший конфиг и балл профиля меняются только на замеренное в этом прогоне.
func TestPipelineRunWithoutMeasuresKeepsProfile(t *testing.T) {
	g, tu, dir := newRig(t,
		func(n int) map[string]bool { return map[string]bool{} },
		func(int, string, config.SmartConfig) *zapret.SingleTestResult { return failedMeasure() },
	)
	g.applied = true
	best := config.DefaultSmartConfig()
	best.BlobGameFake = false
	if err := ProfileSave(dir, "rostelecom", &Profile{Best: &best, BestScore: 92.2}); err != nil {
		t.Fatal(err)
	}
	res := runPipeline(t, g, tu)

	if res["score_before"].(float64) != -1 || res["score_after"].(float64) != -1 {
		t.Fatalf("замеров не было, а баллы %v → %v", res["score_before"], res["score_after"])
	}
	p := ProfileLoad(dir, "rostelecom")
	if p == nil || p.BestScore != 92.2 || p.Best == nil || smartConfigKey(*p.Best) != smartConfigKey(best) {
		t.Fatalf("профиль деградировал без замера: %+v", p)
	}
	if res["applied"].(bool) != true {
		t.Fatalf("гарантия финала: конфиг не трогали, но применили; applied=%v", res["applied"])
	}
}

// Лучший конфиг профиля оператора идёт кандидатом волны 1 и, выиграв,
// становится финалом; профиль обновляется на замеренное.
func TestPipelineProfileBestIsWave1Candidate(t *testing.T) {
	best := config.DefaultSmartConfig()
	best.GooglevideoRepeats = best.GooglevideoRepeats + 4
	g, tu, dir := newRig(t,
		func(n int) map[string]bool { return map[string]bool{} },
		func(wave int, _ string, c config.SmartConfig) *zapret.SingleTestResult {
			switch {
			case wave == 0:
				return scored(70)
			case smartConfigKey(c) == smartConfigKey(best):
				return scored(93)
			}
			return scored(60)
		},
	)
	g.applied = true
	if err := ProfileSave(dir, "rostelecom", &Profile{Best: &best, BestScore: 90}); err != nil {
		t.Fatal(err)
	}
	res := runPipeline(t, g, tu)

	found := false
	for _, m := range g.measured(1) {
		if m.label == "профиль оператора" && smartConfigKey(m.cfg) == smartConfigKey(best) {
			found = true
		}
	}
	if !found {
		t.Fatalf("профиль оператора не пошёл кандидатом волны 1: %+v", g.measured(1))
	}
	if !res["improved"].(bool) || res["score_after"].(float64) != 93 {
		t.Fatalf("профиль выиграл: improved=%v score_after=%v", res["improved"], res["score_after"])
	}
	if g.final == nil || smartConfigKey(*g.final) != smartConfigKey(best) {
		t.Fatalf("финал не конфиг профиля: %+v", g.final)
	}
	p := ProfileLoad(dir, "rostelecom")
	if p == nil || p.BestScore != 93 || p.Best == nil || smartConfigKey(*p.Best) != smartConfigKey(best) {
		t.Fatalf("профиль не обновился на замеренный конфиг: %+v", p)
	}
}

// R14: blocks_remain/blocked — по повторному аудиту на финальном конфиге,
// а не по стартовому.
func TestPipelineBlocksRemainFromReaudit(t *testing.T) {
	blocked := map[string]bool{GroupQUIC: true}
	for _, tc := range []struct {
		name         string
		start, final map[string]bool
		wantRemain   bool
	}{
		{"блок ушёл после настройки", blocked, map[string]bool{}, false},
		{"блок остался", blocked, blocked, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, tu, _ := newRig(t,
				func(n int) map[string]bool {
					if n == 0 {
						return tc.start
					}
					return tc.final
				},
				func(wave int, _ string, _ config.SmartConfig) *zapret.SingleTestResult {
					return scored(80)
				},
			)
			g.applied = true
			res := runPipeline(t, g, tu)

			if len(g.audits) != 2 {
				t.Fatalf("аудитов %d, хотим 2 (стартовый + повторный на финале)", len(g.audits))
			}
			if res["blocks_remain"].(bool) != tc.wantRemain {
				t.Fatalf("blocks_remain = %v, хотим %v по повторному аудиту", res["blocks_remain"], tc.wantRemain)
			}
		})
	}
}

// R15: сводка волн — реально замеренные попытки и лучший балл каждой волны
// (не зашитая единица); та же сводка — в профиле и в smart.json.
func TestPipelineWavesSummaryIsHonest(t *testing.T) {
	g, tu, dir := newRig(t,
		func(n int) map[string]bool {
			return map[string]bool{GroupQUIC: true, GroupGooglevideo: true, GroupYoutubeWeb: true}
		},
		func(wave int, _ string, _ config.SmartConfig) *zapret.SingleTestResult {
			if wave == 0 {
				return scored(70)
			}
			return scored(75)
		},
	)
	g.applied = true
	res := runPipeline(t, g, tu)

	waves := wavesOf(res)
	if len(waves) == 0 || waves[0].Wave != 0 || waves[0].Attempts != 1 {
		t.Fatalf("волна 0 в сводке: %+v", waves)
	}
	multi := false
	for _, w := range waves {
		if w.Attempts != len(g.measured(w.Wave)) {
			t.Errorf("волна %d: attempts=%d, замеров было %d", w.Wave, w.Attempts, len(g.measured(w.Wave)))
		}
		if w.Wave > 0 && w.Attempts > 1 {
			multi = true
		}
	}
	if !multi {
		t.Fatalf("сводка не отличает волны с несколькими замерами: %+v", waves)
	}
	p := ProfileLoad(dir, "rostelecom")
	if p == nil || len(p.Waves) != len(waves) {
		t.Fatalf("волны профиля не совпадают со сводкой: %+v vs %+v", p, waves)
	}
	tl := tu.o.Cfg.SmartTuneLastResult()
	if tl == nil || len(tl.Waves) != len(waves) {
		t.Fatalf("smart.json tuner_last.waves не совпадает со сводкой: %+v", tl)
	}
}

// R16: финал не применился — событие done с applied:false и причина в
// результате (движок не остаётся молча на последнем кандидате).
func TestPipelineFailedFinalApplyReported(t *testing.T) {
	g, tu, _ := newRig(t,
		func(n int) map[string]bool { return map[string]bool{} },
		func(wave int, _ string, _ config.SmartConfig) *zapret.SingleTestResult { return scored(70) },
	)
	g.applied = false
	g.applyWhy = "apply: движок не встал"
	res := runPipeline(t, g, tu)

	if res["applied"].(bool) != false {
		t.Fatalf("applied = %v, хотим false", res["applied"])
	}
	if g.done == nil || g.done["applied"] != false {
		t.Fatalf("событие smart_tune:done не унесло applied:false: %+v", g.done)
	}
	if _, ok := res["run_id"].(string); !ok || res["run_id"] == "" {
		t.Fatalf("в результате нет run_id: %+v", res)
	}
}
