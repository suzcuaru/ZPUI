package zapret

import (
	"context"
	"fmt"
	"time"

	"zpui/internal/blockcheck"
	"zpui/internal/database"
)

// ============================================================
// ИГРОВОЙ РЕЖИМ: отдельная проверка стратегий на игровых целях.
//
// Для каждой стратегии-финалиста движок перезапускается с принудительно
// включённым игровым фильтром, после чего пробуются игровые платформы
// (Steam, Epic, Battle.net, Riot, PSN, Xbox, Nintendo). Игровой балл —
// своя шкала 0..100 (в общий балл стратегии не входит):
//   0.5 × пинг до игровых серверов + 0.3 × стабильность (джиттер) +
//   0.2 × доступность платформ.
// Стратегии с баллом ≥ GameBadgeThreshold получают значок «игровая» —
// только на них можно включить игровой фильтр в настройках.
// ============================================================

var gameTargets = []blockcheck.BulkTarget{
	{Name: "SteamAPI", URL: "https://api.steampowered.com"},
	{Name: "SteamStore", URL: "https://store.steampowered.com"},
	{Name: "EpicGames", URL: "https://store.epicgames.com"},
	{Name: "BattleNet", URL: "https://www.battle.net"},
	{Name: "RiotGames", URL: "https://www.riotgames.com"},
	{Name: "PlayStation", URL: "https://www.playstation.com"},
	{Name: "XboxLive", URL: "https://www.xbox.com"},
	{Name: "Nintendo", URL: "https://accounts.nintendo.com"},
}

// GameScore — результат игрового прогона одной стратегии.
type GameScore struct {
	Strategy string  `json:"strategy"`
	Score    float64 `json:"score"`
	Badge    bool    `json:"badge"`
	PingMs   int64   `json:"ping_ms"`
	JitterMs int64   `json:"jitter_ms"`
	Ok       int     `json:"ok"`
	Total    int     `json:"total"`
	GfTCP    string  `json:"gf_tcp,omitempty"`
	GfUDP    string  `json:"gf_udp,omitempty"`
}

// gamePortPresets — варианты диапазонов портов игрового фильтра для этапа
// подбора (игровой подбор, после выбора лучшей стратегии). Первый — дефолт.
var gamePortPresets = []struct {
	Name string
	TCP  string
	UDP  string
}{
	{"все порты", "1024-65535", "1024-65535"},
	{"без RTMP", "1024-1934,1936-65535", "1024-1934,1936-65535"},
	{"низкие порты", "1024-5000", "1024-5000"},
}

const (
	gameProbeRounds    = 2
	gameStabilityDivMs = 80.0 // джиттер 80+ мс → стабильность 0
)

// RunGamePhase — игровой прогон финалистов автоподбора. Возвращает собранные
// игровые баллы (в том числе при ошибке записи в БД — выбор лучшей идёт по
// памяти). По завершении игровой фильтр возвращается к исходному режиму;
// стратегию восстанавливает вызывающий (apply best / restore original).
func (m *Manager) RunGamePhase(ctx context.Context, finalists []testResultData, emit func(AutoTestResult)) []GameScore {
	if len(finalists) == 0 {
		return nil
	}
	origMode, _, _ := m.LoadGameFilter()
	// Игровой фильтр принудительно включён на всю фазу: SetGameFilter меняет
	// только flag-файл и порты в памяти — аргументы движка применит очередной
	// SetStrategy внутри прогона.
	_ = m.SetGameFilter("all")
	defer func() { _ = m.SetGameFilter(origMode) }()

	emit(AutoTestResult{Type: "info", Message: fmt.Sprintf("Игровой тест: %d стратегий-финалистов", len(finalists))})

	saved := make([]GameScore, 0, len(finalists))
	for i, d := range finalists {
		select {
		case <-ctx.Done():
			return saved
		default:
		}

		emit(AutoTestResult{
			Type: "progress", Phase: "game",
			Current: i + 1, Total: len(finalists),
			Strategy: d.Strategy,
			Message:  fmt.Sprintf("Игровой режим [%d/%d]: %s", i+1, len(finalists), d.Strategy),
		})

		gs := m.probeGameScore(ctx, d.Strategy)
		if gs == nil {
			continue
		}
		saved = append(saved, *gs)
		if err := database.SaveStrategyGame(database.StrategyGame{
			Strategy: gs.Strategy,
			Score:    gs.Score,
			PingMs:   gs.PingMs,
			JitterMs: gs.JitterMs,
			Ok:       gs.Ok,
			Total:    gs.Total,
			TestedAt: time.Now(),
		}); err != nil {
			m.log.Warn("game", "save score "+d.Strategy+": "+err.Error())
		}

		emit(AutoTestResult{
			Type:     "result",
			Strategy: d.Strategy,
			GameScore:  gs.Score,
			GamePingMs: gs.PingMs,
			GameOk:     gs.Ok,
			GameN:      gs.Total,
			Message:    fmt.Sprintf("Игровой балл %s: %.0f", d.Strategy, gs.Score),
		})
	}
	return saved
}

