package zapret

// Гейт 32-бит (решение владельца 05.12.2026): Flowseal 2.0.0+ переехал на ядро
// zapret2 (winws2.exe) и в архиве нет WinDivert32.sys — на 32-битных Windows
// движок не запустится. 32-битная сборка ZPUI (windows/386) остаётся на
// zapret1 1.10.x-семействе: предложения 2.0+ в канале обновлений фильтруются,
// установленный 2.0+ откатывается на последнюю совместимую 1.x.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"zpui/internal/components"
	"zpui/internal/updater"
)

// Zapret2MinVersion — первая версия семейства zapret2 (winws2.exe).
const Zapret2MinVersion = "2.0.0"

// BlockedReason32 — объяснение пользователю, почему последняя версия не предлагается.
const BlockedReason32 = "32-битная версия не поддерживает движок 2.0 — максимум 1.10.x"

// ErrZapret2Arch32 — дистрибутив winws2-семейства попал в 32-битную установку.
var ErrZapret2Arch32 = errors.New("архив не поддерживает 32-бит: движок winws2.exe (zapret 2.0+) собран без WinDivert32.sys")

// processIs32BitFn — точка подмены в тестах (тесты гоняются на amd64).
var processIs32BitFn = func() bool { return runtime.GOARCH == "386" }

// ProcessIs32Bit — битность ПРОЦЕССА, не IsWow64: 32-битный процесс на
// 64-битной системе (Wow64) тоже не работает с 64-битным движком/драйвером.
func ProcessIs32Bit() bool { return processIs32BitFn() }

// VersionIsZapret2 — версия принадлежит семейству zapret2 (>= 2.0.0).
func VersionIsZapret2(version string) bool {
	return updater.CompareVersions(version, Zapret2MinVersion) >= 0
}

// distIsZapret2 — дистрибутив winws2-семейства: по номеру версии или маркерам
// (winws2/zapret2 в URL/notes), которые несёт канал обновлений.
func distIsZapret2(version string, markers ...string) bool {
	if VersionIsZapret2(version) {
		return true
	}
	for _, m := range markers {
		ml := strings.ToLower(m)
		if strings.Contains(ml, "winws2") || strings.Contains(ml, "zapret2") {
			return true
		}
	}
	return false
}

// pickCompatVersion — последняя совместимая с 32-бит версия из списка сервера
// (свежие сверху или вперемешку — выбирает по сравнению версий).
func pickCompatVersion(versions []serverZapretVersion) string {
	best := ""
	for _, v := range versions {
		if distIsZapret2(v.Version, v.Notes) {
			continue
		}
		if best == "" || updater.CompareVersions(v.Version, best) > 0 {
			best = v.Version
		}
	}
	return best
}

// pickCompatTag — первый совместимый тег из фида релизов Flowseal (свежие сверху).
func pickCompatTag(tags []string) string {
	for _, t := range tags {
		v := strings.TrimPrefix(t, "v")
		if !distIsZapret2(v) {
			return v
		}
	}
	return ""
}

// RollbackToCompat32 — автооткат 32-битной системы с движка zapret2 (2.0+) на
// совместимую 1.x: скачивание info, установка с бекапом состояния (как при
// штатном обновлении), маппинг стратегии под zapret1. Только 32-бит.
func (m *Manager) RollbackToCompat32(info *UpdateInfo, progress func(step string, pct int)) error {
	return m.rollbackToCompat32(info, progress, func(i *UpdateInfo, fn ProgressFn) (string, error) {
		return m.DownloadUpdateInfo(i, fn)
	})
}

func (m *Manager) rollbackToCompat32(info *UpdateInfo, progress func(step string, pct int), download func(*UpdateInfo, ProgressFn) (string, error)) error {
	if !ProcessIs32Bit() {
		return fmt.Errorf("откат на zapret1 выполняется только на 32-битной сборке")
	}
	if info == nil || info.DownloadURL == "" {
		return fmt.Errorf("нет совместимой версии для скачивания")
	}

	m.SetUpdating(true)
	defer m.SetUpdating(false)

	emit := func(step string, pct int) {
		if progress != nil {
			progress(step, pct)
		}
	}

	emit("Резервное копирование состояния...", 5)
	snap := m.CaptureState()

	emit("Скачивание совместимой версии "+info.LatestVersion+"...", 15)
	dest, err := download(info, func(downloaded, total int64) {
		if total <= 0 {
			return
		}
		emit(fmt.Sprintf("Скачивание совместимой версии %s...", info.LatestVersion), 15+int(downloaded*50/total))
	})
	if err != nil {
		m.RestoreState(snap)
		return fmt.Errorf("скачивание не удалось: %v", err)
	}

	m.log.Info("updater", "32-бит: откат движка на "+info.LatestVersion)
	emit("Установка совместимой версии...", 70)
	if err := m.applyCompatZip(dest, snap); err != nil {
		return fmt.Errorf("установка не удалась: %v", err)
	}
	emit("Откат завершён", 100)
	return nil
}

