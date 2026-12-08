package pkginst

import "testing"

// A4 (R6): smart.json (память конструктора SMART) входит в оба списка
// сохранения данных — обновление/переустановка приложения её не стирает.
func TestSmartJsonProtected(t *testing.T) {
	found := false
	for _, rel := range protectedUserRel {
		if rel == "smart.json" {
			found = true
		}
	}
	if !found {
		t.Fatal("smart.json missing from protectedUserRel (backup/restore list)")
	}
	if !isUserPath("smart.json") {
		t.Fatal("smart.json must be a user path (never unpacked over)")
	}
}
