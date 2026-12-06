package updater

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// gitReleasesMock — мок API GitHub: /releases отдаёт JSON списка, ассеты
// (checksum.sha256, version.txt) — тем же сервером. Возвращает сервер и
// готовый список релизов с browser_download_url на мок.
func gitReleasesMock(t *testing.T, releases []ghComponentRelease, files map[string]string) *httptest.Server {
	t.Helper()
	// Сначала подменяем плейсхолдеры "@" на адрес мок-сервера, потом маршируем
	// JSON — иначе отдаётся список с неапдейтнутыми URL.
	for i := range releases {
		for j := range releases[i].Assets {
			a := &releases[i].Assets[j]
			if a.BrowserDownloadURL == "@" {
				a.BrowserDownloadURL = "@" // заменяется ниже, после создания srv
			}
		}
	}
	mux := http.NewServeMux()
	for name, body := range files {
		b := body
		mux.HandleFunc("/"+name, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, b)
		})
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	for i := range releases {
		for j := range releases[i].Assets {
			a := &releases[i].Assets[j]
			if a.BrowserDownloadURL == "@" {
				a.BrowserDownloadURL = srv.URL + "/" + a.Name
			}
		}
	}
	raw, err := json.Marshal(releases)
	if err != nil {
		t.Fatal(err)
	}
	mux.HandleFunc("/releases", func(w http.ResponseWriter, r *http.Request) {
		w.Write(raw)
	})
	return srv
}

// Git-источник на моке API: свежайший валидный тег <id>-v<ver>, SHA из
// checksum.sha256, релизы без пакета/без checksum пропускаются.
func TestFetchComponentGitRelease(t *testing.T) {
	old := componentReleasesURLFn
	t.Cleanup(func() { componentReleasesURLFn = old })

	rels := []ghComponentRelease{
		{TagName: "v2.1.5", Assets: []ghAsset{{Name: "ZPUI-Setup-2.1.5.exe"}}},
		{TagName: "tray-v1.1.0", Body: "note 110", Assets: []ghAsset{
			{Name: "tray.zip", BrowserDownloadURL: "@", Size: 10},
			{Name: "checksum.sha256", BrowserDownloadURL: "@"},
			{Name: "version.txt", BrowserDownloadURL: "@"},
		}},
		{TagName: "tray-v1.0.0", Assets: []ghAsset{{Name: "tray.zip", BrowserDownloadURL: "@"}}},
		{TagName: "service-v2.0.0", Assets: []ghAsset{{Name: "service.zip", BrowserDownloadURL: "@"}}},
		{TagName: "tgproxy-v0.5"}, // нет ассетов вовсе
	}
	srv := gitReleasesMock(t, rels, map[string]string{
		"checksum.sha256": "abc123def  tray.zip\n",
		"version.txt":     "1.1.0\n",
	})
	componentReleasesURLFn = func() string { return srv.URL + "/releases" }

	rel, err := FetchComponentGitRelease("tray")
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "1.1.0" || rel.Tag != "tray-v1.1.0" {
		t.Errorf("picked %s (%s), want tray-v1.1.0", rel.Version, rel.Tag)
	}
	if rel.SHA256 != "abc123def" {
		t.Errorf("sha = %q, want from checksum asset", rel.SHA256)
	}
	if rel.ZipSize != 10 || rel.Notes != "note 110" || rel.ZipURL == "" {
		t.Errorf("zip/notes fields wrong: %d %q %q", rel.ZipSize, rel.Notes, rel.ZipURL)
	}

	// tgproxy: релиз без ассета пакета — релизов компонента нет.
	if _, err := FetchComponentGitRelease("tgproxy"); err == nil {
		t.Error("tgproxy without tray-style assets must fail")
	}
}

// Битые релизы бракуются: version.txt расходится с тегом; нет checksum.
func TestFetchComponentGitReleaseRejectsBroken(t *testing.T) {
	old := componentReleasesURLFn
	t.Cleanup(func() { componentReleasesURLFn = old })

	rels := []ghComponentRelease{
		{TagName: "tray-v1.1.0", Assets: []ghAsset{
			{Name: "tray.zip", BrowserDownloadURL: "@"},
			{Name: "checksum.sha256", BrowserDownloadURL: "@"},
			{Name: "version.txt", BrowserDownloadURL: "@"},
		}},
	}
	srv := gitReleasesMock(t, rels, map[string]string{
		"checksum.sha256": "aaa  tray.zip\n",
		"version.txt":     "9.9.9\n",
	})
	componentReleasesURLFn = func() string { return srv.URL + "/releases" }

	if _, err := FetchComponentGitRelease("tray"); err == nil {
		t.Error("release with mismatched version.txt must be rejected")
	}

	rels2 := []ghComponentRelease{
		{TagName: "tray-v1.2.0", Assets: []ghAsset{{Name: "tray.zip", BrowserDownloadURL: "@"}}},
	}
	srv2 := gitReleasesMock(t, rels2, map[string]string{})
	componentReleasesURLFn = func() string { return srv2.URL + "/releases" }
	if _, err := FetchComponentGitRelease("tray"); err == nil {
		t.Error("release without checksum.sha256 must be rejected")
	}
}

func TestGitFallbackEnabledFor(t *testing.T) {
	if !GitFallbackEnabledFor("tgproxy", true) || GitFallbackEnabledFor("tgproxy", false) {
		t.Error("git fallback gate broken for tgproxy")
	}
	if GitFallbackEnabledFor("extension", true) {
		t.Error("extension must keep its own channel (no git fallback)")
	}
}
