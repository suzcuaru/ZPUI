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
	"zpui/internal/executil"
	"zpui/internal/extension"
	"zpui/internal/updater"
	"zpui/internal/zapret"
	"zpui/internal/zsvc"
)

// trayProcessRunning — жив ли процесс тонкого трея (tasklist, как killEngine).
func trayProcessRunning() bool {
	out, err := executil.RunWithTimeout(10*time.Second, "tasklist", "/FI", "IMAGENAME eq ZPUI-Tray.exe", "/NH")
	if err != nil {
		return false
	}
	return strings.Contains(out, "ZPUI-Tray.exe")
}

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
			// tray без version.txt (exe запущен вне установочного дерева):
			// версия с самого ZPUI-Tray.exe.
			"tray": func() string {
				return components.VersionInfoVersion(filepath.Join(a.exeDir, "components", "tray", "ZPUI-Tray.exe"))
			},
		},
	})
}

// fetchComponentsCatalog — каталог манифестов по цепочке «сервер → git →
// Яндекс» (спека component-build-updates §3/§7): сервер одним запросом (R7);
// для компонентов без записи в ответе — git-фолбэк (чекбокс, tgproxy/service/
// tray); Яндекс — последний фолбэк (R4). zapret/core в общий фолбэк не входят:
// у ядра монолитный канал, у запрета собственный в runUpdateCheck (записи
// zapret из ответа сервера на 386 с версией 2.0+ отсекаются — гард 32-бит).
// Второе возвращаемое значение — источник каждой записи (контракт UI).
func (a *App) fetchComponentsCatalog() ([]components.Manifest, map[string]string) {
	sources := map[string]string{}
	var cat []components.Manifest
	if ServerURL != "" {
		if c, err := components.FetchCatalog(ServerURL, a.cfg.GetSyncInstanceID(), 20*time.Second); err == nil {
			for _, mf := range c {
				if mf.Component == "zapret" && zapret.ProcessIs32Bit() && zapret.VersionIsZapret2(mf.Version) {
					a.log.Info("components", "32-бит: запись zapret "+mf.Version+" из каталога сервера пропущена")
					continue
				}
				cat = append(cat, mf)
				sources[mf.Component] = "server"
			}
		} else {
			a.log.Warn("components", "server catalog: "+err.Error())
		}
	}
	have := func(id string) bool {
		for _, mf := range cat {
			if mf.Component == id {
				return true
			}
		}
		return false
	}
	for _, c := range components.Catalog() {
		id := c.ID
		if id == "core" || id == "zapret" || have(id) {
			continue
		}
		if mf := a.fetchGitManifest(id); mf != nil {
			cat = append(cat, *mf)
			sources[id] = "git"
		}
	}
	for _, c := range components.Catalog() {
		id := c.ID
		if id == "core" || id == "zapret" || have(id) {
			continue
		}
		mf, err := components.YandexManifest(id)
		if err != nil {
			a.log.Debug("components", "yandex "+id+": "+err.Error())
			continue
		}
		if mf.Version != "" {
			cat = append(cat, mf)
			sources[id] = "yandex"
		}
	}
	return cat, sources
}

// fetchGitManifest — манифест из git-релиза компонента (сервер → git;
// чекбокс «git-фолбэк» и перечень канальных компонентов — updater).
func (a *App) fetchGitManifest(id string) *components.Manifest {
	if !updater.GitFallbackEnabledFor(id, a.cfg.GetComponentGitFallback()) {
		return nil
	}
	rel, err := updater.FetchComponentGitRelease(id)
	if err != nil {
		a.log.Debug("components", "git "+id+": "+err.Error())
		return nil
	}
	a.log.Info("components", "git "+id+": релиз "+rel.Version)
	return &components.Manifest{
		Component: rel.ID,
		Version:   rel.Version,
		SHA256:    rel.SHA256,
		URL:       rel.ZipURL,
		Notes:     rel.Notes,
		Size:      rel.ZipSize,
	}
}

// findComponentManifest — свежий манифест одного компонента для ручного
// обновления по той же цепочке «сервер → git → Яндекс»; источник — в контракте.
func (a *App) findComponentManifest(id string) (*components.Manifest, string) {
	if ServerURL != "" {
		cat, err := components.FetchCatalog(ServerURL, a.cfg.GetSyncInstanceID(), 20*time.Second)
		if err == nil {
			for _, mf := range cat {
				if mf.Component == id {
					if id == "zapret" && zapret.ProcessIs32Bit() && zapret.VersionIsZapret2(mf.Version) {
						return nil, "server"
					}
					return &mf, "server"
				}
			}
			if mf := a.fetchGitManifest(id); mf != nil {
				return mf, "git"
			}
			return nil, ""
		}
		a.log.Warn("components", "server catalog for "+id+": "+err.Error())
	}
	if mf := a.fetchGitManifest(id); mf != nil {
		return mf, "git"
	}
	mf, err := components.YandexManifest(id)
	if err != nil || mf.Version == "" {
		return nil, ""
	}
	return &mf, "yandex"
}

