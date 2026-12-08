package zapret

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// A1 (R1–R3): паспорт в файле — все строки, формат ID, RFC 3339 с зоной,
// оператор/ASN из подставленного источника, повторная запись = новый ID.
func TestSmartPassportWrittenToFile(t *testing.T) {
	m, cfg, dir := newTestManagerNext(t)
	m.SetSmartPassportMetaFn(func() (string, string, string) {
		return "PJSC Rostelecom", "as12389", "2.1.5"
	})

	pp, err := m.WriteSmartStrategy("manual")
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if !regexp.MustCompile(`^sm-[0-9a-f]{12}$`).MatchString(pp.ID) {
		t.Fatalf("id format: %q", pp.ID)
	}
	ts, err := time.Parse(time.RFC3339, pp.CreatedAt)
	if err != nil {
		t.Fatalf("created_at not RFC 3339: %q (%v)", pp.CreatedAt, err)
	}
	if ts.Location() == time.UTC && !strings.HasSuffix(pp.CreatedAt, "Z") {
		t.Fatalf("created_at must carry a zone: %q", pp.CreatedAt)
	}

	data, err := os.ReadFile(filepath.Join(dir, customStrategyFile))
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	want := []string{
		smartHashMarker + smartHash(cfg.GetSmartConfig()),
		smartIDMarker + pp.ID,
		smartCreatedMarker + pp.CreatedAt,
		smartOperatorMarker + "PJSC Rostelecom",
		smartASNMarker + "AS12389",
		smartAppMarker + "2.1.5",
		smartEngineMarker + m.GetVersion(),
	}
	for _, line := range want {
		if !strings.Contains(content, line+"\n") && !strings.HasSuffix(content, line) {
			t.Errorf("file missing passport line %q", line)
		}
	}

	// Повторная запись — новый ID (и новая запись реестра).
	pp2, err := m.WriteSmartStrategy("manual")
	if err != nil {
		t.Fatal(err)
	}
	if pp2.ID == pp.ID {
		t.Fatal("second write must issue a new id")
	}
	builds := cfg.SmartBuilds()
	if len(builds) < 2 || builds[0].ID != pp2.ID || builds[1].ID != pp.ID {
		t.Fatalf("builds registry: %+v", builds)
	}
	if builds[0].Reason != "manual" {
		t.Fatalf("build reason = %q, want manual", builds[0].Reason)
	}
}

// A1 (R3): оператор неизвестен — явный unknown, строки OPERATOR/ASN на месте.
func TestSmartPassportUnknownOperator(t *testing.T) {
	m, _, dir := newTestManagerNext(t)
	m.SetSmartPassportMetaFn(func() (string, string, string) { return "", "", "" })

	pp, err := m.WriteSmartStrategy("auto")
	if err != nil {
		t.Fatal(err)
	}
	if pp.Operator != "unknown" || pp.ASN != "unknown" {
		t.Fatalf("unknown operator must be explicit: %+v", pp)
	}
	data, err := os.ReadFile(filepath.Join(dir, customStrategyFile))
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if !strings.Contains(content, smartOperatorMarker+"unknown") || !strings.Contains(content, smartASNMarker+"unknown") {
		t.Fatal("OPERATOR/ASN lines must always be present")
	}
}

// A2 (R3): паспорт читается из файла; строки паспорта не попадают в
// аргументы службы; applied-проверка на файле с паспортом проходит.
func TestSmartPassportParsedFromFileNotInArgs(t *testing.T) {
	initLiveScoreDB(t)
	m, cfg, dir := newTestManagerNext(t)
	m.SetSmartPassportMetaFn(func() (string, string, string) {
		return "Test Operator", "AS999", "9.9.9"
	})
	pp, err := m.WriteSmartStrategy("manual")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, customStrategyFile)

	// Аргументы службы: паспортных строк в них быть не должно.
	args, err := parseStrategyArgs(path, cfg.BinDir(), cfg.ListsDir(), "1024-65535", "1024-65535", cfg.GetIpsetMode())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if strings.Contains(args, "ZPUI-SMART") || strings.Contains(args, pp.ID) {
		t.Fatal("passport lines leaked into strategy args")
	}

	// Парсер паспорта — из содержимого файла.
	got := smartPassportFromFile(mustReadFile(t, path))
	if got == nil || got.ID != pp.ID || got.Operator != "Test Operator" || got.ASN != "AS999" {
		t.Fatalf("passport from file: %+v (want %+v)", got, pp)
	}

	// applied-проверка на файле с паспортом — applied, паспорт из файла.
	if err := cfg.SetCurrentStrategy(customStrategyFile); err != nil {
		t.Fatal(err)
	}
	res := m.SmartAppliedCheck()
	if !res.Applied || res.Reason != SmartReasonOK {
		t.Fatalf("applied check: %+v", res)
	}
	if res.Passport == nil || res.Passport.ID != pp.ID {
		t.Fatalf("applied passport: %+v", res.Passport)
	}
	// Снапшот отдаёт паспорт (null-контракт проверен в TestSmartSnapshotNoFile).
	snap := m.SmartSnapshot()
	if pm, ok := snap["passport"].(map[string]interface{}); !ok || pm["id"] != pp.ID {
		t.Fatalf("snapshot passport: %+v", snap["passport"])
	}
}

