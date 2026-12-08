package components

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zpui/internal/updater"
)

// writeArchive складывает zip в temp-файл и возвращает путь к нему.
func writeArchive(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "pkg.zip")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// manifestFor дополняет манифест SHA-256 архива.
func manifestFor(t *testing.T, mf Manifest, archive string) Manifest {
	t.Helper()
	sha, err := updater.ComputeSHA256(archive)
	if err != nil {
		t.Fatal(err)
	}
	mf.SHA256 = sha
	return mf
}

// seedComponent создаёт установленный компонент tgproxy версии oldVer.
func seedComponent(t *testing.T, root, oldVer string) string {
	t.Helper()
	dir := DirPath(root, "tgproxy")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ZPUI-TgProxy.exe"), []byte("<html>old</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteVersionAt(dir, oldVer); err != nil {
		t.Fatal(err)
	}
	return dir
}

func readCompHTML(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(DirPath(root, "tgproxy"), "ZPUI-TgProxy.exe"))
	if err != nil {
		t.Fatalf("ZPUI-TgProxy.exe missing after install: %v", err)
	}
	return string(data)
}

func readCompVersion(t *testing.T, root string) string {
	t.Helper()
	v := ReadVersion(root, "tgproxy")
	if v == "" {
		t.Fatal("version.txt missing after install")
	}
	return v
}

func assertOldIntact(t *testing.T, root string) {
	t.Helper()
	if got := readCompHTML(t, root); got != "<html>old</html>" {
		t.Fatalf("old component content changed: %q", got)
	}
	if got := readCompVersion(t, root); got != "1.0.0" {
		t.Fatalf("old component version changed: %q", got)
	}
	entries, err := os.ReadDir(filepath.Dir(DirPath(root, "tgproxy")))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".comp-install-") {
			t.Fatalf("staging leftover after failed install: %s", e.Name())
		}
	}
}

func TestValidateManifest(t *testing.T) {
	if err := ValidateManifest(Manifest{Component: "no-such", Version: "1.0.0", SHA256: "x"}, "", "1.0.0"); err == nil {
		t.Fatal("unknown component must be rejected")
	}
	if err := ValidateManifest(Manifest{Component: "core", Version: "9.0.0", SHA256: "x"}, "", "1.0.0"); err == nil {
		t.Fatal("core must be rejected: monolith channel")
	}
	if err := ValidateManifest(Manifest{Component: "tgproxy", Version: "", SHA256: "x"}, "", "1.0.0"); err == nil {
		t.Fatal("missing version must be rejected")
	}
	if err := ValidateManifest(Manifest{Component: "tgproxy", Version: "1.0.0", SHA256: ""}, "", "1.0.0"); err == nil {
		t.Fatal("missing sha256 must be rejected")
	}
	if err := ValidateManifest(Manifest{Component: "tgproxy", Version: "1.0.0", SHA256: "x"}, "1.0.0", "1.0.0"); err == nil {
		t.Fatal("equal version must be rejected (anti-downgrade)")
	}
	if err := ValidateManifest(Manifest{Component: "tgproxy", Version: "0.9.0", SHA256: "x"}, "1.0.0", "1.0.0"); err == nil {
		t.Fatal("older version must be rejected (anti-downgrade)")
	}
	if err := ValidateManifest(Manifest{Component: "tgproxy", Version: "1.1.0", SHA256: "x", MinCore: "2.0.0"}, "", "1.5.0"); err == nil {
		t.Fatal("minCore violation must be rejected")
	}
	if err := ValidateManifest(Manifest{Component: "tgproxy", Version: "1.1.0", SHA256: "x", MinCore: "2.0.0"}, "", ""); err == nil {
		t.Fatal("unknown core version with minCore must be rejected")
	}
	if err := ValidateManifest(Manifest{Component: "tgproxy", Version: "1.1.0", SHA256: "x", MinComponent: "2.0.0"}, "1.0.0", "1.0.0"); err == nil {
		t.Fatal("minComponent violation must be rejected")
	}
	if err := ValidateManifest(Manifest{Component: "tgproxy", Version: "1.1.0", SHA256: "x", MinComponent: "2.0.0"}, "", "1.0.0"); err != nil {
		t.Fatalf("fresh install must skip minComponent: %v", err)
	}
	if err := ValidateManifest(Manifest{Component: "tgproxy", Version: "1.1.0", SHA256: "x"}, "1.0.0", "1.0.0"); err != nil {
		t.Fatalf("valid manifest must pass: %v", err)
	}
}

