package zapret

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"zpui/internal/blockcheck"
	"zpui/internal/database"
	"zpui/internal/isp"
	"zpui/internal/netmetrics"
	"zpui/internal/ytcheck"
)


type ResourceResult struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	OK   bool   `json:"ok"`
	Ms   int64  `json:"ms"`
}

type AutoTestResult struct {
	Type            string           `json:"type"`
	Strategy        string           `json:"strategy,omitempty"`
	Current         int              `json:"current,omitempty"`
	Total           int              `json:"total,omitempty"`
	Phase           string           `json:"phase,omitempty"`
	Message         string           `json:"message,omitempty"`
	DiscordOK       bool             `json:"discord_ok,omitempty"`
	YouTubeOK       bool             `json:"youtube_ok,omitempty"`
	ResourcesOK     int              `json:"resources_ok,omitempty"`
	ResourcesN      int              `json:"resources_n,omitempty"`
	ResponseMs      int64            `json:"response_ms,omitempty"`
	Resources       []string         `json:"resources,omitempty"`
	ResourcesDetail []ResourceResult `json:"resources_detail,omitempty"`
	Error           string           `json:"error,omitempty"`
	Cancelled       bool             `json:"cancelled,omitempty"`
	SpeedMbps       float64          `json:"speed_mbps,omitempty"`
	PingMs          int64            `json:"ping_ms,omitempty"`
	// Балльная система v2 (см. score.go).
	Score float64 `json:"score,omitempty"`
	Grade string  `json:"grade,omitempty"`
	KeyOK int     `json:"key_ok,omitempty"`
	KeyN  int     `json:"key_n,omitempty"`
	// Игровой прогон (фаза "game"): отдельный игровой балл стратегии.
	GameScore  float64 `json:"game_score,omitempty"`
	GamePingMs int64   `json:"game_ping_ms,omitempty"`
	GameOk     int     `json:"game_ok,omitempty"`
	GameN      int     `json:"game_n,omitempty"`
	// Сетевые пробы стратегии (probes.go): video — доставка видео YouTube,
	// freeze — «замирание на 16–20 КБ». Checked=false — проба не состоялась.
	VideoChecked  bool `json:"video_checked,omitempty"`
	VideoOK       bool `json:"video_ok,omitempty"`
	FreezeChecked bool `json:"freeze_checked,omitempty"`
	FreezeBlocked bool `json:"freeze_blocked,omitempty"`
}

func (m *Manager) IsAutoTestRunning() bool {
	autoTestMu.Lock()
	defer autoTestMu.Unlock()
	return autoTestActive
}

// beginAutoTest регистрирует запуск автотеста/подбора/одиночной проверки.
// Возвращает контекст с отменой и поколение запуска; ok=false, если уже идёт другой запуск.
func beginAutoTest(ctx context.Context) (context.Context, int, bool) {
	autoTestMu.Lock()
	defer autoTestMu.Unlock()
	if autoTestActive {
		return nil, 0, false
	}
	autoTestActive = true
	autoTestGen++
	testCtx, cancel := context.WithCancel(ctx)
	autoTestCancel = cancel
	return testCtx, autoTestGen, true
}

// endAutoTest снимает флаг активности только у своего поколения —
// задержавшийся горутин старого запуска не может погасить состояние нового.
func endAutoTest(gen int) {
	autoTestMu.Lock()
	defer autoTestMu.Unlock()
	if autoTestGen == gen {
		autoTestActive = false
		if autoTestCancel != nil {
			autoTestCancel()
			autoTestCancel = nil
		}
	}
}

// CancelAutoTest отменяет текущий запуск и СИНХРОННО снимает флаг активности:
// немедленный рестарт после отмены должен быть возможен. Поколение
// инкрементируется, чтобы отложенный endAutoTest сворачивающегося запуска
// не погасил состояние нового запуска.
func (m *Manager) CancelAutoTest() {
	autoTestMu.Lock()
	defer autoTestMu.Unlock()
	autoTestGen++
	autoTestActive = false
	if autoTestCancel != nil {
		autoTestCancel()
		autoTestCancel = nil
	}
}

// ResolveAutoOperatorKey возвращает ключ оператора для сохранения результатов
// автоподбора. ISP-монитор создаёт строку текущего оператора асинхронно и при
// отсутствии сети её нет именно тогда, когда запускают автоподбор; поэтому
// при пустом операторе делаем быструю синхронную попытку детекта, а при
// неудаче — fallback "unknown" (строки позже мигрируют реальному оператору).
func (m *Manager) ResolveAutoOperatorKey() (key, name string) {
	if cur, err := database.GetCurrentOperator(); err == nil && cur != nil && cur.OperatorKey != "" {
		return cur.OperatorKey, cur.OperatorName
	}
	type detRes struct {
		op  *isp.Operator
		err error
	}
	ch := make(chan detRes, 1)
	go func() {
		op, err := isp.DetectOnce()
		ch <- detRes{op, err}
	}()
	select {
	case r := <-ch:
		// Key "unknown" — детект не смог достучаться до провайдеров, это не успех.
		if r.err == nil && r.op != nil && r.op.Key != "" && r.op.Key != "unknown" {
			database.SetCurrentOperator(r.op.Key, r.op.Name, "")
			return r.op.Key, r.op.Name
		}
	case <-time.After(5 * time.Second):
	}
	return "unknown", "unknown"
}

// strategyTestedOK — по стратегии есть успешный результат автоподбора.
// Записи со status=failed считаются непротестированными: режим
// missingOnly («дотестировать недостающие») их ретраит.
func strategyTestedOK(autoTestResults, strategy string) bool {
	if autoTestResults == "" {
		return false
	}
	var rows []testResultData
	if err := json.Unmarshal([]byte(autoTestResults), &rows); err != nil {
		return true
	}
	for _, r := range rows {
		if r.Strategy == strategy && r.Status != "failed" {
			return true
		}
	}
	return false
}