// componentsCatalogTick — такт каталога в проверке обновлений (R7/R12):
// auto-компоненты ставятся сразу (force — всегда), manual — только флаг
// «доступно». Перед планированием каталог проходит правило показа §7:
// при доступном новом приложении компонентные предложения скрываются целиком,
// иначе запись должна быть новее и локальной версии, и версии, вмороженной
// в установленный полный релиз (versions.json). Ошибка одного компонента
// остальные не блокирует.
func (a *App) componentsCatalogTick() {
	if a.HasZPUIUpdateAvailable() {
		// Новое приложение: бейджей по компонентам нет — приедут с полным релизом.
		for _, c := range components.Catalog() {
			if c.ID == "core" || c.ID == "zapret" {
				continue
			}
			a.setComponentFlag(c.ID, func(f *componentUpdFlag) {
				f.available = false
				f.checked = true
				f.blocked = "доступно новое приложение — компонент обновится в составе полного релиза"
			})
		}
		return
	}

	cat, sources := a.fetchComponentsCatalog()
	if len(cat) == 0 {
		return
	}
	installed := a.installedComponentVersions()
	frozen := updater.ReadFrozenVersions(a.exeDir)

	var gated []components.Manifest
	for _, mf := range cat {
		if updater.ComponentOfferAllowed(installed[mf.Component], frozen[mf.Component], mf.Version, false) {
			gated = append(gated, mf)
			continue
		}
		a.setComponentFlag(mf.Component, func(f *componentUpdFlag) {
			f.checked = true
			f.installed = installed[mf.Component]
			f.latest = mf.Version
			f.available = false
			f.errText = ""
			f.source = sources[mf.Component]
			f.blocked = updater.ComponentOfferBlockedReason(installed[mf.Component], frozen[mf.Component], mf.Version, false)
			f.notes = mf.Notes
		})
		a.log.Info("components", fmt.Sprintf("%s: предложение %s скрыто (%s)", mf.Component, mf.Version, updater.ComponentOfferBlockedReason(installed[mf.Component], frozen[mf.Component], mf.Version, false)))
	}

	modes := a.cfg.GetComponentUpdates()
	if a.cfg.GetAutoInstallUpdates() {
		// Глобальный тумблер авто-установки: обновляем всё доступное сразу,
		// независимо от пер-компонентных режимов (решение владельца 05.12).
		modes = map[string]string{}
	}
	auto, manual := components.PlanUpdates(gated, installed, modes)
	if !a.cfg.GetAutoInstallUpdates() {
		// Тумблер выключен: только проверка и показ в панели, без скачивания;
		// force остаётся экстренным каналом сервера и ставится всегда.
		auto, manual = splitAutoInstallPolicy(auto, manual)
	}

	for _, mf := range manual {
		a.setComponentFlag(mf.Component, func(f *componentUpdFlag) {
			f.checked = true
			f.installed = installed[mf.Component]
			f.latest = mf.Version
			f.available = true
			f.errText = ""
			f.source = sources[mf.Component]
			f.notes = mf.Notes
		})
		a.log.Info("components", fmt.Sprintf("%s: доступно обновление %s (manual, %s)", mf.Component, mf.Version, sources[mf.Component]))
		runtime.EventsEmit(a.getContext(), "update:available", map[string]interface{}{
			"component": mf.Component,
			"current":   installed[mf.Component],
			"latest":    mf.Version,
			"source":    sources[mf.Component],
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
				f.source = sources[mf.Component]
				f.notes = mf.Notes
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
				Stop: func(string) error { return zsvc.Stop() },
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
				Stop: func(string) error { return a.zapret.Stop() },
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
	case "tray":
		// Трей — отдельный GUI-процесс: запущенный exe на Windows не заменить.
		// Жил — гасим перед заменой и поднимаем после (best-effort).
		if trayProcessRunning() {
			return components.Hooks{
				Stop: func(string) error {
					executil.RunWithTimeout(10*time.Second, "taskkill", "/IM", "ZPUI-Tray.exe", "/F")
					return nil
				},
				Start: func(string) error {
					exe := filepath.Join(a.exeDir, "components", "tray", "ZPUI-Tray.exe")
					if _, err := os.Stat(exe); err != nil {
						return nil
					}
					return executil.HiddenCmd(exe).Start()
				},
			}
		}
	}
	return components.Hooks{}
}

// UpdateComponent — ручное обновление одного компонента из UI (R12).
// Правило §7 действует и здесь: предложение, скрытое правилом, вручную
// не ставится — пользователь получает честную причину. Для запрета на
// 32-бит — гард семейства winws2 (2.0+): человекочитаемый отказ.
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

	mf, source := a.findComponentManifest(id)
	if mf == nil {
		return errResp("для компонента нет доступных обновлений")
	}
	if id == "zapret" && zapret.ProcessIs32Bit() && zapret.VersionIsZapret2(mf.Version) {
		a.setComponentFlag(id, func(f *componentUpdFlag) {
			f.checked = true
			f.latest = mf.Version
			f.available = false
			f.errText = ""
			f.source = source
			f.blocked = zapret.BlockedReason32
		})
		return errResp(zapret.BlockedReason32)
	}
	installed := a.installedComponentVersions()
	frozen := updater.ReadFrozenVersions(a.exeDir)
	if !updater.ComponentOfferAllowed(installed[id], frozen[id], mf.Version, a.HasZPUIUpdateAvailable()) {
		reason := updater.ComponentOfferBlockedReason(installed[id], frozen[id], mf.Version, a.HasZPUIUpdateAvailable())
		a.setComponentFlag(id, func(f *componentUpdFlag) {
			f.checked = true
			f.latest = mf.Version
			f.available = false
			f.errText = ""
			f.source = source
			f.blocked = reason
		})
		return errResp(reason)
	}
	if err := a.installComponentManifest(*mf); err != nil {
		a.log.Warn("components", id+" update: "+err.Error())
		a.setComponentFlag(id, func(f *componentUpdFlag) {
			f.checked = true
			f.latest = mf.Version
			f.available = true
			f.errText = err.Error()
			f.source = source
		})
		return errResp(err.Error())
	}

	a.setComponentFlag(id, func(f *componentUpdFlag) {
		f.checked = true
		f.installed = mf.Version
		f.latest = mf.Version
		f.available = false
		f.errText = ""
		f.source = source
		f.blocked = ""
	})
	// Финал: update:install-done (а не сырой step="done" в update:install —
	// иначе модалка остаётся в installing и не закрывается, владелец 06.12).
	emitUpdateInstallDone(a, id, mf.Version, source)
	return okRespWithData(map[string]interface{}{"component": id, "version": mf.Version, "source": source})
}

// GetComponentUpdateStatus — состояние обновления одного компонента
// (контракт панели Обновлений §7 + гард 32-бит: version, latest,
// update_needed, source, blocked_version, blocked_reason, arch32).
// Ряд запрета живёт на флагах собственного канала (runUpdateCheck):
// его blocked_* — блокировка winws2-семейства на 32-бит.
func (a *App) GetComponentUpdateStatus(id string) map[string]interface{} {
	if _, ok := components.ByID(id); !ok {
		return errResp("неизвестный компонент")
	}
	installed := a.installedComponentVersions()
	f := a.componentFlag(id)
	blockedVer := ""
	blockedReason := f.blocked
	if id == "zapret" {
		updFlags.mu.Lock()
		if !f.checked && updFlags.zapretChecked {
			f.checked = true
			f.installed = updFlags.zapretCurrent
			f.latest = updFlags.zapretLatest
			f.available = updFlags.zapretAvailable
			f.source = updFlags.zapretSource
		}
		blockedVer = updFlags.zapretBlockedVer
		updFlags.mu.Unlock()
		if blockedReason == "" && blockedVer != "" {
			blockedReason = zapret.BlockedReason32
		}
	}
	return okRespWithData(map[string]interface{}{
		"component":       id,
		"installed":       installed[id],
		"version":         installed[id],
		"latest":          f.latest,
		"available":       f.available,
		"update_needed":   f.available,
		"checked":         f.checked,
		"busy":            f.busy,
		"error":           f.errText,
		"mode":            a.cfg.ComponentUpdateMode(id),
		"source":          f.source,
		"arch32":          zapret.ProcessIs32Bit(),
		"blocked_version": blockedVer,
		"blocked_reason":  blockedReason,
		"notes":           f.notes,
	})
}

// splitAutoInstallPolicy — тумблер «Авто-установка обновлений» выключен:
// force остаётся экстренным каналом (ставится всегда), остальное уходит
// в ручной показ без скачивания.
func splitAutoInstallPolicy(auto, manual []components.Manifest) ([]components.Manifest, []components.Manifest) {
	var stillAuto []components.Manifest
	for _, mf := range auto {
		if mf.Force {
			stillAuto = append(stillAuto, mf)
			continue
		}
		manual = append(manual, mf)
	}
	return stillAuto, manual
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
// emitUpdateInstallDone — успешное завершение установки компонента:
// событие update:install-done (фронт переводит модалку в фазу done).
func emitUpdateInstallDone(a *App, component, version, source string) {
	if a.getContext() == nil {
		return
	}
	runtime.EventsEmit(a.getContext(), "update:install-done", map[string]interface{}{
		"ok":        true,
		"component": component,
		"version":   version,
		"source":    source,
	})
}

func emitUpdateInstall(a *App, component, step string, pct int) {
	runtime.EventsEmit(a.getContext(), "update:install", map[string]interface{}{
		"component": component,
		"status":    "installing",
		"step":      step,
		"percent":   pct,
	})
}
