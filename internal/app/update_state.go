package app

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"zpui/internal/database"
	"zpui/internal/updater"
)

// updateFlags — кэш результатов стартовой проверки обновлений. Читается треем
// (каждые 5с в его цикле) и панелью версий без сетевых вызовов: проверки
// выполняются только при запуске приложения и при ручном скачивании.
type updateFlags struct {
	mu              sync.Mutex
	zpuiChecked     bool
	zpuiAvailable   bool
	zpuiLatest      string
	zpuiSrvVersion  string
	zpuiSrvURL      string
	zpuiSrvSHA      string
	zapretChecked   bool
	zapretAvailable bool
	zapretCurrent   string
	zapretLatest    string
	zapretSource    string
	// 32-бит гейт: последняя версия канала — winws2-семейство и не
	// предлагается; zapretLatest при этом — совместимая 1.x.
	zapretBlockedVer    string
	zapretBlockedReason string
	// components — флаги каталога компонентов (R7): checked/available/busy
	// по id; читаются GetComponentUpdateStatus без сети.
	components map[string]*componentUpdFlag
}

// componentUpdFlag — состояние обновления одного компонента каталога.
type componentUpdFlag struct {
	checked   bool
	installed string
	latest    string
	available bool
	busy      bool
	errText   string
	source    string // server | git | yandex — источник предложения
	blocked   string // почему предложение скрыто (правило §7 / 32-бит); "" — не скрыто
	notes     string // release notes последнего известного выпуска (каталог манифестов)
}

var updFlags updateFlags

func (a *App) setComponentFlag(id string, fn func(f *componentUpdFlag)) {
	updFlags.mu.Lock()
	defer updFlags.mu.Unlock()
	if updFlags.components == nil {
		updFlags.components = map[string]*componentUpdFlag{}
	}
	f, ok := updFlags.components[id]
	if !ok {
		f = &componentUpdFlag{}
		updFlags.components[id] = f
	}
	fn(f)
}

func (a *App) componentFlag(id string) componentUpdFlag {
	updFlags.mu.Lock()
	defer updFlags.mu.Unlock()
	if f, ok := updFlags.components[id]; ok {
		return *f
	}
	return componentUpdFlag{}
}

// tryComponentBusy — занять компонент установкой; false — уже занята.
func (a *App) tryComponentBusy(id string) bool {
	updFlags.mu.Lock()
	defer updFlags.mu.Unlock()
	if updFlags.components == nil {
		updFlags.components = map[string]*componentUpdFlag{}
	}
	f, ok := updFlags.components[id]
	if !ok {
		f = &componentUpdFlag{}
		updFlags.components[id] = f
	}
	if f.busy {
		return false
	}
	f.busy = true
	f.errText = ""
	return true
}

func (a *App) setZPUIUpdateAvailable(latest string) {
	updFlags.mu.Lock()
	updFlags.zpuiChecked = true
	updFlags.zpuiAvailable = latest != ""
	updFlags.zpuiLatest = latest
	updFlags.mu.Unlock()
}

// setZPUIServerManifest — кэш манифеста обновления ZPUI с сервера из последней
// проверки: ручное скачивание достраивает из него план, когда живые источники
// недоступны или противоречивы. Пустая версия очищает запись целиком.
func (a *App) setZPUIServerManifest(version, url, sha string) {
	if version == "" {
		url, sha = "", ""
	}
	updFlags.mu.Lock()
	updFlags.zpuiSrvVersion, updFlags.zpuiSrvURL, updFlags.zpuiSrvSHA = version, url, sha
	updFlags.mu.Unlock()
}

func (a *App) zpuiServerManifestCached() (version, url, sha string) {
	updFlags.mu.Lock()
	defer updFlags.mu.Unlock()
	return updFlags.zpuiSrvVersion, updFlags.zpuiSrvURL, updFlags.zpuiSrvSHA
}

// zpuiManifestCacheNewer — в кэше есть манифест сервера и он новее current.
func (a *App) zpuiManifestCacheNewer(current string) bool {
	v, _, _ := a.zpuiServerManifestCached()
	return v != "" && updater.IsNewer(current, v)
}

func (a *App) setZapretUpdateAvailable(current, latest, source, blockedVer, blockedReason string) {
	updFlags.mu.Lock()
	updFlags.zapretChecked = true
	updFlags.zapretAvailable = latest != "" && latest != current
	updFlags.zapretCurrent = current
	updFlags.zapretLatest = latest
	updFlags.zapretSource = source
	updFlags.zapretBlockedVer = blockedVer
	updFlags.zapretBlockedReason = blockedReason
	updFlags.mu.Unlock()
}

func (a *App) HasZPUIUpdateAvailable() bool {
	updFlags.mu.Lock()
	defer updFlags.mu.Unlock()
	return updFlags.zpuiAvailable
}

func (a *App) HasZapretUpdateAvailable() bool {
	updFlags.mu.Lock()
	defer updFlags.mu.Unlock()
	return updFlags.zapretAvailable
}

