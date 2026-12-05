package zapret

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)


// gameFilterPorts — порты включённого игрового фильтра для стратегии:
// порты, подобранные игровым подбором для этой стратегии, перекрывают
// пользовательские из настроек; пустые настройки дают дефолт 1024-65535.
func (m *Manager) gameFilterPorts(strategy string) (tcp, udp string) {
	tcp, udp = m.cfg.GetGameFilterPorts()
	m.mu.RLock()
	defer m.mu.RUnlock()
	if strategy != "" && m.gfOverrideStrategy == strategy {
		if m.gfOverrideTCP != "" {
			tcp = m.gfOverrideTCP
		}
		if m.gfOverrideUDP != "" {
			udp = m.gfOverrideUDP
		}
	}
	return tcp, udp
}

// syncGameFilterPorts — пересчёт активных портов при смене стратегии:
// пер-стратегийное перекрытие действует только на свою стратегию.
// Поля читают StartWithStrategy/serviceCreate, поэтому пишем под m.mu
// (LoadGameFilterFor вызываем ДО лока — он сам берёт RLock).
func (m *Manager) syncGameFilterPorts(strategy string) {
	_, tcp, udp := m.LoadGameFilterFor(strategy)
	m.mu.Lock()
	m.gameFilterTCP, m.gameFilterUDP = tcp, udp
	m.mu.Unlock()
}

// SetGameFilterPortsOverride — запоминает порты, подобранные игровым
// подбором для стратегии, и сразу делает их активными, если стратегия
// уже применена.
func (m *Manager) SetGameFilterPortsOverride(strategy, tcp, udp string) {
	m.mu.Lock()
	m.gfOverrideStrategy = strategy
	m.gfOverrideTCP = strings.TrimSpace(tcp)
	m.gfOverrideUDP = strings.TrimSpace(udp)
	m.mu.Unlock()
	if m.cfg.GetCurrentStrategy() == strategy {
		m.syncGameFilterPorts(strategy)
	}
}

// LoadGameFilterFor — как LoadGameFilter, но порты считаются для указанной
// стратегии (пер-стратегийное перекрытие).
//
// Формат файла utils\game_filter.enabled (как в service.bat 2.0.0):
//
//	mode=<all|tcp|udp>
//	tcp=<диапазон>
//	udp=<диапазон>
//
// Понимается и прежний однословный формат («all»/«tcp»/«udp» — наши старые
// записи). Диапазоны из файла (tcp=/udp=) перекрывают пользовательские из
// config.json: их туда пишет и Flowseal, и наш игровой подбор.
func (m *Manager) LoadGameFilterFor(strategy string) (mode string, tcp, udp string) {
	flagFile := filepath.Join(m.cfg.GetZapretPath(), "utils", "game_filter.enabled")
	tcp, udp = "12", "12"
	mode = "disabled"

	data, err := os.ReadFile(flagFile)
	if err != nil {
		return mode, tcp, udp
	}

	fileMode, fileTCP, fileUDP := parseGameFilterFile(string(data))
	switch fileMode {
	case "all":
		mode = "all"
		cfgTCP, cfgUDP := m.gameFilterPorts(strategy)
		tcp = firstNonEmpty(fileTCP, cfgTCP)
		udp = firstNonEmpty(fileUDP, cfgUDP)
	case "tcp":
		mode = "tcp"
		cfgTCP, _ := m.gameFilterPorts(strategy)
		tcp = firstNonEmpty(fileTCP, cfgTCP)
	case "udp":
		mode = "udp"
		_, cfgUDP := m.gameFilterPorts(strategy)
		udp = firstNonEmpty(fileUDP, cfgUDP)
	}
	return mode, tcp, udp
}

// parseGameFilterFile разбирает game_filter.enabled: ключ=значение построчно
// (формат Flowseal 2.0.0) или одно слово-режим (наш старый формат).
func parseGameFilterFile(content string) (mode, tcp, udp string) {
	sawMode := false
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		key, value, hasEq := strings.Cut(line, "=")
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		if !hasEq {
			// Однословный legacy-формат: строка без «=» — сам режим.
			if !sawMode {
				mode = key
			}
			continue
		}
		switch key {
		case "mode":
			mode = value
			sawMode = true
		case "tcp":
			tcp = value
		case "udp":
			udp = value
		}
	}
	switch mode {
	case "all", "tcp", "udp":
	default:
		mode = "disabled"
	}
	return mode, tcp, udp
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func (m *Manager) LoadGameFilter() (mode string, tcp, udp string) {
	return m.LoadGameFilterFor(m.cfg.GetCurrentStrategy())
}

func (m *Manager) SetGameFilter(mode string) error {
	flagFile := filepath.Join(m.cfg.GetZapretPath(), "utils", "game_filter.enabled")
	current := m.cfg.GetCurrentStrategy()

	switch mode {
	case "disabled":
		m.mu.Lock()
		m.gameFilterTCP, m.gameFilterUDP = "12", "12"
		m.mu.Unlock()
		// Файл может не существовать (фильтр никогда не включался) — это не ошибка.
		if err := os.Remove(flagFile); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	case "all":
		tcp, udp := m.gameFilterPorts(current)
		m.mu.Lock()
		m.gameFilterTCP, m.gameFilterUDP = tcp, udp
		m.mu.Unlock()
	case "tcp":
		tcp, _ := m.gameFilterPorts(current)
		m.mu.Lock()
		m.gameFilterTCP, m.gameFilterUDP = tcp, "12"
		m.mu.Unlock()
	case "udp":
		_, udp := m.gameFilterPorts(current)
		m.mu.Lock()
		m.gameFilterTCP, m.gameFilterUDP = "12", udp
		m.mu.Unlock()
	default:
		return fmt.Errorf("invalid game filter mode: %s", mode)
	}

	if err := os.MkdirAll(filepath.Dir(flagFile), 0755); err != nil {
		return fmt.Errorf("create utils dir: %w", err)
	}
	// Пишем формат 2.0.0: service.bat Flowseal читает из него и режим, и
	// диапазоны — настройки не расходятся, кто бы их ни менял.
	tcp, udp := m.gameFilterPorts(current)
	content := fmt.Sprintf("mode=%s\ntcp=%s\nudp=%s\n", mode, tcp, udp)
	return os.WriteFile(flagFile, []byte(content), 0644)
}

// ApplyGameFilter применяет к движку смену игрового фильтра/портов: макросы
// %GameFilterTCP/UDP% подставляются в аргументы при старте, поэтому
// запущенный движок надо перезапустить. Со службой — её переустановка
// (как ApplyIpsetMode), без службы — рестарт дочернего процесса. Выключенный
// движок не трогается — режим применится при следующем старте. Внутренние
// прогоны (игровой подбор, одиночная проверка) вызывают SetGameFilter напрямую
// и сами управляют движком — метод предназначен для биндингов UI.
func (m *Manager) ApplyGameFilter() error {
	wasRunning := m.GetStatus() == StatusRunning
	return m.applyModeToEngine(applyModeRoute(serviceExists(engineSvcName(m.cfg)), wasRunning), wasRunning)
}
