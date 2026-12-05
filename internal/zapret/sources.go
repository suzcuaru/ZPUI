package zapret

// Источники проверки/скачивания запрета (спека
// Документы/Задачи/2026-11-12-update-sources-zapret2.md): server (зеркало
// ZPUI Live), yandex (папки «Zapret <ver>»), github/ghproxy (релизы Flowseal,
// ghproxy — через зеркала gh-proxy.com/ghfast.top).

import (
	"fmt"
	"strings"

	"zpui/internal/updater"
)

const zapretReleasesDownloadBase = "https://github.com/Flowseal/zapret-discord-youtube/releases/download/"

// CheckForUpdatesVia — первый доступный источник из цепочки режима.
// Явный режим даёт один источник (без фолбэка), auto — server → yandex → github.
func (m *Manager) CheckForUpdatesVia(mode string) (*UpdateInfo, error) {
	var lastErr error
	for _, src := range updater.Chain(mode, updater.ProductZapret) {
		var info *UpdateInfo
		var err error
		switch src {
		case "server":
			info, err = m.serverUpdateInfo()
		case "yandex":
			info, err = m.yandexUpdateInfo()
		case "github", "ghproxy":
			info, err = m.githubUpdateInfo(src)
		}
		if err != nil {
			lastErr = err
			m.log.Warn("updater", "source "+src+": "+err.Error())
			continue
		}
		m.log.Info("updater", "Found zapret "+info.LatestVersion+" via "+info.Source)
		return info, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("источники не настроены")
	}
	return nil, fmt.Errorf("не удалось получить версию Запрета ни из одного источника: %v", lastErr)
}

// yandexUpdateInfo — UpdateInfo из папки «Zapret <ver>» на Яндекс.Диске.
// Контрольных сумм на Диске нет — SHA фиксируется после загрузки
// (DownloadUpdateInfo это логирует). На 32-бит предложение winws2-семейства
// заменяется последней совместимой 1.x.
func (m *Manager) yandexUpdateInfo() (*UpdateInfo, error) {
	y, err := updater.CheckZapretYandexUpdate()
	if err != nil {
		return nil, err
	}
	info := &UpdateInfo{
		CurrentVersion: m.GetVersion(),
		LatestVersion:  y.Version,
		DownloadURL:    y.URL,
		Source:         "yandex",
	}
	if ProcessIs32Bit() && distIsZapret2(info.LatestVersion) {
		blocked := info.LatestVersion
		yc, cerr := updater.CheckZapretYandexUpdateBelow(Zapret2MinVersion)
		if cerr != nil {
			return nil, fmt.Errorf("32-бит: %v", cerr)
		}
		info = &UpdateInfo{
			CurrentVersion: m.GetVersion(),
			LatestVersion:  yc.Version,
			DownloadURL:    yc.URL,
			Source:         "yandex",
			BlockedVersion: blocked,
			BlockedReason:  BlockedReason32,
		}
	}
	m.markUpdateNeeded(info)
	return info, nil
}

// githubUpdateInfo — последний релиз Flowseal; mode=ghproxy отдаёт зеркала
// основным URL и прямой доступ фолбэком. На 32-бит предложение winws2-семейства
// заменяется последним совместимым релизом 1.x из фида.
func (m *Manager) githubUpdateInfo(mode string) (*UpdateInfo, error) {
	rel, err := updater.GetZapretReleaseInfo()
	if err != nil {
		return nil, err
	}
	tag := strings.TrimPrefix(rel.TagName, "v")
	if rel.TagName == "" {
		return nil, fmt.Errorf("у релиза Flowseal нет тега")
	}
	info, err := m.githubInfoForTag(tag, mode)
	if err != nil {
		return nil, err
	}
	if ProcessIs32Bit() && distIsZapret2(info.LatestVersion) {
		blocked := info.LatestVersion
		tags, lerr := updater.ListZapretReleaseVersions()
		if lerr != nil {
			return nil, fmt.Errorf("32-бит: %v", lerr)
		}
		compat := pickCompatTag(tags)
		if compat == "" {
			return nil, fmt.Errorf("32-бит: среди релизов Flowseal нет совместимых с 32-бит (нужна 1.x)")
		}
		info, err = m.githubInfoForTag(compat, mode)
		if err != nil {
			return nil, err
		}
		info.BlockedVersion = blocked
		info.BlockedReason = BlockedReason32
	}
	return info, nil
}

// githubInfoForTag — UpdateInfo по тегу релиза Flowseal (URL собирается по
// шаблону ассета релиза).
func (m *Manager) githubInfoForTag(tag, mode string) (*UpdateInfo, error) {
	ver := strings.TrimPrefix(tag, "v")
	base := zapretReleasesDownloadBase + tag + "/zapret-discord-youtube-" + tag + ".zip"
	alt := zapretReleasesDownloadBase + tag + "/zapret-discord-youtube-" + ver + ".zip"
	urls := updater.GitHubURLs(mode, base)
	if alt != base {
		urls = append(urls, alt)
	}
	source := "github"
	if mode == "ghproxy" {
		source = "ghproxy"
	}
	info := &UpdateInfo{
		CurrentVersion: m.GetVersion(),
		LatestVersion:  ver,
		DownloadURL:    urls[0],
		FallbackURLs:   urls[1:],
		Source:         source,
	}
	m.markUpdateNeeded(info)
	return info, nil
}

func (m *Manager) markUpdateNeeded(info *UpdateInfo) {
	if info.CurrentVersion != "" && info.CurrentVersion != "unknown" {
		info.UpdateNeeded = updater.IsNewer(info.CurrentVersion, info.LatestVersion)
	}
}
