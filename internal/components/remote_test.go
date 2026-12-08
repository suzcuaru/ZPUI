package components

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestParseCatalog(t *testing.T) {
	body := []byte(`{"status":"ok","components":[
		{"name":"wintun","version":"2.0.0","sha256":"abc","url":"/updates/components/download?id=7","size":123,"force":false},
		{"name":"tgproxy","version":"1.12.0","sha256":"def","url":"https://cdn.example/tgp.zip","min_core":"2.0.0"},
		{"name":"unknown-thing","version":"9.9.9","sha256":"aaa"},
		{"name":"extension","version":"3.1.0","sha256":""}
	]}`)
	cat := ParseCatalog(body)
	if len(cat) != 2 {
		t.Fatalf("catalog entries = %d, want 2 (unknown/без версии/без SHA отсечены)", len(cat))
	}
	if cat[0].Component != "wintun" || cat[0].Version != "2.0.0" || cat[0].SHA256 != "abc" || cat[0].Size != 123 {
		t.Fatalf("wintun manifest wrong: %+v", cat[0])
	}
	if cat[1].Component != "tgproxy" || cat[1].MinCore != "2.0.0" || cat[1].URL != "https://cdn.example/tgp.zip" {
		t.Fatalf("tgproxy manifest wrong: %+v", cat[1])
	}

	if cat := ParseCatalog([]byte(`{"status":"error","error":"db down"}`)); cat != nil {
		t.Fatalf("error envelope must yield nil, got %+v", cat)
	}
	if cat := ParseCatalog([]byte(`not json`)); cat != nil {
		t.Fatalf("garbage must yield nil, got %+v", cat)
	}
}

func TestPlanUpdates(t *testing.T) {
	cat := []Manifest{
		{Component: "core", Version: "9.0.0", SHA256: "x"},
		{Component: "wintun", Version: "2.0.0", SHA256: "x"},
		{Component: "tgproxy", Version: "1.12.0", SHA256: "x"},
		{Component: "extension", Version: "3.2.0", SHA256: "x", Force: true},
		{Component: "skills", Version: "0.0.9", SHA256: "x"},
		{Component: "unknown", Version: "1.0.0", SHA256: "x"},
	}
	installed := map[string]string{"wintun": "2.0.0", "tgproxy": "1.11.3", "skills": "0.1.0", "extension": "3.1.0"}
	modes := map[string]string{"tgproxy": "manual", "skills": "manual"}

	auto, manual := PlanUpdates(cat, installed, modes)

	autoIDs := map[string]bool{}
	for _, mf := range auto {
		autoIDs[mf.Component] = true
	}
	manualIDs := map[string]bool{}
	for _, mf := range manual {
		manualIDs[mf.Component] = true
	}

	if autoIDs["core"] {
		t.Fatal("core must not be updated via component catalog")
	}
	if autoIDs["wintun"] || manualIDs["wintun"] {
		t.Fatal("not-newer wintun must be skipped entirely")
	}
	if !autoIDs["extension"] {
		t.Fatal("force component must go to auto even in manual mode")
	}
	if !manualIDs["tgproxy"] {
		t.Fatal("tgproxy (manual mode, no force) must go to manual list")
	}
	if autoIDs["tgproxy"] {
		t.Fatal("tgproxy (manual mode) must not be auto-installed")
	}
	if !autoIDs["extension"] {
		t.Fatal("force extension must go to auto even in manual mode")
	}
	if manualIDs["skills"] || autoIDs["skills"] {
		t.Fatal("skills older than installed must be skipped entirely")
	}
}

func testSHA(t *testing.T, data []byte) string {
	t.Helper()
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func itoa(n int) string { return strconv.Itoa(n) }

// zipBytes собирает zip-архив в памяти из карты «путь → содержимое».
func zipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestResolveURL(t *testing.T) {
	if got := ResolveURL("http://srv:8080", "/updates/components/download?id=7"); got != "http://srv:8080/updates/components/download?id=7" {
		t.Fatalf("relative resolve = %q", got)
	}
	if got := ResolveURL("http://srv:8080", "https://cdn/x.zip"); got != "https://cdn/x.zip" {
		t.Fatalf("absolute passthrough = %q", got)
	}
	if got := ResolveURL("http://srv:8080/", ""); got != "" {
		t.Fatalf("empty url = %q", got)
	}
}

// TestFetchCatalogDownloadInstall — сквозной прогон с httptest: каталог
// сервера → скачивание пакета → установка компонента tgproxy (без системы).
func TestFetchCatalogDownloadInstall(t *testing.T) {
	zip := zipBytes(t, map[string]string{"ZPUI-TgProxy.exe": "<exe>v2</exe>"})
	sha := testSHA(t, zip)

	mux := http.NewServeMux()
	mux.HandleFunc("/updates/components", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","components":[{"name":"tgproxy","version":"2.0.0","sha256":"` + sha + `","url":"/dl/tgp.zip","size":` + itoa(len(zip)) + `}]}`))
	})
	mux.HandleFunc("/dl/tgp.zip", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(zip)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	cat, err := FetchCatalog(srv.URL, "device-1", 5e9)
	if err != nil {
		t.Fatalf("FetchCatalog: %v", err)
	}
	if len(cat) != 1 || cat[0].Component != "tgproxy" || cat[0].Version != "2.0.0" {
		t.Fatalf("catalog wrong: %+v", cat)
	}
	if got := ResolveURL(srv.URL, cat[0].URL); !strings.HasPrefix(got, srv.URL+"/dl/") {
		t.Fatalf("download url not resolved: %q", got)
	}

	root := t.TempDir()
	dir := DirPath(root, "tgproxy")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteVersionAt(dir, "1.0.0"); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(t.TempDir(), "tgp.zip")
	if err := DownloadPackage(cat[0], srv.URL, 5e9, dest, nil); err != nil {
		t.Fatalf("DownloadPackage: %v", err)
	}
	if err := InstallFromArchive(cat[0], root, "1.0.0", dest, Hooks{}); err != nil {
		t.Fatalf("InstallFromArchive: %v", err)
	}
	if got := ReadVersion(root, "tgproxy"); got != "2.0.0" {
		t.Fatalf("installed version = %q, want 2.0.0", got)
	}
	data, err := os.ReadFile(filepath.Join(dir, "ZPUI-TgProxy.exe"))
	if err != nil || string(data) != "<exe>v2</exe>" {
		t.Fatalf("installed content wrong: %q err=%v", string(data), err)
	}
}
