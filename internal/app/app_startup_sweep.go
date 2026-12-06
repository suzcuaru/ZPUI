package app

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"zpui/internal/database"
	"zpui/internal/logdb"
)

// prevVersionFlag — ключ в таблице flags: версия приложения, зафиксированная
// при прошлом запуске. Смена значения — триггер стартовой зачистки.
const prevVersionFlag = "prev_version"

// sweepTempPatterns — наш мусор в %TEMP%, который переживёт краш/обычный
// запуск (pkginst.CleanupUpdateLeftovers снимает обновленческий набор каждый
// старт; здесь — то, что осталось вне его шаблонов):
//   - zpui-extension-*.crx  — временный пакет расширения (defer Remove не
//     срабатывает при краше);
//   - zpui-start-*.cmd      — помощник перезапуска (самоудаляется, но не
//     всегда успевает);
//   - zpui_comp_*.txt / zpui-comp-*.zip — временные файлы проверки и установки
//     компонентов;
//   - zpui-boot.log         — ранний лог неудавшегося старта (exeDir недоступен).
var sweepTempPatterns = []string{
	"zpui-extension-*.crx",
	"zpui-start-*.cmd",
	"zpui_comp_*.txt",
	"zpui-comp-*.zip",
	"zpui-boot.log",
}

// sweepDataPatterns — мусор в каталоге данных (рядом с config.json):
// недописанный tmp-файл сохранения конфига после краша (save пишет в
// configPath+".tmp" с последующим rename — между ними может упасть).
var sweepDataPatterns = []string{
	"config.json.tmp",
}

// sweepLogMaxAge / sweepActionLogMaxAge — те же лимиты, что у постоянных
// ротаций; на смену версии чистка выполняется немедленно, не дожидаясь тикера.
const (
	sweepLogMaxAge       = 7 * 24 * time.Hour
	sweepActionLogMaxAge = 14 * 24 * time.Hour
)

// versionChanged — запускалась ли ранее другая версия (флаг prev_version в БД).
// Пустой флаг (первый запуск либо БД создана заново) тоже считается сменой:
// зачистка безобидна, а legacy-мусор старых установок убирается.
func (a *App) versionChanged() bool {
	prev, err := database.GetFlag(prevVersionFlag)
	if err != nil {
		return false
	}
	return prev != a.version
}

// runVersionSweep — стартовая зачистка при смене версии приложения.
// Однократно на версию: после прогона prev_version = текущая. Фон (goroutine),
// пользовательские данные, движок zapret и профили WebView2 не трогаются —
// только заведомо мусорные файлы по узким шаблонам и старые записи журналов.
func (a *App) runVersionSweep() {
	if !a.versionChanged() {
		return
	}

	start := time.Now()
	var freed int64
	var removed, skipped int

	f, r, s := sweepGlob(os.TempDir(), sweepTempPatterns)
	freed += f
	removed += r
	skipped += s

	f, r, s = sweepGlob(a.cfg.DataDir(), sweepDataPatterns)
	freed += f
	removed += r
	skipped += s

	logdb.CleanOld(sweepLogMaxAge)
	if _, err := database.CleanOldActionLogs(sweepActionLogMaxAge); err != nil {
		a.log.Debug("cleanup", "action_logs sweep: "+err.Error())
	}

	if err := database.SetFlag(prevVersionFlag, a.version); err != nil {
		// Флаг не записался — зачистка повторится на следующем запуске: безвредно.
		a.log.Debug("cleanup", "prev_version save failed: "+err.Error())
	}

	a.log.Info("cleanup", fmtSweepSummary(a.version, freed, removed, skipped, time.Since(start)))
}

// fmtSweepSummary — строка итогов зачистки для журнала.
func fmtSweepSummary(version string, freed int64, removed, skipped int, took time.Duration) string {
	return fmt.Sprintf("version sweep v%s: removed %d (%.1f MB freed, skipped %d) in %v",
		version, removed, float64(freed)/(1<<20), skipped, took.Round(time.Millisecond))
}

// sweepGlob удаляет в dir файлы и каталоги по шаблонам имён. Шаблоны — только
// наши префиксы, чужие файлы не совпадают. Занятые файлы пропускаются.
func sweepGlob(dir string, patterns []string) (freed int64, removed, skipped int) {
	if dir == "" {
		return 0, 0, 0
	}
	for _, p := range patterns {
		matches, err := filepath.Glob(filepath.Join(dir, p))
		if err != nil {
			continue
		}
		for _, m := range matches {
			info, err := os.Lstat(m)
			if err != nil {
				skipped++
				continue
			}
			if info.IsDir() {
				if err := os.RemoveAll(m); err != nil {
					skipped++
					continue
				}
				removed++
				continue
			}
			if err := os.Remove(m); err != nil {
				skipped++
				continue
			}
			removed++
			if info.Mode().IsRegular() {
				freed += info.Size()
			}
		}
	}
	return freed, removed, skipped
}