type testResultData struct {
	Strategy  string           `json:"strategy"`
	Resources []ResourceResult `json:"resources"`
	Ok        int              `json:"ok"`
	Total     int              `json:"total"`
	AvgMs     int64            `json:"avg_ms"`
	Status    string           `json:"status,omitempty"`
	Error     string           `json:"error,omitempty"`
	// Ключевые ресурсы (голос Discord, видео YouTube, Steam) — компонент балла.
	KeyOk    int `json:"key_ok,omitempty"`
	KeyTotal int `json:"key_total,omitempty"`
	// Замер через инструменты Яндекса (пинг до ya.ru, скорость до
	// repo.yandex.ru) под активной стратегией — влияет на выбор лучшей.
	YandexPingMs    int64   `json:"yandex_ping_ms,omitempty"`
	YandexSpeedMbps float64 `json:"yandex_speed_mbps,omitempty"`
	// База прямого канала на момент сохранения: слабое звено карточки
	// считается по той же нормировке, что балл записи (0 — абсолютная шкала,
	// старые записи).
	BaseSpeedMbps float64 `json:"base_speed_mbps,omitempty"`
	BasePingMs    float64 `json:"base_ping_ms,omitempty"`
	// Сетевые пробы (probes.go): video — redirector.googlevideo.com,
	// freeze — «замирание на 16–20 КБ». Checked-флаг отличает «проба не
	// состоялась» от «проба пройдена» — штраф только за состоявшееся поражение.
	VideoChecked  bool `json:"video_checked,omitempty"`
	VideoOK       bool `json:"video_ok,omitempty"`
	FreezeChecked bool `json:"freeze_checked,omitempty"`
	FreezeBlocked bool `json:"freeze_blocked,omitempty"`
}

// keyFilterPctOf — порог этапа 1 двухэтапного подбора: доля доступных
// ключевых ресурсов (Discord/YouTube/Steam), начиная с которой стратегия
// идёт на полный тест.
func keyFilterPctOf() float64 { return AutoSel().KeyFilterPct }

// KeySweepNames — этап 1 двухэтапного подбора: применить каждую стратегию
// и замерить только ключевые ресурсы. Возвращает финалистов (key-% ≥
// keyFilterPct), отсортированных по key-% по убыванию. Отмена — ctx;
// частичные данные пишутся в БД (доступность по key-замеру).
func (m *Manager) KeySweepNames(ctx context.Context, names []string, emit func(AutoTestResult)) []string {
	// Быстрый фильтр этапа 1 меряет ключевые ресурсы из листов запрета
	// (дедуп по хосту, порядок детерминирован — счёт одинаков на
	// одинаковых листах).
	keyTargets := KeyTargetsFrom(m.loadTestTargets())
	if len(keyTargets) == 0 || len(names) == 0 {
		return names // нечем фильтровать — весь список на этап 2
	}
	bc := m.cfg.GetBlockCheckConfig()
	checker := blockcheck.NewChecker(bc.CheckTCP, bc.CheckTLS, bc.CheckHTTP, bc.TimeoutSec)
	opKey, _, _ := m.currentOperator()

	type keyRes struct {
		name string
		pct  float64
	}

	// measureOne — применить стратегию и промерить ключевые цели. Сет на
	// проверку отдельный: 30-секундный бюджет стратегии съедается
	// переустановкой службы, и замер обрывался на середине пачки —
	// на выходе были мусорные «3/20».
	measureOne := func(name string) (pct float64, ok, total int) {
		strategyCtx, strategyCancel := context.WithTimeout(ctx, time.Duration(AutoSel().EngineStartTimeoutSec)*time.Second)
		defer strategyCancel()
		// Кандидат уже стоит в движке — переключение не нужно ни по смыслу,
		// ни по времени (переустановка службы съедает большую часть бюджета).
		if !(name == m.cfg.GetCurrentStrategy() && m.GetStatus() == StatusRunning && m.verifyStrategyApplied(name)) {
			done := make(chan error, 1)
			go func(fn string) { done <- m.SetStrategy(fn) }(name)
			var setErr error
			select {
			case setErr = <-done:
			case <-strategyCtx.Done():
				setErr = fmt.Errorf("таймаут применения")
			}
			if setErr != nil {
				m.log.Warn("autoselect", fmt.Sprintf("key sweep %s: %v", name, setErr))
				return 0, 0, 0
			}
			if !sleepCtx(strategyCtx, 4*time.Second) {
				return 0, 0, 0
			}
		}
		if m.GetStatus() != StatusRunning {
			m.log.Warn("autoselect", "key sweep "+name+": engine not running")
			return 0, 0, 0
		}
		checkCtx, checkCancel := context.WithTimeout(ctx, time.Duration(AutoSel().CheckTimeoutSec)*time.Second)
		defer checkCancel()
		rep := checker.BulkCheckCtx(checkCtx, keyTargets, nil)
		for _, r := range rep.Default {
			total++
			if r.OK {
				ok++
			}
		}
		if total > 0 {
			pct = float64(ok) / float64(total) * 100
		}
		return pct, ok, total
	}

	finalists := make([]keyRes, 0, len(names))
	for i, name := range names {
		if ctx.Err() != nil {
			break
		}
		if emit != nil {
			emit(AutoTestResult{Type: "keyprogress", Strategy: name, Current: i + 1, Total: len(names)})
		}
		pct, ok, total := measureOne(name)
		// Быстрая переустановка службы иногда оставляет WinDivert «повисшим»:
		// winws числится запущенным, трафик идёт мимо фильтра, замер получает
		// уровень «без обхода» (ровно те 3/20, что в реальности не повторяются).
		// Провального кандидата перемеряем второй попыткой — свежий полный
		// цикл применения службы снимает гонку; в балл идёт лучший результат.
		if total > 0 && pct < keyFilterPctOf() && ctx.Err() == nil {
			sleepCtx(ctx, 2*time.Second)
			if p2, ok2, t2 := measureOne(name); p2 > pct {
				pct, ok, total = p2, ok2, t2
				m.log.Info("autoselect", fmt.Sprintf("key filter %s: retry %d/%d", name, ok2, t2))
			}
		}
		if total == 0 {
			continue // применить не удалось даже с ретраем — как и раньше, без записи
		}
		_ = database.UpdateStrategyAvailability(opKey, name, pct)
		// Отрезанные фильтром получают явную запись эры со свежим tested_at:
		// JSON прошлых прогонов под этим именем затирается сразу, грейд — D.
		if pct < keyFilterPctOf() && opKey != "" {
			d := testResultData{Strategy: name, Status: "filtered", Ok: ok, Total: total, KeyOk: ok, KeyTotal: total}
			if resJSON, jerr := json.Marshal([]testResultData{d}); jerr == nil {
				if err := database.SaveOperatorStrategy(opKey, name, string(resJSON)); err != nil {
					m.log.Warn("autoselect", fmt.Sprintf("filtered save %s: %v", name, err))
				}
			}
		}
		if emit != nil {
			emit(AutoTestResult{Type: "key", Strategy: name, ResourcesOK: ok, ResourcesN: total})
		}
		m.log.Info("autoselect", fmt.Sprintf("key filter %s: %d/%d (%.0f%%)", name, ok, total, pct))
		if pct >= keyFilterPctOf() {
			finalists = append(finalists, keyRes{name: name, pct: pct})
		}
		// Пауза между переключениями: драйверу WinDivert нужно время
		// выгрузиться, иначе следующий кандидат стартует в гонке.
		sleepCtx(ctx, 2*time.Second)
	}
	sort.SliceStable(finalists, func(i, j int) bool { return finalists[i].pct > finalists[j].pct })
	out := make([]string, 0, len(finalists))
	for _, f := range finalists {
		out = append(out, f.name)
	}
	return out
}

