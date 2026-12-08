package smarttune

import (
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Политики алгоритма тюнера — обновляемый КОМПОНЕНТ smarttune (спека
// 2026-12-06, R12/A12). Движок (фазы, замеры, применение, события, БД,
// профиль) живёт в ядре exe; ПРАВИЛА (цели аудита, группы блокировок,
// приёмы и их поля конфига, пороги волн, DNS-пресеты) — данные rules.json.
// Источник по приоритету: <exeDir>\components\smarttune\rules.json (из
// установленного компонента) → встроенный дефолт ниже.

// EmbeddedRulesVersion — версия встроенного дефолта правил (константа,
// ложится в первый релиз компонента; versions.txt smarttune=).
const EmbeddedRulesVersion = "0.1.0"

// Technique — приём движения для группы блокировок: какое поле конфига
// включать/выключать, цикл рецептов, поле повторов; file_field — файловое
// поле приёма (схема v6): альтернативные файлы инвентаря в само-коррекции.
type Technique struct {
	OnOff       string   `json:"onoff,omitempty"`
	RecipeField string   `json:"recipe_field,omitempty"`
	Recipes     []string `json:"recipes,omitempty"`
	OffValue    string   `json:"off_value,omitempty"`
	Repeats     string   `json:"repeats,omitempty"`
	FileField   string   `json:"file_field,omitempty"`
	Note        string   `json:"note,omitempty"`
}

//go:embed rules.json
var embeddedRules []byte

// Rules — политика алгоритма. Версия файла — Rules.Version.
type Rules struct {
	Version       int                  `json:"version"`
	Comment       string               `json:"comment,omitempty"`
	Tuning        TuningRules          `json:"tuning"`
	AuditTargets  []AuditTarget        `json:"audit_targets"`
	GroupHosts    map[string][]string  `json:"group_hosts"`
	InferGroups   map[string][]string  `json:"infer_groups"`
	Probes        ProbeRules           `json:"probes,omitempty"`
	Techniques    map[string]Technique `json:"techniques"`
	AllowedFields map[string]string    `json:"allowed_fields,omitempty"`
	DnsPresets    [][]string           `json:"dns_presets"`
}

// ProbeRules — функциональные пробы аудита (R1–R3). Все ключи опциональны:
// старый rules.json без блока probes даёт выключенные пробы и прежнее
// поведение (A6), встроенные правила включают видео и QUIC явно.
type ProbeRules struct {
	Video       bool   `json:"video,omitempty"`
	VoiceTarget string `json:"voice_target,omitempty"`
	QUICTarget  string `json:"quic_target,omitempty"`
	TimeoutSec  int    `json:"timeout_sec,omitempty"`
}

// VideoProbeEnabled — включена ли video-проба аудита.
func (r *Rules) VideoProbeEnabled() bool { return r != nil && r.Probes.Video }

// VoiceTarget — голосовой эндпоинт Discord (host:port; пусто — пробы нет).
func (r *Rules) VoiceTarget() string {
	if r == nil {
		return ""
	}
	return strings.TrimSpace(r.Probes.VoiceTarget)
}

// QUICTarget — QUIC-эндпоинт (host:port; пусто — пробы нет).
func (r *Rules) QUICTarget() string {
	if r == nil {
		return ""
	}
	return strings.TrimSpace(r.Probes.QUICTarget)
}

// ProbeTimeoutSec — таймаут проб в секундах (дефолт 5).
func (r *Rules) ProbeTimeoutSec() int {
	if r != nil && r.Probes.TimeoutSec > 0 && r.Probes.TimeoutSec <= 30 {
		return r.Probes.TimeoutSec
	}
	return 5
}

// TuningRules — пороги и лимиты конвейера.
type TuningRules struct {
	MaxWaves          int     `json:"max_waves"`
	CandidatesPerWave int     `json:"candidates_per_wave"`
	MinImprove        float64 `json:"min_improve"`
	RepeatsStep       int     `json:"repeats_step"`
	RepeatsMin        int     `json:"repeats_min"`
	RepeatsMax        int     `json:"repeats_max"`
	WavePauseSec      int     `json:"wave_pause_sec"`
	RunTimeoutMin     int     `json:"run_timeout_min"`
}

// AuditTarget — цель аудита блокировок и её группа.
type AuditTarget struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	Group string `json:"group"`
}

var (
	rulesMu    sync.RWMutex
	rulesCache *Rules
	rulesSrc   string
)

// LoadRules — правила тюнера: rules.json рядом с ядром (сборочные/тестовые
// раскладки), при отсутствии/поломке — встроенный дефолт (SmartTune — часть
// приложения, компонентные папки больше нет). Нормализация порогов
// (нулевые/отрицательные → дефолты) обязательна для обоих источников.
func LoadRules(exeDir string) (*Rules, string) {
	rulesMu.RLock()
	cached, src := rulesCache, rulesSrc
	rulesMu.RUnlock()
	if cached != nil {
		return cached, src
	}

	var r *Rules
	source := "embedded"
	paths := []string{
		filepath.Join(exeDir, "rules.json"),
	}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cand Rules
		if json.Unmarshal(data, &cand) == nil && cand.Version > 0 && len(cand.AuditTargets) > 0 {
			r = &cand
			source = p
			break
		}
	}
	if r == nil {
		var def Rules
		if json.Unmarshal(embeddedRules, &def) != nil {
			// Встроенный файл сломан — это ошибка сборки; отдаём пустые правила,
			// движок честно сообщит «конфигурация правил недоступна».
			rulesMu.Lock()
			rulesCache, rulesSrc = &Rules{Version: 1}, "broken-embedded"
			rulesMu.Unlock()
			return rulesCache, "broken-embedded"
		}
		r = &def
	}
	normalizeRules(r)
	rulesMu.Lock()
	rulesCache, rulesSrc = r, source
	rulesMu.Unlock()
	return r, source
}

// normalizeRules — пороги вне разумного возвращаются к дефолтам конвейера.
func normalizeRules(r *Rules) {
	t := &r.Tuning
	if t.MaxWaves <= 0 || t.MaxWaves > 5 {
		t.MaxWaves = 3
	}
	if t.CandidatesPerWave <= 0 || t.CandidatesPerWave > 6 {
		t.CandidatesPerWave = 3
	}
	if t.MinImprove < 0 {
		t.MinImprove = 0
	}
	if t.RepeatsStep <= 0 {
		t.RepeatsStep = 4
	}
	if t.RepeatsMin < 1 {
		t.RepeatsMin = 1
	}
	if t.RepeatsMax <= t.RepeatsMin || t.RepeatsMax > 30 {
		t.RepeatsMax = 30
	}
	if t.WavePauseSec < 0 {
		t.WavePauseSec = 2
	}
	if t.RunTimeoutMin <= 0 {
		t.RunTimeoutMin = 30
	}
	if r.Techniques == nil {
		r.Techniques = map[string]Technique{}
	}
	if r.GroupHosts == nil {
		r.GroupHosts = map[string][]string{}
	}
	if r.InferGroups == nil {
		r.InferGroups = map[string][]string{}
	}
}
