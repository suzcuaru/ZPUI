package zapret

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"zpui/internal/updater"
)

type ProgressFn func(downloaded, total int64)

type UpdateInfo struct {
	CurrentVersion string   `json:"current_version"`
	LatestVersion  string   `json:"latest_version"`
	UpdateNeeded   bool     `json:"update_needed"`
	DownloadURL    string   `json:"download_url"`
	FallbackURLs   []string `json:"-"`
	Source         string   `json:"source"`
	SHA256         string   `json:"-"`
	// 32-бит гейт: последняя версия канала принадлежит winws2-семейству и
	// не предлагается; LatestVersion в этом случае — совместимая 1.x.
	BlockedVersion string `json:"blocked_version,omitempty"`
	BlockedReason  string `json:"blocked_reason,omitempty"`
}

type UpdateProgress struct {
	Step    string `json:"step"`
	Percent int    `json:"percent"`
	Error   string `json:"error,omitempty"`
}

// CheckForUpdates проверяет версию запрета по выбранному источнику
// (config.updates_source): server — зеркало ZPUI Live (основной канал),
// yandex/github/ghproxy — альтернативы, auto — server → yandex → github.
func (m *Manager) CheckForUpdates() (*UpdateInfo, error) {
	return m.CheckForUpdatesVia(m.cfg.GetUpdatesSource())
}

// serverUpdateInfo — UpdateInfo из манифеста зеркала (источник server):
// ссылка ведёт на скачивание с сервера, SHA-256 сверяется после загрузки.
// На 32-бит предложение winws2-семейства заменяется последней совместимой 1.x.
func (m *Manager) serverUpdateInfo() (*UpdateInfo, error) {
	man, err := m.serverManifest()
	if err != nil {
		return nil, err
	}
	dl := man.URL
	if !strings.HasPrefix(dl, "http://") && !strings.HasPrefix(dl, "https://") {
		base := m.serverBaseURL()
		if base == "" {
			return nil, fmt.Errorf("сервер управления не настроен")
		}
		dl = strings.TrimRight(base, "/") + dl
	}
	info := &UpdateInfo{
		CurrentVersion: m.GetVersion(),
		LatestVersion:  man.Version,
		DownloadURL:    dl,
		Source:         "server",
		SHA256:         man.SHA256,
	}
	if info.CurrentVersion != "" && info.CurrentVersion != "unknown" {
		info.UpdateNeeded = updater.IsNewer(info.CurrentVersion, info.LatestVersion)
	}
	if ProcessIs32Bit() && distIsZapret2(info.LatestVersion, man.Notes, dl) {
		return m.serverUpdateInfoCompat32(info.LatestVersion)
	}
	return info, nil
}

// serverUpdateInfoCompat32 — последняя совместимая 1.x из списка версий
// сервера; blocked_* объясняют, почему последняя версия не предлагается.
func (m *Manager) serverUpdateInfoCompat32(blocked string) (*UpdateInfo, error) {
	var resp serverZapretVersionsResp
	if err := serverGet(m.serverBaseURL(), "/updates/zapret/versions", &resp); err != nil {
		return nil, fmt.Errorf("32-бит: %v", err)
	}
	best := pickCompatVersion(resp.Versions)
	if best == "" {
		return nil, fmt.Errorf("32-бит: на сервере нет версий запрета, совместимых с 32-бит (нужна 1.x)")
	}
	info := &UpdateInfo{
		CurrentVersion: m.GetVersion(),
		LatestVersion:  best,
		DownloadURL:    strings.TrimRight(m.serverBaseURL(), "/") + "/updates/zapret/download?version=" + url.QueryEscape(best),
		Source:         "server",
		BlockedVersion: blocked,
		BlockedReason:  BlockedReason32,
	}
	if info.CurrentVersion != "" && info.CurrentVersion != "unknown" {
		info.UpdateNeeded = updater.IsNewer(info.CurrentVersion, info.LatestVersion)
	}
	return info, nil
}

