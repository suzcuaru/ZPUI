package zapret

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"zpui/internal/executil"

	"zpui/internal/components"
	"zpui/internal/config"
	"zpui/internal/logger"

	"golang.org/x/sys/windows/svc"
)

type Status string

const (
	StatusRunning Status = "running"
	StatusStopped Status = "stopped"
	StatusUnknown Status = "unknown"
)

type Manager struct {
	cfg     *config.Config
	log     *logger.Logger
	mu      sync.RWMutex
	applyMu sync.Mutex
	cmd     *exec.Cmd
	stdout  io.ReadCloser
	stderr  io.ReadCloser
	status  Status
	stopCh  chan struct{}
	version string
	outMu   sync.Mutex
	outBuf  []string
	// versionCheckedAt — время последней проверки версии с диска: zapret может
	// обновиться внешним процессом (Центр обновлений), версия в UI должна
	// подхватиться без перезапуска приложения.
	versionCheckedAt time.Time
	gameFilterTCP    string
	gameFilterUDP    string
	// gfOverride* — порты игрового фильтра, подобранные игровым подбором
	// для конкретной стратегии (перекрывают настройки из config.json).
	gfOverrideStrategy string
	gfOverrideTCP      string
	gfOverrideUDP      string
	// speedBaseVal/speedBaseAt — кэш базы канала (медиана Интернетметра
	// за 24 ч) для относительной нормировки скорости в балле стратегий.
	speedBaseVal float64
	speedBaseAt  time.Time
	// baseMeasuredSpeed/baseMeasuredPing/baseMeasuredAt — измеренная база
	// прямого канала (замер без стратегий в начале ручного подбора), TTL 30
	// минут: переиспользуется одиночной проверкой без остановки движка.
	baseMeasuredSpeed float64
	baseMeasuredPing  float64
	baseMeasuredAt    time.Time

	// OnCrash is called when the winws.exe process exits unexpectedly
	// (i.e. not via Stop()). Used to show desktop notifications.
	// stopRequested=true means Stop() was called, so no notification.
	stopRequested bool
	OnCrash       func()

	// serverURLFn — адрес сервера управления (зеркало релизов запрета):
	// когда GitHub с машины недоступен, версия и архив берутся с сервера.
	serverURLFn func() string

	// updating — идёт плановая операция над движком (установка обновления,
	// перестановка): остановка процесса/службы в это время штатная, OnCrash
	// и восстановление на неё реагировать не должны.
	updating atomic.Bool

	// applying — переустановка стратегии/службы идёт прямо сейчас
	// (SetStrategy/InstallService): applied-проверка в этот интервал
	// сравнивала бы старый ImagePath с новым файлом и давала ложный
	// service_mismatch. Краткоживущий статус «применяется».
	applying atomic.Bool

	// youtubeFix — хук приложения: вызывается автоподбором, если после
	// применения лучшей стратегии обнаружена DNS-блокировка YouTube
	// (включает Xbox DNS). Стык высших слоёв, чтобы zapret не знал о DNS.
	youtubeFix func()

	// smartDnsRecommended — хук приложения: рекомендованный тюнером SMART
	// набор DNS-провайдеров из профиля оператора (smarttune) для блока dns
	// снапшота конструктора. Чтение профиля — smarttune, отсюда — только
	// колбэк (обратный импорт сломал бы пакет).
	smartDnsRecommended func() []string

	// smartPassportMeta — хук приложения: имя оператора, ASN и версия ZPUI
	// для паспорта стратегии (REM ZPUI-SMART-OPERATOR/ASN/APP). БД и версия
	// приложения — в app-слое, отсюда — только колбэк.
	smartPassportMeta func() (operator, asn, appVersion string)

	// smartWriteReason — one-shot причина следующей перегенерации SMART-файла
	// (ensureSmartFile): тюнер ставит «tuner» перед замером/финалом, иначе
	// перегенерация устаревшего файла пишется как «auto».
	smartWriteReason string

	// smartMismatchGate — дедуп слепка расхождения ImagePath/файла
	// (smart-mismatch.log): писать при изменении, не на каждый опрос.
	smartMismatchGate mismatchGate

	// onStrategyApplied — хук приложения: стратегия применена вне автотеста
	// (ручная смена, установка, восстановление). Приложение запускает по нему
	// внеплановую проверку доступности, чтобы дашборд отражал новую стратегию.
	// Подборы подавлены флагом IsAutoTestRunning внутри самих применений.
	onStrategyApplied func(strategy string)

	// prober — реализация функциональных проб (боевая по умолчанию,
	// подменяется тестами): см. SetProber/Prober в probes.go.
	prober Prober
}

