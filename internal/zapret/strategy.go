package zapret

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"zpui/internal/database"
)

type Strategy struct {
	Name     string `json:"name"`
	Filename string `json:"filename"`
	Current  bool   `json:"current"`
}

func (m *Manager) ListStrategies() []Strategy {
	zapretDir := m.cfg.GetZapretPath()
	entries, err := os.ReadDir(zapretDir)
	if err != nil {
		return nil
	}

	current := m.cfg.GetCurrentStrategy()
	next := engineIsNext(m.cfg)
	var strategies []Strategy

	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "general") || !strings.HasSuffix(name, ".bat") {
			continue
		}
		if strings.HasPrefix(name, "service") {
			continue
		}
		// После смены поколения в папке остаются пресеты прошлого дистрибутива:
		// их синтаксис чужой движку (winws2 --lua-desync vs winws --dpi-desync).
		if data, err := os.ReadFile(filepath.Join(zapretDir, name)); err == nil && !strategyFitsEngine(string(data), next) {
			continue
		}

		displayName := strings.TrimSuffix(name, ".bat")
		strategies = append(strategies, Strategy{
			Name:     displayName,
			Filename: name,
			Current:  name == current,
		})
	}

	sort.Slice(strategies, func(i, j int) bool {
		return strategies[i].Filename < strategies[j].Filename
	})

	return strategies
}

// strategyFitsEngine — пресет написан под установленное поколение движка.
// zapret2 использует --wf-tcp-out/--lua-desync, zapret1 — --wf-tcp/--dpi-desync.
// Стратегия без характерных флагов считается совместимой.
func strategyFitsEngine(content string, next bool) bool {
	hasNext := strings.Contains(content, "--wf-tcp-out") || strings.Contains(content, "--lua-desync")
	hasLegacy := strings.Contains(content, "--wf-tcp=") || strings.Contains(content, "--dpi-desync")
	if next {
		return !hasLegacy
	}
	return !hasNext
}

// ensureStrategyFileOnUse — при применении собственной стратегии ZPUI SMART
// гарантируем актуальный файл в папке запрета (по маркеру версии): апдейт
// дистрибутива его сносит, смена ядра требует перезаписи под другой движок.
// Без этого «стратегия есть в UI, но не генерируется в папке запрета».
func (m *Manager) ensureStrategyFileOnUse(strategyFile string) {
	base := strings.TrimSuffix(customStrategyFile, ".bat")
	if strategyFile != customStrategyFile && strategyFile != base {
		return
	}
	if err := m.EnsureCustomStrategy(); err != nil {
		m.log.Warn("zapret", "custom strategy ensure: "+err.Error())
	}
}

func (m *Manager) SetStrategy(filename string) error {
	m.applyMu.Lock()
	defer m.applyMu.Unlock()

	// Полный цикл применения (стоп → удалить → создать → запустить службу)
	// занимает секунды: параллельный applied-поллинг видит этот флаг.
	m.applying.Store(true)
	defer m.applying.Store(false)

	// Выбор собственной стратегии — генерируем актуальный файл ДО проверки
	// существования: его мог снести апдейт дистрибутива или осталась старая
	// версия после смены ядра (см. ensureStrategyFileOnUse).
	m.ensureStrategyFileOnUse(filename)

	if _, err := os.Stat(m.cfg.StrategyPath(filename)); os.IsNotExist(err) {
		return err
	}

	m.cfg.SetCurrentStrategy(filename)
	m.syncGameFilterPorts(filename)

	// Служба установлена (даже если сейчас остановлена — сразу после обновления
	// или ручного стопа) — применяем переустановкой службы: запуск дочерним
	// процессом умирал бы вместе с приложением и подменял режим службы.
	if serviceExists(engineSvcName(m.cfg)) {
		if err := m.installService(filename); err != nil {
			return fmt.Errorf("service reinstall: %w", err)
		}
		m.notifyStrategyApplied(filename)
		return nil
	}

	if err := m.StartWithStrategy(filename); err != nil {
		return fmt.Errorf("start with strategy: %w", err)
	}
	m.notifyStrategyApplied(filename)
	return nil
}

func (m *Manager) LogStrategyChange(filename string, source string) {
	database.InsertActionLog(&database.ActionLog{
		Category: "zapret",
		Action:   "strategy_applied",
		Details:  filename + "|" + source,
	})
}

func (m *Manager) GetCurrentStrategy() string {
	return m.cfg.GetCurrentStrategy()
}

var (
	autoTestMu     sync.Mutex
	autoTestActive bool
	autoTestCancel context.CancelFunc
	autoTestGen    int
)

// applyStrategy применяет стратегию, используя режим службы если она установлена,
// или режим прямого процесса в противном случае.
// Используется автоподбором/автотестом для применения и восстановления.
func (m *Manager) applyStrategy(strategyFile string) error {
	m.applyMu.Lock()
	defer m.applyMu.Unlock()

	if serviceExists(engineSvcName(m.cfg)) {
		if err := m.installService(strategyFile); err != nil {
			return err
		}
		if strategyFile == "" {
			strategyFile = m.cfg.GetCurrentStrategy()
		}
		m.notifyStrategyApplied(strategyFile)
		return nil
	}
	m.cfg.SetCurrentStrategy(strategyFile)
	if err := m.StartWithStrategy(strategyFile); err != nil {
		return err
	}
	m.notifyStrategyApplied(strategyFile)
	return nil
}
