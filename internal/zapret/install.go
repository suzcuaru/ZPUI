package zapret

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"zpui/internal/executil"
	"zpui/internal/updater"
)


// waitForProcessDeath ждёт, пока указанный процесс исчезнет из tasklist.
func waitForProcessDeath(name string, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		cmd := executil.HiddenCmd("tasklist", "/FI", "IMAGENAME eq "+name, "/NH")
		output, _ := cmd.Output()
		if !strings.Contains(string(output), name) {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// thoroughCleanup полностью останавливает zapret и освобождает файлы:
// 1) остановка + удаление службы
// 2) убийство winws.exe
// 3) остановка + удаление драйверов WinDivert (выгрузка из ядра)
// 4) ожидание завершения процесса
// 5) повторная проверка
func (m *Manager) thoroughCleanup() {
	if testNoSystem() {
		return
	}
	m.log.Info("updater", "thoroughCleanup: начало полной остановки")

	stopService(engineSvcName(m.cfg))
	deleteService(engineSvcName(m.cfg))
	removeStaleEngineService(m.cfg)

	killEngine()

	executil.HiddenCmd("sc", "stop", "WinDivert").Run()
	executil.HiddenCmd("sc", "stop", "WinDivert14").Run()
	executil.HiddenCmd("sc", "delete", "WinDivert").Run()
	executil.HiddenCmd("sc", "delete", "WinDivert14").Run()

	for _, exe := range engineTasks() {
		waitForProcessDeath(exe, 10*time.Second)
	}

	killEngine()
	time.Sleep(3 * time.Second)

	m.log.Info("updater", "thoroughCleanup: остановка завершена")
}

// DownloadUpdate скачивает архив обновления zapret во временный файл с прогрессом.
// Возвращает путь к скачанному zip. Источник определяется CheckForUpdates
// (сервер управления → GitHub + зеркала).
func (m *Manager) DownloadUpdate(progressFn ProgressFn) (string, error) {
	info, err := m.CheckForUpdates()
	if err != nil {
		return "", err
	}
	if !info.UpdateNeeded {
		return "", fmt.Errorf("обновление не требуется")
	}
	return m.DownloadUpdateInfo(info, progressFn)
}

// DownloadUpdateInfo скачивает архив по уже готовому UpdateInfo (без повторной
// проверки). Позволяет вызывающему сначала узнать версию/источник через
// CheckForUpdates, показать их пользователю, и только потом качать.
func (m *Manager) DownloadUpdateInfo(info *UpdateInfo, progressFn ProgressFn) (string, error) {
	if info == nil || info.DownloadURL == "" {
		return "", fmt.Errorf("нет доступного URL для скачивания")
	}
	// Гейт 32-бит: скачивание дистрибутива winws2-семейства не начинается.
	if ProcessIs32Bit() && distIsZapret2(info.LatestVersion, info.DownloadURL) {
		return "", ErrZapret2Arch32
	}
	tempZip := filepath.Join(os.TempDir(), "zapret-update.zip")
	// URL уже упорядочены CheckForUpdates: свежий источник первым.
	urls := []string{info.DownloadURL}
	urls = append(urls, info.FallbackURLs...)

	var lastErr error
	for _, u := range urls {
		if u == "" {
			continue
		}
		m.log.Info("updater", "Скачивание zapret: "+u)
		if err := downloadFileWithProgress(u, tempZip, progressFn); err != nil {
			m.log.Warn("updater", "Download failed ("+u+"): "+err.Error())
			lastErr = err
			continue
		}
		if err := verifyZip(tempZip); err != nil {
			m.log.Warn("updater", "Zip invalid ("+u+"): "+err.Error())
			lastErr = err
			os.Remove(tempZip)
			continue
		}
		sha, shaErr := updater.ComputeSHA256(tempZip)
		if shaErr != nil {
			m.log.Warn("updater", "SHA-256 compute failed: "+shaErr.Error())
			lastErr = fmt.Errorf("не удалось вычислить контрольную сумму скачанного архива")
			os.Remove(tempZip)
			continue
		}
		if info.SHA256 != "" {
			if !strings.EqualFold(sha, info.SHA256) {
				m.log.Warn("updater", fmt.Sprintf("SHA-256 mismatch: computed %s, expected %s", sha, info.SHA256))
				lastErr = fmt.Errorf("не совпала контрольная сумма скачанного архива")
				os.Remove(tempZip)
				continue
			}
		} else {
			// GitHub не публикует контрольные суммы релизов — фиксируем вычисленную.
			m.log.Info("updater", "SHA-256 архива (источник без checksum): "+sha)
		}
		m.log.Info("updater", "Zapret archive downloaded successfully")
		m.persistArchive(tempZip)
		return tempZip, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("нет доступных URL для скачивания")
	}
	return "", lastErr
}

// InstallFromZip применяет обновление zapret из скачанного архива.
// Шаги: 1) бекап списков + захват стратегии службы, 2) остановка и удаление
// службы, 3) распаковка обновления, 4) восстановление списков, 5) установка
// службы с той же стратегией, что была до обновления. progress сообщает шаги.
func (m *Manager) InstallFromZip(zipPath string, progress func(step string, pct int)) error {
	m.SetUpdating(true)
	defer m.SetUpdating(false)

	emit := func(step string, pct int) {
		if progress != nil {
			progress(step, pct)
		}
	}

	emit("Резервное копирование списков пользователя...", 10)
	snap := m.CaptureState()

	emit("Остановка и удаление службы...", 25)
	m.thoroughCleanup()

	emit("Установка обновления...", 45)
	if err := m.extractUpdate(zipPath); err != nil {
		emit("Восстановление предыдущего состояния...", 70)
		m.RestoreState(snap)
		return err
	}
	if err := m.verifyCoreFiles(); err != nil {
		emit("Восстановление предыдущего состояния...", 70)
		m.RestoreState(snap)
		return err
	}
	if err := m.EnsureUserLists(); err != nil {
		m.log.Warn("updater", "EnsureUserLists after extract: "+err.Error())
	}
	m.ensureStrategyLists()
	ver := detectZapretVersion(m.cfg)
	m.setVersion(ver)
	syncVersionFile(m.cfg, ver)

	emit("Восстановление списков и установка службы...", 75)
	if err := m.RestoreState(snap); err != nil {
		m.log.Warn("updater", "RestoreState error: "+err.Error())
	}

	if err := m.WriteLiveBackup(); err != nil {
		m.log.Warn("updater", "zapret backup: "+err.Error())
	}
	emit("Завершено", 100)
	m.log.Info("updater", fmt.Sprintf("Zapret updated via zip, version: %s", ver))
	return nil
}

// applyDownloadedZip останавливает zapret, распаковывает скачанный архив,
// проверяет состав и восстанавливает состояние. Ошибка объясняет, почему
// архив не принят.
func (m *Manager) applyDownloadedZip(zipPath string, snap *BackupSnapshot) error {
	defer os.Remove(zipPath)

	m.log.Info("updater", "Stopping zapret before extraction...")
	m.thoroughCleanup()

	if err := m.extractUpdate(zipPath); err != nil {
		m.log.Warn("updater", "Extract failed: "+err.Error())
		return fmt.Errorf("распаковка не удалась: %v", err)
	}
	if err := m.verifyCoreFiles(); err != nil {
		m.log.Warn("updater", "Core verify after extract failed: "+err.Error())
		return fmt.Errorf("%v", err)
	}
	// Списки — собственность приложения: создаются до полной проверки.
	if err := m.EnsureUserLists(); err != nil {
		m.log.Warn("updater", "EnsureUserLists after extract: "+err.Error())
	}
	m.ensureStrategyLists()
	if err := m.verifyEssential(); err != nil {
		m.log.Warn("updater", "Verify after extract failed: "+err.Error())
		return fmt.Errorf("%v", err)
	}
	killEngine()
	ver := detectZapretVersion(m.cfg)
	m.setVersion(ver)
	syncVersionFile(m.cfg, ver)
	m.RestoreState(snap)
	if err := m.WriteLiveBackup(); err != nil {
		m.log.Warn("updater", "zapret backup: "+err.Error())
	}
	m.log.Info("updater", fmt.Sprintf("Zapret installed via zip, version: %s", ver))
	return nil
}

// DownloadAndInstall скачивает и ставит zapret. Источник один — сервер
// управления (манифест + SHA-256); GitHub-фолбэки снесены (волна 3A).
func (m *Manager) DownloadAndInstall(progressFn ProgressFn) error {
	m.SetUpdating(true)
	defer m.SetUpdating(false)

	m.log.Info("updater", "Backing up state...")
	snap := m.CaptureState()

	srv, err := m.serverUpdateInfo()
	if err != nil {
		return fmt.Errorf("сервер управления недоступен, установка запрета невозможна: %v", err)
	}
	m.log.Info("updater", "Server source: "+srv.LatestVersion)
	path, derr := m.DownloadUpdateInfo(srv, progressFn)
	if derr != nil {
		return derr
	}
	if err := m.applyDownloadedZip(path, snap); err != nil {
		return fmt.Errorf("архив с сервера не подошёл: %v", err)
	}
	return nil
}

func (m *Manager) InstallZapret(sourceDir string, progress chan<- UpdateProgress) error {
	defer close(progress)
	m.SetUpdating(true)
	defer m.SetUpdating(false)

	sendProgress(progress, "Checking source", 5)
	engineExe := engineBinIn(filepath.Join(sourceDir, "bin"))
	if _, err := os.Stat(filepath.Join(sourceDir, "bin", engineExe)); os.IsNotExist(err) {
		return fmt.Errorf("zapret not found at: %s (нет bin/winws.exe или bin/winws2.exe)", sourceDir)
	}
	// Гейт 32-бит: источник с движком winws2-семейства не ставится.
	if ProcessIs32Bit() && engineExe == nextEngineExe {
		return fmt.Errorf("%w: в источнике bin/winws2.exe (zapret 2.0+)", ErrZapret2Arch32)
	}

	sendProgress(progress, "Backing up state", 10)
	snap := m.CaptureState()

	svc := m.GetServiceStatus()
	wasRunning := svc.Running

	if wasRunning {
		sendProgress(progress, "Stopping current service", 15)
		m.RemoveService()
	}

	sendProgress(progress, "Removing old zapret service", 20)
	m.thoroughCleanup()

	sendProgress(progress, "Copying zapret files", 30)
	zapretDir := m.cfg.GetZapretPath()

	copyDir := executil.HiddenCmd("xcopy", sourceDir, zapretDir, "/E", "/Y", "/I")
	if output, err := copyDir.CombinedOutput(); err != nil {
		m.RestoreState(snap)
		return fmt.Errorf("copy files: %v: %s", err, string(output))
	}

	// Копия не удаляет файлы, которых нет в источнике: при откате на zapret1
	// старый winws2.exe перекрыл бы новый движок.
	if engineExe == legacyEngineExe {
		_ = os.Remove(filepath.Join(zapretDir, "bin", nextEngineExe))
	}

	if err := m.verifyEssential(); err != nil {
		m.RestoreState(snap)
		return fmt.Errorf("источник неполон: %w", err)
	}

	ver := detectZapretVersion(m.cfg)
	m.setVersion(ver)
	syncVersionFile(m.cfg, ver)
	m.log.Info("updater", fmt.Sprintf("Zapret installed, version: %s", ver))

	sendProgress(progress, "Restoring state", 80)
	m.RestoreState(snap)

	sendProgress(progress, "Installation complete", 100)
	return nil
}
