package zapret

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zpui/internal/components"
)

// A1: версия комплекта (LOCAL_VERSION service.bat) главнее устаревшего
// version.txt, и version.txt приводится к ней.
func TestDetectVersionFromServiceBat(t *testing.T) {
	m, _, zapretDir := newTestManager(t)
	writeTestFile(t, filepath.Join(zapretDir, "service.bat"), "set LOCAL_VERSION=2.0.0\r\n")
	writeTestFile(t, filepath.Join(zapretDir, "version.txt"), "1.10.4\n")

	if got := m.GetVersion(); got != "2.0.0" {
		t.Fatalf("version = %q, want 2.0.0 (service.bat wins over stale version.txt)", got)
	}
	if got := components.ReadVersionAt(zapretDir); got != "2.0.0" {
		t.Fatalf("version.txt = %q, want rewritten 2.0.0", got)
	}
}

// A2: service.bat без версии → version.txt; ничего нет → unknown.
func TestDetectVersionFallbacks(t *testing.T) {
	_, cfg, zapretDir := newTestManager(t)
	writeTestFile(t, filepath.Join(zapretDir, "service.bat"), "echo no version here\r\n")

	writeTestFile(t, filepath.Join(zapretDir, "version.txt"), "1.10.4\n")
	if got := detectZapretVersion(cfg); got != "1.10.4" {
		t.Fatalf("version = %q, want 1.10.4 from version.txt", got)
	}

	os.Remove(filepath.Join(zapretDir, "version.txt"))
	if got := detectZapretVersion(cfg); got != "unknown" {
		t.Fatalf("version = %q, want unknown", got)
	}

	writeTestFile(t, filepath.Join(zapretDir, "ENGINE_VERSION"), "3.1.0\n")
	if got := detectZapretVersion(cfg); got != "3.1.0" {
		t.Fatalf("version = %q, want 3.1.0 from ENGINE_VERSION", got)
	}
}

// A3: после установки из архива версия менеджера равна версии комплекта из
// архива, даже если version.txt до установки был устаревшим.
func TestInstallFromArchivePinsDeclaredVersion(t *testing.T) {
	m, cfg, zapretDir := newTestManager(t)
	strategy := "general (ALT).bat"
	writeTestFile(t, cfg.StrategyPath(strategy), "--wf-tcp=80 --dpi-desync=fake\r\n")
	cfg.SetCurrentStrategy(strategy)
	writeTestFile(t, filepath.Join(zapretDir, "version.txt"), "1.10.4\n")

	zipPath := writeTestZip(t, coreArchiveFiles())
	if err := m.applyDownloadedZip(zipPath, nil); err != nil {
		t.Fatalf("applyDownloadedZip: %v", err)
	}

	want := "99.9"
	if got := m.GetVersion(); got != want {
		t.Fatalf("manager version = %q, want %q", got, want)
	}
	if got := components.ReadVersionAt(zapretDir); got != want {
		t.Fatalf("version.txt = %q, want %q", got, want)
	}
	if !strings.HasPrefix(want, "99") {
		t.Fatalf("fixture changed unexpectedly: %q", want)
	}
}
