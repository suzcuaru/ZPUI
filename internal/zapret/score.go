package zapret

import (
	"encoding/json"
	"sort"
	"strings"

	"zpui/internal/blockcheck"
	"zpui/internal/database"
)

// ============================================================
// БАЛЛЬНАЯ СИСТЕМА СТРАТЕГИЙ (0..100)
//
// Балл складывается из четырёх компонентов с фиксированными весами:
//   доступность общих ресурсов — 40
//   доступность ключевых ресурсов — 20
//   пинг (замер Яндекса) — 15
//   скорость (замер Яндекса) — 25
// Доступность (общая + ключевые) доминирует — 60 из 100: стратегия, не
// отстающая по доступности, но уступающая в пинге/скорости, всё равно
// набирает хорошие баллы, а лучшая по скорости И доступности — в приоритете.
//
// Есть измеренная база прямого канала (MeasureChannelBase — замер скорости
// и пинга БЕЗ стратегий в начале ручного подбора): компоненты скорости и
// пинга считаются отношением к базе. Скорость: ≥85% базы — весь вес, ниже —
// линейный спад до нуля на 20% базы, быстрее базы — всё равно весь вес.
// Пинг: ≤1.15 базы — весь вес, рост отношения снижает линейно до нуля на 3х.
// Базы нет — прежние абсолютные нормы (снапшоты Интернетметра для скорости:
// 1 Мбит/с — ноль, 50 Мбит/с — максимум; пинг 25–90 мс).
//
// Замера нет (<=0 — сеть/зеркало недоступны) — вес компоненты переносится
// на доступность: отсутствие данных не штрафует и не награждает стратегию.
//
// ГРЕЙДЫ (пороги — серверный набор подбора, дефолт 90/80/70/60):
//   S ≥ 90, A ≥ 80, B ≥ 70, C ≥ 60, D — ниже 60.
// Стратегия, не прошедшая быструю проверку (этап 1, фильтр ключевых),
// получает D сразу — см. KeySweepNames (status «filtered»).
//
// Нормировка фиксированная, не по прогону: баллы сравнимы между прогонами,
// устройствами и серверной агрегацией (сервер ранжирует по средней
// доступности сэмплов — своей формулой; клиентская балансировка кандидатов
// и выбор лучшей — только по этой формуле).
// ============================================================

// Вес/нормировки балла — поля AutoSelectCfg (autoselectcfg.go; значения по
// умолчанию = прежние константы, серверный набор подбора их перекрывает).
// GameBadgeThreshold() — игровой балл, начиная с которого стратегия получает
// значок «игровая» и право включения игрового фильтра.
func GameBadgeThreshold() float64 { return AutoSel().GameBadgeThreshold }