// SetUpdating выставляет/снимает флаг плановой операции над движком.
func (m *Manager) SetUpdating(v bool) { m.updating.Store(v) }

// IsApplying — переустановка стратегии/службы в процессе (applied-проверка
// в этот интервал отдаёт applying вместо ложного service_mismatch).
func (m *Manager) IsApplying() bool { return m.applying.Load() }

// IsUpdating — true, пока идёт установка обновления/перестановка zapret.
func (m *Manager) IsUpdating() bool { return m.updating.Load() }

// SetYouTubeFixHook регистрирует приложение-колбэк включения Xbox DNS.
func (m *Manager) SetYouTubeFixHook(fn func()) {
	m.mu.Lock()
	m.youtubeFix = fn
	m.mu.Unlock()
}

// SetSmartDnsRecommendedFn регистрирует источник DNS-рекомендации тюнера
// (профиль оператора, smarttune).
func (m *Manager) SetSmartDnsRecommendedFn(fn func() []string) {
	m.mu.Lock()
	m.smartDnsRecommended = fn
	m.mu.Unlock()
}

// SetSmartPassportMetaFn регистрирует источник метаданных паспорта стратегии
// (имя оператора, ASN, версия ZPUI — из БД и app-слоя).
func (m *Manager) SetSmartPassportMetaFn(fn func() (operator, asn, appVersion string)) {
	m.mu.Lock()
	m.smartPassportMeta = fn
	m.mu.Unlock()
}

// SetSmartWriteReason — one-shot причина следующей перегенерации файла
// SMART (см. smartWriteReason).
func (m *Manager) SetSmartWriteReason(reason string) {
	m.mu.Lock()
	m.smartWriteReason = reason
	m.mu.Unlock()
}

// consumeSmartWriteReason — забрать отложенную причину («tuner») либо «auto».
func (m *Manager) consumeSmartWriteReason() string {
	m.mu.Lock()
	r := m.smartWriteReason
	m.smartWriteReason = ""
	m.mu.Unlock()
	if r == "" {
		return "auto"
	}
	return r
}

// SetServerURLFn регистрирует источник адреса сервера управления.
func (m *Manager) SetServerURLFn(fn func() string) {
	m.mu.Lock()
	m.serverURLFn = fn
	m.mu.Unlock()
}

// SetOnStrategyApplied регистрирует хук «стратегия применена вне автотеста».
func (m *Manager) SetOnStrategyApplied(fn func(strategy string)) {
	m.mu.Lock()
	m.onStrategyApplied = fn
	m.mu.Unlock()
}

// notifyStrategyApplied — вызов хука после успешного применения стратегии
// (SetStrategy/applyStrategy). Во время автотеста/подбора не срабатывает:
// промежуточные применения стратегий — часть прогона, проверка запускается
// один раз по его завершении.
func (m *Manager) notifyStrategyApplied(strategy string) {
	if m.IsAutoTestRunning() {
		return
	}
	m.mu.RLock()
	fn := m.onStrategyApplied
	m.mu.RUnlock()
	if fn != nil {
		fn(strategy)
	}
}

// serverBaseURL — адрес сервера управления; пустая строка = зеркала нет
// (функция не зарегистрирована или сервер скрыт конфигурацией).
func (m *Manager) serverBaseURL() string {
	m.mu.RLock()
	fn := m.serverURLFn
	m.mu.RUnlock()
	if fn == nil {
		return ""
	}
	return strings.TrimSpace(fn())
}