// applyCompatZip — шаги applyDownloadedZip, но с маппингом стратегии ПОСЛЕ
// распаковки (DefaultStrategyName выбирает пресет уже под zapret1: winws2.exe
// к этому моменту удалён) и до RestoreState, чтобы служба встала на совместимую
// стратегию.
func (m *Manager) applyCompatZip(zipPath string, snap *BackupSnapshot) error {
	defer os.Remove(zipPath)

	m.log.Info("updater", "Stopping zapret before extraction...")
	m.thoroughCleanup()

	if err := m.extractUpdate(zipPath); err != nil {
		m.log.Warn("updater", "Extract failed: "+err.Error())
		m.RestoreState(snap)
		return fmt.Errorf("распаковка не удалась: %v", err)
	}
	if err := m.verifyCoreFiles(); err != nil {
		m.log.Warn("updater", "Core verify after extract failed: "+err.Error())
		m.RestoreState(snap)
		return err
	}
	if err := m.EnsureUserLists(); err != nil {
		m.log.Warn("updater", "EnsureUserLists after extract: "+err.Error())
	}
	m.ensureStrategyLists()
	mapStrategyForLegacy(m, snap)
	if err := m.verifyEssential(); err != nil {
		m.log.Warn("updater", "Verify after extract failed: "+err.Error())
		m.RestoreState(snap)
		return err
	}
	killEngine()
	// Кэш версии (version.txt) от прежнего поколения недействителен: после
	// смены дистрибутива источник истины — LOCAL_VERSION в service.bat.
	os.Remove(filepath.Join(m.cfg.GetZapretPath(), components.VersionFile))
	ver := detectZapretVersion(m.cfg)
	m.setVersion(ver)
	syncVersionFile(m.cfg, ver)
	m.RestoreState(snap)
	if err := m.WriteLiveBackup(); err != nil {
		m.log.Warn("updater", "zapret backup: "+err.Error())
	}
	m.log.Info("updater", fmt.Sprintf("Zapret rolled back to %s (32-бит)", ver))
	return nil
}

// mapStrategyForLegacy — стратегия от zapret2 (nfqws2-синтаксис) несовместима
// с zapret1: если текущая/служебная стратегия не проходит под 1.x, ставим
// совместимую из новой поставки; сохранённая zapret1-стратегия остаётся.
func mapStrategyForLegacy(m *Manager, snap *BackupSnapshot) {
	strat := snap.ServiceStrategy
	if strat == "" {
		strat = snap.Strategy
	}
	if strat == "" {
		return
	}
	if data, err := os.ReadFile(m.cfg.StrategyPath(strat)); err == nil && strategyFitsEngine(string(data), false) {
		return
	}
	def := m.DefaultStrategyName()
	m.log.Info("updater", "Стратегия "+strat+" от движка 2.x несовместима с zapret1 — ставим "+def)
	snap.Strategy, snap.ServiceStrategy = def, def
	m.cfg.SetCurrentStrategy(def)
}

// ensureWinDivert32 — arch-aware раскладка драйвера на 32-бит: если архив несёт
// WinDivert32.sys в binaries/windows-x86 (раскладка zapret-дистрибутивов),
// копируем его в bin/, где его ждут движок и проверка обязательных файлов.
func (m *Manager) ensureWinDivert32(zapretDir string) {
	if hasBinFile(zapretDir, "WinDivert32.sys") {
		return
	}
	for _, src := range []string{
		filepath.Join(zapretDir, "binaries", "windows-x86", "WinDivert32.sys"),
		filepath.Join(zapretDir, "binaries", "x86", "WinDivert32.sys"),
	} {
		data, err := os.ReadFile(src)
		if err != nil {
			continue
		}
		if err := os.MkdirAll(filepath.Join(zapretDir, "bin"), 0755); err != nil {
			return
		}
		if err := os.WriteFile(filepath.Join(zapretDir, "bin", "WinDivert32.sys"), data, 0644); err != nil {
			m.log.Warn("updater", "WinDivert32.sys copy: "+err.Error())
			return
		}
		m.log.Info("updater", "WinDivert32.sys разложен в bin (32-бит)")
		return
	}
}
