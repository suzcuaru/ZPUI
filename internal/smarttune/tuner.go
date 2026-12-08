package smarttune

import (
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"zpui/internal/config"
	"zpui/internal/database"
	"zpui/internal/logger"
	"zpui/internal/power"
	"zpui/internal/zapret"
)

// Авто-тюнер SMART (спека 2026-12-06, R4; пересмотр 2026-12-07, R13–R17):
// конвейер с фазами анализ → аудит → генерация кандидатов → замер волн
// (≤3, само-коррекция) → фиксация. Полностью автоматическое применение без
// подтверждений. База сравнения всегда замеряется вживую в том же прогоне
// (волна 0); blocks_remain/blocked — по повторному аудиту на финальном
// конфиге; сводка волн — реальные числа замеров; лучший конфиг профиля —
// кандидат волны 1; профиль меняется только замеренными конфигурациями;
// в любой развязке движок и файл приводятся к финальному конфигу.
//
// Гонки: замер каждой попытки идёт через zapret.TestSingleStrategy
// (гвард beginAutoTest + применение штатным SetStrategy), фоновые
// EnsureCustomStrategy на время волн не конкурируют — файл перестраивает
// только тюнер, применение — под мьютексом менеджера (applyMu).

// LogEntry — строка живого лога (событие smart_tune:log и статус).
type LogEntry struct {
	TS  string `json:"ts"`
	Msg string `json:"msg"`
}

// Attempt — исход одной попытки (кандидат волны).
type Attempt struct {
	Wave    int
	Label   string
	Config  config.SmartConfig
	Hash    string
	Result  *zapret.SingleTestResult
	Score   float64
	Before  float64
	Outcome string
}

// waveStat — честный итог волны: сколько попыток реально замерено и их лучший балл.
type waveStat struct {
	attempts int
	best     float64
	has      bool
}

// TestHooks — точки подмены юнит-тестов конвейера (nil поле = боевой путь
// через Mgr/сеть). Покрывают оператора, гейт zapret2, аудит, замер,
// применение финала, сохранённый балл и топ стратегий — тесты гоняют
// конвейер без обращения к реальной службе и движку.
type TestHooks struct {
	Operator    func() (canonKey, asn string)
	EngineNext  func() bool
	Audit       func(ctx context.Context, rules *Rules) *Audit
	Measure     func(cfg config.SmartConfig, wave int, label string) *zapret.SingleTestResult
	Apply       func(final config.SmartConfig) (applied bool, passport *zapret.SmartPassport, reason string)
	StoredScore func() float64
	Top         func(limit int) []map[string]interface{}
	Inventory   func() []config.SmartBlobInfo
}

// Options — зависимости тюнера от приложения (внедрение вместо импорта:
// smarttune не должен тянуть Wails-runtime и app-слой).
type Options struct {
	Cfg     *config.Config
	Mgr     *zapret.Manager
	Log     *logger.Logger
	DataDir string
	ExeDir  string
	// Emit — отправка событий smart_tune:* во фронтенд.
	Emit func(event string, payload map[string]interface{})
	// ApplyDns — включение рекомендованного набора DNS-провайдеров через
	// СУЩЕСТВУЮЩИЙ путь (внутренний ToggleDnsProvider без пометки «юзер»).
	ApplyDns func(ids []string) error
	// Guard — внешние гарды запуска (подбор/применение идут — отказ).
	Guard func() error
	// TestHooks — подмены юнит-тестов (боевой код не задаёт).
	TestHooks *TestHooks
}

// Tuner — состояние и конвейер.
type Tuner struct {
	o       Options
	mu      sync.Mutex
	running bool
	cancel  context.CancelFunc

	phase       string
	phaseIndex  int
	phasesTotal int
	progress    int
	logs        []LogEntry
	lastResult  map[string]interface{}
}

const phasesTotal = 5

// New — тюнер приложения.
func New(o Options) *Tuner {
	return &Tuner{o: o}
}

func (t *Tuner) hooks() *TestHooks { return t.o.TestHooks }

// Running — идёт ли прогон.
func (t *Tuner) Running() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.running
}

// smartConfigKey — хеш конфига (дедуп кандидатов, сэмплы, профиль).
// freeze_probe не входит: тестовая опция не меняет стратегию.
func smartConfigKey(c config.SmartConfig) string {
	c.FreezeProbe = nil
	b, _ := json.Marshal(&c)
	sum := sha1.Sum(b)
	return hex.EncodeToString(sum[:])
}