// runGamePortProbe — этап подбора портов игрового фильтра для лучшей
// стратегии игрового подбора: 2–3 пресета портов × короткий игровой прогон,
// применяется лучший вариант. Результат (включая порты) пишется в
// strategy_games и ставится пер-стратегийным перекрытием портов.
// base — результат лучшей стратегии из основного прогона (уже измерен
// на портах из настроек).
func (m *Manager) runGamePortProbe(ctx context.Context, best GameScore, emit func(AutoTestResult)) GameScore {
	cfgTCP, cfgUDP := m.cfg.GetGameFilterPorts()

	variants := []GameScore{best}
	seen := map[string]bool{cfgTCP + "|" + cfgUDP: true}

	origMode, _, _ := m.LoadGameFilter()
	_ = m.SetGameFilter("all")
	defer func() { _ = m.SetGameFilter(origMode) }()

	for i, p := range gamePortPresets {
		if seen[p.TCP+"|"+p.UDP] {
			continue
		}
		seen[p.TCP+"|"+p.UDP] = true

		select {
		case <-ctx.Done():
			return best
		default:
		}

		emit(AutoTestResult{
			Type: "progress", Phase: "game",
			Current: i + 1, Total: len(gamePortPresets),
			Strategy: best.Strategy,
			Message:  fmt.Sprintf("Подбор портов [%s]: тестируем…", p.Name),
		})

		m.mu.Lock()
		m.gameFilterTCP, m.gameFilterUDP = p.TCP, p.UDP
		m.mu.Unlock()

		gs := m.probeGameScore(ctx, best.Strategy)
		if gs == nil {
			continue
		}
		gs.GfTCP, gs.GfUDP = p.TCP, p.UDP
		if err := database.SaveStrategyGame(database.StrategyGame{
			Strategy: gs.Strategy,
			Score:    gs.Score,
			PingMs:   gs.PingMs,
			JitterMs: gs.JitterMs,
			Ok:       gs.Ok,
			Total:    gs.Total,
			GfTCP:    gs.GfTCP,
			GfUDP:    gs.GfUDP,
			TestedAt: time.Now(),
		}); err != nil {
			m.log.Warn("game", "save ports score "+best.Strategy+": "+err.Error())
		}
		variants = append(variants, *gs)
	}

	winner := variants[0]
	for _, v := range variants[1:] {
		if v.Score > winner.Score {
			winner = v
		}
	}
	// Пустые порты = базовые из настроек: перекрытие сбрасывается.
	m.SetGameFilterPortsOverride(winner.Strategy, winner.GfTCP, winner.GfUDP)

	msg := fmt.Sprintf("Порты игрового фильтра: %s", portsLabel(winner.GfTCP, winner.GfUDP))
	emit(AutoTestResult{
		Type: "info", Phase: "game",
		Strategy: winner.Strategy,
		Message:  msg + fmt.Sprintf(" (балл %.0f)", winner.Score),
	})
	return winner
}

func portsLabel(tcp, udp string) string {
	if tcp == "" && udp == "" {
		return "по умолчанию"
	}
	if tcp == udp {
		return tcp
	}
	return "TCP " + tcp + ", UDP " + udp
}

// probeGameScore — применяет стратегию с игровым фильтром и снимает метрики.
// nil при отмене/ошибке применения.
func (m *Manager) probeGameScore(ctx context.Context, strategyFile string) *GameScore {
	strategyCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- m.SetStrategy(strategyFile) }()
	select {
	case err := <-done:
		if err != nil {
			m.log.Warn("game", "SetStrategy "+strategyFile+": "+err.Error())
			return nil
		}
	case <-strategyCtx.Done():
		return nil
	}
	if !sleepCtx(strategyCtx, 4*time.Second) {
		return nil
	}
	if m.GetStatus() != StatusRunning {
		m.log.Warn("game", "engine not running under "+strategyFile+" with game filter")
		return nil
	}

	bc := m.cfg.GetBlockCheckConfig()
	checker := blockcheck.NewChecker(bc.CheckTCP, bc.CheckTLS, bc.CheckHTTP, bc.TimeoutSec)

	rounds := make([]map[string]int64, 0, gameProbeRounds)
	okCount, total := 0, 0
	for r := 0; r < gameProbeRounds; r++ {
		report := checker.BulkCheckCtx(strategyCtx, gameTargets, nil)
		lat := map[string]int64{}
		ok := 0
		for _, t := range report.Default {
			total++
			if t.OK {
				ok++
				lat[t.Name] = t.LatencyMs
			}
		}
		if r == 0 {
			okCount = ok
		}
		rounds = append(rounds, lat)
		if r < gameProbeRounds-1 && !sleepCtx(strategyCtx, time.Second) {
			return nil
		}
	}

	// Пинг — средний по последнему кругу; джиттер — средний |r1−r2| по
	// платформам, отвечавшим в обоих кругах.
	var pingSum int64
	pingN := 0
	for _, ms := range rounds[len(rounds)-1] {
		pingSum += ms
		pingN++
	}
	ping := int64(0)
	if pingN > 0 {
		ping = pingSum / int64(pingN)
	}
	var jitterSum float64
	jitterN := 0
	if len(rounds) >= 2 {
		for name, ms2 := range rounds[1] {
			if ms1, ok := rounds[0][name]; ok {
				d := float64(ms2 - ms1)
				if d < 0 {
					d = -d
				}
				jitterSum += d
				jitterN++
			}
		}
	}
	jitter := int64(0)
	if jitterN > 0 {
		jitter = int64(jitterSum / float64(jitterN))
	}

	avail := float64(okCount) / float64(len(gameTargets)) * 100
	stability := clamp01(1 - float64(jitter)/gameStabilityDivMs)
	score := 100 * (0.5*normPingScore(float64(ping)) + 0.3*stability + 0.2*clamp01(avail/100))

	m.log.Info("game", fmt.Sprintf("%s: game score %.0f (ping %dms, jitter %dms, %d/%d)",
		strategyFile, score, ping, jitter, okCount, len(gameTargets)))

	return &GameScore{
		Strategy: strategyFile,
		Score:    score,
		Badge:    score >= GameBadgeThreshold(),
		PingMs:   ping,
		JitterMs: jitter,
		Ok:       okCount,
		Total:    len(gameTargets),
	}
}