func NewManager(cfg *config.Config, log *logger.Logger) *Manager {
	m := &Manager{
		cfg:     cfg,
		log:     log,
		status:  StatusStopped,
		version: engineDetectVersion(cfg),
		prober:  DefaultProber(),
	}
	syncVersionFile(cfg, m.version)

	_, m.gameFilterTCP, m.gameFilterUDP = m.LoadGameFilter()

	if m.isServiceRunning() {
		m.status = StatusRunning
		m.log.Info("zapret", "Zapret service is installed and running")
	}

	return m
}

func (m *Manager) GetStatus() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.isProcessRunning() {
		return StatusRunning
	}

	if m.isServiceRunning() {
		return StatusRunning
	}

	return StatusStopped
}

func (m *Manager) isProcessRunning() bool {
	return m.cmd != nil && m.cmd.Process != nil &&
		(m.cmd.ProcessState == nil || !m.cmd.ProcessState.Exited())
}

const versionCheckInterval = 15 * time.Second

// GetVersion возвращает версию zapret, периодически перепроверяя её на диске
// (обновление движка может применить внешний процесс — Центр обновлений).
func (m *Manager) GetVersion() string {
	m.mu.RLock()
	last := m.versionCheckedAt
	cur := m.version
	m.mu.RUnlock()
	if time.Since(last) < versionCheckInterval {
		return cur
	}
	ver := m.applyDetectedVersion()
	m.mu.Lock()
	m.versionCheckedAt = time.Now()
	m.mu.Unlock()
	return ver
}

func (m *Manager) RefreshVersion() {
	ver := m.applyDetectedVersion()
	m.mu.Lock()
	m.versionCheckedAt = time.Now()
	m.mu.Unlock()
	m.log.Info("zapret", "Version refreshed: "+ver)
}

// setVersion — единственная точка записи версии извне GetVersion/RefreshVersion:
// поле читается под локом, поэтому все записи тоже должны быть под ним.
func (m *Manager) setVersion(v string) {
	m.mu.Lock()
	m.version = v
	m.mu.Unlock()
}

func (m *Manager) Start() error {
	m.mu.Lock()
	m.stopRequested = false
	m.mu.Unlock()

	if m.isServiceRunning() {
		m.log.Info("zapret", "Service already running")
		return nil
	}

	if serviceExists(engineSvcName(m.cfg)) {
		killEngine()
		m.log.Info("zapret", "Starting service via sc start...")
		out, err := executil.RunWithTimeout(30*time.Second, "sc", "start", engineSvcName(m.cfg))
		if err != nil {
			m.log.Warn("zapret", "sc start failed: "+err.Error())
			// if "already running" → return nil
			if strings.Contains(out, "already") || strings.Contains(out, "RUNNING") || strings.Contains(out, "РАБОТАЕТ") {
				return nil
			}
			return fmt.Errorf("sc start %s: %w: %s", engineSvcName(m.cfg), err, strings.TrimSpace(out))
		}
		return nil
	}

	return m.StartWithStrategy(m.cfg.GetCurrentStrategy())
}

// StopRequested возвращает true, если последний останов инициирован вызовом Stop().
// Используется монитором здоровья, чтобы отличить ручной стоп от аварийного падения службы.
func (m *Manager) StopRequested() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.stopRequested
}