func (t *Tuner) logf(format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	t.mu.Lock()
	t.logs = append(t.logs, LogEntry{TS: time.Now().Format("15:04:05"), Msg: msg})
	if len(t.logs) > 200 {
		t.logs = t.logs[len(t.logs)-200:]
	}
	t.mu.Unlock()
	t.o.Log.Info("smarttune", msg)
	t.emit("smart_tune:log", map[string]interface{}{"msg": msg})
}

func (t *Tuner) emit(event string, payload map[string]interface{}) {
	if t.o.Emit != nil {
		t.o.Emit(event, payload)
	}
}

func (t *Tuner) setProgress(pct int) {
	if pct > 100 {
		pct = 100
	}
	t.mu.Lock()
	t.progress = pct
	t.mu.Unlock()
}

func (t *Tuner) setPhase(ctx context.Context, phase string, idx int, title, detail string) bool {
	t.mu.Lock()
	t.phase = phase
	t.phaseIndex = idx
	t.mu.Unlock()
	t.emit("smart_tune:phase", map[string]interface{}{
		"phase": phase, "phase_index": idx, "phases_total": phasesTotal,
		"title": title, "detail": detail,
	})
	return ctx.Err() == nil
}

// Start — запустить тюнер. Повторный запуск во время работы запрещён.
func (t *Tuner) Start(reason string) error {
	t.mu.Lock()
	if t.running {
		t.mu.Unlock()
		return fmt.Errorf("авто-тюнер уже идёт")
	}
	if t.o.Guard != nil {
		if err := t.o.Guard(); err != nil {
			t.mu.Unlock()
			return err
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.running = true
	t.cancel = cancel
	t.phase = ""
	t.phaseIndex = 0
	t.progress = 0
	t.lastResult = nil
	t.mu.Unlock()

	go func() {
		defer func() {
			if r := recover(); r != nil {
				t.o.Log.Error("smarttune", fmt.Sprintf("PANIC: %v", r))
				t.emit("smart_tune:error", map[string]interface{}{"message": fmt.Sprintf("внутренняя ошибка тюнера: %v", r)})
			}
			t.finishRun()
		}()
		t.run(ctx, reason)
	}()
	return nil
}

// Cancel — отмена в любой фазе (плюс гашение текущего замера движка).
func (t *Tuner) Cancel() {
	t.mu.Lock()
	cancel := t.cancel
	t.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if t.o.Mgr != nil {
		t.o.Mgr.CancelAutoTest()
	}
}

func (t *Tuner) finishRun() {
	t.mu.Lock()
	t.running = false
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	t.mu.Unlock()
}

// Status — карта статуса по контракту фронта (SmartTuneStatus).
// last_result переживает перезапуск: в памяти пусто — берётся из smart.json.
func (t *Tuner) Status() map[string]interface{} {
	t.mu.Lock()
	defer t.mu.Unlock()
	logs := make([]LogEntry, len(t.logs))
	copy(logs, t.logs)
	out := map[string]interface{}{
		"status":       "ok",
		"running":      t.running,
		"phase":        t.phase,
		"phase_index":  t.phaseIndex,
		"phases_total": phasesTotal,
		"progress":     t.progress,
		"log":          logs,
	}
	// По-групповая картина для модалки (R6/R8) — из последнего прогона.
	groups := []GroupStatus{}
	workingGroups, totalGroups := 0, 0
	if t.lastResult != nil {
		if g, ok := t.lastResult["groups"].([]GroupStatus); ok {
			groups = g
		}
		if v, ok := t.lastResult["working_groups"].(int); ok {
			workingGroups = v
		}
		if v, ok := t.lastResult["total_groups"].(int); ok {
			totalGroups = v
		}
	}
	out["groups"] = groups
	out["working_groups"] = workingGroups
	out["total_groups"] = totalGroups
	if t.lastResult != nil {
		out["last_result"] = t.lastResult
	} else if t.o.Cfg != nil {
		if tl := t.o.Cfg.SmartTuneLastResult(); tl != nil {
			out["last_result"] = map[string]interface{}{
				"ok":           true,
				"restored":     true,
				"at":           tl.At,
				"reason":       tl.Reason,
				"score_before": tl.ScoreBefore,
				"score_after":  tl.ScoreAfter,
				"improved":     tl.Improved,
				"applied":      tl.Applied,
				"waves":        tl.Waves,
			}
		}
	}
	return out
}

// ——————————————————————————— конвейер ———————————————————————————

func (t *Tuner) run(ctx context.Context, reason string) {
	rules, rulesSrc := LoadRules(t.o.ExeDir)
	if len(rules.AuditTargets) == 0 {
		t.fail("конфигурация правил тюнера недоступна")
		return
	}
	budget := time.Duration(rules.Tuning.RunTimeoutMin) * time.Minute
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	runID := newRunID()
	t.setProgress(3)

	// — Фаза 1: анализ —
	if !t.setPhase(ctx, "analyze", 1, "Анализ", reason) {
		return
	}
	canonOp, asn := t.operatorKeys()
	if !t.engineNext() {
		t.fail("тюнер работает только на движке zapret2")
		return
	}
	profile := ProfileLoad(t.o.DataDir, canonOp)
	configBefore := t.o.Cfg.GetSmartConfig()
	stored := t.storedScore()
	t.logf("Оператор: %s (ASN %s)", canonOp, asn)
	t.logf("Правила: %s (v%d), прогон %s", rulesSrc, rules.Version, runID)
	if profile != nil {
		t.logf("Профиль оператора есть: лучший балл %.0f", profile.BestScore)
	} else {
		t.logf("Профиля оператора нет — тюнер обучается с нуля")
	}
	if stored >= 0 {
		t.logf("Сохранённый балл SMART: %.0f (справочно — база замеряется вживую в этом прогоне)", stored)
	} else {
		t.logf("Сохранённого балла SMART нет — база замеряется вживую")
	}
	t.setProgress(8)
	if ctx.Err() != nil {
		return
	}

	// — Фаза 2: аудит —
	if !t.setPhase(ctx, "audit", 2, "Аудит блокировок", "ключевые ресурсы, прямой и обход") {
		return
	}
	audit := t.runAudit(ctx, rules)
	if ctx.Err() != nil {
		return
	}
	var blockedNames []string
	for g, on := range audit.Groups {
		if on {
			blockedNames = append(blockedNames, g)
		}
	}
	sort.Strings(blockedNames)
	if len(blockedNames) == 0 {
		t.logf("Аудит: блокировок ключевых групп не найдено")
	} else {
		t.logf("Аудит: заблокированы группы: %s", joinStrings(blockedNames, ", "))
	}
	if audit.DnsPoisoned {
		t.logf("Аудит: обнаружена DNS-подмена YouTube — попадёт в рекомендацию DNS")
	}
	t.setProgress(20)
	if ctx.Err() != nil {
		return
	}

	// — Фаза 3: генерация кандидатов —
	if !t.setPhase(ctx, "generate", 3, "Генерация кандидатов", "мутации под вектор блокировок") {
		return
	}
	// Старт всегда от текущего конфига; лучший конфиг профиля оператора,
	// если он отличается, идёт отдельным кандидатом волны 1 (T5.1a).
	start := configBefore
	wave1 := make([]candidate, 0, 8)
	if profile != nil && profile.Best != nil && candidateKey(*profile.Best) != candidateKey(configBefore) {
		wave1 = append(wave1, candidate{cfg: *profile.Best, label: "профиль оператора"})
		t.logf("Лучший конфиг профиля добавлен кандидатом волны 1")
	}
	wave1 = append(wave1, GenWave1(rules, start, audit)...)
	wave1 = append(wave1, GenWave1FileAlternatives(rules, start, audit, t.inventoryBlobs())...)
	t.logf("Кандидаты волны 1: %d", len(wave1))
	t.setProgress(25)
	if ctx.Err() != nil {
		return
	}

	// — Фаза 4: волны замеров —
	if !t.setPhase(ctx, "waves", 4, "Замеры", "кандидаты волнами, само-коррекция") {
		return
	}

	// База (волна 0) всегда замеряется вживую (R13), независимо от
	// сохранённого балла — тот остаётся справочной строкой лога.
	stats := map[int]*waveStat{}
	t.measure(ctx, candidate{cfg: configBefore, label: "текущий конфиг"}, 0, 0, canonOp, asn, audit, rules, stats)
	baseline := -1.0
	best := &Attempt{Wave: 0, Label: "текущий", Config: configBefore, Hash: smartConfigKey(configBefore), Score: -1, Outcome: "base"}
	if s := stats[0]; s != nil && s.has {
		baseline = s.best
		best = &Attempt{Wave: 0, Label: "текущий", Config: configBefore, Hash: smartConfigKey(configBefore), Score: baseline, Outcome: "base"}
		t.logf("База (живой замер): %.0f", baseline)
	} else {
		t.logf("Живой замер базы не состоялся — сравнение по кандидатам без базы")
	}

	tried := map[string]bool{candidateKey(best.Config): true}
	lastBest := best
	measuredBest := best
	if best.Score >= 0 {
		measuredBest = best
	}
	improved := false
	waveProgressFrom, waveProgressTo := 25, 85

	for wave := 1; wave <= rules.Tuning.MaxWaves; wave++ {
		if ctx.Err() != nil {
			break
		}
		var cands []candidate
		if wave == 1 {
			cands = wave1
		} else {
			cands = GenCorrection(rules, best.Config, audit, lastBest, t.inventoryBlobs())
		}
		fresh := make([]candidate, 0, len(cands))
		for _, c := range cands {
			if !tried[candidateKey(c.cfg)] {
				fresh = append(fresh, c)
			}
		}
		if len(fresh) == 0 {
			t.logf("Волна %d: новых кандидатов нет — само-коррекция исчерпана", wave)
			break
		}
		if len(fresh) > rules.Tuning.CandidatesPerWave {
			fresh = fresh[:rules.Tuning.CandidatesPerWave]
		}
		t.logf("Волна %d/%d: %d попыток", wave, rules.Tuning.MaxWaves, len(fresh))

		waveBest := lastBest
		for i, c := range fresh {
			if ctx.Err() != nil {
				break
			}
			att := t.measure(ctx, c, wave, baseline, canonOp, asn, audit, rules, stats)
			if att == nil {
				continue
			}
			tried[candidateKey(c.cfg)] = true
			if candidateBetter(att, measuredBest, rules, 0) {
				measuredBest = att
			}
			if candidateBetter(att, best, rules, rules.Tuning.MinImprove) {
				best = att
				att.Outcome = "improved"
				lastBest = att
				improved = true
				t.logf("Волна %d: лучше — %.0f (было %.0f): %s", wave, att.Score, baseline, c.label)
			} else if att.Result != nil && att.Result.Error == "" {
				if candidateBetter(att, waveBest, rules, 0) {
					waveBest = att
				}
			}
			per := (waveProgressTo - waveProgressFrom) / maxInt(rules.Tuning.MaxWaves, 1)
			done := (wave - 1) * per
			part := per * (i + 1) / maxInt(len(fresh), 1)
			t.setProgress(waveProgressFrom + done + part)
		}
		// Само-коррекция мутирует лучшего этой волны (не общего best) —
		// «поправить свои ошибки» смотрит на свежий результат.
		if waveBest.Score > lastBest.Score {
			lastBest = waveBest
		}
		if ctx.Err() != nil {
			break
		}
		sleepCtx(ctx, time.Duration(power.Stretch(time.Duration(rules.Tuning.WavePauseSec)*time.Second)))
	}
	if ctx.Err() != nil {
		t.cancelled(configBefore)
		return
	}
	t.setProgress(85)

	// — Фаза 5: фиксация —
	if !t.setPhase(ctx, "finalize", 5, "Фиксация", "применение лучшего, DNS, профиль") {
		return
	}
	final := best.Config
	if best.Score < 0 {
		// Ни база, ни кандидаты не замерились — конфиг не трогаем, но файл и
		// движок всё равно приводим к текущему конфигу (гарантия финала).
		final = configBefore
	}
	finalJSON, _ := json.Marshal(final)
	applied, passport, applyReason := t.applyFinal(final)
	t.logf("Итог: %s (балл %.0f)", map[bool]string{true: "улучшение применено", false: "улучшений не найдено — остаёмся на текущем"}[improved], best.Score)
	if !applied {
		t.logf("Финал НЕ применён: %s", applyReason)
		t.o.Log.Warn("smarttune", "applyFinal failed: "+applyReason)
	}

	// R14: повторный аудит на финальном конфиге — blocks_remain/blocked по нему.
	auditFinal := audit
	if ctx.Err() == nil {
		auditFinal = t.runAudit(ctx, rules)
	}
	blocksRemain := false
	for _, on := range auditFinal.Groups {
		if on {
			blocksRemain = true
			break
		}
	}

	dnsRec := recommendDns(rules, auditFinal, t.o.Cfg)
	waves := wavesSummary(rules, stats)

	// Профиль оператора: волны — честные числа замеров; лучший конфиг и
	// балл профиля меняются ТОЛЬКО на конфигурацию, замеренную в текущем
	// прогоне, и только если она лучше сохранённой (T5.1a: прогоны без
	// кандидатов профиль не портят).
	p := profile
	if p == nil {
		p = &Profile{}
	}
	p.Priors = priorsOf(final)
	p.DnsRecommendation = dnsRec
	outcome := map[bool]string{true: "improved", false: "kept"}[improved]
	for _, w := range waves {
		ws := WaveSummary{Wave: w.Wave, Attempts: w.Attempts, BestScore: w.BestScore}
		if w.Wave == best.Wave {
			ws.Outcome = outcome
		}
		p.Waves = append(p.Waves, ws)
	}
	if measuredBest != nil && measuredBest.Score >= 0 && measuredBest.Score > p.BestScore {
		cfgCopy := measuredBest.Config
		p.Best = &cfgCopy
		p.BestScore = measuredBest.Score
	}
	if err := ProfileSave(t.o.DataDir, canonOp, p); err != nil {
		t.o.Log.Warn("smarttune", "profile save: "+err.Error())
	} else {
		t.logf("Профиль оператора обновлён: providers/%s", OperatorSlug(mustCanon(canonOp)))
	}

	// Сводка прогона — в smart.json (переживает перезапуск, R15).
	_ = t.o.Cfg.SetSmartTuneLast(config.SmartTuneLast{
		At:          time.Now().Format(time.RFC3339),
		Reason:      reason,
		ScoreBefore: baseline,
		ScoreAfter:  best.Score,
		Improved:    improved,
		Applied:     applied,
		Waves:       waves,
	})

	// DNS-рекомендация: режим auto — включить набор (перезапись user-режима
	// запрещена), набор фиксируется в config.smart_dns.
	if len(dnsRec) > 0 {
		sd := t.o.Cfg.GetSmartDns()
		if sd.Mode == config.SmartDnsModeAuto {
			if t.o.ApplyDns != nil {
				if err := t.o.ApplyDns(dnsRec); err != nil {
					t.o.Log.Warn("smarttune", "apply dns: "+err.Error())
					t.logf("DNS-рекомендация не применилась: %v", err)
				} else {
					_ = t.o.Cfg.SetSmartDns(config.SmartDnsState{Mode: config.SmartDnsModeAuto, Applied: dnsRec})
					t.logf("DNS: включён рекомендованный набор (%s)", joinStrings(dnsRec, ", "))
				}
			}
		} else {
			t.logf("DNS: режим user — рекомендация сохранена в профиль без применения")
		}
	}

	t.setProgress(100)
	strategiesTop := t.topStrategies(5)
	groupStatuses := auditFinal.GroupStatuses
	if groupStatuses == nil {
		groupStatuses = []GroupStatus{}
	}
	t.mu.Lock()
	t.lastResult = map[string]interface{}{
		"ok":                 true,
		"run_id":             runID,
		"config_before":      json.RawMessage(configJSONOf(configBefore)),
		"config_after":       json.RawMessage(finalJSON),
		"config_before_hash": smartConfigKey(configBefore),
		"config_after_hash":  smartConfigKey(final),
		"improved":           improved,
		"score_before":       baseline,
		"score_after":        best.Score,
		"blocked":            auditFinal.Hosts,
		"blocks_remain":      blocksRemain,
		"strategies_top":     strategiesTop,
		"applied":            applied,
		"dns_recommended":    dnsRec,
		"waves":              waves,
		"passport":           passportMap(passport),
		"groups":             groupStatuses,
		"working_groups":     auditFinal.WorkingGroups,
		"total_groups":       auditFinal.TotalGroups,
	}
	last := t.lastResult
	t.mu.Unlock()
	t.emit("smart_tune:done", last)
}

// measure — одна попытка: конфиг → перестройка файла → применение → быстрый
// тест (freeze/video/avail); сэмпл — на каждую попытку (R4c). Замер,
// состоявшийся физически (Result != nil), попадает в честную сводку волны.
func (t *Tuner) measure(ctx context.Context, c candidate, wave int, baseline float64, operator, asn string, audit *Audit, rules *Rules, stats map[int]*waveStat) *Attempt {
	if ctx.Err() != nil {
		return nil
	}
	t.logf("Волна %d: %s", wave, c.label)
	att := &Attempt{Wave: wave, Label: c.label, Config: c.cfg, Hash: smartConfigKey(c.cfg), Before: baseline, Score: -1, Outcome: "failed"}

	if err := t.o.Cfg.SetSmartConfig(c.cfg); err != nil {
		att.Outcome = "invalid"
		t.logf("Волна %d: конфиг не прошёл валидацию: %v", wave, err)
		t.saveSample(att, operator, asn, audit, nil)
		return att
	}

	var res *zapret.SingleTestResult
	if h := t.hooks(); h != nil && h.Measure != nil {
		res = h.Measure(c.cfg, wave, c.label)
	} else if t.o.Mgr != nil {
		t.o.Mgr.SetSmartWriteReason(config.SmartBuildReasonTuner)
		var err error
		res, err = t.o.Mgr.TestSingleStrategy(zapret.CustomStrategyFileName)
		t.o.Mgr.SetSmartWriteReason("")
		if err != nil {
			att.Outcome = "busy"
			t.logf("Волна %d: замер не состоялся: %v", wave, err)
			t.saveSample(att, operator, asn, audit, nil)
			return att
		}
	} else {
		att.Outcome = "busy"
		t.saveSample(att, operator, asn, audit, nil)
		return att
	}
	att.Result = res
	att.Score = res.Score
	recordWaveStat(stats, wave, att)
	switch {
	case res.Cancelled:
		att.Outcome = "cancelled"
	case res.Error != "":
		att.Outcome = "failed"
		t.logf("Волна %d: попытка не удалась: %s", wave, res.Error)
	default:
		att.Outcome = "tested"
		t.logf("Волна %d: балл %.0f (%d/%d, видео %s)", wave, res.Score, res.OkCount, res.Total, map[bool]string{true: "ок", false: "нет"}[res.VideoOK || !res.VideoChecked])
	}
	t.saveSample(att, operator, asn, audit, res)
	return att
}

// recordWaveStat — попытка с состоявшимся замером идёт в сводку волны.
func recordWaveStat(stats map[int]*waveStat, wave int, att *Attempt) {
	if stats == nil || att == nil || att.Result == nil {
		return
	}
	s := stats[wave]
	if s == nil {
		s = &waveStat{}
		stats[wave] = s
	}
	s.attempts++
	if !s.has || att.Score > s.best {
		s.best = att.Score
		s.has = true
	}
}

// wavesSummary — честная сводка по волнам в порядке номеров (R15).
func wavesSummary(rules *Rules, stats map[int]*waveStat) []config.SmartWaveInfo {
	out := []config.SmartWaveInfo{}
	for w := 0; w <= maxInt(rules.Tuning.MaxWaves, 0); w++ {
		s, ok := stats[w]
		if !ok {
			continue
		}
		ws := config.SmartWaveInfo{Wave: w, Attempts: s.attempts}
		if s.has {
			ws.BestScore = s.best
		}
		out = append(out, ws)
	}
	return out
}

// saveSample — обучающий сэмпл на каждую попытку (R4c).
func (t *Tuner) saveSample(att *Attempt, operator, asn string, audit *Audit, res *zapret.SingleTestResult) {
	cfgJSON, _ := json.Marshal(att.Config)
	auditJSON, _ := json.Marshal(audit)
	testsJSON := ""
	if res != nil {
		if b, err := json.Marshal(res); err == nil {
			testsJSON = string(b)
		}
	}
	err := database.SaveSmartTuneSample(&database.SmartTuneSample{
		TS:          time.Now(),
		Operator:    operator,
		ASN:         asn,
		ConfigHash:  att.Hash,
		Config:      string(cfgJSON),
		Audit:       string(auditJSON),
		ScoreBefore: att.Before,
		ScoreAfter:  att.Score,
		Tests:       testsJSON,
		Wave:        att.Wave,
		Outcome:     att.Outcome,
	})
	if err != nil {
		t.o.Log.Warn("smarttune", "sample save: "+err.Error())
	}
}

// applyFinal — гарантия финала (R16): конфиг → файл (tuner, при утере
// явного файла — сборка с запасными) → штатное применение; при неудаче —
// одна повторная попытка. applied=false с причиной — если движок так и не
// встал на финальный конфиг (получит событие done с applied:false).
func (t *Tuner) applyFinal(final config.SmartConfig) (bool, *zapret.SmartPassport, string) {
	if h := t.hooks(); h != nil && h.Apply != nil {
		return h.Apply(final)
	}
	mgr := t.o.Mgr
	if mgr == nil {
		return false, nil, "нет менеджера движка"
	}
	if err := t.o.Cfg.SetSmartConfig(final); err != nil {
		return false, nil, "config: " + err.Error()
	}
	mgr.SetSmartWriteReason(config.SmartBuildReasonTuner)
	defer mgr.SetSmartWriteReason("")
	if _, err := mgr.WriteSmartStrategy(config.SmartBuildReasonTuner); err != nil {
		t.logf("Строгая сборка файла финала не удалась (%v) — сборка с запасными файлами", err)
		mgr.SetSmartWriteReason(config.SmartBuildReasonTuner)
		if err := mgr.EnsureCustomStrategy(); err != nil {
			return false, nil, "file: " + err.Error()
		}
	}
	apply := func() (bool, string, *zapret.SmartPassport) {
		if mgr.GetCurrentStrategy() == zapret.CustomStrategyFileName && mgr.GetStatus() == zapret.StatusRunning && mgr.VerifyStrategyApplied(zapret.CustomStrategyFileName) {
			// Движок уже на собственной стратегии с актуальным файлом.
		} else if err := mgr.SetStrategy(zapret.CustomStrategyFileName); err != nil {
			return false, "apply: " + err.Error(), nil
		}
		ap := mgr.SmartAppliedCheck()
		if ap.Applied {
			return true, "", ap.Passport
		}
		return false, "applied-check: " + ap.Reason, ap.Passport
	}
	ok, reason, pp := apply()
	if !ok {
		t.logf("Повторная попытка применения финала (%s)", reason)
		ok, reason, pp = apply()
	}
	return ok, pp, reason
}

// cancelled — отмена: конфиг и файл возвращаются к стартовым, движок —
// на собственную стратегию с актуальным файлом.
func (t *Tuner) cancelled(configBefore config.SmartConfig) {
	t.logf("Отменено — возвращаем стартовый конфиг")
	_ = t.o.Cfg.SetSmartConfig(configBefore)
	mgr := t.o.Mgr
	if mgr == nil {
		t.emit("smart_tune:error", map[string]interface{}{"message": "тюнер отменён"})
		return
	}
	mgr.SetSmartWriteReason(config.SmartBuildReasonTuner)
	if err := mgr.EnsureCustomStrategy(); err != nil {
		t.o.Log.Warn("smarttune", "cancel file: "+err.Error())
	}
	mgr.SetSmartWriteReason("")
	if mgr.GetCurrentStrategy() == zapret.CustomStrategyFileName && mgr.GetStatus() == zapret.StatusRunning {
		if err := mgr.SetStrategy(zapret.CustomStrategyFileName); err != nil {
			t.o.Log.Warn("smarttune", "cancel apply: "+err.Error())
		}
	}
	t.emit("smart_tune:error", map[string]interface{}{"message": "тюнер отменён"})
}

// fail — ошибка конвейера.
func (t *Tuner) fail(msg string) {
	t.o.Log.Error("smarttune", msg)
	t.emit("smart_tune:error", map[string]interface{}{"message": msg})
}

// ——————————————————————————— хуки/помощники ———————————————————————————

func (t *Tuner) operatorKeys() (canonKey, asn string) {
	if h := t.hooks(); h != nil && h.Operator != nil {
		return h.Operator()
	}
	op, _ := t.o.Mgr.ResolveAutoOperatorKey()
	return CanonOperator(op)
}

func (t *Tuner) engineNext() bool {
	if h := t.hooks(); h != nil && h.EngineNext != nil {
		return h.EngineNext()
	}
	return t.o.Mgr.EngineIsNext()
}

func (t *Tuner) runAudit(ctx context.Context, rules *Rules) *Audit {
	if h := t.hooks(); h != nil && h.Audit != nil {
		if a := h.Audit(ctx, rules); a != nil {
			return a
		}
		return &Audit{Groups: map[string]bool{}}
	}
	return RunAudit(ctx, t.o.Mgr, t.o.Cfg, rules)
}

func (t *Tuner) storedScore() float64 {
	if h := t.hooks(); h != nil && h.StoredScore != nil {
		return h.StoredScore()
	}
	if t.o.Mgr == nil {
		return -1
	}
	snap := t.o.Mgr.SmartSnapshot()
	if s, ok := snap["score"].(float64); ok {
		return s
	}
	return -1
}

func (t *Tuner) topStrategies(limit int) []map[string]interface{} {
	if h := t.hooks(); h != nil && h.Top != nil {
		return h.Top(limit)
	}
	if t.o.Mgr == nil {
		return []map[string]interface{}{}
	}
	return topStrategies(t.o.Mgr, limit)
}

// inventoryBlobs — blob-файлы инвентаря для альтернативных файлов
// само-коррекции (R17); инвентаря нет — пусто.
func (t *Tuner) inventoryBlobs() []config.SmartBlobInfo {
	if h := t.hooks(); h != nil && h.Inventory != nil {
		return h.Inventory()
	}
	if inv := t.o.Cfg.SmartInventoryCached(); inv != nil {
		return inv.Blobs
	}
	return nil
}

// newRunID — идентификатор прогона: 8 hex из crypto/rand (отказ генератора —
// метка времени, формат тот же).
func newRunID() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%08x", time.Now().UnixNano()&0xffffffff)
	}
	return hex.EncodeToString(b)
}

