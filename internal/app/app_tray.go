package app

import (
	"fmt"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"zpui/internal/config"
	"zpui/internal/database"
	"zpui/internal/tray"
	"zpui/internal/zapret"
)

func (a *App) GetCachedResourcePercent() int {
	a.resourceCacheMu.Lock()
	if a.resourceCache == nil {
		a.resourceCacheMu.Unlock()
		return -1
	}
	report := a.resourceCache
	a.resourceCacheMu.Unlock()

	total := 0
	oks := 0
	for _, r := range report.Default {
		total++
		if r.OK {
			oks++
		}
	}
	if total == 0 {
		return -1
	}
	return oks * 100 / total
}

// ── Меню трея: список стратегий и смена стратегии (tray-menu-rework). ──

func (a *App) Strategies() []tray.Strategy {
	list := a.zapret.ListStrategies()
	scores := a.zapret.StrategyScores()
	out := make([]tray.Strategy, 0, len(list))
	for _, s := range list {
		st := tray.Strategy{Name: s.Name, Filename: s.Filename, Current: s.Current}
		if info, ok := scores[s.Filename]; ok {
			st.Score = info.Score
			st.HasScore = true
		}
		out = append(out, st)
	}
	return out
}

func (a *App) ApplyStrategy(filename string) error {
	if resp := a.SetStrategy(filename); resp["error"] != nil {
		return fmt.Errorf("%v", resp["error"])
	}
	return nil
}

func (a *App) StartTrayUpdate(component string) {
	a.log.Info("updater", "Tray update requested: "+component)
	a.ShowWindow()
	runtime.EventsEmit(a.ctx, "update:open-modal", map[string]interface{}{
		"component": component,
	})
}

func (a *App) CloseApp() {
	a.keepEngineOnQuit.Store(true)
	a.Quit()
}

// ── Данные и действия меню трея (трей читает их напрямую из internal,
// тот же процесс, без сети — спека tray-menu-rework R4). ──

func (a *App) EngineState() string {
	return string(a.zapret.GetStatus())
}

func (a *App) EngineStrategy() string {
	strategy := a.zapret.GetCurrentStrategy()
	if strategy != "" && a.zapret.GetStatus() == zapret.StatusRunning {
		if svcStrategy := a.zapret.GetServiceStatus().Strategy; svcStrategy != "" {
			return svcStrategy
		}
	}
	return strategy
}

func (a *App) StartEngine() {
	if resp := a.ZapretStart(); resp["error"] != nil {
		a.log.Warn("tray", fmt.Sprintf("engine start rejected: %v", resp["error"]))
	}
}

func (a *App) StopEngine() {
	a.ZapretStop()
}

// RestartAppTray — перезапуск приложения из трея: чистый Restart() (спавн
// нового exe после выхода текущего + Quit), настройки не трогает. Биндинг
// RestartApp() не годится — он сбрасывает FirstRunDone для восстановления.
func (a *App) RestartAppTray() {
	a.log.Info("tray", "Restart app requested from tray")
	go a.Restart()
}

func (a *App) AutostartEnabled() bool {
	return a.sysAutostartCached()
}

func (a *App) ToggleAutostart() error {
	if a.sysAutostartCached() {
		if resp := a.DisableAutostart(); resp["error"] != nil {
			return fmt.Errorf("%v", resp["error"])
		}
	} else {
		if resp := a.EnableAutostart(); resp["error"] != nil {
			return fmt.Errorf("%v", resp["error"])
		}
	}
	a.invalidateSysCaches()
	return nil
}

func (a *App) TrafficSpeed() (down, up float64) {
	st := a.monitor.GetCurrentStats()
	if st == nil {
		return 0, 0
	}
	return st.DownloadSpeed, st.UploadSpeed
}