// markZapretUpdateFailed запоминает версию, установка которой не закрепилась:
// до конца сеанса она больше не предлагается (R5). Сброс — перезапуск.
func (a *App) markZapretUpdateFailed(version string) {
	updateFlagsSet(func() { updateState.zapretFailedVersion = version })
}

// clearZapretUpdateFailed снимает подавление, если версия всё же установилась.
func (a *App) clearZapretUpdateFailed(version string) {
	updateFlagsSet(func() {
		if updateState.zapretFailedVersion == version {
			updateState.zapretFailedVersion = ""
		}
	})
}

// zapretUpdateSuppressed — версия уже не закрепилась в этом сеансе.
func (a *App) zapretUpdateSuppressed(version string) bool {
	if version == "" {
		return false
	}
	suppressed := false
	updateFlagsGet(func() { suppressed = updateState.zapretFailedVersion == version })
	return suppressed
}

// zapretUpdateSource — источник, с которого будет качаться запрет.
func (a *App) zapretUpdateSource() string {
	updFlags.mu.Lock()
	defer updFlags.mu.Unlock()
	return updFlags.zapretSource
}

// syncVersionsToDB записывает удалённые версии компонентов в БД
// (история версий на мониторе). Вызывается один раз при старте.
// При ошибке проверки строка НЕ замораживается со старым remote: удалённая
// версия сбрасывается, а установленная — обновляется, иначе таблица версий
// вечно показывает протухшие значения (например, zpui 1.6.2 при 1.7.0).
func (a *App) syncVersionsToDB() {
	now := time.Now()

	a.pruneComponentVersions()

	// ZPUI: приоритет источника — сервер управления, фолбэк Яндекс.Диск.
	handled := false
	if m, reachable := a.fetchServerZPUIManifest(); reachable {
		handled = true
		if m != nil {
			database.SaveComponentVersion(&database.ComponentVersion{
				ID:               "zpui",
				InstalledVersion: a.version,
				RemoteVersion:    m.Version,
				RemoteSource:     "server",
				RemoteUpdatedAt:  &now,
			})
		} else {
			database.UpsertComponentInstalled("zpui", a.version)
			database.InvalidateComponentRemote("zpui")
		}
	}
	if !handled {
		if info, err := updater.CheckZPUISetupUpdate(a.version); err == nil && info.Version != "" {
			database.SaveComponentVersion(&database.ComponentVersion{
				ID:               "zpui",
				InstalledVersion: a.version,
				RemoteVersion:    info.Version,
				RemoteSource:     "yandex",
				RemoteUpdatedAt:  &now,
			})
		} else {
			if err != nil {
				a.log.Warn("updater", "ZPUI version sync failed: "+err.Error())
			}
			database.UpsertComponentInstalled("zpui", a.version)
			database.InvalidateComponentRemote("zpui")
		}
	}

	if !a.cfg.GetZapretSkipped() {
		if info, err := a.zapret.CheckForUpdates(); err == nil && info != nil {
			database.SaveComponentVersion(&database.ComponentVersion{
				ID:               "zapret",
				InstalledVersion: info.CurrentVersion,
				RemoteVersion:    info.LatestVersion,
				RemoteSource:     info.Source,
				RemoteUpdatedAt:  &now,
			})
		} else {
			if err != nil {
				a.log.Warn("updater", "zapret version sync failed: "+err.Error())
			}
			database.UpsertComponentInstalled("zapret", a.zapret.GetVersion())
			database.InvalidateComponentRemote("zapret")
		}
	}

	if sv := readSelfupdateVersion(a.exeDir); sv != "" {
		if rv, err := updater.FetchComponentVersion("selfupdate"); err == nil && rv != "" {
			database.SaveComponentVersion(&database.ComponentVersion{
				ID:               "selfupdate",
				InstalledVersion: sv,
				RemoteVersion:    rv,
				RemoteSource:     "yandex",
				RemoteUpdatedAt:  &now,
			})
		} else {
			database.UpsertComponentInstalled("selfupdate", sv)
		}
	}

	a.log.Info("updater", "syncVersionsToDB: versions synced to DB")
}

// readSelfupdateVersion читает версию хелпера самообновления из
// components/selfupdate/version.txt рядом с exe ("" если файла нет).
func readSelfupdateVersion(exeDir string) string {
	data, err := os.ReadFile(filepath.Join(exeDir, "components", "selfupdate", "version.txt"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// pruneComponentVersions удаляет строки удалённых компонентов: их «версии»
// больше ничем не поддерживаются и только путают отчёты (например, давно
// удалённый модуль security продолжал вечно числиться в таблице).
func (a *App) pruneComponentVersions() {
	known := map[string]bool{"zpui": true, "zapret": true, "selfupdate": true, "tgproxy": true}
	rows, err := database.GetAllComponentVersions()
	if err != nil {
		return
	}
	for _, cv := range rows {
		if !known[cv.ID] {
			if err := database.DeleteComponentVersion(cv.ID); err == nil {
				a.log.Info("updater", "pruned stale component version row: "+cv.ID)
			}
		}
	}
}
