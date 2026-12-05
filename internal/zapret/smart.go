package zapret

import (
	"strings"
)

// ============================================================
// ЧИСТЫЕ ХЕЛПЕРЫ УМНОГО ПОДБОРА (кандидаты без сервера)
// ============================================================

// LocalStrategyStat — локальные данные стратегии по оператору:
// доступность/активность из operator_strategies + балл балльной системы.
type LocalStrategyStat struct {
	Filename string
	Score    float64
	Active   bool
}

// SmartLocalLimit — максимум локальных кандидатов умного подбора.
const SmartLocalLimit = 10

// ParseStrategyCSV — CSV имён стратегий из UI в список файлов *.bat:
// пробелы и регистр нормализуются, имена без .bat дополняются, дубликаты
// убираются. Остаются только существующие файлы (known: lower-имя → имя
// файла); exclude (ПКМ-стратегия) из списка исключается.
func ParseStrategyCSV(csvList string, known map[string]string, exclude string) []string {
	excl := strings.ToLower(strings.TrimSpace(exclude))
	if excl != "" && !strings.HasSuffix(excl, ".bat") {
		excl += ".bat"
	}
	seen := make(map[string]bool)
	var out []string
	for _, part := range strings.Split(csvList, ",") {
		name := strings.ToLower(strings.TrimSpace(part))
		if name == "" {
			continue
		}
		if !strings.HasSuffix(name, ".bat") {
			name += ".bat"
		}
		fn, ok := known[name]
		if !ok || seen[fn] || fn == excl {
			continue
		}
		seen[fn] = true
		out = append(out, fn)
	}
	return out
}
