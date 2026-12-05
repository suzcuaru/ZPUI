package zapret

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestStrategyListPath(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"%LISTS%list-google.txt", "lists\\list-google.txt", true},
		{`%LISTS%\list-general.txt`, "lists\\list-general.txt", true},
		{`C:\Program Files\ZPUI\zapret\lists\list-exclude.txt`, "lists\\list-exclude.txt", true},
		{`lists/ipset-all.txt`, "lists\\ipset-all.txt", true},
		{`other\list.txt`, "", false},
		{"", "", false},
	}
	for _, c := range cases {
		got, ok := strategyListPath(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("strategyListPath(%q) = %q,%v; want %q,%v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestStrategyListPathsDeduplicates(t *testing.T) {
	content := `--filter-tcp=443 --hostlist="%LISTS%list-google.txt" --hostlist="%LISTS%list-general.txt"
--filter-tcp=80 --hostlist="%LISTS%list-general.txt" --ipset="%LISTS%ipset-all.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt"
--hostlist-domains=discord.media`
	want := []string{
		"lists\\list-google.txt",
		"lists\\list-general.txt",
		"lists\\ipset-all.txt",
		"lists\\ipset-exclude-user.txt",
	}
	if got := strategyListPaths(content); !reflect.DeepEqual(got, want) {
		t.Fatalf("strategyListPaths() = %v; want %v", got, want)
	}
}

func TestVerifyStrategyListsDetectsMissingList(t *testing.T) {
	m, cfg, zapretDir := newTestManager(t)
	for _, rel := range engineEssentialFiles(cfg) {
		full := filepath.Join(zapretDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	strategy := "general (ALT).bat"
	if err := os.WriteFile(cfg.StrategyPath(strategy), []byte(`--hostlist="%LISTS%list-google.txt"`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.SetCurrentStrategy(strategy)

	if vr := m.VerifyStrategyLists(); vr.AllPresent {
		t.Fatal("expected missing list to be reported")
	}
	listsDir := cfg.ListsDir()
	if err := os.MkdirAll(listsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(listsDir, "list-google.txt"), []byte("google.com\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if vr := m.VerifyStrategyLists(); !vr.AllPresent {
		t.Fatalf("expected all present, got %+v", vr.Files)
	}
}
