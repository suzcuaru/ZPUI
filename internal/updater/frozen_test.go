package updater

import (
	"os"
	"path/filepath"
	"testing"
)

// Правило показа §7: новее локальной И новее вмороженной в установленный
// полный релиз; новое приложение прячет всё.
func TestComponentOfferAllowed(t *testing.T) {
	cases := []struct {
		name            string
		installed       string
		frozen          string
		remote          string
		appUpdateActive bool
		want            bool
	}{
		{"newer than both", "1.0.0", "1.0.0", "1.1.0", false, true},
		{"older than local", "1.2.0", "1.0.0", "1.1.0", false, false},
		{"equal to local", "1.1.0", "1.0.0", "1.1.0", false, false},
		{"not newer than frozen", "1.0.0", "1.1.0", "1.0.5", false, false},
		{"equal to frozen", "1.0.0", "1.1.0", "1.1.0", false, false},
		{"newer than frozen", "1.0.0", "1.1.0", "1.2.0", false, true},
		{"component not frozen yet", "1.0.0", "", "1.0.5", false, true},
		{"component not installed: установка комплектной (06.12)", "", "1.1.0", "1.1.0", false, true},
		{"not installed + pending hides", "", "1.1.0", "1.1.0", true, false},
		{"app update pending hides all", "1.0.0", "1.0.0", "1.1.0", true, false},
	}
	for _, c := range cases {
		if got := ComponentOfferAllowed(c.installed, c.frozen, c.remote, c.appUpdateActive); got != c.want {
			t.Errorf("%s: ComponentOfferAllowed = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestComponentOfferBlockedReason(t *testing.T) {
	if r := ComponentOfferBlockedReason("1.0.0", "1.1.0", "1.0.5", false); r == "" {
		t.Error("frozen-blocked case must have a reason")
	}
	if r := ComponentOfferBlockedReason("1.0.0", "1.0.0", "1.1.0", true); r == "" {
		t.Error("app-pending case must have a reason")
	}
	if r := ComponentOfferBlockedReason("1.0.0", "1.0.0", "1.1.0", false); r != "" {
		t.Errorf("allowed case must have empty reason, got %q", r)
	}
}

// ReadFrozenVersions читает versions.json полного релиза (строки и числа).
func TestReadFrozenVersions(t *testing.T) {
	dir := t.TempDir()
	content := `{"zpui":"2.1.5","build":"42","tgproxy":"1.2.0","service":"1.1.0","tray":"1.0.0"}`
	if err := os.WriteFile(filepath.Join(dir, FrozenVersionsFile), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	got := ReadFrozenVersions(dir)
	if got["zpui"] != "2.1.5" || got["tgproxy"] != "1.2.0" || got["tray"] != "1.0.0" {
		t.Errorf("string values lost: %v", got)
	}
	if got["build"] != "42" {
		t.Errorf("numeric build value lost: %q", got["build"])
	}

	if got := ReadFrozenVersions(t.TempDir()); len(got) != 0 {
		t.Errorf("missing file must yield empty map, got %v", got)
	}
}
