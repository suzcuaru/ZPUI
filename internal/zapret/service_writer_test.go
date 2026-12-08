package zapret

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const legacyStrategyBody = `start "zapret" /min "%%BIN%%winws.exe" --wf-tcp=80 --dpi-desync=fake`

// swapServiceHooks подменяет SCM/реестр-точки на время теста.
func swapServiceHooks(t *testing.T) {
	t.Helper()
	origCreate, origRunning := serviceCreateFn, serviceRunningFn
	origExists, origImage, origStrategy := serviceExistsFn, serviceImagePathFn, serviceStrategyFn
	t.Cleanup(func() {
		serviceCreateFn, serviceRunningFn = origCreate, origRunning
		serviceExistsFn, serviceImagePathFn, serviceStrategyFn = origExists, origImage, origStrategy
	})
}

// prepareServiceTest ставит движок и две стратегии: general (ALT).bat —
// дефолт старт-экрана, general (USER).bat — выбор пользователя.
func prepareServiceTest(t *testing.T) (*Manager, string, string) {
	t.Helper()
	m, cfg, _ := newTestManager(t)
	os.MkdirAll(cfg.BinDir(), 0755)
	writeTestFile(t, filepath.Join(cfg.BinDir(), "winws.exe"), "fake")
	writeTestFile(t, cfg.StrategyPath("general (ALT).bat"), legacyStrategyBody)
	writeTestFile(t, cfg.StrategyPath("general (USER).bat"), legacyStrategyBody)
	cfg.SetCurrentStrategy("general (USER).bat")
	return m, "general (ALT).bat", "general (USER).bat"
}

// A9: явно переданная дефолтная стратегия не подменяет пользовательскую;
// работающая служба с той же стратегией и командной строкой не переустанавливается.
func TestInstallServiceLoggedPrefersUserStrategy(t *testing.T) {
	swapServiceHooks(t)
	m, defStrategy, userStrategy := prepareServiceTest(t)

	var creates int32
	serviceCreateFn = func(*Manager, string) error {
		atomic.AddInt32(&creates, 1)
		return nil
	}
	serviceExistsFn = func(string) bool { return false }
	serviceRunningFn = func(*Manager) bool { return false }
	serviceStrategyFn = func(*Manager) string { return "" }
	serviceImagePathFn = func(string) (string, error) { return "", os.ErrNotExist }

	res, err := m.InstallServiceLogged(defStrategy)
	if err != nil {
		t.Fatalf("InstallServiceLogged: %v", err)
	}
	if res == nil || res.Strategy != userStrategy {
		t.Fatalf("strategy = %+v, want user strategy %s", res, userStrategy)
	}
	if got := atomic.LoadInt32(&creates); got != 1 {
		t.Fatalf("service creates = %d, want 1", got)
	}

	argsLine := m.fileArgsLine(userStrategy, m.cfg.StrategyPath(userStrategy))
	if argsLine == "" {
		t.Fatal("fixture: empty args line")
	}
	imagePath := `"C:\fake\winws.exe" ` + argsLine
	serviceExistsFn = func(string) bool { return true }
	serviceRunningFn = func(*Manager) bool { return true }
	serviceStrategyFn = func(*Manager) string { return userStrategy }
	serviceImagePathFn = func(string) (string, error) { return imagePath, nil }

	res, err = m.InstallServiceLogged(defStrategy)
	if err != nil {
		t.Fatalf("InstallServiceLogged (already running): %v", err)
	}
	if res == nil || !res.Running {
		t.Fatalf("expected running result, got %+v", res)
	}
	if got := atomic.LoadInt32(&creates); got != 1 {
		t.Fatalf("service reinstalled: creates = %d, want 1", got)
	}
}

// A8: параллельные восстановление состояния и установка службы сериализуются,
// служба создаётся один раз, итоговая стратегия — пользовательская.
func TestConcurrentRestoreAndInstall(t *testing.T) {
	swapServiceHooks(t)
	m, _, userStrategy := prepareServiceTest(t)

	argsLine := m.fileArgsLine(userStrategy, m.cfg.StrategyPath(userStrategy))
	if argsLine == "" {
		t.Fatal("fixture: empty args line")
	}

	var running atomic.Bool
	var creates int32
	serviceCreateFn = func(*Manager, string) error {
		atomic.AddInt32(&creates, 1)
		time.Sleep(50 * time.Millisecond)
		running.Store(true)
		return nil
	}
	serviceExistsFn = func(string) bool { return running.Load() }
	serviceRunningFn = func(*Manager) bool { return running.Load() }
	serviceStrategyFn = func(*Manager) string { return userStrategy }
	serviceImagePathFn = func(string) (string, error) { return `"C:\fake\winws.exe" ` + argsLine, nil }

	snap := &BackupSnapshot{
		WasService:      true,
		ServiceStrategy: userStrategy,
		Strategy:        userStrategy,
		UserLists:       map[string]string{},
	}

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		errs <- m.RestoreState(snap)
	}()
	go func() {
		defer wg.Done()
		_, err := m.InstallServiceLogged(m.DefaultStrategyName())
		errs <- err
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent writer failed: %v", err)
		}
	}

	if got := atomic.LoadInt32(&creates); got != 1 {
		t.Fatalf("service creates = %d, want 1 (writers must serialize and skip)", got)
	}
	if got := m.cfg.GetCurrentStrategy(); got != userStrategy {
		t.Fatalf("final strategy = %q, want user strategy %q", got, userStrategy)
	}
}

// R9: ожидающий запрос не завершается, пока писатель держит замок.
func TestWaitServiceIdleBlocks(t *testing.T) {
	m, _, _ := newTestManager(t)
	m.applyMu.Lock()
	done := make(chan struct{})
	go func() {
		m.WaitServiceIdle()
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("WaitServiceIdle returned while a writer held the lock")
	case <-time.After(100 * time.Millisecond):
	}
	m.applyMu.Unlock()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("WaitServiceIdle did not return after the writer released")
	}
}
