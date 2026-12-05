package zapret

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSplitArgs(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"empty", "", nil},
		{"single", "abc", []string{"abc"}},
		{"simple", "a b c", []string{"a", "b", "c"}},
		{"multi-spaces", "  a   b  ", []string{"a", "b"}},
		{"tabs", "a\tb\tc", []string{"a", "b", "c"}},
		{"quoted-keeps-quotes", `"a b" c`, []string{`"a b"`, "c"}},
		{"quote-toggle", `a"b c"d`, []string{`a"b c"d`}},
		{"only-quotes", `""`, []string{`""`}},
		{"trailing-space", "abc ", []string{"abc"}},
		{"leading-tab", "\tx y", []string{"x", "y"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := splitArgs(c.in)
			if len(got) != len(c.want) {
				t.Fatalf("splitArgs(%q) = %v, want %v", c.in, got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Errorf("splitArgs(%q)[%d] = %q, want %q", c.in, i, got[i], c.want[i])
				}
			}
		})
	}
}

func writeStrategyFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestParseStrategyArgs_Simple(t *testing.T) {
	_, cfg, _ := newTestManager(t)
	strategyPath := cfg.StrategyPath("general")
	writeStrategyFile(t, strategyPath, "@echo off\nwinws.exe --filter-tcp=443 --dpi-desync=fake\n")

	got, err := parseStrategyArgs(strategyPath, cfg.BinDir(), cfg.ListsDir(), "12", "12", "loaded")
	if err != nil {
		t.Fatal(err)
	}
	want := "--filter-tcp 443 --dpi-desync=fake"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseStrategyArgs_Continuation(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	_ = m
	strategyPath := cfg.StrategyPath("general")
	content := "@echo off\nwinws.exe --filter-tcp=443 ^\n--dpi-desync=fake ^\n--dup-autofreq\n"
	writeStrategyFile(t, strategyPath, content)

	got, err := parseStrategyArgs(strategyPath, cfg.BinDir(), cfg.ListsDir(), "12", "12", "loaded")
	if err != nil {
		t.Fatal(err)
	}
	want := "--filter-tcp 443 --dpi-desync=fake --dup-autofreq"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseStrategyArgs_EqSplitOnlyForDashDash(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	_ = m
	strategyPath := cfg.StrategyPath("general")
	writeStrategyFile(t, strategyPath, "winws.exe --filter-tcp=443 ipset=foo\n")

	got, err := parseStrategyArgs(strategyPath, cfg.BinDir(), cfg.ListsDir(), "12", "12", "loaded")
	if err != nil {
		t.Fatal(err)
	}
	// "ipset=foo" не начинается с "--", поэтому не разбивается.
	if !strings.Contains(got, "ipset=foo") {
		t.Errorf("expected ipset=foo preserved, got %q", got)
	}
	if !strings.Contains(got, "--filter-tcp 443") {
		t.Errorf("expected --filter-tcp 443 split, got %q", got)
	}
}

func TestParseStrategyArgs_Macros(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	_ = m
	strategyPath := cfg.StrategyPath("general")
	content := "winws.exe --ipset=%LISTS%\\general.txt --gf=%GameFilter% --bin=%BIN%\n"
	writeStrategyFile(t, strategyPath, content)

	got, err := parseStrategyArgs(strategyPath, cfg.BinDir(), cfg.ListsDir(), "1024-65535", "12", "loaded")
	if err != nil {
		t.Fatal(err)
	}
	// %LISTS% → lists dir (с прямыми слешами, затем конвертировано в обратные)
	expectedLists := strings.ReplaceAll(filepath.ToSlash(cfg.ListsDir())+"/", "/", `\`)
	if !strings.Contains(got, expectedLists+`general.txt`) {
		t.Errorf("expected %q in %q", expectedLists+`general.txt`, got)
	}
	// %GameFilter% заменяется на gfTCP.
	if !strings.Contains(got, "--gf 1024-65535") {
		t.Errorf("expected --gf 1024-65535 in %q", got)
	}
	// %BIN% заменяется.
	expectedBin := strings.ReplaceAll(filepath.ToSlash(cfg.BinDir())+"/", "/", `\`)
	if !strings.Contains(got, "--bin "+expectedBin) {
		t.Errorf("expected --bin %q in %q", expectedBin, got)
	}
}

func TestParseStrategyArgs_Dp0Prefix(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	_ = m
	strategyPath := cfg.StrategyPath("general")
	content := `winws.exe --ipset="%~dp0lists\general.txt"` + "\n"
	writeStrategyFile(t, strategyPath, content)

	got, err := parseStrategyArgs(strategyPath, cfg.BinDir(), cfg.ListsDir(), "12", "12", "loaded")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `lists\general.txt`) {
		t.Errorf("expected lists\\general.txt in %q", got)
	}
	if !strings.HasPrefix(got, "--ipset ") {
		t.Errorf("expected --ipset split, got %q", got)
	}
}

func TestParseStrategyArgs_BreakConditions(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	_ = m
	strategyPath := cfg.StrategyPath("general")
	content := "winws.exe --filter-tcp=443\nset FOO=bar\n--should-not-appear\n"
	writeStrategyFile(t, strategyPath, content)

	got, err := parseStrategyArgs(strategyPath, cfg.BinDir(), cfg.ListsDir(), "12", "12", "loaded")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "should-not-appear") {
		t.Errorf("break after 'set ' failed: %q", got)
	}
	if strings.Contains(got, "FOO") {
		t.Errorf("break after 'set ' failed (FOO leaked): %q", got)
	}
	if !strings.Contains(got, "--filter-tcp 443") {
		t.Errorf("expected --filter-tcp 443 in %q", got)
	}
}

func TestParseStrategyArgs_TabCollapsedToSpace(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	_ = m
	strategyPath := cfg.StrategyPath("general")
	writeStrategyFile(t, strategyPath, "winws.exe --filter-tcp=443\t--dpi-desync=fake\n")

	got, err := parseStrategyArgs(strategyPath, cfg.BinDir(), cfg.ListsDir(), "12", "12", "loaded")
	if err != nil {
		t.Fatal(err)
	}
	want := "--filter-tcp 443 --dpi-desync=fake"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseStrategyArgs_NoWinws(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	_ = m
	strategyPath := cfg.StrategyPath("general")
	writeStrategyFile(t, strategyPath, "@echo off\necho hello\n")

	_, err := parseStrategyArgs(strategyPath, cfg.BinDir(), cfg.ListsDir(), "12", "12", "loaded")
	if err == nil {
		t.Fatal("expected error when no winws.exe line")
	}
}

func TestParseStrategyArgs_FileNotFound(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	_ = m
	_, err := parseStrategyArgs(filepath.Join(cfg.GetZapretPath(), "missing.bat"), cfg.BinDir(), cfg.ListsDir(), "12", "12", "loaded")
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestParseStrategyArgs_IpsetModeSwap(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	strategyPath := cfg.StrategyPath("general")
	writeStrategyFile(t, strategyPath,
		"@echo off\nwinws.exe --filter-udp=443 --ipset=\"%LISTS%ipset-all.txt\" --ipset-exclude=\"%LISTS%ipset-exclude.txt\" --dpi-desync=fake\n")

	cases := []struct{ mode, ipset string }{
		{"loaded", `ipset-all.txt`},
		{"none", IpsetNoneStubFile},
		{"any", IpsetAnyStubFile},
	}
	listsBS := strings.ReplaceAll(filepath.ToSlash(cfg.ListsDir())+"/", "/", `\`)
	for _, c := range cases {
		got, err := parseStrategyArgs(strategyPath, cfg.BinDir(), cfg.ListsDir(), "12", "12", c.mode)
		if err != nil {
			t.Fatalf("%s: %v", c.mode, err)
		}
		if !strings.Contains(got, `--ipset "`+listsBS+c.ipset+`"`) {
			t.Errorf("mode %s: --ipset file want %q, got %q", c.mode, listsBS+c.ipset, got)
		}
		if !strings.Contains(got, `--ipset-exclude "`+listsBS+`ipset-exclude.txt"`) {
			t.Errorf("mode %s: exclude list must stay untouched, got %q", c.mode, got)
		}
	}

	// Заглушки создаются рядом с реальным списком и не затирают его.
	listsDir := cfg.ListsDir()
	if err := os.MkdirAll(listsDir, 0755); err != nil {
		t.Fatal(err)
	}
	realList := filepath.Join(listsDir, "ipset-all.txt")
	if err := os.WriteFile(realList, []byte("1.2.3.0/24\n"), 0644); err != nil {
		t.Fatal(err)
	}
	m.EnsureIpsetModeFiles()
	for _, name := range []string{IpsetNoneStubFile, IpsetAnyStubFile} {
		data, err := os.ReadFile(filepath.Join(listsDir, name))
		if err != nil {
			t.Fatalf("stub %s not created: %v", name, err)
		}
		_ = data
	}
	data, err := os.ReadFile(realList)
	if err != nil || string(data) != "1.2.3.0/24\n" {
		t.Errorf("real ipset list must never be touched, got %q (err %v)", data, err)
	}
}

func TestParseStrategyArgs_InjectsSystemExclude(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	listsDir := cfg.ListsDir()
	if err := os.MkdirAll(listsDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(listsDir, SystemExcludeListFile), []byte("dead.example\n"), 0644); err != nil {
		t.Fatal(err)
	}

	strategyPath := cfg.StrategyPath("general")
	content := "winws.exe --filter-tcp=443 --hostlist-exclude=\"%LISTS%list-exclude.txt\" --dpi-desync=split2 ^\n" +
		"--new ^\n" +
		"--filter-tcp=443 --dpi-desync=fake,split2\n"
	writeStrategyFile(t, strategyPath, content)

	got, err := parseStrategyArgs(strategyPath, cfg.BinDir(), listsDir, "12", "12", "loaded")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(got, "--new")
	if len(parts) != 2 {
		t.Fatalf("sections = %d, want 2:\n%s", len(parts), got)
	}
	listsBS := strings.ReplaceAll(filepath.ToSlash(listsDir)+"/", "/", `\`)
	wantFlag := `--hostlist-exclude="` + listsBS + SystemExcludeListFile + `"`
	// Секция 1: инжект после последнего hostlist-exclude, до остальных флагов секции.
	i := strings.Index(parts[0], wantFlag)
	last := strings.LastIndex(parts[0], "--hostlist-exclude")
	if i < 0 || i < last {
		t.Fatalf("section 1: inject flag missing or misplaced:\n%s", parts[0])
	}
	if strings.Contains(parts[0], `list-exclude.txt`) && strings.LastIndex(parts[0], `list-exclude.txt`) > i {
		t.Fatalf("section 1: inject must be after distro exclude:\n%s", parts[0])
	}
	// Секция 2 без своих исключений — инжект в конец.
	if !strings.Contains(parts[1], wantFlag) {
		t.Fatalf("section 2: inject flag missing:\n%s", parts[1])
	}
	if !strings.HasSuffix(strings.TrimSpace(parts[1]), `"`+listsBS+SystemExcludeListFile+`"`) {
		t.Fatalf("section 2: inject must be at section end:\n%s", parts[1])
	}

	// Файла нет — инжекта нет (аргументы не меняются).
	if err := os.Remove(filepath.Join(listsDir, SystemExcludeListFile)); err != nil {
		t.Fatal(err)
	}
	got2, err := parseStrategyArgs(strategyPath, cfg.BinDir(), listsDir, "12", "12", "loaded")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got2, SystemExcludeListFile) {
		t.Fatalf("inject must not fire without the file:\n%s", got2)
	}
	_ = m
}

// Инжект системного исключения не должен попадать в секции-определения
// шаблонов (--template=...): zapret2 не регистрирует hostlist в шаблоне и
// падает на старте («failed to register hostlist»).
func TestParseStrategyArgs_SystemExcludeSkipsTemplates(t *testing.T) {
	_, cfg, _ := newTestManager(t)
	listsDir := cfg.ListsDir()
	if err := os.MkdirAll(listsDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(listsDir, SystemExcludeListFile), []byte("dead.example\n"), 0644); err != nil {
		t.Fatal(err)
	}

	strategyPath := cfg.StrategyPath("general")
	content := "winws2.exe --wf-tcp-out=80,443 ^\n" +
		"--template=i --ipset=\"%LISTS%ipset-all.txt\" --new ^\n" +
		"--template=h --hostlist=\"%LISTS%list-general.txt\" --import=i --new ^\n" +
		"--filter-tcp=443 --hostlist=\"%LISTS%list-general.txt\" --import=h --payload=tls_client_hello --lua-desync=fake:blob=zero4:repeats=11\n"
	writeStrategyFile(t, strategyPath, content)

	got, err := parseStrategyArgs(strategyPath, cfg.BinDir(), listsDir, "12", "12", "loaded")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(got, "--new")
	if len(parts) != 3 {
		t.Fatalf("sections = %d, want 3:\n%s", len(parts), got)
	}
	if strings.Contains(parts[0], SystemExcludeListFile) || strings.Contains(parts[1], SystemExcludeListFile) {
		t.Fatalf("template sections must not receive system exclude:\n%s", got)
	}
	if !strings.Contains(parts[2], SystemExcludeListFile) {
		t.Fatalf("plain profile must receive system exclude:\n%s", got)
	}
	_ = cfg
}

func TestParseStrategyArgs_SystemExcludeKeepsNew(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	listsDir := cfg.ListsDir()
	if err := os.MkdirAll(listsDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(listsDir, SystemExcludeListFile), []byte("dead.example\n"), 0644); err != nil {
		t.Fatal(err)
	}

	strategyPath := cfg.StrategyPath("general")
	content := "winws.exe --filter-tcp=443 --hostlist-exclude=\"%LISTS%list-exclude.txt\" --dpi-desync=split2 ^\n" +
		"--new ^\n" +
		"--filter-udp=443 --dpi-desync=fake ^\n" +
		"--new ^\n" +
		"--filter-tcp=80 --dpi-desync=fake\n"
	writeStrategyFile(t, strategyPath, content)

	got, err := parseStrategyArgs(strategyPath, cfg.BinDir(), listsDir, "12", "12", "loaded")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(got, "--new"); n != 2 {
		t.Fatalf("--new count = %d, want 2 (separators must survive injection):\n%s", n, got)
	}
	parts := strings.Split(got, "--new")
	if len(parts) != 3 {
		t.Fatalf("sections = %d, want 3:\n%s", len(parts), got)
	}
	listsBS := strings.ReplaceAll(filepath.ToSlash(listsDir)+"/", "/", `\`)
	wantFlag := `--hostlist-exclude="` + listsBS + SystemExcludeListFile + `"`
	for i, p := range parts {
		if n := strings.Count(p, SystemExcludeListFile); n != 1 {
			t.Fatalf("section %d: system exclude count = %d, want 1:\n%s", i+1, n, p)
		}
		if !strings.Contains(p, wantFlag) {
			t.Fatalf("section %d: injected flag missing:\n%s", i+1, p)
		}
	}
	_ = m
}
