package zapret

import (
	"fmt"
	"os"
	"strings"
	"time"
	"zpui/internal/executil"
)

// testNoSystem — тестовый режим (ZPUI_TEST_NO_SYSTEM=1, ставится
// newTestManager): системные операции (SCM-создание/удаление/старт службы
// «zapret», taskkill движка) запрещены, чтобы go test на живой машине
// не трогал реальную службу и движок.
func testNoSystem() bool { return os.Getenv("ZPUI_TEST_NO_SYSTEM") == "1" }

func (m *Manager) serviceCreate(strategyFile string) error {
	if testNoSystem() {
		return fmt.Errorf("service create: тестовый режим — системные операции запрещены")
	}
	binPath := m.cfg.BinDir()
	listsPath := m.cfg.ListsDir()
	m.ensureStrategyFileOnUse(strategyFile)
	strategyPath := m.cfg.StrategyPath(strategyFile)

	m.EnsureIpsetModeFiles()
	tcpPorts, udpPorts := m.gameFilterPorts(strategyFile)
	args, err := parseStrategyArgs(strategyPath, binPath, listsPath, tcpPorts, udpPorts, m.cfg.GetIpsetMode())
	if err != nil {
		return fmt.Errorf("parse strategy: %w", err)
	}

	engine := engineBinInPath(binPath)
	fullCmd := fmt.Sprintf(`"%s" %s`, engine, args)
	m.log.Info("service", fmt.Sprintf("sc create binPath: %s", fullCmd))

	svc := engineSvcName(m.cfg)
	stopService(svc)
	deleteService(svc)
	removeStaleEngineService(m.cfg)
	removeWinDivertDrivers()
	// R21: SCM асинхронный — немедленный create/start на живой записи драйвера
	// давал 1053 (инцидент 07.12). Дожидаемся фактического исчезновения.
	waitWinDivertDriversGone(5 * time.Second)

	if err := runSc("create", svc,
		"binPath=", fullCmd,
		"DisplayName=", "zapret",
		"start=", "auto"); err != nil {
		return fmt.Errorf("sc create: %w", err)
	}

	runSc("description", svc, "Zapret DPI bypass software")

	// SCM-recovery: смерть процесса winws — рестарт службы через минуту
	// (три попытки, окно сброса сутки). Мониторинг движка на уровне SCM —
	// работает и без запущенного приложения/службы ZPUI.
	runSc("failure", svc,
		"reset=", "86400",
		"actions=", "restart/60000/restart/60000/restart/60000")

	name := strings.TrimSuffix(strategyFile, ".bat")
	runRegAdd(`HKLM\`+engineSvcRegKey(m.cfg),
		"/v", "zapret-discord-youtube",
		"/t", "REG_SZ",
		"/d", name,
		"/f")

	m.log.Info("service", fmt.Sprintf("Strategy saved to registry: %s", name))

	// R21: до двух повторов старта с паузой 2с (служба должна быть в
	// STOPPED), каждая попытка — в журнале.
	var startErr error
	for attempt := 1; ; attempt++ {
		startErr = runSc("start", svc)
		if startErr == nil || attempt > 2 {
			break
		}
		m.log.Warn("service", fmt.Sprintf("sc start failed (попытка %d/3): %v", attempt, startErr))
		time.Sleep(2 * time.Second)
		if !serviceInState(svc, "STOPPED") {
			m.log.Warn("service", "служба не в STOPPED — повтор старта отменён")
			break
		}
		m.log.Info("service", fmt.Sprintf("повтор старта службы (попытка %d/3)", attempt+1))
	}
	if startErr != nil {
		// Фактическая ошибка старта — в журнал: состояние службы помогает
		// разобрать, почему sc start не взлетел.
		out := runCmd("sc", "query", svc)
		m.log.Error("service", fmt.Sprintf("sc start failed: %v; state: %s", startErr, strings.ReplaceAll(out, "\n", " | ")))
		m.cfg.SetCurrentStrategy(strategyFile)
		return fmt.Errorf("sc start: %w", startErr)
	}

	m.log.Info("service", "Service started successfully")
	return nil
}

// waitWinDivertDriversGone — после удаления записей драйверов ждём их
// фактического исчезновения из SCM (не дольше maxWait), иначе create/start
// нового движка попадает на живую запись.
func waitWinDivertDriversGone(maxWait time.Duration) {
	if testNoSystem() {
		return
	}
	deadline := time.Now().Add(maxWait)
	for {
		gone := true
		for _, drv := range []string{"WinDivert", "WinDivert14"} {
			if _, err := executil.RunWithTimeout(3*time.Second, "sc", "query", drv); err == nil {
				gone = false
				break
			}
		}
		if gone || time.Now().After(deadline) {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// serviceInState — служба пребывает в указанном состоянии (строка из
// «sc query», напр. STOPPED); тестовый режим — true (гвард не доходит сюда).
func serviceInState(name, state string) bool {
	if testNoSystem() {
		return true
	}
	out, err := executil.RunWithTimeout(5*time.Second, "sc", "query", name)
	return err == nil && strings.Contains(out, state)
}

func (m *Manager) serviceRemove() {
	svc := engineSvcName(m.cfg)
	stopService(svc)
	deleteService(svc)
	removeStaleEngineService(m.cfg)

	for _, exe := range engineTasks() {
		out := runCmd("tasklist", "/FI", "IMAGENAME eq "+exe)
		if strings.Contains(out, exe) {
			m.log.Info("service", exe+" still running, killing")
			runCmd("taskkill", "/IM", exe, "/F")
		}
	}

	removeWinDivertDrivers()
}

func (m *Manager) serviceChangeStrategy(strategyFile string) error {
	m.applyMu.Lock()
	defer m.applyMu.Unlock()
	m.log.Info("service", fmt.Sprintf("Changing strategy to: %s", strategyFile))

	svc := engineSvcName(m.cfg)
	if serviceExists(svc) {
		m.log.Info("service", "Existing service found, removing first")
		stopService(svc)
		deleteService(svc)
		removeWinDivertDrivers()
	}

	return m.serviceCreate(strategyFile)
}

func runSc(args ...string) error {
	if testNoSystem() {
		return fmt.Errorf("sc: тестовый режим — системные операции запрещены")
	}
	timeout := 15 * time.Second
	out, err := executil.RunWithTimeout(timeout, "sc", args...)
	if err != nil {
		return fmt.Errorf("sc %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(out))
	}
	return nil
}

func runCmd(name string, args ...string) string {
	// runCmd зовут и читающие (tasklist), и убивающие (taskkill) пути —
	// в тестовом режиме молчим: реальный движок машины не трогаем.
	if testNoSystem() {
		return ""
	}
	out, _ := executil.RunWithTimeout(10*time.Second, name, args...)
	return out
}

func runRegAdd(keyPath string, args ...string) {
	if testNoSystem() {
		return
	}
	allArgs := append([]string{"add", keyPath}, args...)
	executil.RunWithTimeout(10*time.Second, "reg", allArgs...)
}

func stopService(name string) {
	if testNoSystem() {
		return
	}
	executil.RunWithTimeout(10*time.Second, "net", "stop", name)
}

func deleteService(name string) {
	if testNoSystem() {
		return
	}
	executil.RunWithTimeout(10*time.Second, "sc", "delete", name)
}

func serviceExists(name string) bool {
	// В тестовом режиме службы «не существует»: все ветки service-пути
	// (SetStrategy/applyStrategy/Start) уходят в дочерний процесс на
	// временных файлах и физически не доходят до реальной службы машины.
	if testNoSystem() {
		return false
	}
	_, err := executil.RunWithTimeout(5*time.Second, "sc", "query", name)
	return err == nil
}

// StopWinDivertDrivers останавливает драйверы WinDivert (без удаления) —
// перед обновлением или полным выходом: загруженный в ядро драйвер держит
// файлы установочного каталога.
func StopWinDivertDrivers() {
	stopService("WinDivert")
	stopService("WinDivert14")
}

// removeWinDivertDrivers останавливает и удаляет драйверы WinDivert.
func removeWinDivertDrivers() {
	StopWinDivertDrivers()
	deleteService("WinDivert")
	deleteService("WinDivert14")
}

// StopEngineServicesForMaintenance — остановка служб движка перед обновлением
// или удалением приложения (pkginst.KillApps): taskkill живого winws при
// живой записи службы SCM воспринимает как краш — авторестарт через 60 с
// поднимал движок поверх распаковки нового пакета. Best-effort.
func StopEngineServicesForMaintenance() {
	stopService(nextEngineSvc)
	stopService(legacyEngineSvc)
}
