package components

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"zpui/internal/updater"
)

// Клиентские источники компонентных пакетов (R4/R7): каталог манифестов
// с сервера управления (один запрос на все компоненты) и Яндекс-фолбэк
// по структуре /components/<id>/ (updater/components.go).

// ResolveURL — относительный url из манифеста относительно базового адреса.
func ResolveURL(base, u string) string {
	if u == "" || strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return u
	}
	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(u, "/")
}

// ParseCatalog — разбор ответа каталога сервера
// ({status, components:[{name, version, sha256, url, ...}]}); записи без
// имени/версии/SHA пропускаются, чужие компоненты (вне каталога R6) тоже.
func ParseCatalog(body []byte) []Manifest {
	var resp struct {
		Status     string            `json:"status"`
		Error      string            `json:"error"`
		Components []jsonRawManifest `json:"components"`
	}
	if json.Unmarshal(body, &resp) != nil || resp.Error != "" {
		return nil
	}
	out := make([]Manifest, 0, len(resp.Components))
	for _, raw := range resp.Components {
		if raw.Name == "" || raw.Version == "" || raw.SHA256 == "" {
			continue
		}
		if _, known := ByID(raw.Name); !known {
			continue
		}
		out = append(out, Manifest{
			Component:    raw.Name,
			Version:      raw.Version,
			SHA256:       raw.SHA256,
			URL:          raw.URL,
			Notes:        raw.Notes,
			Force:        raw.Force,
			MinCore:      raw.MinCore,
			MinComponent: raw.MinComponent,
			Size:         raw.Size,
		})
	}
	return out
}

type jsonRawManifest struct {
	Name         string `json:"name"`
	Component    string `json:"component"`
	Version      string `json:"version"`
	SHA256       string `json:"sha256"`
	URL          string `json:"url"`
	Notes        string `json:"notes"`
	Force        bool   `json:"force"`
	MinCore      string `json:"min_core"`
	MinComponent string `json:"min_component"`
	Size         int64  `json:"size"`
}

// FetchCatalog — каталог манифестов всех компонентов одним запросом (R7).
func FetchCatalog(base, deviceID string, timeout time.Duration) ([]Manifest, error) {
	if base == "" {
		return nil, fmt.Errorf("сервер управления не настроен")
	}
	u := strings.TrimRight(base, "/") + "/updates/components"
	if deviceID != "" {
		u += "?device_id=" + url.QueryEscape(deviceID)
	}
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("сервер вернул статус %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	cat := ParseCatalog(raw)
	if cat == nil {
		return nil, fmt.Errorf("каталог компонентов сервера недоступен или пуст")
	}
	return cat, nil
}

// DownloadPackage — скачивает пакет манифеста (url резолвится относительно
// base) в dest с прогрессом onBytes(downloaded, total); total может быть 0.
func DownloadPackage(mf Manifest, base string, timeout time.Duration, dest string, onBytes func(downloaded, total int64)) error {
	src := ResolveURL(base, mf.URL)
	if src == "" {
		return fmt.Errorf("в манифесте компонента %s нет ссылки на пакет", mf.Component)
	}
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(src)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("скачивание пакета %s: статус %d", mf.Component, resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer out.Close()

	total := mf.Size
	if total <= 0 {
		total = resp.ContentLength
	}
	var got int64
	buf := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			got += int64(n)
			if _, werr := out.Write(buf[:n]); werr != nil {
				return werr
			}
			if onBytes != nil {
				onBytes(got, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	return nil
}

// YandexManifest — манифест компонента с Яндекс.Диска (фолбэк, R4):
// components/<id>/version.txt + checksum.sha256 + <id>.zip. Пакет на диск
// не скачивается — только данные манифеста; пустой Manifest (без версии) —
// обновления на зеркале нет.
func YandexManifest(id string) (Manifest, error) {
	version, err := updater.FetchComponentVersion(id)
	if err != nil {
		return Manifest{}, err
	}
	if version == "" {
		return Manifest{}, nil
	}
	sha := ""
	tmp := filepath.Join(os.TempDir(), "zpui_comp_"+id+"_sha.txt")
	if err := updater.DownloadComponentFile(id, "checksum.sha256", tmp); err == nil {
		if data, rerr := os.ReadFile(tmp); rerr == nil {
			sha = strings.TrimSpace(string(data))
		}
	}
	os.Remove(tmp)
	if sha == "" {
		return Manifest{}, nil
	}
	return Manifest{
		Component: id,
		Version:   version,
		SHA256:    sha,
		URL:       "yandex:" + id + "/" + id + ".zip",
	}, nil
}

// DownloadYandexPackage — пакет компонента с Яндекс.Диска в dest.
func DownloadYandexPackage(id, dest string) error {
	return updater.DownloadComponentFile(id, id+".zip", dest)
}

// PlanUpdates — распределение каталога по режимам (R7/R12): auto —
// устанавливать сразу (force — всегда, даже из manual), manual — только
// уведомление «доступно». Записи не новее установленной отсекаются; core
// через общий каталог не обновляется. installed: id → версия ("" — нет).
func PlanUpdates(cat []Manifest, installed map[string]string, modes map[string]string) (auto []Manifest, manual []Manifest) {
	auto = []Manifest{}
	manual = []Manifest{}
	for _, mf := range cat {
		if mf.Component == "core" || mf.Component == "" {
			continue
		}
		if _, known := ByID(mf.Component); !known {
			continue
		}
		if cur := installed[mf.Component]; cur != "" && !updater.IsNewer(cur, mf.Version) {
			continue
		}
		if mf.Force || modes[mf.Component] != "manual" {
			auto = append(auto, mf)
		} else {
			manual = append(manual, mf)
		}
	}
	return auto, manual
}
