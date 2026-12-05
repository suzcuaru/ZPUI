package zapret

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"


)


// strategyListPath нормализует путь списка из стратегии в путь относительно
// папки zapret. Поддерживаются %LISTS%\..., абсолютный путь до zapret\lists\
// и уже относительный lists\...; внешние пути не проверяются.
func strategyListPath(val string) (string, bool) {
	val = strings.TrimSpace(val)
	if val == "" {
		return "", false
	}
	norm := strings.ReplaceAll(val, "/", "\\")
	lower := strings.ToLower(norm)
	rel := ""
	switch {
	case strings.HasPrefix(lower, "%lists%"):
		rel = "lists\\" + strings.TrimLeft(norm[len("%lists%"):], "\\")
	case strings.Contains(lower, "\\zapret\\lists\\"):
		rel = "lists\\" + strings.TrimLeft(norm[strings.Index(lower, "\\zapret\\lists\\")+len("\\zapret\\lists\\"):], "\\")
	case strings.HasPrefix(lower, "lists\\"):
		rel = norm
	default:
		return "", false
	}
	rel = strings.TrimLeft(rel, "\\")
	if rel == "" || rel == "lists" {
		return "", false
	}
	return rel, true
}

// strategyListPaths извлекает все пути списков из текста .bat стратегии.
func strategyListPaths(content string) []string {
	seen := make(map[string]bool)
	var paths []string
	add := func(val string) {
		rel, ok := strategyListPath(val)
		if !ok || seen[rel] {
			return
		}
		seen[rel] = true
		paths = append(paths, rel)
	}
	for _, flag := range strategyListFlags {
		rest := content
		for {
			i := strings.Index(rest, flag)
			if i < 0 {
				break
			}
			rest = rest[i+len(flag):]
			if strings.HasPrefix(rest, "\"") {
				end := strings.Index(rest[1:], "\"")
				if end < 0 {
					break
				}
				add(rest[1 : 1+end])
				rest = rest[end+2:]
				continue
			}
			end := strings.IndexAny(rest, " \t\r\n^")
			if end < 0 {
				add(rest)
				break
			}
			add(rest[:end])
			rest = rest[end:]
		}
	}
	return paths
}

// VerifyStrategyLists проверяет обязательные файлы zapret и все списки, на
// которые ссылается активная стратегия. Ранняя проверка не даёт службе упасть
// из-за отсутствующего list-google.txt или пользовательского списка.
func (m *Manager) VerifyStrategyLists() *VerifyResult {
	zapretDir := m.cfg.GetZapretPath()
	strategy := m.cfg.GetCurrentStrategy()
	if strategy == "" {
		strategy = m.DefaultStrategyName()
	}
	result := &VerifyResult{
		Version:    m.GetVersion(),
		AllPresent: true,
	}

	checked := make(map[string]bool)
	check := func(rel string) {
		if checked[rel] {
			return
		}
		checked[rel] = true
		_, err := os.Stat(filepath.Join(zapretDir, rel))
		exists := err == nil
		if !exists {
			result.AllPresent = false
		}
		result.Files = append(result.Files, FileCheckResult{Exists: exists, Path: rel})
	}

	for _, rel := range engineEssentialFiles(m.cfg) {
		check(rel)
	}

	if data, err := os.ReadFile(m.cfg.StrategyPath(strategy)); err == nil {
		for _, rel := range strategyListPaths(string(data)) {
			check(rel)
		}
	}
	return result
}

func (m *Manager) VerifyFiles() *VerifyResult {
	return m.VerifyStrategyLists()
}

func (m *Manager) verifyEssential() error {
	vr := m.VerifyFiles()
	if vr.AllPresent {
		return nil
	}
	var missing []string
	for _, fc := range vr.Files {
		if !fc.Exists {
			missing = append(missing, fc.Path)
		}
	}
	return fmt.Errorf("отсутствуют обязательные файлы: %s", strings.Join(missing, ", "))
}