func TestInstallFromArchiveHappyPath(t *testing.T) {
	root := t.TempDir()
	seedComponent(t, root, "1.0.0")
	archive := writeArchive(t, map[string]string{
		"tgproxy/ZPUI-TgProxy.exe":  "<html>new</html>",
		"tgproxy/version.txt": "9.9.9-from-package",
	})
	mf := manifestFor(t, Manifest{Component: "tgproxy", Version: "1.1.0"}, archive)

	var stops, starts []string
	hooks := Hooks{
		Stop:  func(dir string) error { stops = append(stops, dir); return nil },
		Start: func(dir string) error { starts = append(starts, dir); return nil },
	}
	if err := InstallFromArchive(mf, root, "1.0.0", archive, hooks); err != nil {
		t.Fatalf("install: %v", err)
	}

	if got := readCompHTML(t, root); got != "<html>new</html>" {
		t.Fatalf("new content not installed: %q", got)
	}
	if got := readCompVersion(t, root); got != "1.1.0" {
		t.Fatalf("version.txt = %q, want 1.1.0 from manifest (not %q from zip)", got, "9.9.9-from-package")
	}
	wantDir := DirPath(root, "tgproxy")
	if len(stops) != 1 || stops[0] != wantDir || len(starts) != 1 || starts[0] != wantDir {
		t.Fatalf("hooks called wrong: stops=%v starts=%v", stops, starts)
	}
	if _, err := os.Stat(wantDir + ".bak"); !os.IsNotExist(err) {
		t.Fatalf("backup leftover after success: %v", err)
	}
}

func TestInstallFromArchiveNestedRoot(t *testing.T) {
	for _, layout := range []map[string]string{
		{"tgproxy/ZPUI-TgProxy.exe": "<html>wrapped</html>"},
		{"components/tgproxy/ZPUI-TgProxy.exe": "<html>wrapped2</html>"},
	} {
		root := t.TempDir()
		seedComponent(t, root, "1.0.0")
		archive := writeArchive(t, layout)
		mf := manifestFor(t, Manifest{Component: "tgproxy", Version: "1.1.0"}, archive)
		if err := InstallFromArchive(mf, root, "1.0.0", archive, Hooks{}); err != nil {
			t.Fatalf("install (%v): %v", layout, err)
		}
		if got := readCompHTML(t, root); !strings.HasPrefix(got, "<html>wrapped") {
			t.Fatalf("wrapper dir not stripped (%v): %q", layout, got)
		}
	}
}

func TestInstallFromArchiveBadSHA(t *testing.T) {
	root := t.TempDir()
	seedComponent(t, root, "1.0.0")
	archive := writeArchive(t, map[string]string{"ZPUI-TgProxy.exe": "<html>new</html>"})
	mf := manifestFor(t, Manifest{Component: "tgproxy", Version: "1.1.0"}, archive)
	mf.SHA256 = strings.Repeat("ab", 32)

	if err := InstallFromArchive(mf, root, "1.0.0", archive, Hooks{}); err == nil {
		t.Fatal("bad SHA must be rejected")
	} else if !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("error must mention SHA-256: %v", err)
	}
	assertOldIntact(t, root)
}

func TestInstallFromArchiveAntiDowngrade(t *testing.T) {
	root := t.TempDir()
	seedComponent(t, root, "1.0.0")
	archive := writeArchive(t, map[string]string{"ZPUI-TgProxy.exe": "<html>new</html>"})
	mf := manifestFor(t, Manifest{Component: "tgproxy", Version: "0.9.0"}, archive)

	if err := InstallFromArchive(mf, root, "1.0.0", archive, Hooks{}); err == nil {
		t.Fatal("downgrade must be rejected")
	} else if !strings.Contains(err.Error(), "не новее") {
		t.Fatalf("error must explain anti-downgrade: %v", err)
	}
	entries, err := os.ReadDir(filepath.Dir(DirPath(root, "tgproxy")))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".comp-install-") {
			t.Fatalf("staging leftover: %s", e.Name())
		}
	}
}

