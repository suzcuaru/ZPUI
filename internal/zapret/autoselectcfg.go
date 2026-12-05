package zapret

// Настройки алгоритма подбора стратегий: серверный версионированный набор
// (CRM → вкладка «Подбор», блок autoselect в sync.pull / v5 state.sync).
// Раньше всё это были константы пакета; теперь — поля конфига с теми же
// значениями по умолчанию. Приложение (app-слой) применяет блок через
// ApplyAutoSelectCfg; до первого применения работает дефолт.
//
// Состав ключей зеркалит валидатор CRM (crm/handlers_algorithm.go); лишние
// и неизвестные ключи игнорируются — набор расширяем без обновления клиента.

import (
	"encoding/json"
	"sync"
)

// AutoSelectCfg — параметрический набор алгоритма подбора.
type AutoSelectCfg struct {
	// Грейды балла (0..100): S ≥ GradeS, A ≥ GradeA, B ≥ GradeB,
	// C ≥ GradeC, D — ниже (в т.ч. отрезанные фильтром ключевых — сразу D).
	GradeS float64 `json:"grade_s"`
	GradeA float64 `json:"grade_a"`
	GradeB float64 `json:"grade_b"`
	GradeC float64 `json:"grade_c"`
	KeyFilterPct float64 `json:"key_filter_pct"`
	// Веса компонентов балла
	ScoreWeightAvail float64 `json:"score_weight_avail"`
	ScoreWeightKey   float64 `json:"score_weight_key"`
	ScoreWeightPing  float64 `json:"score_weight_ping"`
	ScoreWeightSpeed float64 `json:"score_weight_speed"`
	// Нормировки пинга/скорости (абсолютная шкала)
	PingNormBestMs       float64 `json:"ping_norm_best_ms"`
	PingNormWorstMs      float64 `json:"ping_norm_worst_ms"`
	SpeedNormWorstMbps   float64 `json:"speed_norm_worst_mbps"`
	SpeedNormBestMbps    float64 `json:"speed_norm_best_mbps"`
	SpeedRatioFull       float64 `json:"speed_ratio_full"`
	SpeedRatioZero       float64 `json:"speed_ratio_zero"`
	PingRatioFull        float64 `json:"ping_ratio_full"`
	PingRatioZero        float64 `json:"ping_ratio_zero"`
	GameBadgeThreshold   float64 `json:"game_badge_threshold"`
	SpeedBaseFloor       float64 `json:"speed_base_floor"`
	// Тайминги (сек/мс)
	EngineStartTimeoutSec     int `json:"engine_start_timeout_sec"`
	EngineStartTimeoutLongSec int `json:"engine_start_timeout_long_sec"`
	CheckTimeoutSec           int `json:"check_timeout_sec"`
	PauseAfterStartMs         int `json:"pause_after_start_ms"`
	PauseAfterChangeMs        int `json:"pause_after_change_ms"`
	PauseAfterStopMs          int `json:"pause_after_stop_ms"`
	PauseVerifyMs             int `json:"pause_verify_ms"`
	// Умный подбор
	SmartAcceptableScore float64 `json:"smart_acceptable_score"`
	PoolExtraRandom      int     `json:"pool_extra_random"`
	// Автосмена
	AutoSwitchThresholdPct float64 `json:"auto_switch_threshold_pct"`
	AutoSwitchIntervalMin  int     `json:"auto_switch_interval_min"`
	// Проверки
	VerifyYouTube bool `json:"verify_youtube"`
	// VerifyVideo — video-проба redirector.googlevideo.com в подборах;
	// VerifyFreeze — freeze-проба «замирание на 16–20 КБ». Поражение пробы
	// снимает с балла стратегии VideoPenalty/FreezePenalty очков.
	VerifyVideo    bool    `json:"verify_video"`
	VerifyFreeze   bool    `json:"verify_freeze"`
	VideoPenalty   float64 `json:"video_penalty"`
	FreezePenalty  float64 `json:"freeze_penalty"`
}

// DefaultAutoSelectCfg — прежние константы пакета (история в score.go).
func DefaultAutoSelectCfg() AutoSelectCfg {
	return AutoSelectCfg{
		GradeS: 90,
		GradeA: 80,
		GradeB: 70,
		GradeC: 60,
		KeyFilterPct: 70,

		// Доступность (общая + ключевые) — доминирует: 60 из 100.
		ScoreWeightAvail: 40,
		ScoreWeightKey:   20,
		ScoreWeightPing:  15,
		ScoreWeightSpeed: 25,

		PingNormBestMs:     25,
		PingNormWorstMs:    90,
		SpeedNormWorstMbps: 1,
		SpeedNormBestMbps:  50,

		SpeedRatioFull: 0.85,
		SpeedRatioZero: 0.2,
		PingRatioFull:  1.15,
		PingRatioZero:  3.0,

		GameBadgeThreshold: 60,
		SpeedBaseFloor:     0.4,

		EngineStartTimeoutSec:     30,
		EngineStartTimeoutLongSec: 60,
		CheckTimeoutSec:           60,
		PauseAfterStartMs:         4000,
		PauseAfterChangeMs:        8000,
		PauseAfterStopMs:          2000,
		PauseVerifyMs:             1500,

		SmartAcceptableScore: 70,
		PoolExtraRandom:      2,

		AutoSwitchThresholdPct: 40,
		AutoSwitchIntervalMin:  30,

		VerifyYouTube: true,
		VerifyVideo:   true,
		VerifyFreeze:  true,
		VideoPenalty:  12,
		FreezePenalty: 15,
	}
}

var (
	autoSelMu   sync.RWMutex
	autoSelCfg  = DefaultAutoSelectCfg()
	autoSelUsed bool // серверный набор вообще применялся (для UI «чья версия»)
)

// AutoSel — снимок текущего набора (потокобезопасно).
func AutoSel() AutoSelectCfg {
	autoSelMu.RLock()
	defer autoSelMu.RUnlock()
	return autoSelCfg
}

// AutoSelIsCustom — применён ли серверный набор (иначе — дефолт).
func AutoSelIsCustom() bool {
	autoSelMu.RLock()
	defer autoSelMu.RUnlock()
	return autoSelUsed
}

// ApplyAutoSelectCfg — применить серверный блок (data из sync.pull/state.sync,
// autoselect.data): числовые ключи по имени поля JSON, неизвестные — мимо.
// Пустой data = возврат к дефолту (набор в CRM сброшен).
func ApplyAutoSelectCfg(data map[string]any) {
	cfg := DefaultAutoSelectCfg()
	if len(data) > 0 {
		// через JSON: имена полей структур уже совпадают с ключами сервера
		if raw, err := json.Marshal(data); err == nil {
			_ = json.Unmarshal(raw, &cfg)
		}
	}
	autoSelMu.Lock()
	autoSelCfg = cfg
	autoSelUsed = len(data) > 0
	autoSelMu.Unlock()
}