// currentOperator — ключ оператора для записей автоподбора (nil — неизвестен).
func (m *Manager) currentOperator() (string, string, error) {
	op, err := database.GetCurrentOperator()
	if err != nil || op == nil {
		return "", "", err
	}
	return op.OperatorKey, op.OperatorName, nil
}

// speedBase — база канала устройства: медиана скорости загрузки
// Интернетметра за 24 ч (Мбит/с). 0 — замеров нет: компонент скорости
// работает по абсолютной шкале. Кэш 30 минут.
func (m *Manager) speedBase() float64 {
	m.mu.RLock()
	base, at := m.speedBaseVal, m.speedBaseAt
	m.mu.RUnlock()
	if !at.IsZero() && time.Since(at) < 30*time.Minute {
		return base
	}
	if snaps, err := database.GetSnapshots(time.Now().Add(-24 * time.Hour)); err == nil {
		// Проваленные замеры пишут нули и разваливают медиану (реальная база
		// 34 Мбит/с превращалась в 0.1) — берём только валидные ≥1 Мбит/с.
		speeds := make([]float64, 0, len(snaps))
		for _, s := range snaps {
			if mbps := s.DLSpeed * 8 / 1e6; mbps >= 1 {
				speeds = append(speeds, mbps)
			}
		}
		if len(speeds) > 0 {
			sort.Float64s(speeds)
			base = speeds[len(speeds)/2]
		}
	}
	m.mu.Lock()
	m.speedBaseVal, m.speedBaseAt = base, time.Now()
	m.mu.Unlock()
	return base
}

// measuredChannelBase — измеренная база прямого канала (замер без стратегий
// в начале ручного подбора). Сначала кэш текущего прогона (TTL 30 минут,
// чтобы база не «протухала» посреди долгого перебора и все стратегии прогона
// scoring'ались одинаково), затем сохранённый замер (БД, TTL 24 ч — свойство
// канала за сутки): пересчёт сохранённых результатов (вкладка стратегий,
// повторное открытие модалки) не должен падать на медиану Интернетметра —
// из-за этого лучшей стратегии недодавали баллов. Нет/просрочено — false:
// скоринг идёт по прежним нормам.
func (m *Manager) measuredChannelBase() (speed, ping float64, ok bool) {
	m.mu.RLock()
	at, sp, pg := m.baseMeasuredAt, m.baseMeasuredSpeed, m.baseMeasuredPing
	m.mu.RUnlock()
	if !at.IsZero() && time.Since(at) < 30*time.Minute && sp > 0 && pg > 0 {
		return sp, pg, true
	}
	if raw, err := database.GetFlag(baseFlagKey); err == nil && raw != "" {
		var b struct {
			Speed float64 `json:"speed"`
			Ping  float64 `json:"ping"`
			TS    int64   `json:"ts"`
		}
		if json.Unmarshal([]byte(raw), &b) == nil && b.Speed > 0 && b.Ping > 0 && b.TS > 0 &&
			time.Since(time.Unix(b.TS, 0)) < 24*time.Hour {
			return b.Speed, b.Ping, true
		}
	}
	return 0, 0, false
}

// baseFlagKey — флаг БД с последним удачным базовым замером (см.
// measuredChannelBase).
const baseFlagKey = "autoselect_base_json"

// scoreFor — балл результата: при свежей измеренной базе — отношение к
// прямому каналу, иначе прежние нормы (медиана Интернетметра + абсолютные).
func (m *Manager) scoreFor(pct, keyPct, pingMs, speedMbps float64) float64 {
	if sp, pg, ok := m.measuredChannelBase(); ok {
		return ScoreWeightedWithMeasuredBase(pct, keyPct, pingMs, speedMbps, sp, pg)
	}
	return ScoreWeightedWithBase(pct, keyPct, pingMs, speedMbps, m.speedBase())
}

// MeasureChannelBase — базовый замер прямого канала (без стратегий) для
// ручного подбора: скорость и пинг, относительно которых считается балл
// стратегий. Работающий движок останавливается на время замера (первый
// SetStrategy прогона поднимет его); отмена контекста возвращает прежнюю
// стратегию. Замер не удался (офлайн) — база не сохраняется, скоринг идёт
// по прежним нормам.
func (m *Manager) MeasureChannelBase(ctx context.Context) (speedMbps, pingMs float64, ok bool) {
	prev := m.cfg.GetCurrentStrategy()
	wasRunning := m.GetStatus() == StatusRunning
	if wasRunning {
		m.log.Info("autoselect", "base measure: stopping engine ("+prev+")")
		if err := m.Stop(); err != nil {
			m.log.Warn("autoselect", "base measure stop: "+err.Error())
		}
		// Пауза — дать сети успокоиться после выгрузки WinDivert.
		select {
		case <-time.After(time.Duration(AutoSel().PauseAfterStartMs) * time.Millisecond):
		case <-ctx.Done():
			m.restoreAfterBaseMeasure(prev)
			return 0, 0, false
		}
	}
	pm, sm, err := netmetrics.Quick()
	if err != nil || pm <= 0 || sm <= 0 {
		reason := "нет данных"
		if err != nil {
			reason = err.Error()
		}
		m.log.Warn("autoselect", "base measure failed: "+reason)
		if wasRunning && ctx.Err() == nil {
			m.restoreAfterBaseMeasure(prev)
		}
		return 0, 0, false
	}
	if ctx.Err() != nil {
		if wasRunning {
			m.restoreAfterBaseMeasure(prev)
		}
		return 0, 0, false
	}
	m.mu.Lock()
	m.baseMeasuredSpeed, m.baseMeasuredPing, m.baseMeasuredAt = sm, float64(pm), time.Now()
	m.mu.Unlock()
	// Сохраняем в БД: баллы сохранённых результатов пересчитываются и после
	// прогона (вкладка стратегий) — им нужна та же база, что и прогону.
	if blob, err := json.Marshal(map[string]any{"speed": sm, "ping": float64(pm), "ts": time.Now().Unix()}); err == nil {
		_ = database.SetFlag(baseFlagKey, string(blob))
	}
	m.log.Info("autoselect", fmt.Sprintf("base channel: %.1f Mbps / %d ms", sm, pm))
	return sm, float64(pm), true
}

// restoreAfterBaseMeasure — возврат прежней стратегии после остановки
// движка фазой базы (тот же код применения, что у кандидатов прогона).
func (m *Manager) restoreAfterBaseMeasure(strategy string) {
	if strategy == "" {
		return
	}
	m.log.Info("autoselect", "base measure: restoring "+strategy)
	if err := m.SetStrategy(strategy); err != nil {
		m.log.Warn("autoselect", "base restore failed: "+err.Error())
	}
}