func TestInstallFromArchiveMinCoreReject(t *testing.T) {
	root := t.TempDir()
	seedComponent(t, root, "1.0.0")
	archive := writeArchive(t, map[string]string{"ZPUI-TgProxy.exe": "<html>new</html>"})
	mf := manifestFor(t, Manifest{Component: "tgproxy", Version: "1.1.0", MinCore: "2.0.0"}, archive)

	if err := InstallFromArchive(mf, root, "1.5.0", archive, Hooks{}); err == nil {
		t.Fatal("minCore violation must be rejected")
	} else if !strings.Contains(err.Error(), "ядро") {
		t.Fatalf("error must explain minCore: %v", err)
	}
	assertOldIntact(t, root)
}

func TestInstallFromArchiveRollbackOnBadArchive(t *testing.T) {
	root := t.TempDir()
	seedComponent(t, root, "1.0.0")
	archive := writeArchive(t, map[string]string{"../evil.txt": "boom", "ZPUI-TgProxy.exe": "<html>new</html>"})
	mf := manifestFor(t, Manifest{Component: "tgproxy", Version: "1.1.0"}, archive)

	var stops, starts int
	hooks := Hooks{
		Stop:  func(dir string) error { stops++; return nil },
		Start: func(dir string) error { starts++; return nil },
	}
	if err := InstallFromArchive(mf, root, "1.0.0", archive, hooks); err == nil {
		t.Fatal("traversal package must be rejected")
	}
	assertOldIntact(t, root)
	if stops != 1 || starts != 1 {
		t.Fatalf("stop/start hooks not balanced on rollback: stops=%d starts=%d", stops, starts)
	}
}

func TestInstallFromArchiveRollbackOnStartFailure(t *testing.T) {
	root := t.TempDir()
	seedComponent(t, root, "1.0.0")
	archive := writeArchive(t, map[string]string{"ZPUI-TgProxy.exe": "<html>new</html>"})
	mf := manifestFor(t, Manifest{Component: "tgproxy", Version: "1.1.0"}, archive)

	fail := true
	hooks := Hooks{
		Stop: func(dir string) error { return nil },
		Start: func(dir string) error {
			if fail {
				return errors.New("component did not come up")
			}
			return nil
		},
	}
	if err := InstallFromArchive(mf, root, "1.0.0", archive, hooks); err == nil {
		t.Fatal("start failure must fail the install")
	} else if !strings.Contains(err.Error(), "не поднялся") {
		t.Fatalf("error must explain start failure: %v", err)
	}
	assertOldIntact(t, root)
}

func TestInstallFromArchivePreservesUserData(t *testing.T) {
	root := t.TempDir()
	zdir := DirPath(root, "zapret")
	if err := os.MkdirAll(filepath.Join(zdir, "lists"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(zdir, "lists", "list-general-user.txt"), []byte("example.com"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(zdir, "service.bat"), []byte("set LOCAL_VERSION=1.0.0"), 0o644); err != nil {
		t.Fatal(err)
	}

	archive := writeArchive(t, map[string]string{"service.bat": "set LOCAL_VERSION=2.0.0"})
	mf := manifestFor(t, Manifest{Component: "zapret", Version: "2.0.0"}, archive)
	if err := InstallFromArchive(mf, root, "1.0.0", archive, Hooks{}); err != nil {
		t.Fatalf("install: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(zdir, "lists", "list-general-user.txt"))
	if err != nil || string(data) != "example.com" {
		t.Fatalf("user lists lost after install: %q err=%v", string(data), err)
	}
	bat, err := os.ReadFile(filepath.Join(zdir, "service.bat"))
	if err != nil || !strings.Contains(string(bat), "2.0.0") {
		t.Fatalf("service.bat not replaced: %q err=%v", string(bat), err)
	}
	if got := ReadVersion(root, "zapret"); got != "2.0.0" {
		t.Fatalf("zapret version.txt = %q, want 2.0.0", got)
	}
}

func TestInstallFromArchiveFilesAllowlist(t *testing.T) {
	root := t.TempDir()
	seedComponent(t, root, "1.0.0")
	archive := writeArchive(t, map[string]string{
		"ZPUI-TgProxy.exe": "<html>new</html>",
		"extra.txt":  "should not land",
	})
	mf := manifestFor(t, Manifest{Component: "tgproxy", Version: "1.1.0", Files: []string{"ZPUI-TgProxy.exe"}}, archive)
	if err := InstallFromArchive(mf, root, "1.0.0", archive, Hooks{}); err != nil {
		t.Fatalf("install: %v", err)
	}
	if _, err := os.Stat(filepath.Join(DirPath(root, "tgproxy"), "extra.txt")); !os.IsNotExist(err) {
		t.Fatalf("file outside allowlist extracted: %v", err)
	}
}
