package zapret

import (
	"fmt"
	"os"
	"strings"
	"unsafe"
	"zpui/internal/executil"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

type ServiceStatus struct {
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Strategy  string `json:"strategy"`
	PID       int    `json:"pid"`
}

func (m *Manager) GetServiceStatus() ServiceStatus {
	s := ServiceStatus{}

	state, installed := queryServiceState(engineSvcName(m.cfg))
	if !installed {
		return s
	}
	s.Installed = true
	s.Running = state == svc.Running

	if s.Running {
		svcStrategy := m.GetInstalledServiceStrategy()
		if svcStrategy != "" {
			s.Strategy = svcStrategy
		} else {
			s.Strategy = m.cfg.GetCurrentStrategy()
		}
		s.PID = findProcessPID(engineExeName(m.cfg))
	} else {
		s.Strategy = m.cfg.GetCurrentStrategy()
	}

	return s
}

// queryServiceState опрашивает диспетчер служб (SCM) напрямую — без спавна
// процесса sc query на каждый вызов. Возвращает состояние и факт установки.
func queryServiceState(name string) (svc.State, bool) {
	if testNoSystem() {
		return svc.Stopped, false
	}
	m, err := mgr.Connect()
	if err != nil {
		// Не удалось получить дескриптор SCM — пробуем старым способом.
		return scQueryState(name)
	}
	defer m.Disconnect()
	s, err := m.OpenService(name)
	if err != nil {
		return svc.Stopped, false
	}
	defer s.Close()
	status, err := s.Query()
	if err != nil {
		return svc.Stopped, true
	}
	return status.State, true
}

func scQueryState(name string) (svc.State, bool) {
	output, err := executil.RunWithTimeout(5*time.Second, "sc", "query", name)
	if err != nil {
		return svc.Stopped, false
	}
	installed := !strings.Contains(output, "1060")
	if strings.Contains(output, "RUNNING") || strings.Contains(output, "РАБОТАЕТ") {
		return svc.Running, installed
	}
	return svc.Stopped, installed
}

// findProcessPID ищет PID процесса через Toolhelp32Snapshot — в процессе,
// вместо спавна tasklist.
func findProcessPID(imageName string) int {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)

	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return 0
	}
	for {
		if strings.EqualFold(windows.UTF16ToString(pe.ExeFile[:]), imageName) {
			return int(pe.ProcessID)
		}
		if err := windows.Process32Next(snap, &pe); err != nil {
			return 0
		}
	}
}

