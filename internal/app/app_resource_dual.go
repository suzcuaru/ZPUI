package app

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"zpui/internal/blockcheck"
	"zpui/internal/zapret"
)

// Двухрежимная проба для анализа ресурса (спека 2026-12-03-blockcheck-rework).
// Пробa через обход не рестартует движок: если движок запущен и цель покрыта —
// обычный путь и есть обход; «мимо-движка» прямая проба получается временным
// исключением цели из list-general-user.txt (движок перечитывает список сам,
// без рестарта). Непокрытую цель временно добавляют в тот же список.

// userListFileName — файл пользовательского списка обхода.
const userListFileName = "list-general-user.txt"

// listReloadWait — пауза после записи списка: watcher движка перечитывает
// хостлисты с задержкой.
const listReloadWait = 3 * time.Second

// resourceProbeMu сериализует двухрежимные пробы: временные перевороты
// пользовательского списка не должны пересекаться.
var resourceProbeMu sync.Mutex

// probeEngineState — состояние движка на момент анализа.
type probeEngineState struct {
	Running   bool
	Covered   bool
	CoverList string
	// DirectMode / BypassMode — как выполнялась каждая проба:
	// direct | temp_uncovered | skipped / engine | temp_covered | skipped.
	DirectMode string
	BypassMode string
}

// dualProbe — обе пробы с разведением путей без рестарта движка.
func (a *App) dualProbe(checker *blockcheck.Checker, rawURL string) (blockcheck.ModeResult, blockcheck.ModeResult, probeEngineState) {
	resourceProbeMu.Lock()
	defer resourceProbeMu.Unlock()

	st := probeEngineState{}
	st.Running = a.zapret != nil && a.zapret.GetStatus() == zapret.StatusRunning

	if !st.Running {
		st.DirectMode, st.BypassMode = "direct", "skipped"
		direct := blockcheck.ModeFromCheck(checker.Check(rawURL))
		bypass := blockcheck.SkippedMode("движок не запущен — проба через обход не выполнялась; запустите движок и повторите анализ")
		return direct, bypass, st
	}

	st.CoverList = a.zapret.HostCovered(blockcheck.HostOfURL(rawURL))
	st.Covered = st.CoverList != ""

	if st.Covered {
		return a.probeCovered(checker, rawURL, st)
	}
	return a.probeUncovered(checker, rawURL, st)
}

// probeCovered — цель покрыта движком: обычный путь = обход. Прямая проба —
// через временное исключение из пользовательского списка, если цель покрыта
// именно им; иначе прямой путь развести нельзя.
func (a *App) probeCovered(checker *blockcheck.Checker, rawURL string, st probeEngineState) (blockcheck.ModeResult, blockcheck.ModeResult, probeEngineState) {
	st.BypassMode = "engine"
	bypass := blockcheck.ModeFromCheck(checker.Check(rawURL))

	if st.CoverList != userListFileName || !a.zapret.StrategyUsesList(userListFileName) {
		st.DirectMode = "skipped"
		direct := blockcheck.SkippedMode("цель покрыта списком " + st.CoverList + " — прямая проба без рестарта движка невозможна")
		return direct, bypass, st
	}

	host := blockcheck.HostOfURL(rawURL)
	st.DirectMode = "skipped"
	direct := blockcheck.SkippedMode("не удалось временно исключить цель из пользовательского списка — прямая проба невозможна")
	a.withUserListHostRemoved(host, func() {
		if a.zapret.HostCovered(host) != "" {
			direct = blockcheck.SkippedMode("цель также покрыта базовым списком — прямая проба без рестарта движка невозможна")
			return
		}
		st.DirectMode = "temp_uncovered"
		direct = blockcheck.ModeFromCheck(checker.Check(rawURL))
	})
	return direct, bypass, st
}

