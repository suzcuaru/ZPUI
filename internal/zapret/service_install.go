package zapret

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)


// InstallServiceLogged устанавливает службу запрета, записывая процесс в
// logs/install.log (перезаписываемый, не накапливается), и проверяет, что
// служба создалась и отвечает. Один писатель службы (R8).
func (m *Manager) InstallServiceLogged(strategyFile string) (*InstallResult, error) {
	m.applyMu.Lock()
	defer m.applyMu.Unlock()
	return m.installServiceLogged(strategyFile)
}

// resolveInstallStrategy выбирает стратегию автоматической установки службы
// (R10): текущая из конфига → последняя установленная (реестр) → запрошенная →
// умолчание. Явно переданная стратегия по умолчанию пользовательскую не
// подменяет.
func (m *Manager) resolveInstallStrategy(requested string) string {
	user := m.cfg.GetCurrentStrategy()
	if user == "" {
		user = serviceStrategyFn(m)
		if user != "" && !strings.HasSuffix(user, ".bat") {
			user += ".bat"
		}
	}
	if requested == "" {
		if user != "" {
			return user
		}
		return m.DefaultStrategyName()
	}
	if user != "" && requested == m.DefaultStrategyName() {
		return user
	}
	return requested
}

func (m *Manager) installServiceLogged(strategyFile string) (*InstallResult, error) {
	m.applying.Store(true)
	defer m.applying.Store(false)

	logsDir := m.cfg.LogsDir()
	if err := os.MkdirAll(logsDir, 0755); err != nil {
		return nil, fmt.Errorf("create logs dir: %w", err)
	}
	logPath := filepath.Join(logsDir, "install.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0644)
	if err != nil {
		return nil, fmt.Errorf("open install log: %w", err)
	}
	defer f.Close()

	wlog := func(step, msg string) {
		ts := time.Now().Format("2006-01-02 15:04:05")
		fmt.Fprintf(f, "[%s] [%s] %s\n", ts, step, msg)
		m.log.Info("install", "["+step+"] "+msg)
	}

	strategyFile = m.resolveInstallStrategy(strategyFile)

	wlog("init", fmt.Sprintf("Установка службы запрета, стратегия: %s", strategyFile))

	wlog("lists", "Проверка пользовательских списков...")
	if err := m.EnsureUserLists(); err != nil {
		wlog("warn", "Не удалось создать списки: "+err.Error())
	}

	strategyPath := m.cfg.StrategyPath(strategyFile)
	m.ensureStrategyFileOnUse(strategyFile)
	if _, err := os.Stat(strategyPath); err != nil {
		// Заданная стратегия удалена/не существует — парсить её нельзя,
		// откатываемся на дефолт вместо ошибки установки службы.
		wlog("warn", "Файл стратегии не найден — берём стратегию по умолчанию вместо "+strategyFile)
		strategyFile = m.DefaultStrategyName()
		strategyPath = m.cfg.StrategyPath(strategyFile)
	}
	engine := engineBinIn(m.cfg.BinDir())
	winws := filepath.Join(strings.TrimSuffix(m.cfg.BinDir(), `\`), engine)
	if _, err := os.Stat(winws); err != nil {
		wlog("error", engine+" не найден: "+winws)
		return &InstallResult{Errors: []string{engine+" не найден — запрет не установлен"}}, nil
	}

	if !m.serviceReinstallNeeded(strategyFile) {
		wlog("service", "Служба уже работает с этой стратегией и теми же аргументами — переустановка не нужна")
		m.cfg.SetCurrentStrategy(strategyFile)
		return &InstallResult{
			Success:  true,
			Version:  m.GetVersion(),
			Strategy: strategyFile,
			Running:  true,
		}, nil
	}

	wlog("service", "Остановка и удаление прежней службы...")
	m.Stop()
	m.serviceRemove()

	wlog("service", "Создание и запуск службы...")
	if err := serviceCreateFn(m, strategyFile); err != nil {
		wlog("error", "Ошибка создания службы: "+err.Error())
		return &InstallResult{Errors: []string{err.Error()}}, nil
	}
	wlog("service", "Служба создана и запущена")

	wlog("verify", "Проверка состояния службы...")
	time.Sleep(1500 * time.Millisecond)
	running := m.isServiceRunning()
	svc := m.GetServiceStatus()
	wlog("verify", fmt.Sprintf("installed=%v running=%v pid=%d", svc.Installed, running, svc.PID))

	if !running {
		wlog("warn", "Служба не отвечает на запрос (RUNNING)")
	}

	m.cfg.SetCurrentStrategy(strategyFile)

	return &InstallResult{
		Success:  true,
		Version:  m.GetVersion(),
		Strategy: strategyFile,
		Running:  running,
	}, nil
}