// ResolvedTheme — light/dark для меню трея: явная тема из конфига; custom —
// база активного слота; system/пусто — тема Windows (кэш 10 с: GetSystemTheme
// порождает процесс reg, а pushState дергает ResolvedTheme каждые 3 с при
// открытом меню).
func (a *App) ResolvedTheme() string {
	switch setting := a.cfg.GetTheme(); setting {
	case "light", "dark":
		return setting
	case "custom":
		if act := a.themes.Active(); act != nil {
			if base, _ := act.Theme["base"].(string); base == "light" {
				return "light"
			}
			return "dark"
		}
	}
	a.sysCacheMu.Lock()
	defer a.sysCacheMu.Unlock()
	if a.trayThemeAt.IsZero() || time.Since(a.trayThemeAt) >= 10*time.Second {
		a.trayTheme = a.GetSystemTheme()
		a.trayThemeAt = time.Now()
	}
	return a.trayTheme
}

// ── Мини-дашборд панели трея и быстрые тумблеры вкладки «Запрет»
// (tray-mini-dashboard). ──

// trayDashBuckets — число бакетов графика за 1ч (5 мин на бакет: записи
// доступности пишутся раз в 5–10 мин, иначе бакеты пустуют и линия рвётся).
const trayDashBuckets = 12

// TrayDashboard — данные мини-дашборда: три серии доступности за 1ч
// (standard/key/user — те же серии, цвета и счётчики, что у блока
// «Доступность ресурсов» дашборда) и статусы сервисов. Вызывается из кэша
// трея (~раз в минуту), не на каждый pushState.
func (a *App) TrayDashboard() tray.Dashboard {
	since := time.Now().Add(-time.Hour)
	stdOK, stdTotal, usrOK, usrTotal, stdPct, usrPct := a.resourceCounters()

	series := make([]tray.DashSeries, 0, 3)
	if recs, err := database.GetAvailabilityHistory(since); err == nil {
		series = append(series,
			dashSeries("standard", bucketSeries(recs, "standard", since), stdPct, stdOK, stdTotal),
			dashSeries("user", bucketSeries(recs, "user", since), usrPct, usrOK, usrTotal),
		)
	} else {
		series = append(series,
			dashSeries("standard", emptySeries(), -1, 0, 0),
			dashSeries("user", emptySeries(), -1, 0, 0),
		)
	}
	// Основные (ключевые) — агрегат по discord/youtube/steam: тот же расчёт,
	// что GET /api/availability/history?type=key; счётчики — из последнего
	// замера.
	key := tray.DashSeries{ID: "key", Pct: -1}
	if resp := a.GetAvailabilityHistory(1, "key"); resp["error"] == nil {
		if recs, ok := resp["records"].([]database.AvailabilityRecord); ok {
			key.Points = bucketSeries(recs, "key", since)
			if len(recs) > 0 {
				last := recs[len(recs)-1]
				key.Pct = int(last.Pct + 0.5)
				key.OK, key.Total = last.OKResources, last.TotalResources
			}
		}
	}
	series = append(series, key)

	dash := tray.Dashboard{Series: series}
	dash.Engine = a.trayEngineService()
	dash.DNS = trayDnsService(a.cfg.GetXboxDnsConfig())
	dash.Socks = tray.DashService{On: a.socks != nil && a.socks.IsRunning()}
	dash.Tg = tray.DashService{On: a.tgproxy.IsRunning()}
	return dash
}

// resourceCounters — ok/total и проценты по стандартным и пользовательским
// ресурсам из последнего отчёта мониторинга (тот же кэш и та же математика,
// что чипы легенды дашборда).
func (a *App) resourceCounters() (stdOK, stdTotal, usrOK, usrTotal, stdPct, usrPct int) {
	stdPct, usrPct = -1, -1
	a.resourceCacheMu.Lock()
	report := a.resourceCache
	a.resourceCacheMu.Unlock()
	if report == nil {
		return
	}
	for _, r := range report.Default {
		stdTotal++
		if r.OK {
			stdOK++
		}
	}
	for _, r := range report.User {
		usrTotal++
		if r.OK {
			usrOK++
		}
	}
	if stdTotal > 0 {
		stdPct = stdOK * 100 / stdTotal
	}
	if usrTotal > 0 {
		usrPct = usrOK * 100 / usrTotal
	}
	return
}

// dashSeries — собранная серия графика.
func dashSeries(id string, points []float64, pct, ok, total int) tray.DashSeries {
	return tray.DashSeries{ID: id, Points: points, Pct: pct, OK: ok, Total: total}
}