func (m *Manager) StartWithStrategy(strategyFile string) error {
	// Проверка файлов — ДО лока: внутри неё GetVersion берёт m.mu.RLock,
	// и под удерживаемым здесь write-локом это второй самодедлок.
	if err := m.verifyEssential(); err != nil {
		return fmt.Errorf("zapret files incomplete: %w", err)
	}

	m.mu.Lock()

	m.stopRequested = false

	killed := false
	if m.isProcessRunning() {
		m.stopLocked()
		killed = true
	}

	// After the Kill process and WinDivert driver are released asynchronously:
	// instant restart (strategy change, restore) dies on a busy driver and
	// spins the OnCrash loop. Wait for the old engine to die and give the
	// driver time; on a normal start (nothing was killed) — no pause.
	if killed {
		waitForProcessDeath(engineExeName(m.cfg), 5*time.Second)
		time.Sleep(1 * time.Second)
	}

	strategyPath := m.cfg.StrategyPath(strategyFile)
	m.ensureStrategyFileOnUse(strategyFile)
	if _, err := os.Stat(strategyPath); os.IsNotExist(err) {
		m.mu.Unlock()
		return fmt.Errorf("strategy file not found: %s", strategyPath)
	}

	m.log.Info("zapret", fmt.Sprintf("Starting zapret with strategy: %s", strategyFile))

	m.EnsureIpsetModeFiles()
	args, err := parseStrategyArgs(strategyPath, m.cfg.BinDir(), m.cfg.ListsDir(), m.gameFilterTCP, m.gameFilterUDP, m.cfg.GetIpsetMode())
	if err != nil {
		m.mu.Unlock()
		return fmt.Errorf("parse strategy args: %w", err)
	}

	binDir := strings.TrimSuffix(m.cfg.BinDir(), `\`)
	engine := engineBinIn(m.cfg.BinDir())
	enginePath := filepath.Join(binDir, engine)
	if _, err := os.Stat(enginePath); os.IsNotExist(err) {
		m.mu.Unlock()
		return fmt.Errorf("%s not found: %s", engine, enginePath)
	}

	m.log.Info("zapret", fmt.Sprintf("%s args: %s", engine, args))

	argTokens := splitArgs(args)
	// Кавычки снимаются ПОЛНОСТЬЮ, а не только по краям: дочерний процесс
	// получает токены через argv и «--lua-init=@"C:\Program Files\...» с
	// оборванной кавычкой падает у winws с «bad file». Служебный путь (ImagePath)
	// даёт winws те же значения без кавычек (их снимает CommandLineToArgvW) —
	// нормализуем дочерний путь к тому же виду.
	for i := range argTokens {
		argTokens[i] = strings.ReplaceAll(argTokens[i], `"`, "")
	}
	m.cmd = executil.HiddenCmd(enginePath, argTokens...)
	m.cmd.Dir = binDir

	var err2 error
	m.stdout, err2 = m.cmd.StdoutPipe()
	if err2 != nil {
		m.mu.Unlock()
		return fmt.Errorf("stdout pipe: %w", err2)
	}
	m.stderr, err2 = m.cmd.StderrPipe()
	if err2 != nil {
		m.mu.Unlock()
		return fmt.Errorf("stderr pipe: %w", err2)
	}

	// Close old stopCh to signal any previous streamOutput goroutines to exit
	m.closeStopChLocked()
	m.outMu.Lock()
	m.outBuf = nil
	m.outMu.Unlock()
	stopCh := make(chan struct{})
	m.stopCh = stopCh

	if err2 := m.cmd.Start(); err2 != nil {
		m.mu.Unlock()
		return fmt.Errorf("start process: %w", err2)
	}

	m.status = StatusRunning
	pid := m.cmd.Process.Pid
	cmd := m.cmd

	go m.streamOutput(m.stdout, stopCh)
	go m.streamOutput(m.stderr, stopCh)

	go func() {
		err := cmd.Wait()
		m.mu.Lock()
		// Погибель старого процесса при перезапуске (замена стратегии/настроек)
		// штатная: к моменту разбора Wait-горутины m.cmd уже заменён новым
		// процессом — старый убили сознательно, не краш (иначе каждая смена
		// стратегии в процессном режиме даёт OnCrash: уведомления + recovery).
		current := cmd == m.cmd
		wasStopRequested := m.stopRequested || !current
		if current {
			m.status = StatusStopped
		}
		m.mu.Unlock()
		if err != nil {
			// Штатная остановка (Stop/Restart/замена процесса — stopRequested или
			// поколение уже сменено; Kill на Windows даёт exit status 1) — не
			// ошибка. Ошибка уровня ERROR только настоящая гибель текущего
			// процесса: иначе журнал забит ложными ERROR на каждую смену
			// стратегии/тумблер. Важно: был ли это штатный стоп, определяет
			// wasStopRequested, а не current — в Restart() Wait-горутина
			// срабатывает в паузе до замены m.cmd.
			if wasStopRequested {
				m.log.Info("zapret", "Process stopped for restart")
			} else {
				m.log.Error("zapret", fmt.Sprintf("Process exited with error: %v", err))
				if current {
					if tail := m.outputTail(); tail != "" {
						m.log.Error("zapret", "Вывод winws перед смертью: "+tail)
					}
				}
			}
		} else {
			m.log.Info("zapret", "Process exited normally")
		}
		// If process died on its own (not via Stop()), trigger crash callback.
		// Убийство при установке обновления — плановое, это не краш.
		if !wasStopRequested && err != nil && !m.updating.Load() && m.OnCrash != nil {
			go m.OnCrash()
		}
	}()

	m.mu.Unlock()

	m.log.Info("zapret", fmt.Sprintf("Zapret started (PID: %d)", pid))

	// Give the process up to 2 seconds to crash. %s can exit
	// immediately if strategy args are invalid or DPI kills it.
	// Without this check we would return success and show "started"
	// notification even though the process already died.
	// Ждём БЕЗ лока: mutex не реентерабелен — повторный Lock под удерживаемым
	// локом самодедлокился и навсегда вешал весь менеджер (GetStatus и все
	// биндинги переставали отвечать, стартовый экран застревал на connect).
	time.Sleep(2 * time.Second)

	m.mu.Lock()
	stillRunning := m.status == StatusRunning
	m.mu.Unlock()
	if !stillRunning {
		return fmt.Errorf("процесс %s завершился сразу после запуска — проверьте стратегию или логи", engineExeName(m.cfg))
	}

	return nil
}