func (m *Manager) GetInstalledServiceStrategy() string {
	if testNoSystem() {
		return ""
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, engineSvcRegKey(m.cfg), registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	val, _, err := k.GetStringValue("zapret-discord-youtube")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(val)
}

// Точки подмены в тестах: ZPUI_TEST_NO_SYSTEM запрещает SCM и реестр, поэтому
// тесты замка писателя и идемпотентности подставляют состояние службы.
var (
	serviceCreateFn  = func(m *Manager, strategyFile string) error { return m.serviceCreate(strategyFile) }
	serviceRunningFn = func(m *Manager) bool { return m.isServiceRunning() }
)

// InstallService ставит службу с указанной стратегией. Писатель службы один:
// замок сериализует установку, восстановление состояния и смену стратегии (R8).
func (m *Manager) InstallService(strategyFile string) error {
	m.applyMu.Lock()
	defer m.applyMu.Unlock()
	return m.installService(strategyFile)
}

// WaitServiceIdle ждёт окончания идущей установки/восстановления службы:
// ответ «служба установлена» не должен обгонять писателя (R9).
func (m *Manager) WaitServiceIdle() {
	m.applyMu.Lock()
	m.applyMu.Unlock()
}

// serviceReinstallNeeded решает, нужна ли переустановка (R11): служба
// работает, стратегия та же и командная строка службы совпадает с той, что
// была бы создана сейчас. Проверить нельзя (нет службы/данных/ошибка) — true.
func (m *Manager) serviceReinstallNeeded(strategyFile string) bool {
	svc := engineSvcName(m.cfg)
	if !serviceExistsFn(svc) || !serviceRunningFn(m) {
		return true
	}
	installed := strings.TrimSuffix(serviceStrategyFn(m), ".bat")
	if installed == "" || installed != strings.TrimSuffix(strategyFile, ".bat") {
		return true
	}
	imagePath, err := serviceImagePathFn(svc)
	if err != nil || strings.TrimSpace(imagePath) == "" {
		return true
	}
	fileArgs := m.fileArgsLine(strategyFile, m.cfg.StrategyPath(strategyFile))
	if fileArgs == "" {
		return true
	}
	return normalizeArgsLine(imagePath) != fileArgs
}

func (m *Manager) installService(strategyFile string) error {
	m.log.Info("service", fmt.Sprintf("Installing service with strategy: %s", strategyFile))
	m.applying.Store(true)
	defer m.applying.Store(false)

	if strategyFile == "" {
		strategyFile = m.cfg.GetCurrentStrategy()
	}
	if strategyFile == "" {
		strategyFile = "general.bat"
	}
	// Конфиг мог указывать удалённый файл (машине с era zapret2 некуда
	// мигрировать раньше старта) — парсить его нельзя, берём дефолт.
	m.ensureStrategyFileOnUse(strategyFile)
	if _, err := os.Stat(m.cfg.StrategyPath(strategyFile)); err != nil {
		m.log.Warn("service", "Стратегия не найдена — берём стратегию по умолчанию: "+strategyFile)
		strategyFile = m.DefaultStrategyName()
	}

	if !m.serviceReinstallNeeded(strategyFile) {
		m.cfg.SetCurrentStrategy(strategyFile)
		m.log.Info("service", "Служба уже работает с этой стратегией и теми же аргументами — переустановка не нужна")
		return nil
	}

	m.Stop()
	m.RemoveService()

	if err := serviceCreateFn(m, strategyFile); err != nil {
		return fmt.Errorf("service create: %w", err)
	}

	m.cfg.SetCurrentStrategy(strategyFile)
	m.log.Info("service", "Service installed successfully")
	return nil
}

func (m *Manager) RemoveService() error {
	m.log.Info("service", "Removing zapret service...")

	m.Stop()
	m.serviceRemove()

	m.log.Info("service", "Service removed")
	return nil
}

// zapretSvcRegKey — реестр службы zapret. Через SCM-конфиг нельзя: ImagePath
// службы — полная командная строка winws на несколько КБ, и QueryServiceConfig
// на такой службе падает с ошибкой 1734 «Неверные границы массива» (то же
// показывает и `sc qc zapret`). Читаем/пишем Start напрямую в реестре.
// zapretSvcRegKey replaced by engineSvcRegKey(engine.go): engine name survives bundle upgrade.

// GetServiceAutostart — включён ли автозапуск службы запрета (Start в
// реестре не «Отключена»=4). Служба не установлена/нет доступа — false.
func (m *Manager) GetServiceAutostart() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, engineSvcRegKey(m.cfg), registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	start, _, err := k.GetIntegerValue("Start")
	if err != nil {
		return false
	}
	return start != 4
}

