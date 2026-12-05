package components

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCatalogCoversR6(t *testing.T) {
	want := []string{"core", "service", "tgproxy", "zapret", "extension", "wintun", "tray", "skills", "themes"}
	seen := map[string]bool{}
	for _, c := range Catalog() {
		if c.ID == "" {
			t.Fatal("component with empty id")
		}
		if seen[c.ID] {
			t.Fatalf("duplicate id %q", c.ID)
		}
		seen[c.ID] = true
	}
	for _, id := range want {
		if !seen[id] {
			t.Fatalf("catalog misses component %q", id)
		}
	}
}

func TestVersionReadWriteAt(t *testing.T) {
	dir := t.TempDir()
	if v := ReadVersionAt(dir); v != "" {
		t.Fatalf("version in empty dir = %q, want empty", v)
	}
	if err := WriteVersionAt(dir, ""); err != nil {
		t.Fatalf("write empty version: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, VersionFile)); !os.IsNotExist(err) {
		t.Fatal("empty version must not create version.txt")
	}
	if err := WriteVersionAt(dir, "1.2.3\n"); err != nil {
		t.Fatalf("write: %v", err)
	}
	if v := ReadVersionAt(dir); v != "1.2.3" {
		t.Fatalf("version = %q, want 1.2.3", v)
	}
}

func TestEnsureVersionAt(t *testing.T) {
	dir := t.TempDir()
	if err := EnsureVersionAt(dir, ""); err != nil {
		t.Fatalf("ensure empty: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, VersionFile)); !os.IsNotExist(err) {
		t.Fatal("ensure empty must not create version.txt")
	}
	if err := EnsureVersionAt(dir, "2.0.0"); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if v := ReadVersionAt(dir); v != "2.0.0" {
		t.Fatalf("version = %q, want 2.0.0", v)
	}
	if err := EnsureVersionAt(dir, "2.0.0"); err != nil {
		t.Fatalf("ensure same: %v", err)
	}
	if v := ReadVersionAt(dir); v != "2.0.0" {
		t.Fatalf("same-version ensure changed file: %q", v)
	}
}

func TestDirPathAndIsInstalled(t *testing.T) {
	root := t.TempDir()
	if got := DirPath(root, "core"); got != root {
		t.Fatalf("core dir = %q, want root %q", got, root)
	}
	want := filepath.Join(root, "components", "service")
	if got := DirPath(root, "service"); got != want {
		t.Fatalf("service dir = %q, want %q", got, want)
	}
	if IsInstalled(root, "service") {
		t.Fatal("empty install reported as installed")
	}
	if err := os.MkdirAll(want, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(want, "ZPUI-Service.exe"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write exe: %v", err)
	}
	if !IsInstalled(root, "service") {
		t.Fatal("component with key file reported as not installed")
	}
	if _, ok := ByID("no-such"); ok {
		t.Fatal("unknown id found in catalog")
	}
	if err := WriteVersion(root, "no-such", "1.0"); err == nil {
		t.Fatal("write to unknown component must fail")
	}
}

func TestInstalledVersions(t *testing.T) {
	root := t.TempDir()

	svcDir := filepath.Join(root, "components", "service")
	if err := os.MkdirAll(svcDir, 0o755); err != nil {
		t.Fatalf("mkdir service: %v", err)
	}
	if err := os.WriteFile(filepath.Join(svcDir, "ZPUI-Service.exe"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write service exe: %v", err)
	}
	if err := WriteVersionAt(svcDir, "2.0.1"); err != nil {
		t.Fatalf("write service version: %v", err)
	}

	tgpDir := filepath.Join(root, "components", "tgproxy")
	if err := os.MkdirAll(tgpDir, 0o755); err != nil {
		t.Fatalf("mkdir tgproxy: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tgpDir, "ZPUI-TgProxy.exe"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write tgproxy exe: %v", err)
	}

	zapretDir := t.TempDir()
	if err := WriteVersionAt(zapretDir, "8.0.0"); err != nil {
		t.Fatalf("write zapret version: %v", err)
	}

	list := InstalledVersions(root, Options{
		ZapretDir: zapretDir,
		Fallbacks: map[string]func() string{
			"tgproxy": func() string { return "1.11.3" },
			"core":    func() string { return "5.5.5" },
		},
	})

	byID := map[string]Info{}
	for _, i := range list {
		byID[i.ID] = i
	}
	if len(list) != 9 {
		t.Fatalf("installed list length = %d, want 9", len(list))
	}

	svc := byID["service"]
	if svc.Version != "2.0.1" || svc.Source != SourceVersionFile || !svc.Installed || !svc.Required {
		t.Fatalf("service info wrong: %+v", svc)
	}

	tgp := byID["tgproxy"]
	if tgp.Version != "1.11.3" || tgp.Source != SourceFallback || !tgp.Installed || tgp.Required {
		t.Fatalf("tgproxy info wrong: %+v", tgp)
	}

	core := byID["core"]
	if core.Version != "5.5.5" || core.Source != SourceFallback || core.Installed {
		t.Fatalf("core info wrong: %+v", core)
	}

	zap := byID["zapret"]
	if zap.Version != "8.0.0" || zap.Source != SourceVersionFile {
		t.Fatalf("zapret info wrong: %+v", zap)
	}
	if zap.Dir != filepath.ToSlash(zapretDir) {
		t.Fatalf("zapret dir = %q, want override %q", zap.Dir, filepath.ToSlash(zapretDir))
	}

	tray := byID["tray"]
	if tray.Version != "" || tray.Source != "" {
		t.Fatalf("tray must allow missing version: %+v", tray)
	}

	wt := byID["wintun"]
	if wt.Installed || wt.Version != "" {
		t.Fatalf("wintun info wrong: %+v", wt)
	}
}

func TestVersionInfoVersionFakeFile(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "fake.exe")
	if err := os.WriteFile(fake, []byte("not an exe"), 0o644); err != nil {
		t.Fatalf("write fake exe: %v", err)
	}
	if v := VersionInfoVersion(fake); v != "" {
		t.Fatalf("VersionInfoVersion(fake) = %q, want empty", v)
	}
	if err := EnsureFromVersionInfo(dir, "fake.exe"); err != nil {
		t.Fatalf("EnsureFromVersionInfo: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, VersionFile)); !os.IsNotExist(err) {
		t.Fatal("EnsureFromVersionInfo must not write version.txt without VERSIONINFO")
	}
}