// DnsOn / SocksOn / TgOn — состояния для секции «Состояние» и тумблеров
// вкладки «Запрет» (buildState трея).
func (a *App) DnsOn() bool   { return a.cfg.GetXboxDnsConfig().Enabled }
func (a *App) SocksOn() bool { return a.socks != nil && a.socks.IsRunning() }
func (a *App) TgOn() bool    { return a.tgproxy.IsRunning() }

// DnsSetEnabled — включение/выключение замены DNS (реюз SetDnsConfig,
// тот же путь, что POST /api/dns/config {enabled}); может применяться
// несколько секунд (netsh) — вызывается из фона.
func (a *App) DnsSetEnabled(enabled bool) error {
	if resp := a.SetDnsConfig(map[string]interface{}{"enabled": enabled}); resp["error"] != nil {
		return fmt.Errorf("%v", resp["error"])
	}
	return nil
}

// ProxySetEnabled — мастер-тумблер SOCKS (реюз SetSocksEnabled).
func (a *App) ProxySetEnabled(enabled bool) error {
	if resp := a.SetSocksEnabled(enabled); resp["error"] != nil {
		return fmt.Errorf("%v", resp["error"])
	}
	return nil
}

// TgSetEnabled — мост Telegram: старт/стоп супервизора (реюз биндингов
// вкладки «Прокси»).
func (a *App) TgSetEnabled(enabled bool) error {
	if enabled {
		if resp := a.TgProxyStart(); resp["error"] != nil {
			return fmt.Errorf("%v", resp["error"])
		}
		return nil
	}
	a.TgProxyStop()
	return nil
}

// trayEngineService — движок: работает/нет + стратегия с баллом.
func (a *App) trayEngineService() tray.DashService {
	running := a.zapret.GetStatus() == zapret.StatusRunning
	name := a.zapret.GetCurrentStrategy()
	detail := name
	if running && name != "" {
		if scores := a.zapret.StrategyScores(); scores != nil {
			if info, ok := scores[name]; ok {
				detail = fmt.Sprintf("%s · %d", name, int(info.Score+0.5))
			}
		}
	}
	return tray.DashService{On: running, Detail: detail}
}

// trayDnsService — DNS: включена ли замена и какой провайдер активен.
func trayDnsService(cfg config.XboxDnsConfig) tray.DashService {
	if !cfg.Enabled {
		return tray.DashService{}
	}
	names := []string{}
	for _, p := range config.Providers() {
		if cfg.Providers[p.ID] {
			names = append(names, p.Name)
			if len(names) == 2 {
				break
			}
		}
	}
	for _, c := range cfg.Custom {
		if c.Enabled {
			names = append(names, c.Name)
			break
		}
	}
	detail := ""
	if len(names) > 0 {
		detail = names[0]
		if len(names) == 2 {
			detail += " +" + names[1]
		}
	}
	return tray.DashService{On: true, Detail: detail}
}

// bucketSeries — запись истории в равномерные бакеты (среднее по бакету),
// пустые бакеты — -1.
func bucketSeries(recs []database.AvailabilityRecord, typ string, since time.Time) []float64 {
	span := time.Since(since)
	sums := make([]float64, trayDashBuckets)
	cnt := make([]int, trayDashBuckets)
	for _, r := range recs {
		if r.Type != typ {
			continue
		}
		idx := int(float64(r.Timestamp.Sub(since)) / float64(span) * trayDashBuckets)
		if idx < 0 {
			idx = 0
		}
		if idx >= trayDashBuckets {
			idx = trayDashBuckets - 1
		}
		sums[idx] += r.Pct
		cnt[idx]++
	}
	pts := make([]float64, trayDashBuckets)
	last := -1.0
	for i := range pts {
		if cnt[i] == 0 {
			// пустой бакет тянем последним значением (линия без разрывов,
			// как на дашборде приложения); до первой записи — пропуск.
			pts[i] = last
		} else {
			pts[i] = sums[i] / float64(cnt[i])
			last = pts[i]
		}
	}
	return pts
}

func emptySeries() []float64 {
	pts := make([]float64, trayDashBuckets)
	for i := range pts {
		pts[i] = -1
	}
	return pts
}
