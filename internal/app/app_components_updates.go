package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"zpui/internal/components"
	"zpui/internal/config"
	"zpui/internal/extension"
	"zpui/internal/zsvc"
)

// Клиентский цикл обновлений компонентов (Ф4, R7/R12): каталог манифестов
// при запуске (сервер одним запросом → Яндекс-фолбэк per-component), режимы
// auto/manual из config.component_updates, ручное обновление из UI.

// installedComponentVersions — снимок установленных версий каталога
// (version.txt → фолбэки), единый с GetComponents.
func (a *App) installedComponentVersions() map[string]string {
	out := map[string]string{}
	for _, info := range a.componentsSnapshot() {
		out[info.ID] = info.Version
	}
	return out
}

func (a *App) componentsSnapshot() []components.Info {
	zdir := a.cfg.GetZapretPath()
	if zdir != "" && !filepath.IsAbs(zdir) {
		zdir = filepath.Join(a.exeDir, zdir)
	}
	return components.InstalledVersions(a.exeDir, components.Options{
		ZapretDir: zdir,
		Fallbacks: map[string]func() string{
			"core":    func() string { return a.version },
			"service": func() string { return zsvc.BundleVersion },
			"tgproxy": func() string { return a.tgproxy.Version() },
			"zapret":  func() string { return a.zapret.GetVersion() },
		},
	})
}

// fetchComponentsCatalog — каталог манифестов: сервер одним запросом (R7);
// сервер недоступен — Яндекс-фолбэк по известным компонентам (R4). zapret
// в общий фолбэк не входит: у него собственный канал в runUpdateCheck.
func (a *App) fetchComponentsCatalog() []components.Manifest {
	if ServerURL != "" {
		cat, err := components.FetchCatalog(ServerURL, a.cfg.GetSyncInstanceID(), 20*time.Second)
		if err == nil {
			return cat
		}
		a.log.Warn("components", "server catalog: "+err.Error())
	}
	var cat []components.Manifest
	for _, c := range components.Catalog() {
		if c.ID == "core" || c.ID == "zapret" {
			continue
		}
		mf, err := components.YandexManifest(c.ID)
		if err != nil {
			a.log.Debug("components", "yandex "+c.ID+": "+err.Error())
			continue
		}
		if mf.Version != "" {
			cat = append(cat, mf)
		}
	}
	return cat
}

// findComponentManifest — свежий манифест одного компонента для ручного
// обновления: сервер доступен — его ответ окончателен; иначе Яндекс.
func (a *App) findComponentManifest(id string) *components.Manifest {
	if ServerURL != "" {
		cat, err := components.FetchCatalog(ServerURL, a.cfg.GetSyncInstanceID(), 20*time.Second)
		if err == nil {
			for _, mf := range cat {
				if mf.Component == id {
					return &mf
				}
			}
			return nil
		}
		a.log.Warn("components", "server catalog for "+id+": "+err.Error())
	}
	mf, err := components.YandexManifest(id)
	if err != nil || mf.Version == "" {
		return nil
	}
	return &mf
}

// componentsCatalogTick — такт каталога в проверке обновлений (R7/R12):
// auto-компоненты ставятся сразу (force — всегда), manual — только флаг
// «доступно». Ошибка одного компонента остальные не блокирует.
func (a *App) componentsCatalogTick() {
	cat := a.fetchComponentsCatalog()
	if len(cat) == 0 {
		return
	}
	installed := a.installedComponentVersions()
	modes := a.cfg.GetComponentUpdates()
	auto, manual := components.PlanUpdates(cat, installed, modes)

	for _, mf := range manual {
		a.setComponentFlag(mf.Component, func(f *componentUpdFlag) {
			f.checked = true
			f.installed = installed[mf.Component]
			f.latest = mf.Version
			f.available = true
			f.errText = ""
		})
		a.log.Info("components", fmt.Sprintf("%s: доступно обновление %s (manual)", mf.Component, mf.Version))
		runtime.EventsEmit(a.getContext(), "update:available", map[string]interface{}{
			"component": mf.Component,
			"current":   installed[mf.Component],
			"latest":    mf.Version,
			"mode":      "manual",
		})
	}

	for _, mf := range auto {
		if err := a.installComponentManifest(mf); err != nil {
			a.log.Warn("components", mf.Component+" auto-update: "+err.Error())
			a.setComponentFlag(mf.Component, func(f *componentUpdFlag) {
				f.checked = true
				f.installed = installed[mf.Component]
				f.latest = mf.Version
				f.available = true
				f.errText = err.Error()
			})
			continue
		}
		a.log.Info("components", mf.Component+" auto-updated to "+mf.Version)
	}
}

// installComponentManifest — общий хвост auto и ручного обновления:
// валидация (R5: анти-даунгрейд, minCore) → скачивание → InstallFromArchive
// с реальными хуками перезапуска затронутого процесса.
func (a *App) installComponentManifest(mf components.Manifest) error {
	installed := a.installedComponentVersions()
	if err := components.ValidateManifest(mf, installed[mf.Component], a.version); err != nil {
		return err
	}

	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("zpui-comp-%s-%s.zip", mf.Component, strings.ReplaceAll(mf.Version, ".", "_")))
	defer os.Remove(tmp)

	if strings.HasPrefix(mf.URL, "yandex:") {
		if err := components.DownloadYandexPackage(mf.Component, tmp); err != nil {
			return fmt.Errorf("скачивание с зеркала: %w", err)
		}
	} else {
		var lastPct int
		err := components.DownloadPackage(mf, ServerURL, 15*time.Minute, tmp, func(downloaded, total int64) {
			pct := 0
			if total > 0 {
				pct = int(downloaded * 100 / total)
			}
			if pct-lastPct >= 5 || downloaded == 0 {
				lastPct = pct
				emitDownload(a, mf.Component, "downloading", pct, downloaded, total)
			}
		})
		if err != nil {
			return fmt.Errorf("скачивание пакета: %w", err)
		}
	}
	emitDownload(a, mf.Component, "downloaded", 100, mf.Size, mf.Size)

	hooks := a.componentHooks(mf.Component)
	hooks.Progress = func(step string, pct int) {
		emitUpdateInstall(a, mf.Component, step, pct)
	}
	return components.InstallFromArchive(mf, a.exeDir, a.version, tmp, hooks)
}

