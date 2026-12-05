package zapret

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// set32Bit подменяет битность процесса (тесты гоняются на amd64).
func set32Bit(t *testing.T, v bool) {
	t.Helper()
	old := processIs32BitFn
	processIs32BitFn = func() bool { return v }
	t.Cleanup(func() { processIs32BitFn = old })
}

// zapret2DistFiles / legacyDistFiles — минимальные архивы двух семейств.
func zapret2DistFiles() map[string]string {
	return map[string]string{
		"bin/winws2.exe":       "fake-winws2",
		"bin/WinDivert.dll":    "fake-divert",
		"bin/WinDivert64.sys":  "fake-sys64",
		"service.bat":          "set LOCAL_VERSION=2.0.0\r\n",
		"general.bat":          "--wf-tcp-out --lua-desync\r\n",
		"general (ALT).bat":    "--wf-tcp-out --lua-desync\r\n",
		"lists/list-large.txt": "example.com\n",
	}
}

func legacyDistFiles() map[string]string {
	return map[string]string{
		"bin/winws.exe":        "fake-winws",
		"bin/WinDivert.dll":    "fake-divert",
		"bin/WinDivert64.sys":  "fake-sys64",
		"service.bat":          "set LOCAL_VERSION=1.10.5\r\n",
		"general.bat":          "--wf-tcp=80 --dpi-desync=fake\r\n",
		"general (ALT).bat":    "--wf-tcp=80 --dpi-desync=fake\r\n",
		"lists/list-large.txt": "example.com\n",
	}
}

func TestVersionIsZapret2(t *testing.T) {
	cases := []struct {
		ver  string
		want bool
	}{
		{"2.0.0", true},
		{"2.1", true},
		{"v2.0.1", true},
		{"1.10.4", false},
		{"1.9.9d", false},
		{"unknown", false},
		{"", false},
	}
	for _, c := range cases {
		if got := VersionIsZapret2(c.ver); got != c.want {
			t.Errorf("VersionIsZapret2(%q) = %v, want %v", c.ver, got, c.want)
		}
	}
}

func TestDistIsZapret2ByMarkers(t *testing.T) {
	// Версия 1.x, но маркеры winws2/zapret2 в URL/notes выдают семейство.
	if !distIsZapret2("1.9.9", "https://host/zapret2-1.9.9.zip") {
		t.Error("marker winws2 in URL not detected")
	}
	if !distIsZapret2("1.9.9", "дистрибутив zapret2-core") {
		t.Error("marker zapret2 in notes not detected")
	}
	if distIsZapret2("1.10.4", "https://github.com/Flowseal/zapret-discord-youtube/releases/download/v1.10.4/zapret-discord-youtube-v1.10.4.zip") {
		t.Error("plain 1.10.4 dist marked as zapret2")
	}
}

func TestPickCompatVersion32(t *testing.T) {
	list := []serverZapretVersion{
		{Version: "2.0.0"},
		{Version: "1.10.4"},
		{Version: "1.10.2"},
		{Version: "1.9.9d"},
	}
	if got := pickCompatVersion(list); got != "1.10.4" {
		t.Errorf("pickCompatVersion = %q, want 1.10.4", got)
	}
	only2x := []serverZapretVersion{{Version: "2.0.0"}, {Version: "2.1"}}
	if got := pickCompatVersion(only2x); got != "" {
		t.Errorf("pickCompatVersion(all 2.x) = %q, want empty", got)
	}
}

func TestPickCompatTag32(t *testing.T) {
	tags := []string{"v2.0.0", "v1.10.4", "v1.9.9d"}
	if got := pickCompatTag(tags); got != "1.10.4" {
		t.Errorf("pickCompatTag = %q, want 1.10.4", got)
	}
	if got := pickCompatTag([]string{"v2.0.0"}); got != "" {
		t.Errorf("pickCompatTag(all 2.x) = %q, want empty", got)
	}
}

