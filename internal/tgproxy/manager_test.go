package tgproxy

import (
	"net"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	"zpui/internal/config"
	"zpui/internal/logdb"
	"zpui/internal/logger"
)

func intPtr(v int) *int { return &v }

// fallbackPort — гейт второго экземпляра: включён только при валидном
// fallback_port, отличном от основного порта.
func TestFallbackPortResolution(t *testing.T) {
	secret := "abcdef0123456789abcdef0123456789"
	cases := []struct {
		name string
		pc   config.TelegramProxyConfig
		want int
	}{
		{"key absent (nil)", config.TelegramProxyConfig{Port: 1443}, 0},
		{"explicit off", config.TelegramProxyConfig{Port: 1443, FallbackPort: intPtr(0)}, 0},
		{"default on", config.TelegramProxyConfig{Port: 1443, FallbackPort: intPtr(80)}, 80},
		{"custom port", config.TelegramProxyConfig{Port: 1443, FallbackPort: intPtr(8443)}, 8443},
		{"equals main port", config.TelegramProxyConfig{Port: 80, FallbackPort: intPtr(80)}, 0},
		{"negative", config.TelegramProxyConfig{Port: 1443, FallbackPort: intPtr(-1)}, 0},
		{"too big", config.TelegramProxyConfig{Port: 1443, FallbackPort: intPtr(70000)}, 0},
		{"main port invalid", config.TelegramProxyConfig{Port: 0, FallbackPort: intPtr(80)}, 0},
	}
	for _, c := range cases {
		c.pc.Secret = secret
		if got := fallbackPort(c.pc); got != c.want {
			t.Errorf("%s: fallbackPort = %d, want %d", c.name, got, c.want)
		}
	}
}

// Второй экземпляр получает те же секрет/настройки, но --port запасного
// порта и свой лог-файл.
func TestBuildArgsFallbackInstance(t *testing.T) {
	pc := config.TelegramProxyConfig{
		BindHost: "0.0.0.0", Port: 1443, FallbackPort: intPtr(80),
		Secret: "abcdef0123456789abcdef0123456789", PoolSize: 8,
	}
	fbPC := pc
	fbPC.Port = 80
	args := buildArgs(fbPC, `C:\logs\tgproxy-fallback.log`)
	joined := joinArgs(args)
	for _, want := range []string{
		"--port 80",
		"--host 0.0.0.0",
		"--secret abcdef0123456789abcdef0123456789",
		`--log-file C:\logs\tgproxy-fallback.log`,
		"--pool-size 8",
	} {
		if !contains(joined, want) {
			t.Fatalf("fallback args missing %q: %v", want, args)
		}
	}
	if hasPair(args, "--port", "1443") {
		t.Fatalf("fallback instance must not use main port: %v", args)
	}
}

func joinArgs(args []string) string {
	out := ""
	for i, a := range args {
		if i > 0 {
			out += " "
		}
		out += a
	}
	return out
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// Watchdog пары на стабах (ping вместо ZPUI-TgProxy.exe, готовность портов —
// слушатели теста): падение основного = рестарт ОБОИХ, падение запасного =
// отдельный рестарт без влияния на основной, Stop гасит оба.
// Реальный компонент и его пути не задействуются (exePath — заглушка,
// спавн подменён spawnFn).
func TestSupervisePairWatchdog(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-only")
	}
	t.Setenv("ZPUI_TEST_NO_SYSTEM", "1")

	dir := t.TempDir()
	cfg := config.Load(filepath.Join(dir, "config.json"), dir)

	mainLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer mainLn.Close()
	fbLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer fbLn.Close()
	mainPort := mainLn.Addr().(*net.TCPAddr).Port
	fbPortNum := fbLn.Addr().(*net.TCPAddr).Port

	if err := cfg.SetTgProxyConfig(config.TelegramProxyConfig{
		Enabled:      true,
		BindHost:     "127.0.0.1",
		Port:         mainPort,
		Secret:       "abcdef0123456789abcdef0123456789",
		FallbackPort: &fbPortNum,
	}); err != nil {
		t.Fatalf("SetTgProxyConfig: %v", err)
	}

	logMgr, err := logger.New(filepath.Join(dir, "logs"), filepath.Join(dir, "logdb"))
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	// Закрытие логгера — последним (LIFO): сначала Stop гасит процессы.
	// logdb.Close освобождает logs.db, иначе TempDir cleanup падает.
	t.Cleanup(func() { logMgr.Close(); _ = logdb.Close() })
	m := NewManager(cfg, logMgr)
	m.spawnFn = func(exe string, args []string) *exec.Cmd {
		c := exec.Command("ping", "-n", "120", "127.0.0.1")
		c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
		return c
	}
	m.exePath = "stub-not-used"
	logPath := filepath.Join(dir, "tgproxy.log")
	m.logPath = logPath
	m.fbLogPath = filepath.Join(dir, "tgproxy-fallback.log")
	m.wantRunning = true
	m.state = "starting"

	pc := cfg.GetTgProxyConfig()
	first, err := m.spawnLocked(pc, logPath)
	if err != nil {
		t.Fatalf("spawn stub: %v", err)
	}
	go m.supervise(first, pc, logPath)

	t.Cleanup(func() { m.Stop() })

	waitFor(t, 10*time.Second, func() bool {
		return m.GetStatus() == "running" && m.FallbackRunning()
	}, "pair did not reach running state")

	pids := func() (mainPID, fbPID int) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.cmd == nil || m.cmd.Process == nil || m.fbCmd == nil || m.fbCmd.Process == nil {
			return 0, 0
		}
		return m.cmd.Process.Pid, m.fbCmd.Process.Pid
	}
	killMain := func() {
		m.mu.Lock()
		c := m.cmd
		m.mu.Unlock()
		if c != nil && c.Process != nil {
			_ = c.Process.Kill()
		}
	}
	killFallback := func() {
		m.mu.Lock()
		c := m.fbCmd
		m.mu.Unlock()
		if c != nil && c.Process != nil {
			_ = c.Process.Kill()
		}
	}

	// 1) Падение основного: рестарт пары — оба PID меняются.
	mainPID1, fbPID1 := pids()
	killMain()
	waitFor(t, 10*time.Second, func() bool {
		mainPID, fbPID := pids()
		return mainPID != 0 && fbPID != 0 &&
			m.GetStatus() == "running" && m.FallbackRunning() &&
			mainPID != mainPID1 && fbPID != fbPID1
	}, "pair was not restarted after main crash")

	// 2) Падение запасного: рестарт только запасного, основной не тронут.
	mainPID2, fbPID2 := pids()
	killFallback()
	waitFor(t, 10*time.Second, func() bool {
		mainPID, fbPID := pids()
		return m.FallbackRunning() && fbPID != 0 && fbPID != fbPID2 && mainPID == mainPID2
	}, "fallback was not restarted alone / main was disturbed")

	if st := m.GetStatus(); st != "running" {
		t.Fatalf("main state after fallback crash = %q, want running", st)
	}

	// 3) Stop(): оба экземпляра гасятся, состояние честное.
	m.Stop()
	if st := m.GetStatus(); st != "stopped" {
		t.Fatalf("state after Stop = %q, want stopped", st)
	}
	if m.FallbackRunning() {
		t.Fatal("fallback still running after Stop")
	}
}

func waitFor(t *testing.T, d time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatal(msg)
}