// componentHooks — перезапуск затронутого процесса (Ф2-хуки): хуки
// подключаются только когда процесс реально жив (не запущенный компонент
// не должен «подниматься» установщиком и откатывать файлы).
func (a *App) componentHooks(id string) components.Hooks {
	switch id {
	case "service":
		if installed, _ := zsvc.IsInstalled(); installed && a.svcAlive(svcPingTimeout) {
			return components.Hooks{
				Stop:  func(string) error { return zsvc.Stop() },
				Start: func(string) error {
					if err := zsvc.Start(); err != nil {
						return err
					}
					if _, ok := a.svcAwaitReady(svcStartReadyTimeout); !ok {
						return fmt.Errorf("служба не отвечает после старта")
					}
					return nil
				},
			}
		}
	case "tgproxy":
		if a.tgproxy.IsRunning() {
			return components.Hooks{
				Stop:  func(string) error { a.tgproxy.Stop(); return nil },
				Start: func(string) error { return a.tgproxy.Start() },
			}
		}
	case "zapret":
		if a.zapret.GetServiceStatus().Running {
			return components.Hooks{
				Stop:  func(string) error { return a.zapret.Stop() },
				Start: func(string) error {
					if err := a.zapret.Start(); err != nil {
						return err
					}
					a.zapret.RefreshVersion()
					return nil
				},
			}
		}
	case "extension":
		// Процесса нет; после замены CRX синхронизируем standalone-каталог
		// и точки регистрации (best-effort — без отката по ошибке).
		return components.Hooks{
			Start: func(string) error {
				if _, _, err := extension.EnsureLocalPackage(a.exeDir); err != nil {
					a.log.Warn("components", "extension package sync: "+err.Error())
				}
				a.ensureExtLink()
				return nil
			},
		}
	}
	return components.Hooks{}
}

// UpdateComponent — ручное обновление одного компонента из UI (R12).
func (a *App) UpdateComponent(id string) map[string]interface{} {
	if _, ok := components.ByID(id); !ok {
		return errResp("неизвестный компонент")
	}
	if id == "core" {
		return errResp("ядро обновляется по прежней схеме Setup/Update")
	}
	if !a.tryComponentBusy(id) {
		return errResp("обновление компонента уже выполняется")
	}
	defer a.setComponentFlag(id, func(f *componentUpdFlag) { f.busy = false })

	mf := a.findComponentManifest(id)
	if mf == nil {
		return errResp("для компонента нет доступных обновлений")
	}
	if err := a.installComponentManifest(*mf); err != nil {
		a.log.Warn("components", id+" update: "+err.Error())
		a.setComponentFlag(id, func(f *componentUpdFlag) {
			f.checked = true
			f.latest = mf.Version
			f.available = true
			f.errText = err.Error()
		})
		return errResp(err.Error())
	}

	a.setComponentFlag(id, func(f *componentUpdFlag) {
		f.checked = true
		f.installed = mf.Version
		f.latest = mf.Version
		f.available = false
		f.errText = ""
	})
	emitUpdateInstall(a, id, "done", 100)
	return okRespWithData(map[string]interface{}{"component": id, "version": mf.Version})
}

// GetComponentUpdateStatus — состояние обновления одного компонента
// (installed/latest/available/busy/error + режим R12).
func (a *App) GetComponentUpdateStatus(id string) map[string]interface{} {
	if _, ok := components.ByID(id); !ok {
		return errResp("неизвестный компонент")
	}
	installed := a.installedComponentVersions()
	f := a.componentFlag(id)
	return okRespWithData(map[string]interface{}{
		"component": id,
		"installed": installed[id],
		"latest":    f.latest,
		"available": f.available,
		"checked":   f.checked,
		"busy":      f.busy,
		"error":     f.errText,
		"mode":      a.cfg.ComponentUpdateMode(id),
	})
}

// SetComponentUpdateMode — переключение режима auto/manual (R12).
func (a *App) SetComponentUpdateMode(id, mode string) map[string]interface{} {
	if _, ok := components.ByID(id); !ok || id == "core" {
		return errResp("неизвестный компонент")
	}
	if mode != config.ComponentUpdateAuto && mode != config.ComponentUpdateManual {
		return errResp("режим должен быть auto или manual")
	}
	if err := a.cfg.SetComponentUpdateMode(id, mode); err != nil {
		return errResp(err.Error())
	}
	return okResp()
}

// emitUpdateInstall — прогресс установки компонента (расширение update:*,
// R8: поле component).
func emitUpdateInstall(a *App, component, step string, pct int) {
	runtime.EventsEmit(a.getContext(), "update:install", map[string]interface{}{
		"component": component,
		"status":    "installing",
		"step":      step,
		"percent":   pct,
	})
}
