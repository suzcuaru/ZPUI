package updater

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Цели сборки: нормализация аргумента и явная ошибка со списком.
func TestResolveBuildTarget(t *testing.T) {
	for in, want := range map[string]string{
		"":         BuildTargetFull,
		"full":     BuildTargetFull,
		"ALL":      BuildTargetFull,
		"App":      "app",
		"tgproxy":  "tgproxy",
		" Service": "service",
		"extension": "extension",
	} {
		got, err := ResolveBuildTarget(in)
		if err != nil || got != want {
			t.Errorf("ResolveBuildTarget(%q) = %q, %v; want %q", in, got, err, want)
		}
	}

	// tray/smarttune выведены (foldin 07.12): цель больше не существует.
	if _, err := ResolveBuildTarget("tray"); err == nil {
		t.Error("removed target tray must fail")
	}
	_, err := ResolveBuildTarget("widget")
	if err == nil || !strings.Contains(err.Error(), "widget") || !strings.Contains(err.Error(), "tgproxy") {
		t.Errorf("unknown target must fail listing targets, got %v", err)
	}
}

// Раскладка компонентной сборки: dist/components/<id>/<ver>.
func TestResolveComponentDist(t *testing.T) {
	spec, err := ResolveComponentDist(`C:\repo`, "tgproxy", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(spec.DistDir, filepath.Join("dist", "components", "tgproxy", "1.0.0")) {
		t.Errorf("unexpected dist dir: %s", spec.DistDir)
	}
	if spec.Artifact != "ZPUI-TgProxy.exe" {
		t.Errorf("artifact = %q", spec.Artifact)
	}
	if _, err := ResolveComponentDist(`C:\repo`, "tgproxy", ""); err == nil {
		t.Error("empty version must fail")
	}
	if _, err := ResolveComponentDist(`C:\repo`, "widget", "1.0.0"); err == nil {
		t.Error("unknown component must fail")
	}
}

// Дымок записи метаданных компонентной сборки (без реальной сборки).
func TestWriteComponentDistMeta(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "ZPUI-TgProxy.exe"), []byte("x"), 0o644)
	spec := ComponentDistSpec{ID: "tgproxy", Version: "1.0.0", DistDir: dir, Artifact: "ZPUI-TgProxy.exe"}
	if err := WriteComponentDistMeta(spec); err != nil {
		t.Fatal(err)
	}

	ver, err := os.ReadFile(filepath.Join(dir, "version.txt"))
	if err != nil || strings.TrimSpace(string(ver)) != "1.0.0" {
		t.Errorf("version.txt = %q, %v", string(ver), err)
	}
	mfData, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var mf ComponentManifest
	if err := json.Unmarshal(mfData, &mf); err != nil {
		t.Fatal(err)
	}
	if mf.Component != "tgproxy" || mf.Version != "1.0.0" || mf.Artifact != "ZPUI-TgProxy.exe" {
		t.Errorf("manifest fields wrong: %+v", mf)
	}
	for _, f := range mf.Files {
		if f == "manifest.json" {
			t.Error("manifest.json must not list itself")
		}
	}
	if len(mf.Files) != 2 { // exe + version.txt
		t.Errorf("files = %v", mf.Files)
	}
}

// FindBuiltComponentDir находит ранее собранный артефакт и пуст на отсутствие.
func TestFindBuiltComponentDir(t *testing.T) {
	repo := t.TempDir()
	if d := FindBuiltComponentDir(repo, "service", "1.1.0"); d != "" {
		t.Errorf("missing artifact must return empty, got %q", d)
	}
	dir := filepath.Join(repo, "dist", "components", "service", "1.1.0")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "ZPUI-Service.exe"), []byte("x"), 0o644)
	if d := FindBuiltComponentDir(repo, "service", "1.1.0"); d != dir {
		t.Errorf("FindBuiltComponentDir = %q, want %q", d, dir)
	}
}