// ScoreComponents — разложение балла по компонентам (для UI).
type ScoreComponents struct {
	Availability float64 `json:"availability"` // % общих ресурсов
	KeyResources float64 `json:"key_resources"` // % ключевых; <0 — данных нет
	PingMs       float64 `json:"ping_ms"`       // <=0 — замера нет
	SpeedMbps    float64 `json:"speed_mbps"`    // <=0 — замера нет
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func normPingScore(pingMs float64) float64 {
	c := AutoSel()
	return clamp01((c.PingNormWorstMs - pingMs) / (c.PingNormWorstMs - c.PingNormBestMs))
}

func normSpeedScore(mbps float64) float64 {
	c := AutoSel()
	return clamp01((mbps - c.SpeedNormWorstMbps) / (c.SpeedNormBestMbps - c.SpeedNormWorstMbps))
}

// normSpeedWithBase — компонент скорости с базой канала: скорость
// нормируется относительно типовой загрузки канала устройства
// (медиана Интернетметра за 24 ч, base>0), а не по фиксированной шкале:
// 48 Мбит/с — почти весь канал на линии 50 Мбит/с, но треть на 150.
// Достижение 85 % базы — максимум компоненты (замер шумный). Нет базы —
// абсолютная шкала.
// Острые пороги относительно канала: ниже 40% базы — ноль компоненты
// (стратегия душит канал), 100% базы — максимум. Разница «весь канал против
// половины» стоит ~25 баллов, а не 2–3, как на мягкой линейной шкале.
func normSpeedWithBase(mbps, baseMbps float64) float64 {
	if baseMbps <= 0 {
		return normSpeedScore(mbps)
	}
	floor := AutoSel().SpeedBaseFloor
	rel := mbps / baseMbps
	return clamp01((rel - floor) / (1 - floor))
}

// normSpeedRatio — компонент скорости относительно измеренной базы прямого
// канала: ≥85% базы — весь канал (максимум), линейный спад до нуля на 20%,
// быстрее базы — всё равно максимум (не наказываем). Нет базы — абсолютная
// шкала.
func normSpeedRatio(mbps, baseMbps float64) float64 {
	if baseMbps <= 0 {
		return normSpeedScore(mbps)
	}
	c := AutoSel()
	ratio := mbps / baseMbps
	switch {
	case ratio >= c.SpeedRatioFull:
		return 1
	case ratio <= c.SpeedRatioZero:
		return 0
	default:
		return (ratio - c.SpeedRatioZero) / (c.SpeedRatioFull - c.SpeedRatioZero)
	}
}

// normPingRatio — компонент пинга относительно базы: ≤1.15 базы — максимум,
// рост отношения линейно снижает до нуля на 3х. Нет базы — абсолютная шкала.
func normPingRatio(pingMs, basePingMs float64) float64 {
	if basePingMs <= 0 {
		return normPingScore(pingMs)
	}
	c := AutoSel()
	ratio := pingMs / basePingMs
	switch {
	case ratio <= c.PingRatioFull:
		return 1
	case ratio >= c.PingRatioZero:
		return 0
	default:
		return (c.PingRatioZero - ratio) / (c.PingRatioZero - c.PingRatioFull)
	}
}

// ScoreWeighted — итоговый балл по компонентам. keyPct < 0 (нет данных)
// переносит вес ключевых на доступность; pingMs/speedMbps <= 0 (замер не
// удался) переносят свой вес туда же — отсутствующие данные нейтральны.
func ScoreWeighted(availabilityPct, keyPct, pingMs, speedMbps float64) float64 {
	return ScoreWeightedWithBase(availabilityPct, keyPct, pingMs, speedMbps, 0)
}

// ScoreWeightedWithBase — как ScoreWeighted, но компонент скорости
// нормируется относительно базы канала устройства (baseMbps>0).
func ScoreWeightedWithBase(availabilityPct, keyPct, pingMs, speedMbps, speedBaseMbps float64) float64 {
	c := AutoSel()
	avWeight := c.ScoreWeightAvail + c.ScoreWeightKey + c.ScoreWeightPing + c.ScoreWeightSpeed
	if keyPct >= 0 {
		avWeight -= c.ScoreWeightKey
	}
	if pingMs > 0 {
		avWeight -= c.ScoreWeightPing
	}
	if speedMbps > 0 {
		avWeight -= c.ScoreWeightSpeed
	}
	av := clamp01(availabilityPct / 100) * avWeight
	key := 0.0
	if keyPct >= 0 {
		key = clamp01(keyPct / 100) * c.ScoreWeightKey
	}
	ping := 0.0
	if pingMs > 0 {
		ping = normPingScore(pingMs) * c.ScoreWeightPing
	}
	speed := 0.0
	if speedMbps > 0 {
		speed = normSpeedWithBase(speedMbps, speedBaseMbps) * c.ScoreWeightSpeed
	}
	total := av + key + ping + speed
	if total > 100 {
		total = 100
	}
	if total < 0 {
		total = 0
	}
	return total
}

// ScoreWeightedWithMeasuredBase — как ScoreWeighted, но скорость и пинг
// нормируются отношением к измеренной базе прямого канала (замер без
// стратегий в начале ручного подбора).
func ScoreWeightedWithMeasuredBase(availabilityPct, keyPct, pingMs, speedMbps, baseSpeedMbps, basePingMs float64) float64 {
	c := AutoSel()
	avWeight := c.ScoreWeightAvail + c.ScoreWeightKey + c.ScoreWeightPing + c.ScoreWeightSpeed
	if keyPct >= 0 {
		avWeight -= c.ScoreWeightKey
	}
	if pingMs > 0 {
		avWeight -= c.ScoreWeightPing
	}
	if speedMbps > 0 {
		avWeight -= c.ScoreWeightSpeed
	}
	av := clamp01(availabilityPct / 100) * avWeight
	key := 0.0
	if keyPct >= 0 {
		key = clamp01(keyPct / 100) * c.ScoreWeightKey
	}
	ping := 0.0
	if pingMs > 0 {
		ping = normPingRatio(pingMs, basePingMs) * c.ScoreWeightPing
	}
	speed := 0.0
	if speedMbps > 0 {
		speed = normSpeedRatio(speedMbps, baseSpeedMbps) * c.ScoreWeightSpeed
	}
	total := av + key + ping + speed
	if total > 100 {
		total = 100
	}
	if total < 0 {
		total = 0
	}
	return total
}

// ScoreStrategy — балл без данных по ключевым ресурсам и скорости (совместимость).
func ScoreStrategy(availabilityPct, pingMs float64) float64 {
	return ScoreWeighted(availabilityPct, -1, pingMs, -1)
}

// GradeOf — грейд стратегии по баллу: S/A/B/C/D. Пороги — серверный набор
// подбора (GradeS/GradeA/GradeB/GradeC; дефолт 90/80/70/60, D — ниже).
func GradeOf(score float64) string {
	c := AutoSel()
	switch {
	case score >= c.GradeS:
		return "S"
	case score >= c.GradeA:
		return "A"
	case score >= c.GradeB:
		return "B"
	case score >= c.GradeC:
		return "C"
	default:
		return "D"
	}
}

// WeakestComponent — компонент, внёсший меньше всего относительно своего
// максимума ("availability" | "key" | "ping" | "speed" | "" при пустых данных).
// Компоненты без замера (ping/speed <=0, key <0) в «худшие» не попадают:
// нет данных — не слабое место.
func WeakestComponent(c ScoreComponents) string {
	return WeakestComponentN(c, 0, 0)
}

// WeakestComponentN — как WeakestComponent, но пинг/скорость нормируются
// сохранённой базой прямого канала (normPingRatio/normSpeedRatio) — той же,
// что в балле записи (ScoreWeightedWithMeasuredBase). Базы нет (0) —
// прежние абсолютные нормы.
func WeakestComponentN(c ScoreComponents, baseSpeedMbps, basePingMs float64) string {
	type w struct {
		name  string
		score float64
	}
	parts := []w{{"availability", clamp01(c.Availability / 100)}}
	if c.KeyResources >= 0 {
		parts = append(parts, w{"key", clamp01(c.KeyResources / 100)})
	}
	if c.PingMs > 0 {
		parts = append(parts, w{"ping", normPingRatio(c.PingMs, basePingMs)})
	}
	if c.SpeedMbps > 0 {
		parts = append(parts, w{"speed", normSpeedRatio(c.SpeedMbps, baseSpeedMbps)})
	}
	weakest, worst := "", 2.0
	for _, p := range parts {
		if p.score < worst {
			worst, weakest = p.score, p.name
		}
	}
	return weakest
}

// isKeyTarget — ключевой ресурс: голос/медиа Discord, видео YouTube, Steam.
// IsKeyTarget — основной ресурс (как при подборе стратегий): discord,
// youtube/googlevideo/ytimg, steam. Экспорт для дашборда и телеметрии.
func IsKeyTarget(name, url string) bool { return isKeyTarget(name, url) }

// keyResourceDomains — список основных ресурсов (семейства Discord, YouTube,
// Steam) по листам запрета (list-general.txt и родственные). Ресурс считается
// основным, если его хост равен домену из списка или оканчивается на него.
// Используется и баллом стратегий (key_ok/key_total), и панелью «Основные»
// на дашборде, и телеметрией data.resources.
var keyResourceDomains = []string{
	// Discord
	"discord.com", "discord.gg", "discord.media", "discord.app", "discord.co",
	"discord.dev", "discord.new", "discord.store", "discord.status",
	"discord.design", "discord.gift", "discord.gifts", "discordapp.com",
	"discordapp.net", "discordcdn.com", "discord-activities.com",
	"discordactivities.com", "discordmerch.com", "discordpartygames.com",
	"discordsays.com", "discordsez.com", "discordstatus.com", "dis.gd",
	"discord-attachments-uploads-prd.storage.googleapis.com",
	// YouTube
	"youtube.com", "youtu.be", "ytimg.com", "googlevideo.com", "ggpht.com",
	"youtube-nocookie.com", "youtubei.googleapis.com",
	// Steam
	"steampowered.com", "steamcommunity.com", "steamcontent.com",
	"steamstatic.com", "steamserver.net", "steamuserscontentfiles.com",
}

// keyTargetHost — хост цели: из имени или URL (цель может быть и доменом).
func keyTargetHost(name, url string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		s = url
	}
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.Index(s, "@"); i >= 0 {
		s = s[i+1:]
	}
	if i := strings.Index(s, ":"); i >= 0 {
		s = s[:i]
	}
	return strings.ToLower(strings.TrimSpace(s))
}