// passportMap — паспорт для события done (nil → null в JSON).
func passportMap(pp *zapret.SmartPassport) interface{} {
	if pp == nil {
		return nil
	}
	return pp
}

// configJSONOf — конфиг для события done.
func configJSONOf(c config.SmartConfig) []byte {
	b, _ := json.Marshal(&c)
	return b
}

// auditHosts — блокированные цели для события done (совместимость).
func auditHosts(a *Audit) []BlockedHost {
	return a.Hosts
}

// priorsOf — приоры параметров профиля (повторы рецептов).
func priorsOf(c config.SmartConfig) map[string]int {
	return map[string]int{
		"googlevideo_repeats": c.GooglevideoRepeats,
		"youtube_repeats":     c.YoutubeRepeats,
	}
}

// recommendDns — рекомендованный набор провайдеров: DNS-подмены нет —
// рекомендация не нужна; есть — первый пресет правил, все id которого
// известны и не отключены сервером.
func recommendDns(rules *Rules, audit *Audit, cfg *config.Config) []string {
	if !audit.DnsPoisoned {
		return nil
	}
	known := map[string]config.DnsProvider{}
	for _, p := range config.Providers() {
		known[p.ID] = p
	}
	for _, preset := range rules.DnsPresets {
		ids := make([]string, 0, len(preset))
		ok := true
		for _, id := range preset {
			p, found := known[id]
			if !found || p.Blocked {
				ok = false
				break
			}
			ids = append(ids, id)
		}
		if ok && len(ids) > 0 {
			return ids
		}
	}
	for _, preset := range rules.DnsPresets {
		for _, id := range preset {
			if p, found := known[id]; found && !p.Blocked {
				return []string{id}
			}
		}
	}
	return nil
}

// topStrategies — топ стратегий по сохранённым баллам (информативно в done).
func topStrategies(mgr *zapret.Manager, limit int) []map[string]interface{} {
	scores := mgr.StrategyScores()
	type row struct {
		name  string
		score float64
		grade string
	}
	var rows []row
	for name, info := range scores {
		rows = append(rows, row{name: name, score: info.Score, grade: info.Grade})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].score != rows[j].score {
			return rows[i].score > rows[j].score
		}
		return rows[i].name < rows[j].name
	})
	out := make([]map[string]interface{}, 0, limit)
	for i, r := range rows {
		if i >= limit {
			break
		}
		out = append(out, map[string]interface{}{"name": r.name, "score": r.score, "grade": r.grade})
	}
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func joinStrings(items []string, sep string) string {
	out := ""
	for i, s := range items {
		if i > 0 {
			out += sep
		}
		out += s
	}
	return out
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	select {
	case <-time.After(d):
		return true
	case <-ctx.Done():
		return false
	}
}

// mustCanon — slug канонического ключа для сообщений.
func mustCanon(key string) string {
	canon, _ := CanonOperator(key)
	return OperatorSlug(canon)
}
