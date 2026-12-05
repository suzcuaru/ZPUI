package zapret

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"


)


// CaptureState создаёт слепок текущего состояния: стратегия, версия,
// все пользовательские списки (*-user.txt) и режим game_filter.
// ServiceStrategy фиксирует стратегию, с которой служба была УСТАНОВЛЕНА
// (из реестра), чтобы после обновления поставить службу с той же стратегией.
func (m *Manager) CaptureState() *BackupSnapshot {
	svcStatus := m.GetServiceStatus()
	snap := &BackupSnapshot{
		Timestamp:  time.Now(),
		Strategy:   m.cfg.GetCurrentStrategy(),
		Version:    m.GetVersion(),
		WasService: svcStatus.Installed,
		UserLists:  make(map[string]string),
	}

	if svcStrat := m.GetInstalledServiceStrategy(); svcStrat != "" {
		if !strings.HasSuffix(svcStrat, ".bat") {
			svcStrat += ".bat"
		}
		snap.ServiceStrategy = svcStrat
	}
	if snap.Strategy == "" && snap.ServiceStrategy != "" {
		snap.Strategy = snap.ServiceStrategy
	}

	listsDir := m.cfg.ListsDir()
	if entries, err := os.ReadDir(listsDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if strings.HasSuffix(name, "-user.txt") {
				if data, err := os.ReadFile(filepath.Join(listsDir, name)); err == nil {
					snap.UserLists[name] = string(data)
				}
			}
		}
	}

	gfPath := filepath.Join(m.cfg.GetZapretPath(), "utils", "game_filter.enabled")
	if data, err := os.ReadFile(gfPath); err == nil {
		snap.GameFilter = strings.TrimSpace(string(data))
	}

	m.log.Info("zapret", fmt.Sprintf("CaptureState: стратегия=%s, служба=%v (svc=%s), списков=%d, game_filter=%q, версия=%s", snap.Strategy, snap.WasService, snap.ServiceStrategy, len(snap.UserLists), snap.GameFilter, snap.Version))
	m.PersistListsBackup(snap)
	return snap
}

// RestoreState восстанавливает состояние из слепка: пользовательские списки,
// game_filter, стратегию и (если служба была установлена) переустанавливает
// службу с той же стратегией, что была до обновления.
// Живой список с данными пользователя (или пустой — сознательная очистка)
// никогда не перезаписывается снимком: снимок мог быть снят до правок
// (прерванное обновление) или содержать заглушку. Заглушка в снимке
// заменяется персистентной копией, если в ней есть реальные данные.
func (m *Manager) RestoreState(snap *BackupSnapshot) error {
	if snap == nil {
		return nil
	}

	listsDir := m.cfg.ListsDir()
	os.MkdirAll(listsDir, 0755)

	for name, content := range snap.UserLists {
		dst := filepath.Join(listsDir, name)
		if cur, err := os.ReadFile(dst); err == nil && !listIsStub(string(cur)) {
			continue
		}
		if listIsStub(content) && m.backupHasRealData(name) {
			if b, err := os.ReadFile(filepath.Join(m.listsBackupDir(), name)); err == nil {
				content = string(b)
			}
		}
		if err := os.WriteFile(dst, []byte(content), 0644); err != nil {
			m.log.Warn("zapret", "Восстановление списка "+name+": "+err.Error())
		}
	}

	m.EnsureUserLists()

	if snap.GameFilter != "" {
		gfPath := filepath.Join(m.cfg.GetZapretPath(), "utils", "game_filter.enabled")
		if cur, err := os.ReadFile(gfPath); err != nil || strings.TrimSpace(string(cur)) == "" {
			os.MkdirAll(filepath.Dir(gfPath), 0755)
			if err := os.WriteFile(gfPath, []byte(snap.GameFilter+"\n"), 0644); err != nil {
				m.log.Warn("zapret", "Восстановление game_filter: "+err.Error())
			}
		}
	}

	// Копия догоняет итоговое состояние (снимок + живые данные), чтобы
	// следующий запуск не откатывал то, что только что восстановили.
	m.persistLiveLists()

	// Prefer the strategy the service was actually installed with.
	strat := snap.ServiceStrategy
	if strat == "" {
		strat = snap.Strategy
	}

	if strat != "" {
		m.cfg.SetCurrentStrategy(strat)
	}

	// Reinstall the service only if it was installed before the update.
	if snap.WasService && strat != "" {
		strategyPath := m.cfg.StrategyPath(strat)
		engineExe := engineExeName(m.cfg)
		enginePath := filepath.Join(m.cfg.BinDir(), engineExe)
		if _, err := os.Stat(strategyPath); err == nil {
			if _, err := os.Stat(enginePath); err == nil {
				m.log.Info("zapret", "RestoreState: переустановка службы "+strat)
				if err := m.InstallService(strat); err != nil {
					m.log.Warn("zapret", "RestoreState: служба не установлена: "+err.Error())
				}
			} else {
				m.log.Warn("zapret", "RestoreState: "+engineExe+" отсутствует — запуск пропущен")
			}
		} else {
			m.log.Warn("zapret", "RestoreState: стратегия не найдена: "+strat)
		}
	} else if !snap.WasService {
		m.log.Info("zapret", "RestoreState: служба не была установлена — запуск пропущен")
	}

	m.log.Info("zapret", "RestoreState завершён")
	return nil
}
