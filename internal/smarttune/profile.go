package smarttune

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"zpui/internal/config"
	"zpui/internal/database"
)

// Профиль тюнера — ФАЙЛ, не база (спека 2026-12-06, R4d):
// <dataDir>/providers/<slug-оператора>/smart-tune.json. Человекочитаемый,
// редактируемый, попадает в бекапы данных. Лучшая конфигурация, приоры
// параметров, DNS-рекомендация и компактная история волн.
//
// Профиль — per-ASN (уточнение владельца 06.12): каталог ключуется по
// ASN-каноничному ключу оператора (database.ResolveOperatorByASN), одна сеть
// под разными geo-IP именами = один профиль; второй компьютер с тем же ASN
// стартует из того же знания.

const profileFileName = "smart-tune.json"

// WaveSummary — компактный итог волны (история профиля).
type WaveSummary struct {
	Wave      int     `json:"wave"`
	Attempts  int     `json:"attempts"`
	BestScore float64 `json:"best_score"`
	Outcome   string  `json:"outcome,omitempty"`
}

// Profile — профиль оператора для тюнера SMART.
type Profile struct {
	Version           int                 `json:"version"`
	Operator          string              `json:"operator"`
	ASN               string              `json:"asn,omitempty"`
	UpdatedAt         int64               `json:"updated_at"`
	Best              *config.SmartConfig `json:"best,omitempty"`
	BestScore         float64             `json:"best_score"`
	Priors            map[string]int      `json:"priors,omitempty"`
	DnsRecommendation []string            `json:"dns_recommendation,omitempty"`
	Waves             []WaveSummary       `json:"waves,omitempty"`
}

// CanonOperator — per-ASN канонический ключ оператора и его ASN. ASN
// оператора неизвестен — ключ возвращается как есть.
func CanonOperator(key string) (canonKey, asn string) {
	key = strings.TrimSpace(key)
	if key == "" {
		return "unknown", ""
	}
	info, err := database.GetOperatorInfo(key)
	if err != nil || info == nil || strings.TrimSpace(info.ASN) == "" {
		return key, ""
	}
	asn = strings.ToUpper(strings.TrimSpace(info.ASN))
	if canon, _, err := database.ResolveOperatorByASN(asn); err == nil && canon != "" {
		return canon, asn
	}
	return key, asn
}

// ProfilePath — путь файла профиля оператора (per-ASN slug).
func ProfilePath(dataDir, operator string) string {
	slug, _ := CanonOperator(operator)
	return filepath.Join(dataDir, "providers", OperatorSlug(slug), profileFileName)
}

// ProfileLoad — профиль оператора; файла нет/битый — nil.
func ProfileLoad(dataDir, operator string) *Profile {
	data, err := os.ReadFile(ProfilePath(dataDir, operator))
	if err != nil {
		return nil
	}
	var p Profile
	if json.Unmarshal(data, &p) != nil || p.Version <= 0 {
		return nil
	}
	return &p
}

// ProfileSave пишет профиль (каталог создаётся); ключ профиля канонизируется.
func ProfileSave(dataDir, operator string, p *Profile) error {
	if p == nil {
		return nil
	}
	canon, asn := CanonOperator(operator)
	p.Version = 1
	p.Operator = canon
	p.ASN = asn
	p.UpdatedAt = time.Now().Unix()
	path := ProfilePath(dataDir, canon)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// RecommendedDns — рекомендованный набор провайдеров из профиля (пусто —
// рекомендации нет).
func RecommendedDns(dataDir, operator string) []string {
	p := ProfileLoad(dataDir, operator)
	if p == nil {
		return nil
	}
	return p.DnsRecommendation
}

// OperatorSlug — файловый ключ оператора: транслит+дефисы, lowercase.
// «PJSC Rostelecom» → «pjsc-rostelecom»; кириллица транслитерируется,
// прочие символы схлопываются в один дефис.
func OperatorSlug(operator string) string {
	s := strings.ToLower(strings.TrimSpace(operator))
	var b strings.Builder
	gap := true
	for _, r := range s {
		if tr, ok := translitRune(r); ok {
			b.WriteString(tr)
			gap = false
			continue
		}
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			gap = false
			continue
		}
		if !gap {
			b.WriteByte('-')
			gap = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "unknown"
	}
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

// translitRune — транслитерация кириллицы для slug.
func translitRune(r rune) (string, bool) {
	m := map[rune]string{
		'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "e",
		'ж': "zh", 'з': "z", 'и': "i", 'й': "y", 'к': "k", 'л': "l", 'м': "m",
		'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u",
		'ф': "f", 'х': "kh", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'щ': "sch",
		'ъ': "", 'ы': "y", 'ь': "", 'э': "e", 'ю': "yu", 'я': "ya",
	}
	if s, ok := m[r]; ok {
		return s, true
	}
	return "", false
}