// Файла стратегии нет — в снапшоте паспорт null (контракт фронта).
func TestSmartSnapshotNoFile(t *testing.T) {
	m, _, _ := newTestManagerNext(t)
	snap := m.SmartSnapshot()
	if snap["passport"] != nil {
		t.Fatalf("passport must be null without file, got %+v", snap["passport"])
	}
}

func mustReadFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// fakeRunningCmd — «живой движок» для GetStatus: дочерний процесс-копия
// тестового бинарника в режиме ZPUI_TEST_FAKE_WINWS (просто живёт, см.
// main_test.go); реальную службу/движок машины не трогает.
func fakeRunningCmd(t *testing.T) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), "ZPUI_TEST_FAKE_WINWS=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd
}

// A8 (R18): восемь причин + applied_strategy для чужой стратегии.
func TestSmartAppliedCheckOtherStrategy(t *testing.T) {
	m, cfg, dir := newTestManagerNext(t)
	def := cfg.GetSmartConfig()
	smartPath := filepath.Join(dir, customStrategyFile)
	if err := os.WriteFile(smartPath, []byte(buildSmartFileSimple(def)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetCurrentStrategy(customStrategyFile); err != nil {
		t.Fatal(err)
	}

	oldStrategy := serviceStrategyFn
	serviceExistsFn = func(string) bool { return true }
	serviceStrategyFn = func(*Manager) string { return "general (SIMPLE FAKE ALT2)" }
	serviceImagePathFn = func(string) (string, error) { return "", nil }
	t.Cleanup(func() {
		serviceExistsFn = serviceExists
		serviceStrategyFn = oldStrategy
		serviceImagePathFn = serviceImagePath
	})

	res := m.SmartAppliedCheck()
	if res.Applied || res.Reason != SmartReasonOtherStrat {
		t.Fatalf("other strategy: %+v", res)
	}
	if res.AppliedStrategy != "general (SIMPLE FAKE ALT2).bat" {
		t.Fatalf("applied_strategy = %q", res.AppliedStrategy)
	}
	if got := appliedReasonCoarse(res); got != AppliedReasonServiceOther {
		t.Fatalf("coarse = %q, want %q", got, AppliedReasonServiceOther)
	}
	snap := m.SmartSnapshot()
	if snap["applied_strategy"] != "general (SIMPLE FAKE ALT2).bat" {
		t.Fatalf("snapshot applied_strategy: %+v", snap["applied_strategy"])
	}
	if snap["applied_reason"] != AppliedReasonServiceOther {
		t.Fatalf("snapshot applied_reason: %+v", snap["applied_reason"])
	}
}

// A9 (R20): идемпотентность applyBest — движок уже на лучшей стратегии:
// переустановка не нужна независимо от исходной стратегии подбора.
func TestBestAlreadyOnEngine(t *testing.T) {
	m, cfg, _ := newTestManagerNext(t)
	if err := cfg.SetCurrentStrategy("general (ALT2).bat"); err != nil {
		t.Fatal(err)
	}
	// Статус stopped — не считается.
	if m.bestAlreadyOnEngine("general (ALT2).bat") {
		t.Fatal("stopped engine must not count as applied")
	}
	// Движок работает (живой дочерний процесс — как его видит GetStatus),
	// конфиг указывает на лучшую стратегию (дочерний режим: verifyStrategyApplied
	// сверяет по config) — применена, хотя «исходной» стратегией подбора была SMART.
	m.mu.Lock()
	m.cmd = fakeRunningCmd(t)
	m.mu.Unlock()
	t.Cleanup(func() {
		if m.cmd != nil && m.cmd.Process != nil {
			_ = m.cmd.Process.Kill()
		}
	})
	if m.GetStatus() != StatusRunning {
		t.Fatalf("precondition: fake engine must be running, got %v", m.GetStatus())
	}
	if !m.bestAlreadyOnEngine("general (ALT2).bat") {
		t.Fatal("running engine on the best strategy must skip reinstall")
	}
	if m.bestAlreadyOnEngine("general (ZPUI SMART).bat") {
		t.Fatal("different strategy must not count as applied")
	}
}
