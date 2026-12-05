package blockcheck

// Двухрежимная проверка ресурса (анализ/автодобавление, не фоновый мониторинг):
// проба по прямому каналу (движок остановлен или цель не покрыта обходом)
// и проба через работающий обход; вывод — по матрице решений.

// Итоговые статусы двухрежимной проверки.
const (
	// DualWorks — оба режима отвечают: ресурс работает.
	DualWorks = "WORKS"
	// DualBlocked — прямой канал не отвечает, через обход отвечает:
	// заблокирован, обход помогает (показание для автодобавления).
	DualBlocked = "BLOCKED"
	// DualGlobalDown — оба режима не отвечают: недоступен глобально (сайт
	// лежит), это не блокировка.
	DualGlobalDown = "GLOBAL_DOWN"
	// DualBlockedUnverified — прямой канал не отвечает, обход не проверен
	// (движок не запущен или цель не удалось включить в обход без рестарта).
	DualBlockedUnverified = "BLOCKED_UNVERIFIED"
	// DualWorksViaBypass — через обход отвечает, прямой пробы не было
	// (цель покрыта движком и «мимо-движка» путь недоступен).
	DualWorksViaBypass = "WORKS_VIA_BYPASS"
)

// ModeResult — итог одной пробы (прямой или через обход).
type ModeResult struct {
	// OK — факт загрузки контента: вердикт пробы OK.
	OK bool
	// Verdict — вердикт пробы (или "SKIPPED", если проба не выполнялась).
	Verdict string
	Notes   []string
	// Skipped — непусто, если проба не выполнялась: причина.
	Skipped string
	// Check — полный результат пробы (слои TCP/TLS/HTTP); нулевой, если
	// проба не выполнялась.
	Check CheckResult
}

// ModeFromCheck — ModeResult из результата обычной пробы Check.
func ModeFromCheck(r CheckResult) ModeResult {
	return ModeResult{OK: r.Verdict == VerdictOK, Verdict: r.Verdict, Notes: r.Notes, Check: r}
}

// SkippedMode — проба не выполнялась по указанной причине.
func SkippedMode(reason string) ModeResult {
	return ModeResult{Verdict: "SKIPPED", Skipped: reason}
}

// DualResult — итог двухрежимной проверки.
type DualResult struct {
	Status string
	Notes  []string
	// Blocked — проба показала блокировку (показание для автодобавления).
	Blocked bool
}

// DecideDual — матрица решений: прямая проба × проба через обход → статус.
//   direct ok  + bypass ok  → WORKS
//   direct fail+ bypass ok  → BLOCKED
//   direct fail+ bypass fail→ GLOBAL_DOWN
//   direct ok  + bypass fail→ WORKS (обход не потребовался; редкий случай — примечание)
//   bypass skipped          → по прямой: WORKS / BLOCKED_UNVERIFIED
//   direct skipped          → по обходу: WORKS_VIA_BYPASS / GLOBAL_DOWN
func DecideDual(direct, bypass ModeResult) DualResult {
	res := DualResult{}
	switch {
	case bypass.Skipped != "":
		if direct.OK {
			res.Status = DualWorks
		} else {
			res.Status = DualBlockedUnverified
			res.Blocked = true
		}
		res.Notes = append(res.Notes, bypass.Skipped)
	case direct.Skipped != "":
		if bypass.OK {
			res.Status = DualWorksViaBypass
		} else {
			res.Status = DualGlobalDown
		}
		res.Notes = append(res.Notes, direct.Skipped)
	case direct.OK && bypass.OK:
		res.Status = DualWorks
	case !direct.OK && bypass.OK:
		res.Status = DualBlocked
		res.Blocked = true
		res.Notes = append(res.Notes, "напрямую не отвечает, через обход отвечает — заблокирован, обход помогает")
	case direct.OK:
		res.Status = DualWorks
		res.Notes = append(res.Notes, "напрямую отвечает, через обход не отвечает — возможно, обход мешает этому ресурсу")
	default:
		res.Status = DualGlobalDown
		res.Notes = append(res.Notes, "не отвечает ни напрямую, ни через обход — недоступен глобально, это не блокировка")
	}

	// NXDOMAIN — домен не существует: это не блокировка, обход бессмыслен.
	if res.Status != DualWorks && (direct.Check.DNSNotFound || bypass.Check.DNSNotFound) {
		res.Status = DualGlobalDown
		res.Blocked = false
		res.Notes = append(res.Notes, "домен не существует (NXDOMAIN) — обход не поможет")
	}
	return res
}