// probeUncovered — цель не покрыта: обычный путь = прямой канал. Проба через
// обход — через временное добавление цели в пользовательский список
// (движок перечитывает список сам).
func (a *App) probeUncovered(checker *blockcheck.Checker, rawURL string, st probeEngineState) (blockcheck.ModeResult, blockcheck.ModeResult, probeEngineState) {
	st.DirectMode = "direct"
	direct := blockcheck.ModeFromCheck(checker.Check(rawURL))

	if direct.Check.DNSNotFound {
		st.BypassMode = "skipped"
		bypass := blockcheck.SkippedMode("домен не существует — проба через обход не выполнялась")
		return direct, bypass, st
	}

	if !a.zapret.StrategyUsesList(userListFileName) {
		st.BypassMode = "skipped"
		bypass := blockcheck.SkippedMode("активная стратегия не читает " + userListFileName + " — проба через обход без смены стратегии невозможна")
		return direct, bypass, st
	}

	st.BypassMode = "temp_covered"
	bypass := blockcheck.SkippedMode("не удалось временно добавить цель в пользовательский список — проба через обход не выполнена")
	a.withUserListHostAdded(blockcheck.HostOfURL(rawURL), func() {
		bypass = blockcheck.ModeFromCheck(checker.Check(rawURL))
	})
	return direct, bypass, st
}

// withUserListHostRemoved — временно убирает host из пользовательского списка,
// ждёт перечитывание списка движком, вызывает fn и возвращает исходное
// содержимое файла (включая повторное ожидание перечитывания).
func (a *App) withUserListHostRemoved(host string, fn func()) bool {
	path := a.userListPath()
	orig, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	kept, removed := removeHostLine(string(orig), host)
	if !removed {
		return false
	}
	if err := os.WriteFile(path, []byte(kept), 0644); err != nil {
		return false
	}
	a.log.Info("resource-check", "probe: host temporarily removed from user list: "+host)
	time.Sleep(listReloadWait)
	fn()
	a.restoreUserList(orig)
	return true
}

// withUserListHostAdded — временно добавляет host в пользовательский список,
// ждёт перечитывание списка движком, вызывает fn и возвращает исходное
// содержимое файла.
func (a *App) withUserListHostAdded(host string, fn func()) {
	path := a.userListPath()
	orig, err := os.ReadFile(path)
	if err != nil {
		orig = nil
	}
	if hasHostLine(string(orig), host) {
		fn()
		return
	}
	content := string(orig)
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += host + "\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		return
	}
	a.log.Info("resource-check", "probe: host temporarily added to user list: "+host)
	time.Sleep(listReloadWait)
	fn()
	a.restoreUserList(orig)
}

func (a *App) userListPath() string {
	return filepath.Join(a.cfg.ListsDir(), userListFileName)
}

// restoreUserList — возвращает исходное содержимое списка и ждёт
// перечитывание, чтобы состояние обхода после анализа осталось прежним.
func (a *App) restoreUserList(orig []byte) {
	if err := os.WriteFile(a.userListPath(), orig, 0644); err != nil {
		a.log.Warn("resource-check", "probe: failed to restore user list: "+err.Error())
		return
	}
	time.Sleep(listReloadWait)
}

// removeHostLine — убирает из списка запись, покрывающую host (точную или
// родительскую по семантике hostlist zapret); возвращает новое содержимое
// и признак того, что запись была.
func removeHostLine(content, host string) (string, bool) {
	removed := false
	var kept []string
	for _, line := range strings.Split(content, "\n") {
		entry := strings.TrimSpace(line)
		if !removed && entry != "" && !strings.HasPrefix(entry, "#") && zapret.ListMatchesHost(entry, host) {
			removed = true
			continue
		}
		kept = append(kept, line)
	}
	if !removed {
		return content, false
	}
	return strings.Join(kept, "\n"), true
}

func hasHostLine(content, host string) bool {
	for _, line := range strings.Split(content, "\n") {
		if strings.TrimSpace(line) == host {
			return true
		}
	}
	return false
}