// strategyScore — балл результата теста: доступность (общие + ключевые
// ресурсы, пинг/скорость) минус штрафы сетевых проб (video/freeze).
func (m *Manager) strategyScore(d testResultData) float64 {
	pct := 0.0
	if d.Total > 0 {
		pct = float64(d.Ok) / float64(d.Total) * 100
	}
	keyPct := -1.0
	if d.KeyTotal > 0 {
		keyPct = float64(d.KeyOk) / float64(d.KeyTotal) * 100
	}
	return applyProbePenalties(m.scoreFor(pct, keyPct, float64(d.YandexPingMs), d.YandexSpeedMbps), d)
}

// applyProbePenalties — штрафы проб поверх базового балла: поражённая
// video-проба (доставка видео YouTube) и пойманное «замирание» снимают
// фиксированные веса набора подбора. Проба, не состоявшаяся (Checked=false),
// штрафует — нет сигнала, нет штрафа.
func applyProbePenalties(score float64, d testResultData) float64 {
	c := AutoSel()
	if d.VideoChecked && !d.VideoOK {
		score -= c.VideoPenalty
	}
	if d.FreezeChecked && d.FreezeBlocked {
		score -= c.FreezePenalty
	}
	return clampScore(score)
}

// sortAutoResults — сортировка результатов по единому баллу.
func (m *Manager) sortAutoResults(rs []testResultData) {
	sort.SliceStable(rs, func(i, j int) bool {
		si, sj := m.strategyScore(rs[i]), m.strategyScore(rs[j])
		if si != sj {
			return si > sj
		}
		return rs[i].AvgMs < rs[j].AvgMs
	})
}

// bestMessage — человекочитаемое описание лучшей стратегии.
func (m *Manager) bestMessage(d testResultData) string {
	msg := fmt.Sprintf("Лучшая: %s (балл %.0f; %d/%d ресурсов, %d мс", d.Strategy, m.strategyScore(d), d.Ok, d.Total, d.AvgMs)
	if d.YandexSpeedMbps > 0 {
		msg += fmt.Sprintf(", %.1f Мбит/с", d.YandexSpeedMbps)
	}
	if d.YandexPingMs > 0 {
		msg += fmt.Sprintf(", пинг Яндекса %d мс", d.YandexPingMs)
	}
	return msg + ")"
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	select {
	case <-time.After(d):
		return true
	case <-ctx.Done():
		return false
	}
}

// loadTestTargetSets — тот же набор целей, что проверяет дашборд
// (blockcheck.ReadCheckTargets): основной + пользовательский списки, единый
// гейт исключений (config.IsExcludedHost).
func (m *Manager) loadTestTargetSets() (def, user []blockcheck.BulkTarget) {
	def, user = blockcheck.ReadCheckTargets(m.cfg.GetZapretPath(), m.cfg.ListsDir())
	def = blockcheck.FilterCheckTargets(def, m.cfg.IsExcludedHost)
	user = blockcheck.FilterCheckTargets(user, m.cfg.IsExcludedHost)
	return def, user
}

// loadTestTargets — полный набор целей подбора: основной + пользовательский
// списки (те же, что проверяет дашборд).
func (m *Manager) loadTestTargets() []blockcheck.BulkTarget {
	def, user := m.loadTestTargetSets()
	out := make([]blockcheck.BulkTarget, 0, len(def)+len(user))
	out = append(out, def...)
	out = append(out, user...)
	return out
}

// runGameOnlySelect — игровой подбор (кнопка «Игровой подбор» в панели
// стратегий): список стратегий прогоняется только по игровым целям
// (RunGamePhase), применяется лучшая по игровому баллу. Ресурсный перебор
// не выполняется — игровой балл в общую шкалу не входит.
func (m *Manager) runGameOnlySelect(ctx context.Context, strategies []Strategy, originalStrategy string, results chan<- AutoTestResult) {
	results <- AutoTestResult{
		Type:    "info",
		Total:   len(strategies),
		Message: fmt.Sprintf("Игровой подбор: %d стратегий", len(strategies)),
	}
	finalists := make([]testResultData, 0, len(strategies))
	for _, s := range strategies {
		finalists = append(finalists, testResultData{Strategy: s.Filename})
	}
	scores := m.RunGamePhase(ctx, finalists, func(r AutoTestResult) { results <- r })

	if ctx.Err() != nil {
		results <- AutoTestResult{Type: "info", Message: "Подбор отменён — восстанавливаем исходную стратегию"}
		if originalStrategy != "" {
			if err := m.applyStrategy(originalStrategy); err != nil {
				m.log.Warn("autoselect", "restore failed: "+err.Error())
			}
		}
		results <- AutoTestResult{Type: "done", Cancelled: true}
		return
	}
	if len(scores) == 0 {
		results <- AutoTestResult{Type: "info", Message: "Игровые данные не собраны"}
		if originalStrategy != "" {
			m.applyStrategy(originalStrategy)
		}
		results <- AutoTestResult{Type: "done", Error: "no game results"}
		return
	}

	best := scores[0]
	for _, g := range scores[1:] {
		if g.Score > best.Score {
			best = g
		}
	}

	best = m.runGamePortProbe(ctx, best, func(r AutoTestResult) { results <- r })
	if ctx.Err() != nil {
		results <- AutoTestResult{Type: "info", Message: "Подбор отменён — восстанавливаем исходную стратегию"}
		if originalStrategy != "" {
			if err := m.applyStrategy(originalStrategy); err != nil {
				m.log.Warn("autoselect", "restore failed: "+err.Error())
			}
		}
		results <- AutoTestResult{Type: "done", Cancelled: true}
		return
	}

	results <- AutoTestResult{
		Type:       "result",
		Phase:      "apply",
		Strategy:   best.Strategy,
		GameScore:  best.Score,
		GamePingMs: best.PingMs,
		GameOk:     best.Ok,
		GameN:      best.Total,
		Message:    fmt.Sprintf("Лучшая игровая: %s (%.0f), порты %s", best.Strategy, best.Score, portsLabel(best.GfTCP, best.GfUDP)),
	}
	results <- AutoTestResult{Type: "info", Message: "Применяем лучшую игровую: " + best.Strategy}
	if err := m.SetStrategy(best.Strategy); err != nil {
		results <- AutoTestResult{Type: "info", Message: "Не удалось применить: " + err.Error()}
		if originalStrategy != "" {
			m.applyStrategy(originalStrategy)
		}
		results <- AutoTestResult{Type: "done", Error: "Не удалось применить лучшую игровую стратегию"}
		return
	}
	sleepCtx(ctx, 3*time.Second)
	if m.GetStatus() != StatusRunning {
		results <- AutoTestResult{Type: "info", Message: "Лучшая не запустилась, восстанавливаем исходную"}
		if originalStrategy != "" {
			m.applyStrategy(originalStrategy)
		}
		results <- AutoTestResult{Type: "done", Error: "Лучшая игровая стратегия упала после применения"}
		return
	}
	results <- AutoTestResult{Type: "done"}
}

