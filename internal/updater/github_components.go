package updater

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Git-фолбэк источник компонентных обновлений (спека component-build-updates
// §7): в репозитории ZPUI у каждого компонента ветка components/<name> и
// релизы с тегом <name>-v<ver>; артефакты релиза — <name>.zip (пакет для
// components.InstallFromArchive) + version.txt + checksum.sha256.
// Канал — второй в цепочке «сервер → git» (чекбокс «git-фолбэк», дефолт вкл).

// ComponentRepo — репозиторий публикации компонентных релизов.
const ComponentRepo = "suzcuaru/ZPUI"

// componentReleasesURL — список последних релизов репозитория.
func componentReleasesURL() string {
	return "https://api.github.com/repos/" + ComponentRepo + "/releases?per_page=50"
}

// componentReleasesURLFn — точка подмены в тестах (мок API).
var componentReleasesURLFn = componentReleasesURL

// GitFallbackComponents — компоненты с git-каналом «сервер → git» (плагин
// сохраняет свой канал без изменений, решение владельца — спека §3).
var GitFallbackComponents = map[string]bool{
	"tgproxy": true,
	"service": true,
	"tray":    true,
}

// GitFallbackEnabledFor — у компонента есть git-канал и фолбэк включён.
func GitFallbackEnabledFor(id string, gitFallbackOn bool) bool {
	return gitFallbackOn && GitFallbackComponents[id]
}

// ComponentGitRelease — релиз компонента, пригодный к установке.
type ComponentGitRelease struct {
	ID      string
	Version string
	Tag     string
	ZipURL  string
	ZipSize int64
	SHA256  string
	Notes   string
}

type ghComponentRelease struct {
	TagName string    `json:"tag_name"`
	Body    string    `json:"body"`
	Assets  []ghAsset `json:"assets"`
}

// FetchComponentGitRelease — последний релиз компонента в git: свежайший тег
// <id>-v<ver>, у которого есть ассет <id>.zip; SHA256 — из ассета
// checksum.sha256 (обязателен: установщик проверяет манифест), version.txt
// из релиза сверяется с тегом — расходящийся релиз бракуется.
func FetchComponentGitRelease(id string) (*ComponentGitRelease, error) {
	rels, err := fetchComponentReleases()
	if err != nil {
		return nil, err
	}
	best := pickComponentGitRelease(rels, id)
	if best == nil {
		return nil, fmt.Errorf("в git нет релизов компонента %s", id)
	}
	if best.SHA256 == "" {
		return nil, fmt.Errorf("у релиза %s нет checksum.sha256 — пакет не может быть проверен", best.Tag)
	}
	return best, nil
}

// fetchComponentReleases — сырой список релизов (URL подменяется в тестах).
func fetchComponentReleases() ([]ghComponentRelease, error) {
	req, err := newGitHubRequest(componentReleasesURLFn())
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github api: статус %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	var rels []ghComponentRelease
	if err := json.Unmarshal(raw, &rels); err != nil {
		return nil, fmt.Errorf("разбор ответа GitHub: %w", err)
	}
	return rels, nil
}

// pickComponentGitRelease — свежайший валидный релиз компонента из списка
// (теги могут идти в любом порядке). Разбор тега и ассетов — чистая функция
// для тестов.
func pickComponentGitRelease(rels []ghComponentRelease, id string) *ComponentGitRelease {
	prefix := id + "-v"
	var best *ComponentGitRelease
	for i := range rels {
		rel := ghComponentRelease{
			TagName: rels[i].TagName,
			Body:    rels[i].Body,
			Assets:  rels[i].Assets,
		}
		tag := rel.TagName
		if !strings.HasPrefix(tag, prefix) {
			continue
		}
		ver := strings.TrimPrefix(tag, prefix)
		if !looksLikeVersion(ver) {
			continue
		}
		var zip, sums, verFile *ghAsset
		for j := range rel.Assets {
			switch strings.ToLower(rel.Assets[j].Name) {
			case id + ".zip":
				zip = &rel.Assets[j]
			case "checksum.sha256":
				sums = &rel.Assets[j]
			case "version.txt":
				verFile = &rel.Assets[j]
			}
		}
		if zip == nil {
			continue
		}
		out := &ComponentGitRelease{
			ID:      id,
			Version: ver,
			Tag:     tag,
			ZipURL:  zip.BrowserDownloadURL,
			ZipSize: zip.Size,
			Notes:   rel.Body,
		}
		if sums != nil {
			out.SHA256 = fetchChecksumAsset(sums.BrowserDownloadURL)
		}
		if verFile != nil {
			if v := fetchVersionAsset(verFile.BrowserDownloadURL); v != "" && CompareVersions(v, ver) != 0 {
				// version.txt расходится с тегом — релиз собран криво, пропускаем.
				continue
			}
		}
		if best == nil || CompareVersions(out.Version, best.Version) > 0 {
			best = out
		}
	}
	return best
}

// looksLikeVersion — строка начинается с цифры (защита от тегов вида
// <id>-v<не-версия>).
func looksLikeVersion(s string) bool {
	return len(s) > 0 && s[0] >= '0' && s[0] <= '9'
}

// fetchChecksumAsset — первая строка checksum.sha256 релиза ("" при сбое:
// вызывающий бракует релиз без контрольной суммы).
func fetchChecksumAsset(url string) string {
	raw, err := httpGetAsset(url)
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(raw))
	if i := strings.IndexAny(line, " \t"); i >= 0 {
		line = line[:i]
	}
	return line
}

// fetchVersionAsset — содержимое version.txt релиза.
func fetchVersionAsset(url string) string {
	raw, err := httpGetAsset(url)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// httpGetAsset — GET ассета релиза (GitHub отдаёт browser_download_url как
// обычный redirect на S3).
func httpGetAsset(url string) ([]byte, error) {
	req, err := newGitHubRequest(url)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/octet-stream")
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("asset: статус %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

// DownloadComponentGitPackage — пакет <id>.zip релиза в dest (через
// DownloadHTTPWithProgress с общей отдачей прогресса).
func DownloadComponentGitPackage(rel *ComponentGitRelease, dest string, progressCb func(int, int64, int64)) error {
	if rel == nil || rel.ZipURL == "" {
		return fmt.Errorf("у git-релиза нет ссылки на пакет")
	}
	return DownloadHTTPWithProgress(rel.ZipURL, dest, progressCb)
}
