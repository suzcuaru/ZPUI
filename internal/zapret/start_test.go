package zapret

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Регрессия самодедлока: StartWithStrategy держал m.mu через defer Unlock и
// после запуска процесса брал его повторно для проверки «жив ли через 2с» —
// функция зависала навсегда, унося с собой весь менеджер (GetStatus и все
// биндинги переставали отвечать, стартовый экран застревал на connect).
func TestStartWithStrategyProcessModeNoDeadlock(t *testing.T) {
	m, cfg, _ := newTestManager(t)

	binDir := cfg.BinDir()
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}
	testExe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(testExe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "winws.exe"), src, 0755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{
		filepath.Join(binDir, "WinDivert.dll"),
		filepath.Join(binDir, "WinDivert64.sys"),
		filepath.Join(cfg.GetZapretPath(), "service.bat"),
		filepath.Join(cfg.GetZapretPath(), "general.bat"),
	} {
		if err := os.WriteFile(f, nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	writeStrategyFile(t, cfg.StrategyPath("general (T).bat"), "@echo off\r\nwinws.exe --filter-tcp=443\r\n")

	// Дочерний процесс — копия тестового бинарника; переменная уводит его
	// TestMain в режим «просто жить» (main_test.go). Дочерний наследует env.
	os.Setenv("ZPUI_TEST_FAKE_WINWS", "1")
	defer os.Unsetenv("ZPUI_TEST_FAKE_WINWS")

	done := make(chan error, 1)
	go func() { done <- m.StartWithStrategy("general (T).bat") }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("StartWithStrategy: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("StartWithStrategy не вернулся за 15с — повторный захват мьютекса под своим локом (самодедлок)")
	}

	m.mu.Lock()
	cmd := m.cmd
	m.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		t.Fatal("процесс не запущен")
	}
	cmd.Process.Kill()
}