// AutoSelectAndApply последовательно тестирует все стратегии через SetStrategy
// (тот же метод что в панели стратегий) по тем же целям и правилам, что и
// проверка доступности на дашборде: list-general.txt + list-general-user.txt,
// единый гейт исключений (config.IsExcludedHost), один чекер и критерий ok.
// После тестирования применяет лучшую стратегию.
// onlyStrategy — проверка одной стратегии (ПКМ); missingOnly — только стратегии
// без успешных данных; listOnly — ограничение списка (умный подбор: группы
// с сервера или локальные данные; игровой подбор: выбранный в UI список),
// имена = имена файлов general*.bat; withGame — тяжёлый игровой
// прогон финалистов (галочка в модалке подбора, по умолчанию выключен);
// gameOnly — игровой подбор: без ресурсного перебора, список из listOnly
// гоняется только по игровым целям, применяется лучшая по игровому баллу.
// bestAlreadyOnEngine — движок уже работает на указанной стратегии с
// совпадающими аргументами (R20): переустановка службы не нужна независимо
// от «исходной» стратегии подбора.
func (m *Manager) bestAlreadyOnEngine(strategy string) bool {
	return m.GetStatus() == StatusRunning && m.verifyStrategyApplied(strategy)
}

func (m *Manager) AutoSelectAndApply(ctx context.Context, results chan<- AutoTestResult, done chan<- struct{}, onlyStrategy string, missingOnly bool, listOnly []string, withGame bool, gameOnly bool, applyBest bool) {
	defer close(done)
	defer close(results)
	defer func() {
		if r := recover(); r != nil {
			m.log.Error("autoselect", fmt.Sprintf("panic recovered: %v", r))
		}
	}()

	log := func(msg string) { m.log.Info("autoselect", msg) }
	logWarn := func(msg string) { m.log.Warn("autoselect", msg) }
	logErr := func(msg string) { m.log.Error("autoselect", msg) }

	log("=== started ===")

	testCtx, gen, ok := beginAutoTest(ctx)
	if !ok {
		logErr("already running, aborting")
		results <- AutoTestResult{Type: "done", Error: "already_running"}
		return
	}
	defer endAutoTest(gen)

	opKey, opName := m.ResolveAutoOperatorKey()

	strategies := m.ListStrategies()
	if len(listOnly) > 0 {
		// Умный подбор: только стратегии из списка сервера.
		want := make(map[string]bool, len(listOnly))
		for _, n := range listOnly {
			want[strings.ToLower(strings.TrimSpace(n))] = true
		}
		filtered := strategies[:0]
		for _, s := range strategies {
			if want[strings.ToLower(s.Filename)] || want[strings.ToLower(s.Name)] {
				filtered = append(filtered, s)
			}
		}
		strategies = filtered
	} else if onlyStrategy != "" {
		// Режим проверки одной стратегии (ПКМ): фильтруем список.
		filtered := strategies[:0]
		for _, s := range strategies {
			if s.Filename == onlyStrategy || s.Name == onlyStrategy {
				filtered = append(filtered, s)
			}
		}
		strategies = filtered
	} else if missingOnly {
		// Режим «только стратегии без данных»: исключаем те, по которым
		// уже есть успешный результат проверки в БД (failed — ретраим).
		tested := map[string]bool{}
		if existing, err := database.GetOperatorStrategies(opKey); err == nil {
			for _, es := range existing {
				if strategyTestedOK(es.AutoTestResults, es.Strategy) {
					tested[es.Strategy] = true
				}
			}
		}
		filtered := strategies[:0]
		for _, s := range strategies {
			if !tested[s.Filename] {
				filtered = append(filtered, s)
			}
		}
		strategies = filtered
	}
	resDef, resUser := m.loadTestTargetSets()
	resourcesN := len(resDef) + len(resUser)
	originalStrategy := m.cfg.GetCurrentStrategy()

	log(fmt.Sprintf("strategies: %d, resources: %d, original: %q, only: %q, missingOnly: %v", len(strategies), resourcesN, originalStrategy, onlyStrategy, missingOnly))

	if len(strategies) == 0 {
		logErr("no strategies found")
		results <- AutoTestResult{Type: "info", Message: "Стратегии не найдены — нечего подбирать"}
		results <- AutoTestResult{Type: "done", Error: "no strategies"}
		return
	}

	// Игровой подбор: ресурсный перебор не нужен — только игровой тест списка
	// и применение лучшей по игровому баллу.
	if gameOnly {
		m.runGameOnlySelect(testCtx, strategies, originalStrategy, results)
		return
	}

	results <- AutoTestResult{
		Type:    "info",
		Total:   len(strategies),
		Message: fmt.Sprintf("Подбор лучшей стратегии: %d стратегий, %d ресурсов", len(strategies), resourcesN),
	}

	bc := m.cfg.GetBlockCheckConfig()
	checker := blockcheck.NewChecker(bc.CheckTCP, bc.CheckTLS, bc.CheckHTTP, bc.TimeoutSec)

	// Бюджет проверки ресурсов — отдельный от 60с окна применения стратегии и
	// достаточный на всю пачку, как у дашборда (контекст без дедлайна): волна
	// из BulkConcurrency целей тратит до трёх таймаутов подряд (TCP/TLS/HTTP).
	// Иначе чек обрезался контекстом, а незапущенные цели возвращались как
	// провалы — проценты подбора расходились с дашбордом.
	timeoutSec := bc.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = 8
	}
	waves := (resourcesN + blockcheck.BulkConcurrency - 1) / blockcheck.BulkConcurrency
	if waves < 1 {
		waves = 1
	}
	checkBudget := time.Duration(waves*3*timeoutSec)*time.Second + 15*time.Second

	// Неудачная попытка тоже пишется в БД (status=failed, availability не
	// трогаем) — иначе подбор «теряет» стратегии при таймаутах, а missingOnly
	// не знает, что их уже пробовали.
	saveFailedResult := func(filename, reason string) {
		d := testResultData{Strategy: filename, Status: "failed", Error: reason, Total: resourcesN}
		resJSON, err := json.Marshal([]testResultData{d})
		if err != nil {
			return
		}
		if err := database.SaveOperatorStrategy(opKey, filename, string(resJSON)); err != nil {
			logWarn(fmt.Sprintf("failed save %s: %v", filename, err))
		}
	}

	var allResults []testResultData

	for i, s := range strategies {
		select {
		case <-testCtx.Done():
			logWarn(fmt.Sprintf("[%d/%d] cancelled", i+1, len(strategies)))
			results <- AutoTestResult{Type: "info", Message: "Подбор отменён"}
			goto applyBest
		default:
		}

		log(fmt.Sprintf("[%d/%d] %s", i+1, len(strategies), s.Name))

		results <- AutoTestResult{
			Type:     "progress",
			Current:  i + 1,
			Total:    len(strategies),
			Strategy: s.Filename,
			Phase:    "start",
			Message:  fmt.Sprintf("[%d/%d] Применяем %s", i+1, len(strategies), s.Name),
		}

		strategyCtx, strategyCancel := context.WithTimeout(testCtx, time.Duration(AutoSel().EngineStartTimeoutLongSec)*time.Second)
		if s.Filename == originalStrategy && m.GetStatus() == StatusRunning && m.verifyStrategyApplied(s.Filename) {
			// Стратегия уже активна и движок работает именно на ней (в середине
			// перебора «движок работает» означал бы предыдущего кандидата):
			// SetStrategy переустановил бы службу (холодный рестарт) и замер
			// через 4 секунды занижал результаты — кейс стартового экрана.
			// Проверяем как есть.
		} else {
			strategyDone := make(chan error, 1)
			go func(fn string) {
				strategyDone <- m.SetStrategy(fn)
			}(s.Filename)

			var setErr error
			select {
			case setErr = <-strategyDone:
			case <-strategyCtx.Done():
				setErr = fmt.Errorf("таймаут применения стратегии")
			}

			if setErr != nil {
				strategyCancel()
				logWarn(fmt.Sprintf("[%d/%d] SetStrategy failed: %v", i+1, len(strategies), setErr))
				saveFailedResult(s.Filename, setErr.Error())
				results <- AutoTestResult{Type: "result", Strategy: s.Filename, Error: setErr.Error()}
				continue
			}

			if !sleepCtx(strategyCtx, 8*time.Second) {
				strategyCancel()
				goto applyBest
			}

			status := m.GetStatus()
			if status != StatusRunning {
				strategyCancel()
				logWarn(fmt.Sprintf("[%d/%d] service not running (status=%v)", i+1, len(strategies), status))
				saveFailedResult(s.Filename, "служба/процесс не запустились")
				results <- AutoTestResult{Type: "result", Strategy: s.Filename, Error: "служба/процесс не запустились"}
				continue
			}

			if !m.waitStrategyAppliedStrict(s.Filename, strategyCtx) {
				strategyCancel()
				logWarn(fmt.Sprintf("[%d/%d] strategy not verified", i+1, len(strategies)))
				saveFailedResult(s.Filename, "стратегия не применилась")
				results <- AutoTestResult{Type: "result", Strategy: s.Filename, Error: "стратегия не применилась"}
				continue
			}
		}

		results <- AutoTestResult{
			Type:     "progress",
			Current:  i + 1,
			Total:    len(strategies),
			Strategy: s.Filename,
			Phase:    "test",
			Message:  fmt.Sprintf("[%d/%d] %s — проверка ресурсов", i+1, len(strategies), s.Name),
		}

		checkCtx, checkCancel := context.WithTimeout(testCtx, checkBudget)
		checkDone := make(chan *blockcheck.BulkReport, 1)
		go func() {
			checkDone <- checker.BulkCheckCtx(checkCtx, resDef, resUser)
		}()

		var report *blockcheck.BulkReport
		select {
		case report = <-checkDone:
		case <-checkCtx.Done():
			checkCancel()
			strategyCancel()
			logWarn(fmt.Sprintf("[%d/%d] проверка ресурсов превысила таймаут", i+1, len(strategies)))
			saveFailedResult(s.Filename, "таймаут проверки ресурсов")
			results <- AutoTestResult{Type: "result", Strategy: s.Filename, Error: "таймаут проверки ресурсов"}
			continue
		}

		// Хвост чека поверх другой стратегии (край службы, восстановление
		// watchdog'а) — замер не кандидата: бракуем целиком, чтобы балл
		// подбора не расходился с реальной доступностью на дашборде.
		if !m.verifyStrategyAppliedStrict(s.Filename) {
			strategyCancel()
			checkCancel()
			logWarn(fmt.Sprintf("[%d/%d] стратегия сменилась во время проверки — замер отброшен", i+1, len(strategies)))
			saveFailedResult(s.Filename, "стратегия сменилась во время проверки")
			results <- AutoTestResult{Type: "result", Strategy: s.Filename, Error: "стратегия сменилась во время проверки"}
			continue
		}

		// Пауза после bulk-чека: спидтест вперёд 50-конкурентного бёрста
		// замерял разгон, а не канал.
		sleepCtx(strategyCtx, time.Duration(AutoSel().PauseVerifyMs)*time.Millisecond)

		// Замер Яндекса под активной стратегией — влияет на выбор лучшей.
		yaPing, yaSpeed := int64(0), 0.0
		if pm, sm, err := netmetrics.Quick(); err == nil {
			yaPing, yaSpeed = pm, sm
		} else {
			logWarn(fmt.Sprintf("[%d/%d] yandex measure: %v", i+1, len(strategies), err))
		}

		// Сетевые пробы (video/freeze) — дополнительные сигналы поверх
		// HTTP-проверки ресурсов; поражения снимают вес в балле.
		videoChecked, videoOK, freezeChecked, freezeBlocked := m.runStrategyProbes(testCtx)

		strategyCancel()
		checkCancel()

		var detail []ResourceResult
		var totalMs int64
		okCount, keyOk, keyTotal := 0, 0, 0
		all := make([]blockcheck.BulkResult, 0, len(report.Default)+len(report.User))
		all = append(all, report.Default...)
		all = append(all, report.User...)
		// Ключевые — дедуп по хосту, чтобы запись листа и её поддомен/
		// каноничная строка не считались дважды.
		seenKey := make(map[string]bool, 8)
		for _, r := range all {
			detail = append(detail, ResourceResult{Name: r.Name, URL: r.URL, OK: r.OK, Ms: r.LatencyMs})
			if isKeyTarget(r.Name, r.URL) {
				if h := keyTargetHost(r.Name, r.URL); !seenKey[h] {
					seenKey[h] = true
					keyTotal++
					if r.OK {
						keyOk++
					}
				}
			}
			if r.OK {
				okCount++
				totalMs += r.LatencyMs
			}
		}

		avgMs := int64(0)
		if okCount > 0 {
			avgMs = totalMs / int64(okCount)
		}

		log(fmt.Sprintf("[%d/%d] result: %d/%d ok (%d/%d key), %dms avg, yandex %.1f Mbps / %d ms", i+1, len(strategies), okCount, resourcesN, keyOk, keyTotal, avgMs, yaSpeed, yaPing))

		d := testResultData{
			Strategy:        s.Filename,
			Resources:       detail,
			Ok:              okCount,
			Total:           resourcesN,
			AvgMs:           avgMs,
			KeyOk:           keyOk,
			KeyTotal:        keyTotal,
			YandexPingMs:    yaPing,
			YandexSpeedMbps: yaSpeed,
			VideoChecked:    videoChecked,
			VideoOK:         videoOK,
			FreezeChecked:   freezeChecked,
			FreezeBlocked:   freezeBlocked,
		}
		// scoreFor уже посчитал балл по текущей базе — сохраняем её в записи,
		// чтобы пересчёт балла и слабого звена позже шёл по той же нормировке.
		if sp, pg, ok := m.measuredChannelBase(); ok {
			d.BaseSpeedMbps, d.BasePingMs = sp, pg
		}
		allResults = append(allResults, d)

		// Частичное сохранение: результат каждой стратегии пишется в БД сразу,
		// чтобы прерванный подбор не терял уже проверенное.
		pct := 0
		if resourcesN > 0 {
			pct = okCount * 100 / resourcesN
		}
		resJSON, _ := json.Marshal([]testResultData{d})
		if err := database.SaveOperatorStrategy(opKey, s.Filename, string(resJSON)); err != nil {
			logWarn(fmt.Sprintf("partial save %s: %v", s.Filename, err))
		}
		if err := database.UpdateStrategyAvailability(opKey, s.Filename, float64(pct)); err != nil {
			logWarn(fmt.Sprintf("partial availability %s: %v", s.Filename, err))
		}

		results <- AutoTestResult{
			Type:            "result",
			Strategy:        s.Filename,
			ResourcesOK:     okCount,
			ResourcesN:      resourcesN,
			ResponseMs:      avgMs,
			SpeedMbps:       yaSpeed,
			PingMs:          yaPing,
			Score:           m.strategyScore(d),
			Grade:           GradeOf(m.strategyScore(d)),
			KeyOK:           keyOk,
			KeyN:            keyTotal,
			ResourcesDetail: detail,
			VideoChecked:    videoChecked,
			VideoOK:         videoOK,
			FreezeChecked:   freezeChecked,
			FreezeBlocked:   freezeBlocked,
		}

		if !sleepCtx(testCtx, 2*time.Second) {
			goto applyBest
		}
	}

