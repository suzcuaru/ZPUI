package updater

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Стейдж-детект: свежайший из ZPUI-Setup/ZPUI-Update, мусор игнорируется.
func TestFindStagedSetup(t *testing.T) {
	dir := t.TempDir()
	if p, v := FindStagedSetup(dir); p != "" || v != "" {
		t.Errorf("empty dir: %q %q", p, v)
	}
	for _, name := range []string{"readme.txt", "payload.zip", "ZPUI.exe"} {
		os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644)
	}
	os.WriteFile(filepath.Join(dir, "ZPUI-Setup-2.2.0.exe"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "ZPUI-Update-2.3.1.exe"), []byte("x"), 0o644)

	p, v := FindStagedSetup(dir)
	if v != "2.3.1" {
		t.Errorf("version = %q, want newest 2.3.1", v)
	}
	if !strings.HasSuffix(p, "ZPUI-Update-2.3.1.exe") {
		t.Errorf("path = %q", p)
	}
}

// Действие по стейджу: новее установленной — применить, иначе — чистить.
func TestStagedSetupAction(t *testing.T) {
	if got := StagedSetupAction("2.3.0", "2.2.5"); got != "apply" {
		t.Errorf("newer staged: %q, want apply", got)
	}
	for _, c := range [][2]string{{"2.2.5", "2.2.5"}, {"2.2.0", "2.2.5"}} {
		if got := StagedSetupAction(c[0], c[1]); got != "cleanup" {
			t.Errorf("staged %s vs installed %s: %q, want cleanup", c[0], c[1], got)
		}
	}
}

func TestStagedUpdatesDir(t *testing.T) {
	got := StagedUpdatesDir(`C:\Users\u\AppData\Local\ZPUI`)
	want := filepath.Join(`C:\Users\u\AppData\Local\ZPUI`, "updates", "staged")
	if got != want {
		t.Errorf("StagedUpdatesDir = %q, want %q", got, want)
	}
}