// На 32-бит скачивание дистрибутива 2.0+ отвергается до сети; 1.x проходит гейт.
func TestDownloadUpdateInfoArchGate(t *testing.T) {
	m, _, _ := newTestManager(t)
	set32Bit(t, true)

	_, err := m.DownloadUpdateInfo(&UpdateInfo{LatestVersion: "2.0.0", DownloadURL: "https://example.invalid/z.zip"}, nil)
	if !errors.Is(err, ErrZapret2Arch32) {
		t.Fatalf("2.0.0 on 386: err = %v, want ErrZapret2Arch32", err)
	}

	// Совместимая 1.x гейт не проходит — ошибка уже про пустой URL, не про архив.
	_, err = m.DownloadUpdateInfo(&UpdateInfo{LatestVersion: "1.10.4", DownloadURL: ""}, nil)
	if err == nil || strings.Contains(err.Error(), "не поддерживает 32-бит") {
		t.Fatalf("1.10.4 on 386: err = %v, want URL error (gate not triggered)", err)
	}
}

// 2.0.0-архив на 32-бит бракуется до записи файлов.
func TestExtractRejectsZapret2ArchiveOn386(t *testing.T) {
	m, cfg, zapretDir := newTestManager(t)
	set32Bit(t, true)

	zipPath := writeTestZip(t, zapret2DistFiles())
	err := m.extractUpdate(zipPath)
	if !errors.Is(err, ErrZapret2Arch32) {
		t.Fatalf("extract 2.0 dist on 386: err = %v, want ErrZapret2Arch32", err)
	}
	if _, serr := os.Stat(filepath.Join(cfg.BinDir(), "winws2.exe")); serr == nil {
		t.Error("winws2.exe must not be extracted on 386")
	}
	_ = zapretDir
}