applyBest:
	// Отмена — восстанавливаем исходную стратегию, ничего не применяем.
	if testCtx.Err() != nil {
		logWarn("cancelled — restoring original strategy: " + originalStrategy)
		results <- AutoTestResult{Type: "info", Message: "Подбор отменён — восстанавливаем исходную стратегию"}
		if originalStrategy != "" {
			if err := m.applyStrategy(originalStrategy); err != nil {
				logWarn("restore failed: " + err.Error())
			}
		}
		results <- AutoTestResult{Type: "done", Cancelled: true}
		return
	}

	log(fmt.Sprintf("applyBest: %d results", len(allResults)))
	if len(allResults) == 0 {
		logErr("no working strategies found")
		results <- AutoTestResult{Type: "info", Message: "Нет рабочих стратегий"}
		if originalStrategy != "" {
			m.applyStrategy(originalStrategy)
		}
		results <- AutoTestResult{Type: "done", Error: "no working strategy"}
		return
	}

	m.sortAutoResults(allResults)

	// Игровой прогон финалистов (топ-5 по баллу): отдельные игровые баллы и
	// значки «игровая». Только по явной галочке (withGame): прогон тяжёлый —
	// по умолчанию подбор его не делает. ПКМ-проверку одной стратегии не
	// трогаем. Фаза сама возвращает игровой фильтр к исходному режиму.
	if onlyStrategy == "" && withGame {
		finalists := allResults
		if len(finalists) > 5 {
			finalists = finalists[:5]
		}
		m.RunGamePhase(testCtx, finalists, func(r AutoTestResult) { results <- r })
		if testCtx.Err() != nil {
			logWarn("cancelled during game phase — restoring original strategy: " + originalStrategy)
			results <- AutoTestResult{Type: "info", Message: "Подбор отменён — восстанавливаем исходную стратегию"}
			if originalStrategy != "" {
				m.applyStrategy(originalStrategy)
			}
			results <- AutoTestResult{Type: "done", Cancelled: true}
			return
		}
	}

	best := allResults[0]
	log(fmt.Sprintf("best: %s (%d/%d, %dms)", best.Strategy, best.Ok, best.Total, best.AvgMs))

	if !applyBest {
		// Промежуточная группа умного подбора: применять нельзя (группа
		// может целиком оказаться хуже предыдущей) — restores исходную,
		// решение примет вызывающий после всех групп.
		log("no-apply run: restoring original strategy " + originalStrategy)
		results <- AutoTestResult{Type: "info", Message: "Группа проверена — выбор после остальных групп"}
		if originalStrategy != "" {
			m.applyStrategy(originalStrategy)
		}
		results <- AutoTestResult{Type: "done"}
		return
	}

	// Ретай замера лучшей: скорость сильно ниже базы при высоком пинге —
	// признак того, что замер попал в разгон канала. Даём сети устаканиться,
	// перемеряем и берём лучший по скорости результат.
	if best.YandexSpeedMbps < 0.4*m.speedBase() && best.YandexPingMs > 150 {
		log(fmt.Sprintf("best measure looks ramp-limited (%.1f Mbps, base %.1f, ping %d ms) — retesting", best.YandexSpeedMbps, m.speedBase(), best.YandexPingMs))
		if sleepCtx(testCtx, 5*time.Second) {
			if ping, speed, err := netmetrics.Quick(); err == nil && speed > best.YandexSpeedMbps {
				best.YandexPingMs, best.YandexSpeedMbps = ping, speed
				log(fmt.Sprintf("retest improved best measure: %.1f Mbps / %d ms", speed, ping))
			}
		}
	}

	// R20: движок уже работает на лучшей стратегии с совпадающими аргументами —
	// переустановка не нужна независимо от «исходной» стратегии. Раньше
	// исключался только случай best == original (в режиме startup-last
	// original = SMART, а лучшая ALT2 переустанавливалась второй раз за 30 с:
	// stop/delete/create/start — инцидент 07.12 16:07).
	if m.bestAlreadyOnEngine(best.Strategy) {
		log("best already running with matching args — keeping engine as is")
	} else {
		results <- AutoTestResult{
			Type:    "info",
			Message: "Применяем лучшую. " + m.bestMessage(best),
		}

		if err := m.SetStrategy(best.Strategy); err != nil {
			logErr(fmt.Sprintf("failed to apply best: %v", err))
			results <- AutoTestResult{Type: "info", Message: "Не удалось применить: " + err.Error()}
			if originalStrategy != "" {
				m.applyStrategy(originalStrategy)
			}
			results <- AutoTestResult{Type: "done", Error: "Не удалось применить лучшую стратегию"}
			return
		}

		sleepCtx(testCtx, 4*time.Second)

		status := m.GetStatus()
		if status != StatusRunning {
			logErr(fmt.Sprintf("best strategy crashed (status=%v)", status))
			results <- AutoTestResult{Type: "info", Message: "Лучшая стратегия не запустилась, восстанавливаем исходную"}
			if originalStrategy != "" {
				m.applyStrategy(originalStrategy)
			}
			results <- AutoTestResult{Type: "done", Error: "Лучшая стратегия упала после применения"}
			return
		}
	}

	// Пост-проверка YouTube (только полный подбор — режим ПКМ не трогаем):
	// при DNS-подмене включаем DNS-функцию и перепроверяем, показывая разницу.
	if onlyStrategy == "" {
		if AutoSel().VerifyYouTube {
			m.verifyYouTubeAfterBest(testCtx, results)
		}
	}

	results <- AutoTestResult{
		Type:            "result",
		Strategy:        best.Strategy,
		ResourcesOK:     best.Ok,
		ResourcesN:      best.Total,
		ResponseMs:      best.AvgMs,
		SpeedMbps:       best.YandexSpeedMbps,
		PingMs:          best.YandexPingMs,
		Score:           m.strategyScore(best),
		Grade:           GradeOf(m.strategyScore(best)),
		KeyOK:           best.KeyOk,
		KeyN:            best.KeyTotal,
		ResourcesDetail: best.Resources,
	}
	results <- AutoTestResult{Type: "info", Message: "Применена стратегия: " + best.Strategy}
	log(fmt.Sprintf("COMPLETE: applied %s", best.Strategy))

	// Сохраняем только запись лучшей стратегии: частичные сохранения выше уже
	// записали каждую стратегию под своим именем; сваливать весь прогон в
	// запись лучшей нельзя — читатель балла возьмёт из неё чужой результат.
	bestJSON, _ := json.Marshal([]testResultData{best})
	database.SaveOperatorStrategy(opKey, best.Strategy, string(bestJSON))
	database.SetCurrentOperator(opKey, opName, best.Strategy)
	log(fmt.Sprintf("saved strategy %s for operator %s", best.Strategy, opName))

	results <- AutoTestResult{Type: "done"}
}