func (m *Manager) Stop() error {
	m.mu.Lock()
	m.stopRequested = true
	m.mu.Unlock()

	if m.isServiceRunning() {
		m.log.Info("zapret", "Stopping service...")
		stopService(engineSvcName(m.cfg))
		killEngine()
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stopLocked()
}

func (m *Manager) stopLocked() error {
	if m.cmd != nil && m.cmd.Process != nil {
		m.log.Info("zapret", "Stopping zapret process...")
		m.closeStopChLocked()
		if err := m.cmd.Process.Kill(); err != nil {
			// Процесс уже вышел и дожат горутиной supervise — Kill по
			// освобождённому хендлу даёт «invalid argument»/«already finished».
			// Штатный исход, не ошибка остановки.
			msg := err.Error()
			if !strings.Contains(msg, "invalid argument") && !strings.Contains(msg, "already finished") {
				m.log.Error("zapret", fmt.Sprintf("Kill process error: %v", err))
			}
		}
		killEngine()
		m.status = StatusStopped
		m.log.Info("zapret", "Zapret process stopped")
	}
	return nil
}

func (m *Manager) Restart() error {
	strategy := m.cfg.GetCurrentStrategy()
	if err := m.Stop(); err != nil {
		return err
	}
	time.Sleep(2 * time.Second)
	return m.StartWithStrategy(strategy)
}

// closeStopChLocked закрывает канал останова стримеров вывода и зануляет его:
// повторный close закрытого канала паниковал и ронял весь процесс («бэкенд
// недоступен» после любого рестарта движка в child-режиме). Вызывается только
// под m.mu.
func (m *Manager) closeStopChLocked() {
	if m.stopCh != nil {
		close(m.stopCh)
		m.stopCh = nil
	}
}

func (m *Manager) streamOutput(r io.Reader, stopCh <-chan struct{}) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		select {
		case <-stopCh:
			return
		default:
			line := scanner.Text()
			m.log.WriteZapretOutput(line)
			m.rememberOutput(line)
		}
	}
}

// rememberOutput хранит хвост вывода winws: сам вывод пишется на уровне
// Debug и по умолчанию отбрасывается, а причина смерти движка нужна
// в журнале ошибок — она прикладывается к ERROR при гибели процесса.
func (m *Manager) rememberOutput(line string) {
	m.outMu.Lock()
	defer m.outMu.Unlock()
	m.outBuf = append(m.outBuf, line)
	if len(m.outBuf) > 30 {
		m.outBuf = m.outBuf[len(m.outBuf)-30:]
	}
}