func (m *Manager) PerformUpdate(progress chan<- UpdateProgress) error {
	defer close(progress)
	m.SetUpdating(true)
	defer m.SetUpdating(false)

	sendProgress(progress, "Checking for updates", 5)

	info, err := m.CheckForUpdates()
	if err != nil {
		progress <- UpdateProgress{Step: "Error", Error: err.Error()}
		return err
	}

	if !info.UpdateNeeded {
		sendProgress(progress, "Already up to date", 100)
		return nil
	}

	m.log.Info("updater", fmt.Sprintf("Updating from %s to %s", info.CurrentVersion, info.LatestVersion))

	sendProgress(progress, "Backing up state", 10)
	snap := m.CaptureState()

	sendProgress(progress, "Stopping zapret", 20)
	m.thoroughCleanup()

	sendProgress(progress, "Downloading update", 30)
	tempZip := filepath.Join(os.TempDir(), "zapret-update.zip")
	// Список URL уже упорядочен CheckForUpdates: основной источник (с более
	// свежей версией) первым, затем зеркала и альтернативный источник.
	urls := []string{info.DownloadURL}
	urls = append(urls, info.FallbackURLs...)

	var dlErr error
	downloaded := false
	for _, u := range urls {
		if u == "" {
			continue
		}
		if err := downloadFile(u, tempZip); err != nil {
			dlErr = err
			m.log.Warn("updater", "Download failed ("+u[:min(len(u), 60)]+"): "+err.Error())
			continue
		}
		downloaded = true
		break
	}
	if !downloaded {
		if dlErr == nil {
			dlErr = fmt.Errorf("нет доступных URL для скачивания")
		}
		m.RestoreState(snap)
		progress <- UpdateProgress{Step: "Error", Error: fmt.Sprintf("Download failed: %v", dlErr)}
		return dlErr
	}
	m.log.Info("updater", "Download complete")

	if info.SHA256 != "" {
		sha, shaErr := updater.ComputeSHA256(tempZip)
		if shaErr != nil {
			os.Remove(tempZip)
			m.RestoreState(snap)
			err := fmt.Errorf("не удалось вычислить контрольную сумму скачанного архива: %v", shaErr)
			progress <- UpdateProgress{Step: "Error", Error: err.Error()}
			return err
		}
		if !strings.EqualFold(sha, info.SHA256) {
			m.log.Warn("updater", fmt.Sprintf("SHA-256 mismatch: %s", sha))
			os.Remove(tempZip)
			m.RestoreState(snap)
			err := fmt.Errorf("не совпала контрольная сумма скачанного архива")
			progress <- UpdateProgress{Step: "Error", Error: err.Error()}
			return err
		}
	} else {
		m.log.Warn("updater", "У манифеста нет SHA-256 — архив принят без проверки контрольной суммы")
	}

	m.persistArchive(tempZip)

	sendProgress(progress, "Extracting update", 60)
	if err := m.extractUpdate(tempZip); err != nil {
		m.RestoreState(snap)
		progress <- UpdateProgress{Step: "Error", Error: fmt.Sprintf("Extract failed: %v", err)}
		return err
	}
	os.Remove(tempZip)

	sendProgress(progress, "Restoring state", 80)
	m.RestoreState(snap)

	ver := detectZapretVersion(m.cfg)
	m.setVersion(ver)
	m.log.Info("updater", fmt.Sprintf("Updated to version: %s", ver))

	sendProgress(progress, "Update complete", 100)
	return nil
}

const (
	// BackupArchiveName — резервная копия рабочего zapret рядом с ZPUI.exe.
	BackupArchiveName = "zapret-backup.zip"
	// PendingBackupName — свежая копия от установщика/обновлятора, которая
	// станет основной только после успешного запуска движка.
	PendingBackupName = "zapret-backup.zip.new"
)

func sendProgress(ch chan<- UpdateProgress, step string, pct int) {
	ch <- UpdateProgress{Step: step, Percent: pct}
}