// verifyYouTubeAfterBest — проверяет YouTube на уровне DNS после применения
// лучшей стратегии. При DNS-подмене включает DNS-функцию через хук приложения
// (см. SetYouTubeFixHook) и перепроверяет, репортя разницу «до/после»
// в поток автоподбора.
func (m *Manager) verifyYouTubeAfterBest(ctx context.Context, results chan<- AutoTestResult) {
	emit := func(msg string) {
		select {
		case results <- AutoTestResult{Type: "info", Message: msg}:
		case <-ctx.Done():
		}
	}

	emit("Проверка YouTube (уровень DNS)...")
	before := ytcheck.Check()
	if !before.DNSPoisoned {
		if before.OK {
			emit("YouTube: доступен — DNS-подмена не обнаружена")
		} else {
			emit("YouTube недоступен, но DNS-подмены нет — причина в другом")
		}
		return
	}

	emit("YouTube: обнаружена DNS-блокировка (подмена адресов)")
	m.mu.RLock()
	fix := m.youtubeFix
	m.mu.RUnlock()
	if fix == nil {
		emit("Включить DNS автоматически нельзя — сделайте это вручную")
		return
	}

	emit("Включаем DNS и перепроверяем...")
	fix()
	time.Sleep(time.Duration(AutoSel().PauseAfterStopMs) * time.Second/1000)

	after := ytcheck.Check()
	if after.OK {
		emit("YouTube с DNS: доступен ✓ (без DNS была подмена)")
		m.log.Info("autoselect", "youtube: DNS poisoning fixed by DNS feature")
	} else {
		emit("YouTube с DNS: всё ещё недоступен — проверьте источники на вкладке DNS")
		m.log.Warn("autoselect", "youtube: still failing with DNS feature")
	}
}