// outputTail — последние строки вывода winws одной строкой.
func (m *Manager) outputTail() string {
	m.outMu.Lock()
	defer m.outMu.Unlock()
	if len(m.outBuf) == 0 {
		return ""
	}
	joined := strings.Join(m.outBuf, " | ")
	if len(joined) > 800 {
		joined = joined[len(joined)-800:]
	}
	return joined
}

func (m *Manager) isServiceRunning() bool {
	state, installed := queryServiceState(engineSvcName(m.cfg))
	return installed && state == svc.Running
}

func detectZapretVersion(cfg *config.Config) string { return detectEngineVersion(cfg) }

// syncVersionFile — писатель R13: версия движка дублируется в version.txt
// папки zapret (источник истины каталога компонентов). Best-effort.
func syncVersionFile(cfg *config.Config, ver string) {
	if ver == "" || ver == "unknown" {
		return
	}
	_ = components.EnsureVersionAt(cfg.GetZapretPath(), ver)
}

// applyDetectedVersion — единственная точка «определил → записал»: кэш
// менеджера и version.txt приводятся к версии комплекта. Через неё идут все
// пути установки движка (R2), иначе версия ярлыка расходится с диском.
func (m *Manager) applyDetectedVersion() string {
	ver := detectEngineVersion(m.cfg)
	m.setVersion(ver)
	syncVersionFile(m.cfg, ver)
	return ver
}

// ---- движок: winws.exe (zapret1) | winws2.exe (zapret2-core) ----

func engineExeFrom(cfg *config.Config) string { return engineExeName(cfg) }

// killLeftoverEngine — хвост Stop() в service-режиме: у остановленной службы
// своего движка быть не должно, так что переживший net stop процесс — это
// осиротевший child от смешанного состояния (как в ApplyIpsetMode).
// Если служба так и не остановилась, её процесс не трогаем.
func (m *Manager) killLeftoverEngine() {
	waitForProcessDeath(engineExeName(m.cfg), 8*time.Second)
	if m.isServiceRunning() {
		return
	}
	if engineAlive() {
		m.log.Info("zapret", engineExeName(m.cfg)+" survived service stop, killing leftover process")
		killEngine()
	}
}

// Teardown полностью останавливает и удаляет службу движка вместе с драйверами WinDivert.
// Используется при ручном удалении системной службы (RemoveSystemZapretService).
func (m *Manager) Teardown() {
	svc := engineSvcName(m.cfg)
	m.log.Info("zapret", "Teardown: stopping "+svc+" service and WinDivert drivers")
	stopService(svc)
	deleteService(svc)
	removeStaleEngineService(m.cfg)
	killEngine()
	time.Sleep(1 * time.Second)
	removeWinDivertDrivers()
}

// InstallResult — результат установки службы запрета с логом.
type InstallResult struct {
	Success  bool     `json:"success"`
	Version  string   `json:"version"`
	Strategy string   `json:"strategy"`
	Running  bool     `json:"running"`
	Errors   []string `json:"errors,omitempty"`
}

type FileCheckResult struct {
	Exists bool   `json:"exists"`
	Path   string `json:"path"`
}

type VerifyResult struct {
	AllPresent bool              `json:"all_present"`
	Version    string            `json:"version"`
	Files      []FileCheckResult `json:"files"`
}

var strategyListFlags = []string{
	"--hostlist=",
	"--hostlist-exclude=",
	"--ipset=",
	"--ipset-exclude=",
}

// ============================================================
// BACKUP / RESTORE состояния zapret
// ============================================================

// BackupSnapshot — слепок состояния zapret перед обновлением.
type BackupSnapshot struct {
	Timestamp       time.Time         `json:"timestamp"`
	Strategy        string            `json:"strategy"`
	ServiceStrategy string            `json:"service_strategy"`
	WasService      bool              `json:"was_service"`
	Version         string            `json:"version"`
	UserLists       map[string]string `json:"user_lists"`
	GameFilter      string            `json:"game_filter"`
}
