package pkginst

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestExtractTreeProducesTgproxy(t *testing.T) {
	if os.Getenv("ZPUI_TEST_NO_PAYLOAD") != "" {
		t.Skip("placeholder payload (CI)")
	}
	data, err := os.ReadFile(`../../cmd/setup/payload.zip`)
	if err != nil {
		t.Skip("payload.zip not found")
	}
	p := &Payload{Reader: sliceReader(data), Size: int64(len(data))}
	dir := t.TempDir()
	if err := extractTree(p, dir, nil, false, true, ""); err != nil {
		t.Fatalf("extractTree: %v", err)
	}
	tgp := filepath.Join(dir, "components", "tgproxy")
	entries, err := os.ReadDir(tgp)
	if err != nil {
		t.Fatalf("no components/tgproxy after extractTree: %v", err)
	}
	for _, e := range entries {
		t.Logf("tgproxy/%s (%d bytes)", e.Name(), eSize(filepath.Join(tgp, e.Name())))
	}
	if _, err := os.Stat(filepath.Join(tgp, "ZPUI-TgProxy.exe")); err != nil {
		t.Fatalf("ZPUI-TgProxy.exe not extracted")
	}

	// Регрессия (фикс 2.1.2): записи каталогов payload («x64/skills/», size 0)
	// не должны разворачиваться в нулевой файл «skills» — иначе дочерние
	// записи падают в MkdirAll («предок — файл»).
	if fi, err := os.Stat(filepath.Join(dir, "skills")); err != nil || !fi.IsDir() {
		t.Fatalf("skills must exist as a directory: err=%v", err)
	}
	skillRel := hostArchPrefix() + "skills/zpui-mcp/SKILL.md"
	skillPath := filepath.Join(dir, "skills", "zpui-mcp", "SKILL.md")
	st, err := os.Stat(skillPath)
	if err != nil {
		t.Fatalf("skills/zpui-mcp/SKILL.md not extracted: %v", err)
	}
	var wantSkill int64 = -1
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		if filepath.ToSlash(filepath.Clean(f.Name)) == skillRel {
			wantSkill = f.FileInfo().Size()
			break
		}
	}
	if wantSkill < 0 {
		t.Fatalf("payload has no entry %s", skillRel)
	}
	if st.Size() != wantSkill {
		t.Fatalf("SKILL.md size mismatch: got %d, payload entry %s = %d", st.Size(), skillRel, wantSkill)
	}
	t.Logf("skills/zpui-mcp/SKILL.md (%d bytes, matches payload)", st.Size())
}

func eSize(p string) int64 {
	st, err := os.Stat(p)
	if err != nil {
		return -1
	}
	return st.Size()
}

// TestExtractTreePreservesUnknownComponents — Ф2: extractTree сносит только
// известные компоненты payload'а; пользовательские и неизвестные подпапки
// components/ переживают установку.
func TestExtractTreePreservesUnknownComponents(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "components")
	for _, sub := range []string{"custom-plugin", "user-notes"} {
		if err := os.MkdirAll(filepath.Join(legacy, sub), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(legacy, sub, "data.txt"), []byte("keep me"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(legacy, "tgproxy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "tgproxy", "ZPUI-TgProxy.exe"), []byte("stale exe"), 0o644); err != nil {
		t.Fatal(err)
	}

	prefix := hostArchPrefix()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	entries := []string{
		prefix + "components/tgproxy/ZPUI-TgProxy.exe",
		prefix + "components/tgproxy/version.txt",
	}
	for _, name := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("payload data")); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	p := &Payload{Reader: sliceReader(buf.Bytes()), Size: int64(buf.Len())}

	if err := extractTree(p, dir, nil, false, true, ""); err != nil {
		t.Fatalf("extractTree: %v", err)
	}

	for _, sub := range []string{"custom-plugin", "user-notes"} {
		data, err := os.ReadFile(filepath.Join(legacy, sub, "data.txt"))
		if err != nil || string(data) != "keep me" {
			t.Fatalf("unknown component %s wiped by extractTree: err=%v data=%q", sub, err, string(data))
		}
	}
	data, err := os.ReadFile(filepath.Join(legacy, "tgproxy", "ZPUI-TgProxy.exe"))
	if err != nil || string(data) != "payload data" {
		t.Fatalf("known payload component not replaced: err=%v data=%q", err, string(data))
	}
	if v, err := os.ReadFile(filepath.Join(legacy, "tgproxy", "version.txt")); err != nil || len(v) == 0 {
		t.Fatalf("version.txt not written for tgproxy: err=%v", err)
	}
}
