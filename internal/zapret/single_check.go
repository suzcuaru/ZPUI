package zapret

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"zpui/internal/blockcheck"
	"zpui/internal/database"
	"zpui/internal/netmetrics"
)

// SingleTestResult — итог проверки одной стратегии.
type SingleTestResult struct {
	Strategy  string  `json:"strategy"`
	Passed    bool    `json:"passed"`
	Error     string  `json:"error,omitempty"`
	Pct       int     `json:"pct"`
	OkCount   int     `json:"ok_count"`
	Total     int     `json:"total"`
	PingMs    int64   `json:"ping_ms,omitempty"`
	SpeedMbps float64 `json:"speed_mbps,omitempty"`
	Score     float64 `json:"score,omitempty"`
	Grade     string  `json:"grade,omitempty"`
	Cancelled bool    `json:"cancelled,omitempty"`
	// Resources — детали проверенных целей: тюнер SMART группирует их по
	// правилам и считает число работающих групп (R5).
	Resources []ResourceResult `json:"resources,omitempty"`
	// Сетевые пробы (probes.go): video — доставка видео googlevideo,
	// freeze — «замирание на 16–20 КБ». Checked=false — проба не состоялась.
	VideoChecked  bool `json:"video_checked,omitempty"`
	VideoOK       bool `json:"video_ok,omitempty"`
	FreezeChecked bool `json:"freeze_checked,omitempty"`
	FreezeBlocked bool `json:"freeze_blocked,omitempty"`
}

// TestSingleStrategy проверяет доступность ресурсов под одной стратегией:
// временно применяет её, проверяет ресурсы, сохраняет результат в БД
// (только по этой стратегии) и возвращает исходную.
// Отменяема через CancelAutoTest().
func (m *Manager) TestSingleStrategy(filename string) (*SingleTestResult, error) {
	baseCtx, baseCancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer baseCancel()
	testCtx, gen, ok := beginAutoTest(baseCtx)
	if !ok {
		return nil, fmt.Errorf("проверка уже запущена")
	}
	defer endAutoTest(gen)

	original := m.cfg.GetCurrentStrategy()
	m.log.Info("autoselect", fmt.Sprintf("single test: %q (original=%q)", filename, original))

	res := &SingleTestResult{Strategy: filename}

	// Восстановление исходной стратегии в конце — даже при отмене.
	defer func() {
		if original != "" && original != filename {
			m.log.Info("autoselect", "single test: restoring "+original)
			if err := m.applyStrategy(original); err != nil {
				m.log.Warn("autoselect", "single test restore failed: "+err.Error())
			}
		}
	}()

	// Применяем стратегию.
	if err := m.SetStrategy(filename); err != nil {
		res.Error = err.Error()
		return res, nil
	}

	if !sleepCtx(testCtx, 8*time.Second) {
		res.Cancelled = true
		res.Error = "отменено"
		return res, nil
	}
	if testCtx.Err() != nil {
		res.Cancelled = true
		res.Error = "отменено"
		return res, nil
	}

	if m.GetStatus() != StatusRunning {
		res.Error = "движок не запустился под этой стратегией"
		return res, nil
	}

	if !m.verifyStrategyApplied(filename) {
		res.Error = "стратегия не применилась"
		return res, nil
	}

	resDef, resUser := m.loadTestTargetSets()
	if len(resDef)+len(resUser) == 0 {
		res.Error = "нет ресурсов для проверки"
		return res, nil
	}

	bc := m.cfg.GetBlockCheckConfig()
	checker := blockcheck.NewChecker(bc.CheckTCP, bc.CheckTLS, bc.CheckHTTP, bc.TimeoutSec)

	// Бюджет проверки — как в автоподборе: на всю пачку целей, независимо
	// от остатка общего окна (обрезанный чек возвращает незапущенные цели
	// как провалы и занижает проценты относительно дашборда).
	timeoutSec := bc.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = 8
	}
	nTargets := len(resDef) + len(resUser)
	waves := (nTargets + blockcheck.BulkConcurrency - 1) / blockcheck.BulkConcurrency
	if waves < 1 {
		waves = 1
	}
	checkCtx, checkCancel := context.WithTimeout(testCtx, time.Duration(waves*3*timeoutSec)*time.Second+15*time.Second)
	defer checkCancel()

	// BulkCheck в горутине с таймаутом от testCtx.
	checkDone := make(chan *blockcheck.BulkReport, 1)
	go func() {
		checkDone <- checker.BulkCheckCtx(checkCtx, resDef, resUser)
	}()
	var report *blockcheck.BulkReport
	select {
	case report = <-checkDone:
	case <-checkCtx.Done():
		res.Cancelled = true
		res.Error = "отменено во время проверки"
		return res, nil
	}
	if report == nil {
		res.Error = "проверка не удалась"
		return res, nil
	}

	all := append(report.Default, report.User...)
	res.Total = len(all)
	var totalMs int64
	detail := make([]ResourceResult, 0, len(all))
	for _, r := range all {
		detail = append(detail, ResourceResult{Name: r.Name, URL: r.URL, OK: r.OK, Ms: r.LatencyMs})
		if r.OK {
			res.OkCount++
			totalMs += r.LatencyMs
		}
	}
	res.Resources = detail
	if res.Total > 0 {
		res.Pct = res.OkCount * 100 / res.Total
	}
	res.Passed = res.Pct >= 70
	avgMs := int64(0)
	if res.OkCount > 0 {
		avgMs = totalMs / int64(res.OkCount)
	}

	m.log.Info("autoselect", fmt.Sprintf("single test %q: %d/%d (%d%%)", filename, res.OkCount, res.Total, res.Pct))

	// Замер Яндекса под активной стратегией — как в автоподборе: те же
	// данные (скорость/пинг) попадают в тиер и график мониторинга.
	yaPing, yaSpeed := int64(0), 0.0
	if pm, sm, err := netmetrics.Quick(); err == nil {
		yaPing, yaSpeed = pm, sm
	} else {
		m.log.Warn("autoselect", "single test yandex measure: "+err.Error())
	}
	res.PingMs, res.SpeedMbps = yaPing, yaSpeed

	// Сетевые пробы (video/freeze) — те же сигналы, что в прогоне подбора.
	videoChecked, videoOK, freezeChecked, freezeBlocked := m.runStrategyProbes(testCtx)
	res.VideoChecked, res.VideoOK = videoChecked, videoOK
	res.FreezeChecked, res.FreezeBlocked = freezeChecked, freezeBlocked

	// Результат в БД — в том же формате, что пишет автоподбор
	// (testResultData): тиер/скорость/пинг карточки обновляются одинаково.
	if op, err := database.GetCurrentOperator(); err == nil && op != nil && op.OperatorKey != "" {
		d := testResultData{
			Strategy:        filename,
			Resources:       detail,
			Ok:              res.OkCount,
			Total:           res.Total,
			AvgMs:           avgMs,
			YandexPingMs:    yaPing,
			YandexSpeedMbps: yaSpeed,
			VideoChecked:    videoChecked,
			VideoOK:         videoOK,
			FreezeChecked:   freezeChecked,
			FreezeBlocked:   freezeBlocked,
		}
		// База на момент записи: балл и слабое звено карточки всегда одной
		// нормировки (см. strategyScore/ScoreFromStoredResults).
		if sp, pg, ok := m.measuredChannelBase(); ok {
			d.BaseSpeedMbps, d.BasePingMs = sp, pg
		}
		resJSON, _ := json.Marshal([]testResultData{d})
		if err := database.SaveOperatorStrategy(op.OperatorKey, filename, string(resJSON)); err != nil {
			m.log.Warn("autoselect", "single test save: "+err.Error())
		}
		if err := database.UpdateStrategyAvailability(op.OperatorKey, filename, float64(res.Pct)); err != nil {
			m.log.Warn("autoselect", "single test availability: "+err.Error())
		}
		res.Score = m.strategyScore(d)
		res.Grade = GradeOf(res.Score)
	}

	return res, nil
}

