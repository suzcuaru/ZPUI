package extension

import (
	"os"
	"path/filepath"
	"testing"
)

// TestVerGreater — численное сравнение версий: 1.0.10 > 1.0.9, отстающие
// сегменты, пустая версия всегда старше; независимость от инжекта
// updater.CompareVersions.
func TestVerGreater(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"1.0.5", "1.0.3", true},
		{"1.0.3", "1.0.5", false},
		{"1.0.5", "1.0.5", false},
		{"1.0.10", "1.0.9", true}, // не строковое сравнение
		{"1.0", "1.0.1", false},
		{"1.0.1", "1.0", true},
		{"2.0", "1.9.9", true},
		{"", "1.0.0", false},
		{"1.0.0", "", true},
		{"", "", false},
	}
	for _, c := range cases {
		if got := verGreater(c.a, c.b); got != c.want {
			t.Errorf("verGreater(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// TestReadProfileStateVersion — версия плагина берётся из manifest записи
// профиля (то, что браузер реально распаковал), а не из реестра.
func TestReadProfileStateVersion(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "profile")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	prefsFile(t, dir, "Secure Preferences",
		`"disable_reasons":[],"manifest":{"name":"ZPUI","version":"1.0.3"}`)
	ps := readProfileState(filepath.Join(dir, "Secure Preferences"))
	if ps.present != 1 || ps.version != "1.0.3" {
		t.Fatalf("got present=%d version=%q, want 1/1.0.3", ps.present, ps.version)
	}

	// Запись без manifest (старые профили) — версия пустая, но плагин есть.
	dir2 := filepath.Join(t.TempDir(), "profile")
	if err := os.MkdirAll(dir2, 0o755); err != nil {
		t.Fatal(err)
	}
	prefsFile(t, dir2, "Preferences", `"disable_reasons":[]`)
	ps = readProfileState(filepath.Join(dir2, "Preferences"))
	if ps.present != 1 || ps.version != "" {
		t.Fatalf("no manifest: got present=%d version=%q, want 1/\"\"", ps.present, ps.version)
	}
}

// TestProfileSummaryVersions — сводка по профилям: наибольшая из
// распакованных версий (несколько профилей), состояние — как раньше.
func TestProfileSummaryVersions(t *testing.T) {
	b, ok := byID("chrome")
	if !ok {
		t.Fatal("chrome пропал из списка браузеров")
	}
	base := t.TempDir()
	writeProfile := func(name, file, entry string) {
		t.Helper()
		d := filepath.Join(base, "Google", "Chrome", "User Data", name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		prefsFile(t, d, file, entry)
	}
	// Default: 1.0.1 выключен; Profile 1: 1.0.5 включён.
	writeProfile("Default", "Secure Preferences",
		`"disable_reasons":[256],"manifest":{"version":"1.0.1"}`)
	writeProfile("Profile 1", "Preferences",
		`"disable_reasons":[],"manifest":{"version":"1.0.5"}`)

	sum := b.profileSummaryIn(base)
	if sum.state != StateEnabled {
		t.Fatalf("state = %q, want enabled", sum.state)
	}
	if sum.version != "1.0.5" {
		t.Fatalf("version = %q, want 1.0.5 (наибольшая среди профилей)", sum.version)
	}

	// Нет записей вовсе — пустая сводка.
	if sum := b.profileSummaryIn(t.TempDir()); sum.state != "" || sum.version != "" {
		t.Fatalf("empty base: got %q/%q", sum.state, sum.version)
	}

	// Забытый каталог Extensions\<ID> без записи в Preferences версию не даёт:
	// плагина в профиле нет — и версии «не установленного» быть не должно.
	base3 := t.TempDir()
	ext3 := filepath.Join(base3, "Google", "Chrome", "User Data", "Default", "Extensions", ID)
	if err := os.MkdirAll(filepath.Join(ext3, "1.0.1_0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if sum := b.profileSummaryIn(base3); sum.state != "" || sum.version != "" {
		t.Fatalf("leftover dir without prefs entry: got %q/%q, want \"\"/\"\"", sum.state, sum.version)
	}
}

// TestDirVersionFallback — если в записи Preferences нет manifest.version,
// версия берётся из распакованных каталогов Extensions\<ID>\<версия>_N.
func TestDirVersionFallback(t *testing.T) {
	b, ok := byID("chrome")
	if !ok {
		t.Fatal("chrome пропал из списка браузеров")
	}
	base := t.TempDir()
	profile := filepath.Join(base, "Google", "Chrome", "User Data", "Default")
	ext := filepath.Join(profile, "Extensions", ID)
	for _, v := range []string{"1.0.1_0", "1.0.3_0", "not-a-version_0", "1.0.10_0"} {
		if err := os.MkdirAll(filepath.Join(ext, v), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	prefsFile(t, profile, "Preferences", `"disable_reasons":[]`)

	sum := b.profileSummaryIn(base)
	if sum.state != StateEnabled {
		t.Fatalf("state = %q, want enabled", sum.state)
	}
	if sum.version != "1.0.10" {
		t.Fatalf("dir fallback version = %q, want 1.0.10", sum.version)
	}

	// manifest.version приоритетнее каталога: профиль 1.0.3, в каталоге и
	// 1.0.1_0, и 1.0.3_0 — берётся из записи.
	base2 := t.TempDir()
	profile2 := filepath.Join(base2, "Google", "Chrome", "User Data", "Default")
	ext2 := filepath.Join(profile2, "Extensions", ID)
	for _, v := range []string{"1.0.1_0", "1.0.3_0"} {
		if err := os.MkdirAll(filepath.Join(ext2, v), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	prefsFile(t, profile2, "Preferences", `"disable_reasons":[],"manifest":{"version":"1.0.3"}`)
	if sum := b.profileSummaryIn(base2); sum.version != "1.0.3" {
		t.Fatalf("manifest version priority: got %q, want 1.0.3", sum.version)
	}
}

// TestRemoveLocalPackageIn — «удалить полностью» убирает каталог standalone-
// пакета целиком; несуществующий каталог — nil без ошибки.
func TestRemoveLocalPackageIn(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, File), []byte("Cr24"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "version.txt"), []byte("1.0.5"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := removeLocalPackageIn(dir); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("каталог остался: %v", err)
	}
	// Повторный вызов — тихо.
	if err := removeLocalPackageIn(dir); err != nil {
		t.Fatalf("second remove: %v", err)
	}
}