// SetServiceAutostart — тумблер автозапуска службы запрета: 2 (авто) или
// 4 (отключена) в реестре — то же, что «sc config zapret start=». SCM
// подхватывает значение без перезапуска службы.
func (m *Manager) SetServiceAutostart(enabled bool) error {
	if testNoSystem() {
		return nil
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, engineSvcRegKey(m.cfg), registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	v := uint64(4)
	if enabled {
		v = 2
	}
	if err := k.SetDWordValue("Start", uint32(v)); err != nil {
		return err
	}
	m.log.Info("service", fmt.Sprintf("autostart set to %v", enabled))
	return nil
}

// ipsetMode — режим фильтра из config.json (loaded/none/any). Спец-режимы
// реализуются подменой файла в аргументах: реальный ipset-all.txt не трогается.
func parseStrategyArgs(strategyPath, binPath, listsPath, gfTCP, gfUDP, ipsetMode string) (string, error) {
	data, err := os.ReadFile(strategyPath)
	if err != nil {
		return "", err
	}

	content := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(content, "\n")

	var argLines []string
	inArgs := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		// Пустые строки не прерывают набор: в 2.0.0 секции аргументов
		// раздёрганы пустыми строками, а cmd-парсер service.bat их пропускает.
		if trimmed == "" {
			continue
		}

		// Маркер движка: winws2.exe (zapret2-core) и winws.exe (zapret1).
		marker, idx := "", -1
		if i := strings.Index(trimmed, "winws2.exe"); i >= 0 {
			marker, idx = "winws2.exe", i
		} else if i := strings.Index(trimmed, "winws.exe"); i >= 0 {
			marker, idx = "winws.exe", i
		}
		if marker != "" {
			rest := trimmed[idx+len(marker):]
			rest = strings.TrimLeft(rest, ` "`)
			rest = strings.TrimSpace(rest)
			if rest != "" {
				argLines = append(argLines, rest)
				inArgs = true
				// Стратегия одной строкой — аргументы закончились.
				if !strings.HasSuffix(rest, "^") {
					break
				}
			}
			continue
		}

		if inArgs {
			if strings.HasPrefix(trimmed, "@echo") || strings.HasPrefix(trimmed, "set ") || strings.HasPrefix(trimmed, "cd ") || strings.HasPrefix(trimmed, "call ") || strings.HasPrefix(trimmed, "start ") || strings.HasPrefix(trimmed, "chcp ") || strings.HasPrefix(trimmed, "::") || strings.HasPrefix(trimmed, "rem ") {
				break
			}
			// Синтаксис продолжения строк 2.0.0 (как в service.bat): пока
			// строка кончается «^» — аргументы продолжаются; первая строка
			// без «^» завершает набор (сама при этом аргумент).
			if !strings.HasSuffix(trimmed, "^") {
				argLines = append(argLines, trimmed)
				break
			}
			argLines = append(argLines, strings.TrimSuffix(trimmed, "^"))
		}
	}

	if len(argLines) == 0 {
		return "", fmt.Errorf("no arguments found after winws(2).exe")
	}

	raw := strings.Join(argLines, " ")
	raw = strings.ReplaceAll(raw, "^", "")
	raw = strings.ReplaceAll(raw, "\t", " ")

	raw = strings.ReplaceAll(raw, `%BIN%`, filepath.ToSlash(binPath)+"/")
	raw = strings.ReplaceAll(raw, `%LISTS%`, filepath.ToSlash(listsPath)+"/")
	// %LUA% — lua-библиотеки дистрибутива (zapret2/winws2: --lua-init), лежат
	// рядом с bin/ и lists/ в корне папки запрета.
	raw = strings.ReplaceAll(raw, `%LUA%`, filepath.ToSlash(filepath.Join(filepath.Dir(listsPath), "lua"))+"/")
	raw = strings.ReplaceAll(raw, `%GameFilterTCP%`, gfTCP)
	raw = strings.ReplaceAll(raw, `%GameFilterUDP%`, gfUDP)
	raw = strings.ReplaceAll(raw, `%GameFilter%`, gfTCP)
	// %YoutubeWSOptions%/%YoutubeWSProfile% — профиль YouTube WS дистрибутива
	// 2.0.0: резолвятся из utils\youtube_ws.enabled так же, как это делает
	// :youtube_ws_status в его service.bat (подробности в youtubews.go).
	wsOptions, wsProfile := youtubeWSStrings(filepath.Dir(listsPath))
	raw = strings.ReplaceAll(raw, `%YoutubeWSOptions%`, wsOptions)
	raw = strings.ReplaceAll(raw, `%YoutubeWSProfile%`, wsProfile)

	switch ipsetMode {
	case IpsetModeNone:
		raw = strings.ReplaceAll(raw, "ipset-all.txt", IpsetNoneStubFile)
	case IpsetModeAny:
		raw = strings.ReplaceAll(raw, "ipset-all.txt", IpsetAnyStubFile)
	}

	raw = strings.ReplaceAll(raw, `"%~dp0bin\`, fmt.Sprintf(`"%s`, filepath.ToSlash(binPath)+"/"))
	raw = strings.ReplaceAll(raw, `"%~dp0lists\`, fmt.Sprintf(`"%s`, filepath.ToSlash(listsPath)+"/"))

	raw = strings.ReplaceAll(raw, `/`, `\`)
	// Схлопнуть сдвоенные обратные слеши, возникшие от стыка макроса (с хвостовым
	// разделителем) и пути в стратегии (с ведущим '\'). Пути здесь локальные (C:\...).
	for strings.Contains(raw, `\\`) {
		raw = strings.ReplaceAll(raw, `\\`, `\`)
	}

	tokens := splitArgs(raw)
	var result []string
	for _, t := range tokens {
		if strings.HasPrefix(t, "--") && strings.Contains(t, "=") {
			parts := strings.SplitN(t, "=", 2)
			if spaceValueFlags[parts[0]] {
				result = append(result, parts[0])
				if len(parts) > 1 {
					result = append(result, parts[1])
				}
				continue
			}
		}
		result = append(result, t)
	}

	result = injectSystemExclude(result, listsPath)

	return strings.Join(result, " "), nil
}

// SystemExcludeListFile — системный список исключений доменов (ZPUI):
// инжектится парсером в каждую секцию winws, сам дистрибутив на него не ссылается.
const SystemExcludeListFile = "list-exclude-system.txt"

// injectSystemExclude добавляет системный список исключений в каждую секцию
// аргументов winws (секции разделяются токеном --new): точка вставки — после
// последнего --hostlist-exclude секции, при отсутствии такового — в конец
// секции. Файл дистрибутива list-exclude.txt / list-exclude-user.txt не трогается.
//
// Секции-ОПРЕДЕЛЕНИЯ шаблонов (--template=i/h ... --new) пропускаются:
// zapret2 отказывается регистрировать hostlist в шаблоне («failed to register
// hostlist», движок не стартует; на ALT9 2.0.0 проверено живьём) — у самого
// дистрибутива в template-секциях i-типа хост-листов нет.
func injectSystemExclude(tokens []string, listsPath string) []string {
	listFile := filepath.Join(listsPath, SystemExcludeListFile)
	if _, err := os.Stat(listFile); err != nil {
		return tokens
	}
	flag := `--hostlist-exclude="` + listFile + `"`
	out := make([]string, 0, len(tokens)+4)
	start := 0
	for i := 0; i <= len(tokens); i++ {
		if i == len(tokens) || tokens[i] == "--new" {
			seg := tokens[start:i]
			if !hasTemplateMarker(seg) {
				seg = appendSystemExclude(seg, flag)
			}
			out = append(out, seg...)
			if i < len(tokens) {
				out = append(out, tokens[i])
			}
			start = i + 1
		}
	}
	return out
}

// hasTemplateMarker — секция определяет desync-шаблон (--template=...).
func hasTemplateMarker(seg []string) bool {
	for _, t := range seg {
		if strings.HasPrefix(t, "--template=") {
			return true
		}
	}
	return false
}

func appendSystemExclude(seg []string, flag string) []string {
	last := -1
	for i, t := range seg {
		if strings.HasPrefix(t, "--hostlist-exclude") {
			last = i
		}
	}
	out := make([]string, 0, len(seg)+1)
	if last < 0 {
		out = append(out, seg...)
		out = append(out, flag)
		return out
	}
	out = append(out, seg[:last+1]...)
	out = append(out, flag)
	out = append(out, seg[last+1:]...)
	return out
}

// DiagStrategyArgs — токены аргументов движка для стратегии, как их собирает
// StartWithStrategy (диагностика/cmd-утилиты: живой прогон стратегии без
// переустановки службы). Порты игрового фильтра — 12/12 (фильтр выключен).
func DiagStrategyArgs(strategyPath, binPath, listsPath string) ([]string, error) {
	args, err := parseStrategyArgs(strategyPath, binPath, listsPath, "12", "12", "loaded")
	if err != nil {
		return nil, err
	}
	tokens := splitArgs(args)
	// Кавычки снимаются целиком (см. комментарий в StartWithStrategy).
	for i := range tokens {
		tokens[i] = strings.ReplaceAll(tokens[i], `"`, "")
	}
	return tokens, nil
}

// spaceValueFlags — флаги winws, значение которых передаётся отдельным аргументом
// через пробел (--flag value). Для них нормализуем "--flag=value" в "--flag value".
// Прочие флаги (например --dpi-desync=fake) используют "=" нативно и не разбиваются.
var spaceValueFlags = map[string]bool{
	"--filter-tcp":     true,
	"--filter-udp":     true,
	"--filter-tcp-udp": true,
	"--ipset":          true,
	"--ipset-ip":       true,
	"--ipset-exclude":  true,
	"--gf":             true,
	"--gf-exclude":     true,
	"--bin":            true,
}

func splitArgs(s string) []string {
	var tokens []string
	var cur strings.Builder
	inQuote := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '"' {
			inQuote = !inQuote
			cur.WriteByte(ch)
			continue
		}
		if (ch == ' ' || ch == '\t') && !inQuote {
			if cur.Len() > 0 {
				tokens = append(tokens, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(ch)
	}
	if cur.Len() > 0 {
		tokens = append(tokens, cur.String())
	}
	return tokens
}
