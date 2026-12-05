package extension

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// cmpSemver — числовое сравнение x.y.z для теста (в приложении инжектится
// updater.CompareVersions через SetVersionCmp).
func cmpSemver(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if x != y {
			if x > y {
				return 1
			}
			return -1
		}
	}
	return len(pa) - len(pb)
}

// TestUpdateURL — адрес update-манифеста строится от сервера управления,
// пустой сервер даёт пустой URL.
func TestUpdateURL(t *testing.T) {
	if got := UpdateURL(""); got != "" {
		t.Fatalf("empty server: got %q", got)
	}
	if got := UpdateURL("http://srv:8080/"); got != "http://srv:8080/updates/extension/update.xml" {
		t.Fatalf("got %q", got)
	}
}

// TestEnsureLocalPackage — канонический путь: пакет приложения новее —
// копируется в standalone-каталог; standalone свежее — остаётся; пакетов
// нет — ошибка.
func TestEnsureLocalPackage(t *testing.T) {
	SetVersionCmp(cmpSemver)
	exeDir := t.TempDir()
	dir := t.TempDir()

	if _, _, err := ensureLocalPackage(exeDir, dir); err == nil {
		t.Fatal("no packages anywhere: want error")
	}

	appPkg := filepath.Join(exeDir, "components", "extension")
	if err := os.MkdirAll(appPkg, 0o755); err != nil {
		t.Fatal(err)
	}
	crx := crxWithManifest(t, `{"manifest_version":3,"name":"ZPUI","version":"1.0.0"}`)
	if err := os.WriteFile(filepath.Join(appPkg, File), crx, 0o644); err != nil {
		t.Fatal(err)
	}

	// Пакет приложения единственный — копируется в standalone-каталог,
	// путь регистрации указывает туда.
	p, v, err := ensureLocalPackage(exeDir, dir)
	if err != nil || v != "1.0.0" || filepath.Dir(p) != dir {
		t.Fatalf("first ensure: p=%q v=%q err=%v", p, v, err)
	}

	// Standalone новее — не перезаписывается старым пакетом приложения.
	newer := crxWithManifest(t, `{"manifest_version":3,"name":"ZPUI","version":"2.0.0"}`)
	if err := os.WriteFile(filepath.Join(dir, File), newer, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, v, err := ensureLocalPackage(exeDir, dir); err != nil || v != "2.0.0" {
		t.Fatalf("newer local kept: v=%q err=%v", v, err)
	}

	// Пакет приложения новее — копируется поверх.
	evenNewer := crxWithManifest(t, `{"manifest_version":3,"name":"ZPUI","version":"3.0.0"}`)
	if err := os.WriteFile(filepath.Join(appPkg, File), evenNewer, 0o644); err != nil {
		t.Fatal(err)
	}
	p, v, err = ensureLocalPackage(exeDir, dir)
	if err != nil || v != "3.0.0" || !strings.HasSuffix(p, File) {
		t.Fatalf("app newer copied: p=%q v=%q err=%v", p, v, err)
	}
}