// TestSingleStrategyGame — игровая проверка одной стратегии (ПКМ «Проверка
// игрового режима»): применяет её с игровым фильтром, снимает игровой балл
// (probeGameScore сам применяет стратегию), сохраняет в strategy_games —
// значок геймпада на карточке обновляется сразу — и возвращает исходную.
func (m *Manager) TestSingleStrategyGame(filename string) (*GameScore, error) {
	baseCtx, baseCancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer baseCancel()
	testCtx, gen, ok := beginAutoTest(baseCtx)
	if !ok {
		return nil, fmt.Errorf("проверка уже запущена")
	}
	defer endAutoTest(gen)

	original := m.cfg.GetCurrentStrategy()
	m.log.Info("autoselect", fmt.Sprintf("single game test: %q (original=%q)", filename, original))
	defer func() {
		if original != "" && original != filename {
			m.log.Info("autoselect", "single game test: restoring "+original)
			if err := m.applyStrategy(original); err != nil {
				m.log.Warn("autoselect", "single game test restore failed: "+err.Error())
			}
		}
	}()

	// Игровой фильтр принудительно включён на время проверки: флаг-файл +
	// порты в памяти, аргументы движка применит SetStrategy внутри прогона.
	origMode, _, _ := m.LoadGameFilter()
	_ = m.SetGameFilter("all")
	defer func() { _ = m.SetGameFilter(origMode) }()

	gs := m.probeGameScore(testCtx, filename)
	if gs == nil {
		if testCtx.Err() != nil {
			return nil, fmt.Errorf("отменено")
		}
		return nil, fmt.Errorf("игровая проверка не удалась — движок не поднялся или платформы не ответили")
	}
	if err := database.SaveStrategyGame(database.StrategyGame{
		Strategy: gs.Strategy,
		Score:    gs.Score,
		PingMs:   gs.PingMs,
		JitterMs: gs.JitterMs,
		Ok:       gs.Ok,
		Total:    gs.Total,
		TestedAt: time.Now(),
	}); err != nil {
		m.log.Warn("game", "save score "+filename+": "+err.Error())
	}
	return gs, nil
}
