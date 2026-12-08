package pkginst

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"zpui/internal/extension"
)

// crxWithVersion — синтетический CRX3: Cr24 + версия 3 + пустой заголовок
// (zip сразу за 12 байтами) + zip с manifest.json нужной версии. Формат
// читается extension.ReadVersionBytes как настоящий пакет.
func crxWithVersion(t *testing.T, version string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(w, `{"version":%q}`, version); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	crx := make([]byte, 0, 12+buf.Len())
	crx = append(crx, []byte("Cr24")...)
	var num [4]byte
	binary.LittleEndian.PutUint32(num[:], 3)
	crx = append(crx, num[:]...)
	binary.LittleEndian.PutUint32(num[:], 0)
	crx = append(crx, num[:]...)
	crx = append(crx, buf.Bytes()...)
	if v, err := extension.ReadVersionBytes(crx); err != nil || v != version {
		t.Fatalf("crxWithVersion self-check: v=%q err=%v, want %q", v, err, version)
	}
	return crx
}

// extensionPayload — payload с пакетом плагина нужной версии; withTgproxy
// добавляет файл моста, чтобы убедиться: skip гарда не выходит за пределы
// components/extension/.
func extensionPayload(t *testing.T, crx []byte, withTgproxy bool) *Payload {
	t.Helper()
	prefix := hostArchPrefix()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	write := func(name string, data []byte) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	write(prefix+"components/extension/"+extension.File, crx)
	write(prefix+"components/extension/version.txt", []byte("payload\n"))
	if withTgproxy {
		write(prefix+"components/tgproxy/ZPUI-TgProxy.exe", []byte("payload tgproxy"))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return &Payload{Reader: sliceReader(buf.Bytes()), Size: int64(buf.Len())}
}

// TestExtractTreeKeepsNewerExtension — установленный из канала обновлений
// плагин НОВЕЕ payload-версии переживает установку: папку components/extension
// не сносят и не перезаписывают (гард до сноса), мост из payload ставится.
func TestExtractTreeKeepsNewerExtension(t *testing.T) {
	dir := t.TempDir()
	inst := filepath.Join(dir, "components", "extension")
	if err := os.MkdirAll(inst, 0o755); err != nil {
		t.Fatal(err)
	}
	installedCrx := crxWithVersion(t, "9.9.9")
	if err := os.WriteFile(filepath.Join(inst, extension.File), installedCrx, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inst, "version.txt"), []byte("9.9.9\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := extensionPayload(t, crxWithVersion(t, "0.2.0"), true)
	if err := extractTree(p, dir, nil, false, true, ""); err != nil {
		t.Fatalf("extractTree: %v", err)
	}

	disk, err := os.ReadFile(filepath.Join(inst, extension.File))
	if err != nil || !bytes.Equal(disk, installedCrx) {
		t.Fatalf("newer crx wiped/downgraded by extractTree: err=%v samePayload=%v", err, bytes.Equal(disk, installedCrx))
	}
	if v, err := extension.ReadVersion(filepath.Join(inst, extension.File)); err != nil || v != "9.9.9" {
		t.Fatalf("installed crx version changed: v=%q err=%v", v, err)
	}
	if ver, err := os.ReadFile(filepath.Join(inst, "version.txt")); err != nil || string(bytes.TrimSpace(ver)) != "9.9.9" {
		t.Fatalf("extension version.txt replaced: err=%v data=%q", err, string(ver))
	}
	tgp := filepath.Join(dir, "components", "tgproxy", "ZPUI-TgProxy.exe")
	if data, err := os.ReadFile(tgp); err != nil || string(data) != "payload tgproxy" {
		t.Fatalf("tgproxy not extracted while extension kept: err=%v data=%q", err, string(data))
	}
}

// TestExtractTreeReplacesOlderExtension — установленная версия СТАРЕЕ
// комплектной: payload перезаписывает пакет.
func TestExtractTreeReplacesOlderExtension(t *testing.T) {
	dir := t.TempDir()
	inst := filepath.Join(dir, "components", "extension")
	if err := os.MkdirAll(inst, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inst, extension.File), crxWithVersion(t, "0.0.1"), 0o644); err != nil {
		t.Fatal(err)
	}

	payloadCrx := crxWithVersion(t, "0.2.0")
	p := extensionPayload(t, payloadCrx, false)
	if err := extractTree(p, dir, nil, false, true, ""); err != nil {
		t.Fatalf("extractTree: %v", err)
	}
	disk, err := os.ReadFile(filepath.Join(inst, extension.File))
	if err != nil || !bytes.Equal(disk, payloadCrx) {
		t.Fatalf("payload crx not installed over older copy: err=%v samePayload=%v", err, bytes.Equal(disk, payloadCrx))
	}
	if v, err := extension.ReadVersion(filepath.Join(inst, extension.File)); err != nil || v != "0.2.0" {
		t.Fatalf("installed crx version after replace: v=%q err=%v", v, err)
	}
}
