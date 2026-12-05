package zapret

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeTestZip упаковывает files (путь → содержимое) во временный архив
// без корневого каталога.
func writeTestZip(t *testing.T, files map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "zapret-update.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// coreArchiveFiles — минимальный архив дистрибутива: ядро + список без
// пользовательских списков (как в новых релизах Flowseal).
func coreArchiveFiles() map[string]string {
	return map[string]string{
		"bin/winws.exe":        "fake-winws",
		"bin/WinDivert.dll":    "fake-divert",
		"bin/WinDivert64.sys":  "fake-sys",
		"service.bat":          "set LOCAL_VERSION=99.9\r\n",
		"general.bat":          "@echo off\r\n",
		"lists/list-general.txt": "google.com\n",
	}
}

// Архив без пользовательских списков устанавливается: списки создаёт
// приложение, полная проверка после установки проходит.
func TestApplyDownloadedZipWithoutUserLists(t *testing.T) {
	m, cfg, zapretDir := newTestManager(t)
	strategy := "general (ALT).bat"
	content := `--hostlist="%LISTS%list-general.txt" --hostlist="%LISTS%list-general-user.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt"`
	if err := os.WriteFile(cfg.StrategyPath(strategy), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	cfg.SetCurrentStrategy(strategy)

	zipPath := writeTestZip(t, coreArchiveFiles())
	if err := m.applyDownloadedZip(zipPath, nil); err != nil {
		t.Fatalf("applyDownloadedZip: %v", err)
	}
	for _, name := range []string{"list-general-user.txt", "ipset-exclude-user.txt"} {
		if _, err := os.Stat(filepath.Join(cfg.ListsDir(), name)); err != nil {
			t.Errorf("user list %s not created: %v", name, err)
		}
	}
	if err := m.verifyEssential(); err != nil {
		t.Errorf("verifyEssential after install: %v", err)
	}
	if _, err := os.Stat(filepath.Join(zapretDir, "bin", "winws.exe")); err != nil {
		t.Errorf("winws.exe not extracted: %v", err)
	}
}

// Архив без ядра дистрибутива бракуется с перечнем отсутствующих файлов.
func TestApplyDownloadedZipMissingCore(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	files := coreArchiveFiles()
	delete(files, "bin/winws.exe")
	zipPath := writeTestZip(t, files)

	err := m.applyDownloadedZip(zipPath, nil)
	if err == nil {
		t.Fatal("expected error for archive without winws.exe")
	}
	if !strings.Contains(err.Error(), "отсутствуют обязательные файлы") || !strings.Contains(err.Error(), "winws.exe") {
		t.Fatalf("unexpected error: %v", err)
	}
	_ = cfg
}