// KeyTargetHost — экспорт для дедупа key-целей по хосту в internal/app
// (построчные записи истории и телеметрия матчатся по тому же хосту).
func KeyTargetHost(name, url string) string { return keyTargetHost(name, url) }

func isKeyTarget(name, url string) bool {
	host := keyTargetHost(name, url)
	if host == "" {
		return false
	}
	for _, d := range keyResourceDomains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// KeyTargetsFrom — key-подмножество целей из листов запрета (def+user):
// хост матчится с keyResourceDomains. Дедуп по URL-хосту (один хост,
// записанный в лист доменом и полной URL-строкой, не считается дважды)
// и сортировка по хосту — на одинаковых листах набор и порядок всегда
// одинаковы.
func KeyTargetsFrom(targets []blockcheck.BulkTarget) []blockcheck.BulkTarget {
	out := make([]blockcheck.BulkTarget, 0, len(targets))
	seen := make(map[string]bool, len(targets))
	for _, t := range targets {
		if !isKeyTarget(t.Name, t.URL) {
			continue
		}
		h := keyTargetHost(t.Name, t.URL)
		if seen[h] {
			continue
		}
		seen[h] = true
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		hi, hj := keyTargetHost(out[i].Name, out[i].URL), keyTargetHost(out[j].Name, out[j].URL)
		if hi != hj {
			return hi < hj
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// ScoreInfo — балл стратегии для UI: из последнего сохранённого результата
// теста + игровой балл из strategy_games.
type ScoreInfo struct {
	Score        float64 `json:"score"`
	Grade        string  `json:"grade"`
	Availability float64 `json:"availability"`
	KeyResources float64 `json:"key_resources"` // -1 — данных нет
	SpeedMbps    float64 `json:"speed_mbps"`
	PingMs       float64 `json:"ping_ms"`
	Weakest      string  `json:"weakest"`
	GameScore    float64 `json:"game_score"`
	GameBadge    bool    `json:"game_badge"`
	// Детали игрового прогона — для подсказки на карточке (пинг, платформы).
	GamePingMs int64 `json:"game_ping_ms,omitempty"`
	GameOk     int   `json:"game_ok,omitempty"`
	GameTotal  int   `json:"game_total,omitempty"`
	// GfTCP/GfUDP — порты игрового фильтра, подобранные для стратегии
	// (пусто = порты не подбирались).
	GameGfTCP string `json:"game_gf_tcp,omitempty"`
	GameGfUDP string `json:"game_gf_udp,omitempty"`
	// Сетевые пробы записи (video/freeze): Checked=false — проба не состоялась.
	VideoChecked  bool `json:"video_checked,omitempty"`
	VideoOK       bool `json:"video_ok,omitempty"`
	FreezeChecked bool `json:"freeze_checked,omitempty"`
	FreezeBlocked bool `json:"freeze_blocked,omitempty"`
}

// ScoreFromStoredResults — расчёт балла из сохранённого auto_test_results
// (JSON []testResultData из operator_strategies). strategy — имя файла записи:
// в массиве берётся последняя запись именно этой стратегии (в старых записях
// под одним именем мог лежать весь прогон). ok=false — данных нет.
func (m *Manager) ScoreFromStoredResults(autoTestResultsJSON, strategy string) (ScoreInfo, bool) {
	info := ScoreInfo{KeyResources: -1}
	var rs []testResultData
	if strings.TrimSpace(autoTestResultsJSON) == "" {
		return info, false
	}
	if err := json.Unmarshal([]byte(autoTestResultsJSON), &rs); err != nil || len(rs) == 0 {
		return info, false
	}
	pick := func(match bool) *testResultData {
		for i := len(rs) - 1; i >= 0; i-- {
			d := &rs[i]
			// filtered-записи (этап 1) имеют собственный маркер и Total по
			// ключевым целям — не пропускаем, иначе эра теряет грейд D.
			if d.Total == 0 && d.Status != "filtered" {
				continue
			}
			if match && strategy != "" && d.Strategy != strategy {
				continue
			}
			return d
		}
		return nil
	}
	d := pick(true)
	if d == nil {
		d = pick(false)
	}
	if d == nil {
		return info, false
	}

	if g, _, err := database.GetStrategyGame(d.Strategy); err == nil && g.Strategy != "" {
		info.GameScore = g.Score
		info.GameBadge = g.Score >= GameBadgeThreshold()
		info.GamePingMs = g.PingMs
		info.GameOk = g.Ok
		info.GameTotal = g.Total
		info.GameGfTCP = g.GfTCP
		info.GameGfUDP = g.GfUDP
	}
	// Отрезана ключевым фильтром (этап 1 подбора): полного теста не было —
	// явный маркер эры «отфильтрованная», балл нулевой, грейд D.
	if d.Status == "filtered" {
		info.Score = 0
		info.Grade = "D"
		return info, true
	}
	pct := float64(d.Ok) / float64(d.Total) * 100
	keyPct := -1.0
	if d.KeyTotal > 0 {
		keyPct = float64(d.KeyOk) / float64(d.KeyTotal) * 100
	}
	// База из самой записи (сохранена при прогоне): балл и слабое звено
	// считаются одной нормировкой навсегда, без зависимости от TTL флага
	// базы. Старые записи без базы — прежний путь scoreFor и абсолютная
	// шкала слабого звена.
	if d.BaseSpeedMbps > 0 || d.BasePingMs > 0 {
		info.Score = applyProbePenalties(ScoreWeightedWithMeasuredBase(pct, keyPct, float64(d.YandexPingMs), d.YandexSpeedMbps, d.BaseSpeedMbps, d.BasePingMs), *d)
	} else {
		info.Score = applyProbePenalties(m.scoreFor(pct, keyPct, float64(d.YandexPingMs), d.YandexSpeedMbps), *d)
	}
	// Пробы в карточке: видео/freeze — как в прогоне подбора.
	info.VideoChecked, info.VideoOK = d.VideoChecked, d.VideoOK
	info.FreezeChecked, info.FreezeBlocked = d.FreezeChecked, d.FreezeBlocked
	info.Grade = GradeOf(info.Score)
	info.Availability = pct
	info.KeyResources = keyPct
	info.SpeedMbps = d.YandexSpeedMbps
	info.PingMs = float64(d.YandexPingMs)
	info.Weakest = WeakestComponentN(ScoreComponents{
		Availability: pct, KeyResources: keyPct,
		PingMs:    float64(d.YandexPingMs),
		SpeedMbps: d.YandexSpeedMbps,
	}, d.BaseSpeedMbps, d.BasePingMs)
	return info, true
}

// StrategyScores — баллы всех стратегий с сохранёнными результатами
// (для вкладки стратегий; без сети и без повторных тестов).
func (m *Manager) StrategyScores() map[string]ScoreInfo {
	out := map[string]ScoreInfo{}
	op, err := database.GetCurrentOperator()
	if err != nil || op == nil || op.OperatorKey == "" {
		return out
	}
	existing, err := database.GetOperatorStrategies(op.OperatorKey)
	if err != nil {
		return out
	}
	for _, es := range existing {
		if info, ok := m.ScoreFromStoredResults(es.AutoTestResults, es.Strategy); ok {
			out[es.Strategy] = info
		}
	}
	return out
}

// liveScoreStatus — маркер записи-замера такта проверки ресурсов. Читатели
// берут последнюю запись стратегии (ScoreFromStoredResults), поэтому live-запись
// становится источником показываемого балла активной стратегии, а записи
// реальных прогонов остаются нетронутыми (новый прогон перезаписывает JSON целиком).
const liveScoreStatus = "live"

// UpdateLiveScore — свежий замер такта проверки ресурсов в auto_test_results
// активной стратегии: одна запись Status=="live" — in place при повторных
// вызовах (JSON не растёт), при первой — append с наследованием ping/speed/base
// последней реальной записи прогона. Реальной записи нет — наследовать нечего,
// no-op без ошибки. ok/total — доступность стандартного пула такта,
// keyOk/keyTotal — ключевых ресурсов (keyTotal==0 — ключевых в такте нет,
// наследуются из прежней записи).
func (m *Manager) UpdateLiveScore(strategy string, ok, total, keyOk, keyTotal int) error {
	if strategy == "" || total <= 0 {
		return nil
	}
	op, err := database.GetCurrentOperator()
	if err != nil {
		return err
	}
	if op == nil || op.OperatorKey == "" {
		return nil
	}
	raw, err := database.GetOperatorStrategyResults(op.OperatorKey, strategy)
	if err != nil {
		return err
	}
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var rs []testResultData
	if err := json.Unmarshal([]byte(raw), &rs); err != nil || len(rs) == 0 {
		return nil
	}

	liveIdx := -1
	real := (*testResultData)(nil)
	for i := len(rs) - 1; i >= 0; i-- {
		d := &rs[i]
		if d.Strategy != strategy {
			continue
		}
		if d.Status == liveScoreStatus {
			if liveIdx < 0 {
				liveIdx = i
			}
			continue
		}
		// pick(true)-логика ScoreFromStoredResults: пропуская Total==0 не-filtered.
		if d.Total == 0 && d.Status != "filtered" {
			continue
		}
		if real == nil {
			real = d
		}
	}

	if liveIdx >= 0 {
		lv := &rs[liveIdx]
		newKeyOk, newKeyTotal := lv.KeyOk, lv.KeyTotal
		if keyTotal > 0 {
			newKeyOk, newKeyTotal = keyOk, keyTotal
		}
		if lv.Ok == ok && lv.Total == total && lv.KeyOk == newKeyOk && lv.KeyTotal == newKeyTotal {
			return nil
		}
		lv.Ok, lv.Total, lv.KeyOk, lv.KeyTotal = ok, total, newKeyOk, newKeyTotal
	} else {
		if real == nil {
			return nil
		}
		d := *real
		d.Status = liveScoreStatus
		d.Error = ""
		d.Ok, d.Total = ok, total
		if keyTotal > 0 {
			d.KeyOk, d.KeyTotal = keyOk, keyTotal
		}
		rs = append(rs, d)
	}

	data, err := json.Marshal(rs)
	if err != nil {
		return err
	}
	return database.SetOperatorStrategyAutoTestResults(op.OperatorKey, strategy, string(data))
}