// verifyStrategyApplied запрашивает у службы/процесса текущую стратегию
// и сравнивает с ожидаемой. Возвращает true если стратегия применилась.
func (m *Manager) verifyStrategyApplied(expectedFilename string) bool {
	if m.isServiceRunning() {
		svc := m.GetServiceStatus()
		if svc.Strategy != "" {
			expected := strings.TrimSuffix(expectedFilename, ".bat")
			actual := strings.TrimSuffix(svc.Strategy, ".bat")
			return actual == expected
		}
	}
	current := m.cfg.GetCurrentStrategy()
	return current == expectedFilename
}

// verifyStrategyAppliedStrict — как verifyStrategyApplied, но без фолбэка на
// config, когда служба установлена и работает: SetStrategy пишет config ДО
// фактической переустановки службы, поэтому «current == expected» из конфига
// означает «мы попросили», а не «движок работает на ней». Замер под такой
// «верификацией» шёл по предыдущей стратегии — источник завышенных баллов
// подбора. Службы нет (режим прямого процесса) — config остаётся источником.
func (m *Manager) verifyStrategyAppliedStrict(expectedFilename string) bool {
	if m.isServiceRunning() {
		svc := m.GetServiceStatus()
		return svc.Strategy != "" &&
			strings.TrimSuffix(svc.Strategy, ".bat") == strings.TrimSuffix(expectedFilename, ".bat")
	}
	return m.cfg.GetCurrentStrategy() == expectedFilename
}

// waitStrategyAppliedStrict — строгая верификация с ожиданием: после
// переустановки служба отчитывается актуальной стратегией не мгновенно.
// Опрос раз в 2с в рамках ctx (бюджет — остаток окна применения); false —
// так и не подтвердилась, кандидат бракуется без замера.
func (m *Manager) waitStrategyAppliedStrict(filename string, ctx context.Context) bool {
	for {
		if m.verifyStrategyAppliedStrict(filename) {
			return true
		}
		if !sleepCtx(ctx, 2*time.Second) {
			return false
		}
	}
}

// VerifyStrategyApplied — обёртка для app-слоя (быстрый путь стартового
// подбора): фактическая стратегия службы совпадает с ожидаемой.
func (m *Manager) VerifyStrategyApplied(expectedFilename string) bool {
	return m.verifyStrategyApplied(expectedFilename)
}
