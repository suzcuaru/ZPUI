package app

import (
	"path/filepath"
	"testing"

	"zpui/internal/config"
	"zpui/internal/smarttune"
)

// Логика связки SMART ↔ DNS (R11/A7): восстановление после перезагрузки в
// режиме auto включает ТОЛЬКО недостающих провайдеров рекомендации; лишние
// пользовательские провайдеры не мешают; профиль с рекомендацией читается
// по транслит-slug оператора.
func TestSmartDnsRestoreLogic(t *testing.T) {
	rec := []string{"comss", "adguard"}

	// Всё уже включено — недостающих нет.
	if got := smartDnsMissing(rec, map[string]bool{"comss": true, "adguard": true}); len(got) != 0 {
		t.Fatalf("fully applied set: missing = %v, want empty", got)
	}
	// Частично — только недостающие.
	if got := smartDnsMissing(rec, map[string]bool{"comss": true}); len(got) != 1 || got[0] != "adguard" {
		t.Fatalf("partial set: missing = %v, want [adguard]", got)
	}
	// Пусто включено — вся рекомендация.
	if got := smartDnsMissing(rec, map[string]bool{}); len(got) != 2 {
		t.Fatalf("empty set: missing = %v", got)
	}
	// Лишние пользовательские провайдеры не вычитаются и не ломают набор.
	if got := smartDnsMissing(rec, map[string]bool{"cloudflare": true, "yandex": true}); len(got) != 2 {
		t.Fatalf("extra user providers must not affect recommendation: %v", got)
	}

	// Профиль оператора: рекомендация сохраняется и читается по slug
	// (транслит+дефисы), путь — providers/<slug>/smart-tune.json.
	dir := t.TempDir()
	best := config.DefaultSmartConfig()
	p := &smarttune.Profile{Best: &best, BestScore: 80, DnsRecommendation: rec}
	if err := smarttune.ProfileSave(dir, "Оператор Связи", p); err != nil {
		t.Fatalf("profile save: %v", err)
	}
	got := smarttune.RecommendedDns(dir, "Оператор Связи")
	if len(got) != 2 || got[0] != "comss" || got[1] != "adguard" {
		t.Fatalf("recommendation = %v", got)
	}
	want := filepath.Join(dir, "providers", "operator-svyazi", "smart-tune.json")
	if smarttune.ProfilePath(dir, "Оператор Связи") != want {
		t.Fatalf("profile path = %s, want %s", smarttune.ProfilePath(dir, "Оператор Связи"), want)
	}
}