// verifyCoreFiles проверяет только ядро дистрибутива (essentialFiles).
// Скачанные архивы не обязаны содержать списки стратегии (в новых релизах
// Flowseal нет пользовательских) — их отсутствие не бракует архив.
func (m *Manager) verifyCoreFiles() error {
	zapretDir := m.cfg.GetZapretPath()
	var missing []string
	for _, rel := range engineEssentialFiles(m.cfg) {
		if _, err := os.Stat(filepath.Join(zapretDir, rel)); err != nil {
			missing = append(missing, rel)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("отсутствуют обязательные файлы: %s", strings.Join(missing, ", "))
}

// ensureStrategyLists создаёт пустыми отсутствующие списки, на которые
// ссылается активная стратегия: winws падает на отсутствующем файле списка.
// Пользовательские *-user.txt до этого заполняет EnsureUserLists (с заглушками
// и восстановлением из персистентной копии).
func (m *Manager) ensureStrategyLists() {
	zapretDir := m.cfg.GetZapretPath()
	strategy := m.cfg.GetCurrentStrategy()
	if strategy == "" {
		strategy = m.DefaultStrategyName()
	}
	data, err := os.ReadFile(m.cfg.StrategyPath(strategy))
	if err != nil {
		return
	}
	for _, rel := range strategyListPaths(string(data)) {
		path := filepath.Join(zapretDir, rel)
		if _, err := os.Stat(path); err == nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			m.log.Warn("zapret", "lists dir: "+err.Error())
			continue
		}
		if err := os.WriteFile(path, nil, 0644); err != nil {
			m.log.Warn("zapret", "create "+rel+": "+err.Error())
			continue
		}
		m.log.Info("zapret", "Создан отсутствующий список стратегии: "+rel)
	}
}

// DefaultStrategyName возвращает стратегию по умолчанию (первый general* ALT).
func (m *Manager) DefaultStrategyName() string {
	strategies := m.ListStrategies()
	preferred := "general (ALT).bat"
	for _, s := range strategies {
		if s.Filename == preferred {
			return preferred
		}
	}
	if len(strategies) > 0 {
		return strategies[0].Filename
	}
	return "general.bat"
}

// EnsureUserLists создаёт пользовательские списки со значениями по умолчанию,
// если они отсутствуют (аналог load_user_lists в service.bat). Без этих файлов
// winws.exe падает с exit status 1, ссылаясь на отсутствующий ipset-exclude-user.
// Заодно восстанавливает собственную стратегию ZPUI — обновления дистрибутива
// сносят её так же, как списки.
func (m *Manager) EnsureUserLists() error {
	if err := m.EnsureCustomStrategy(); err != nil {
		m.log.Warn("zapret", "custom strategy: "+err.Error())
	}
	listsDir := m.cfg.ListsDir()
	if err := os.MkdirAll(listsDir, 0755); err != nil {
		return fmt.Errorf("create lists dir: %w", err)
	}
	defaults := map[string]string{
		"ipset-exclude-user.txt": "203.0.113.113/32",
		"list-general-user.txt":  "domain.example.abc",
		"list-exclude-user.txt":  "domain.example.abc",
	}
	var created []string
	for name, content := range defaults {
		path := filepath.Join(listsDir, name)
		if cur, err := os.ReadFile(path); err == nil {
			// Файл есть: живые данные и пустой список (сознательная очистка)
			// не трогаются; заглушка дистрибутива лечится персистентной
			// копией — установка/обновление могло снести списки.
			if !listIsStub(string(cur)) {
				continue
			}
			if m.backupHasRealData(name) {
				if b, berr := os.ReadFile(filepath.Join(m.listsBackupDir(), name)); berr == nil {
					if werr := os.WriteFile(path, b, 0644); werr == nil {
						created = append(created, name+" (из копии)")
						continue
					}
				}
			}
			continue
		}
		if err := os.WriteFile(path, []byte(content+"\n"), 0644); err != nil {
			return fmt.Errorf("create %s: %w", name, err)
		}
		created = append(created, name)
	}
	if len(created) > 0 {
		m.log.Info("zapret", "Созданы пользовательские списки: "+strings.Join(created, ", "))
	}
	return nil
}
