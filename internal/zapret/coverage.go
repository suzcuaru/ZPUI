package zapret

import (
	"os"
	"path/filepath"
	"strings"
)

// HostCovered — покрыт ли хост хостлистами активной стратегии.
// Возвращает имя файла списка, по которому найдено покрытие
// ("" если не покрыт). Нужен анализу ресурса, чтобы понять,
// идёт ли проба через работающий обход.
func (m *Manager) HostCovered(host string) string {
	host = normalizeHost(host)
	if host == "" {
		return ""
	}
	for _, rel := range m.currentStrategyListPaths() {
		data, err := os.ReadFile(filepath.Join(m.cfg.GetZapretPath(), filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		if ListMatchesHost(string(data), host) {
			return filepath.Base(rel)
		}
	}
	return ""
}

// StrategyListFiles — базовые имена всех файлов списков, на которые
// ссылается активная стратегия.
func (m *Manager) StrategyListFiles() []string {
	var names []string
	for _, rel := range m.currentStrategyListPaths() {
		names = append(names, filepath.Base(rel))
	}
	return names
}

// StrategyUsesList — ссылается ли активная стратегия на файл списка
// с указанным именем.
func (m *Manager) StrategyUsesList(name string) bool {
	for _, n := range m.StrategyListFiles() {
		if strings.EqualFold(n, name) {
			return true
		}
	}
	return false
}

func (m *Manager) currentStrategyListPaths() []string {
	strategy := m.cfg.GetCurrentStrategy()
	if strategy == "" {
		strategy = m.DefaultStrategyName()
	}
	data, err := os.ReadFile(m.cfg.StrategyPath(strategy))
	if err != nil {
		return nil
	}
	return strategyListPaths(string(data))
}

// normalizeHost — нижний регистр, без хвостовой точки и префикса www.
func normalizeHost(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimSuffix(host, ".")
	return strings.TrimPrefix(host, "www.")
}

// ListMatchesHost — семантика hostlist zapret: запись покрывает домен и все
// его сабдомены; префикс «^» отключает сабдомены.
func ListMatchesHost(list, host string) bool {
	for _, line := range strings.Split(list, "\n") {
		entry := strings.ToLower(strings.TrimSpace(line))
		entry = strings.TrimSuffix(entry, ".")
		if entry == "" || strings.HasPrefix(entry, "#") {
			continue
		}
		sub := !strings.HasPrefix(entry, "^")
		entry = normalizeHost(strings.TrimPrefix(entry, "^"))
		if entry == "" {
			continue
		}
		if host == entry || (sub && strings.HasSuffix(host, "."+entry)) {
			return true
		}
	}
	return false
}
