package zapret

import (
	"os"
	"path/filepath"
	"testing"
)

// A6: заглушечная запись ipset-all.txt из архива не заменяет реальный список;
// при отсутствии файла запись ставится как раньше.
func TestExtractUpdateKeepsRealIpset(t *testing.T) {
	realList := "1.2.3.4/32\n5.6.7.8/32\n"
	stubs := map[string]string{
		"служебная заглушка": "203.0.113.113/32\n",
		"пустая запись":     "",
	}

	for name, stub := range stubs {
		t.Run(name, func(t *testing.T) {
			m, _, zapretDir := newTestManager(t)
			ipsetPath := filepath.Join(zapretDir, "lists", "ipset-all.txt")
			writeTestFile(t, ipsetPath, realList)

			zipPath := writeTestZip(t, map[string]string{
				"lists/ipset-all.txt": stub,
				"service.bat":         "set LOCAL_VERSION=2.0.0\r\n",
			})
			if err := m.extractUpdate(zipPath); err != nil {
				t.Fatalf("extractUpdate: %v", err)
			}

			got, err := os.ReadFile(ipsetPath)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != realList {
				t.Fatalf("real ipset-all.txt overwritten by placeholder: %q", got)
			}

			os.Remove(ipsetPath)
			if err := m.extractUpdate(writeTestZip(t, map[string]string{
				"lists/ipset-all.txt": stub,
				"service.bat":         "set LOCAL_VERSION=2.0.0\r\n",
			})); err != nil {
				t.Fatalf("extractUpdate (no file): %v", err)
			}
			if _, err := os.Stat(ipsetPath); err != nil {
				t.Fatalf("missing ipset-all.txt must still be created: %v", err)
			}
		})
	}
}

// Реальная запись ipset-all.txt из архива заменяет прежний список.
func TestExtractUpdateWritesRealIpset(t *testing.T) {
	m, _, zapretDir := newTestManager(t)
	ipsetPath := filepath.Join(zapretDir, "lists", "ipset-all.txt")
	writeTestFile(t, ipsetPath, "1.2.3.4/32\n")

	fresh := "9.9.9.9/32\n"
	if err := m.extractUpdate(writeTestZip(t, map[string]string{
		"lists/ipset-all.txt": fresh,
		"service.bat":         "set LOCAL_VERSION=2.0.0\r\n",
	})); err != nil {
		t.Fatalf("extractUpdate: %v", err)
	}
	got, err := os.ReadFile(ipsetPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != fresh {
		t.Fatalf("ipset-all.txt = %q, want %q", got, fresh)
	}
}
