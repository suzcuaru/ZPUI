package zapret

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListMatchesHost(t *testing.T) {
	list := "example.com\n^sub.example.com\n# comment\n\nyoutube.com\ndomain.ru.\n"
	cases := []struct {
		host string
		want bool
	}{
		{"example.com", true},
		{"sub.example.com", true},
		{"deep.sub.example.com", true},
		{"notexample.com", false},
		{"youtube.com", true},
		{"www.youtube.com", true},
		{"domain.ru", true},
		{"a.domain.ru", true},
		{"other.com", false},
	}
	for _, c := range cases {
		if got := ListMatchesHost(list, c.host); got != c.want {
			t.Errorf("ListMatchesHost(%q) = %v, want %v", c.host, got, c.want)
		}
	}

	// «^» отключает сабдомены: точное совпадение — да, поддомен — нет.
	exact := "^openbot.run\n"
	if !ListMatchesHost(exact, "openbot.run") {
		t.Error("^entry must match exact host")
	}
	if ListMatchesHost(exact, "www.openbot.run") {
		t.Error("^entry must not match subdomains")
	}
}

func TestHostCovered(t *testing.T) {
	m, cfg, zapretDir := newTestManager(t)
	listsDir := filepath.Join(zapretDir, "lists")
	if err := os.MkdirAll(listsDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(listsDir, "list-general.txt"), []byte("youtube.com\nopenbot.run\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(listsDir, "list-general-user.txt"), []byte("mysite.example\n"), 0644); err != nil {
		t.Fatal(err)
	}
	strategy := "--filter-tcp=443 --hostlist=\"%LISTS%list-general.txt\" --hostlist=\"%LISTS%list-general-user.txt\""
	if err := os.WriteFile(filepath.Join(zapretDir, "general.bat"), []byte(strategy), 0644); err != nil {
		t.Fatal(err)
	}
	cfg.SetCurrentStrategy("general.bat")

	if got := m.HostCovered("openbot.run"); got != "list-general.txt" {
		t.Errorf("HostCovered(openbot.run) = %q, want list-general.txt", got)
	}
	if got := m.HostCovered("mysite.example"); got != "list-general-user.txt" {
		t.Errorf("HostCovered(mysite.example) = %q, want list-general-user.txt", got)
	}
	if got := m.HostCovered("uncovered.example"); got != "" {
		t.Errorf("HostCovered(uncovered.example) = %q, want empty", got)
	}

	if !m.StrategyUsesList("list-general-user.txt") {
		t.Error("StrategyUsesList(list-general-user.txt) = false, want true")
	}
	if m.StrategyUsesList("list-google.txt") {
		t.Error("StrategyUsesList(list-google.txt) = true, want false")
	}
}