// Архив с 1.x на 32-бит ставится, WinDivert32.sys из binaries/windows-x86
// раскладывается в bin.
func TestExtractPlacesWinDivert32On386(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	set32Bit(t, true)

	files := legacyDistFiles()
	files["binaries/windows-x86/WinDivert32.sys"] = "fake-sys32"
	zipPath := writeTestZip(t, files)

	if err := m.extractUpdate(zipPath); err != nil {
		t.Fatalf("extract 1.x dist on 386: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.BinDir(), "WinDivert32.sys")); err != nil {
		t.Errorf("bin/WinDivert32.sys not placed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.BinDir(), "winws.exe")); err != nil {
		t.Errorf("winws.exe not extracted: %v", err)
	}
}

// Обязательный .sys arch-aware: на 386 — WinDivert32.sys, а при его отсутствии
// в каталоге допускается WinDivert64.sys (дистрибутивы Flowseal кладут только 64).
func TestWinDivertSysArchAware(t *testing.T) {
	_, cfg, _ := newTestManager(t)
	set32Bit(t, true)

	if got := winDivertSys(cfg); got != "bin/WinDivert32.sys" {
		t.Errorf("empty dir: sys = %q, want bin/WinDivert32.sys", got)
	}
	os.MkdirAll(cfg.BinDir(), 0755)
	os.WriteFile(filepath.Join(cfg.BinDir(), "WinDivert64.sys"), []byte("x"), 0644)
	if got := winDivertSys(cfg); got != "bin/WinDivert64.sys" {
		t.Errorf("only 64.sys present: sys = %q, want bin/WinDivert64.sys", got)
	}
	os.WriteFile(filepath.Join(cfg.BinDir(), "WinDivert32.sys"), []byte("x"), 0644)
	if got := winDivertSys(cfg); got != "bin/WinDivert32.sys" {
		t.Errorf("32.sys present: sys = %q, want bin/WinDivert32.sys", got)
	}

	set32Bit(t, false)
	if got := winDivertSys(cfg); got != "bin/WinDivert64.sys" {
		t.Errorf("amd64: sys = %q, want bin/WinDivert64.sys", got)
	}
}

// Сценарий автоотката: на 32-бит с установленным движком 2.0 установка
// совместимого 1.x сносит winws2.exe, ставит winws.exe, обновляет версию и
// оставляет zapret1-совместимую стратегию.
func TestRollbackToCompat32OnMocks(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	set32Bit(t, true)

	// Установленный 2.0: winws2 + nfqws2-стратегия как текущая.
	for name, content := range zapret2DistFiles() {
		path := filepath.Join(cfg.GetZapretPath(), filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(path), 0755)
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	strategy := "general (ALT).bat"
	cfg.SetCurrentStrategy(strategy)
	m.version = detectZapretVersion(cfg)

	download := func(info *UpdateInfo, fn ProgressFn) (string, error) {
		return writeTestZip(t, legacyDistFiles()), nil
	}
	info := &UpdateInfo{LatestVersion: "1.10.5", DownloadURL: "mock://compat"}
	if err := m.rollbackToCompat32(info, nil, download); err != nil {
		t.Fatalf("rollbackToCompat32: %v", err)
	}

	if _, err := os.Stat(filepath.Join(cfg.BinDir(), "winws2.exe")); !os.IsNotExist(err) {
		t.Error("winws2.exe must be removed after rollback")
	}
	if _, err := os.Stat(filepath.Join(cfg.BinDir(), "winws.exe")); err != nil {
		t.Errorf("winws.exe not installed: %v", err)
	}
	if v := m.GetVersion(); v != "1.10.5" {
		t.Errorf("version after rollback = %q, want 1.10.5", v)
	}
	if cur := cfg.GetCurrentStrategy(); cur != strategy {
		t.Errorf("strategy = %q, want preserved %q (1.x syntax after overwrite)", cur, strategy)
	}
	if !strategyFitsEngine(m.strategyContent(t, cfg.GetCurrentStrategy()), false) {
		t.Error("current strategy must fit zapret1 after rollback")
	}
}

// Тот же откат, но текущая стратегия — zapret2-пресет, которого нет в поставке
// 1.x: маппинг обязан переключить на совместимую из поставки.
func TestRollbackToCompat32MapsStrategy(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	set32Bit(t, true)

	for name, content := range zapret2DistFiles() {
		path := filepath.Join(cfg.GetZapretPath(), filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(path), 0755)
		os.WriteFile(path, []byte(content), 0644)
	}
	os.WriteFile(cfg.StrategyPath("general (Z2).bat"), []byte("--wf-tcp-out --lua-desync\r\n"), 0644)
	cfg.SetCurrentStrategy("general (Z2).bat")
	m.version = detectZapretVersion(cfg)

	download := func(info *UpdateInfo, fn ProgressFn) (string, error) {
		return writeTestZip(t, legacyDistFiles()), nil
	}
	if err := m.rollbackToCompat32(&UpdateInfo{LatestVersion: "1.10.5", DownloadURL: "mock://compat"}, nil, download); err != nil {
		t.Fatalf("rollbackToCompat32: %v", err)
	}

	cur := cfg.GetCurrentStrategy()
	if cur == "general (Z2).bat" {
		t.Error("zapret2-only strategy must be replaced")
	}
	data := m.strategyContent(t, cur)
	if !strategyFitsEngine(data, false) {
		t.Errorf("strategy %q does not fit zapret1: %q", cur, data)
	}
}

// На 64-бит откат не выполняется (гард процесса).
func TestRollbackToCompat32SkippedOnAmd64(t *testing.T) {
	m, _, _ := newTestManager(t)
	set32Bit(t, false)
	err := m.rollbackToCompat32(&UpdateInfo{LatestVersion: "1.10.5", DownloadURL: "mock://"}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "32-битной сборке") {
		t.Fatalf("amd64 rollback: err = %v, want arch guard", err)
	}
}

func (m *Manager) strategyContent(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(m.cfg.StrategyPath(name))
	if err != nil {
		t.Fatalf("read strategy %s: %v", name, err)
	}
	return string(data)
}
