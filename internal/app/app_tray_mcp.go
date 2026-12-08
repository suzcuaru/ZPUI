package app

import (
	"fmt"
	"strings"
	"time"

	"zpui/internal/power"
	"zpui/internal/tray"
)

// MCP-инструменты tray_* — общий слой данных и действий панели трея. Сама
// панель (ZPUI.exe --traypanel) ходит через named-pipe мост
// (app_traybridge.go) на эти же обработчики; по MCP инструменты остаются
// внешним агентам (скилл zpui-mcp).

// trayMcpDashEvery — базовый интервал пересборки тяжёлой части tray_get_state
// (история доступности из SQLite); при опросе 200 мс дёргается только лёгкий
// агрегат. Интервал растягивается экономным режимом.
const trayMcpDashEvery = time.Minute

// cachedTrayDashboard — мини-дашборд с кэшем (тот же паттерн, что у host-
// трея: DB-запросы не идут на каждый опрос).
func (a *App) cachedTrayDashboard() tray.Dashboard {
	a.trayMcpMu.Lock()
	defer a.trayMcpMu.Unlock()
	if a.trayMcpDashAt.IsZero() || time.Since(a.trayMcpDashAt) >= power.Stretch(trayMcpDashEvery) {
		a.trayMcpDash = a.TrayDashboard()
		a.trayMcpDashAt = time.Now()
	}
	return a.trayMcpDash
}

// mcpTrayState — payload tray_get_state: РОВНО тот shape, что host-трей пушит
// в window.__panel.apply (buildState), — панель ест его без трансформаций.
func (a *App) mcpTrayState() map[string]interface{} {
	dl, ul := a.TrafficSpeed()
	return okRespWithData(map[string]interface{}{
		"lang":    a.cfg.GetLanguage(),
		"version": a.version,
		"engine": map[string]interface{}{
			"state":    a.EngineState(),
			"strategy": a.EngineStrategy(),
			// Версия запрета: кэш менеджера с перепроверкой диска не чаще
			// раза в 15 с — на опросе 200 мс это дешёвое чтение.
			"version": a.zapret.GetVersion(),
		},
		"updates": map[string]interface{}{
			"zpui":   a.HasZPUIUpdateAvailable(),
			"zapret": a.HasZapretUpdateAvailable(),
		},
		"autostart":  a.AutostartEnabled(),
		"strategies": a.Strategies(),
		"theme":      a.ResolvedTheme(),
		"availability": map[string]interface{}{
			"percent": a.GetCachedResourcePercent(),
		},
		"speed": map[string]interface{}{"down": dl, "up": ul},
		"dns": map[string]interface{}{
			"on": a.DnsOn(),
			// Имя активного провайдера (или «X + Y»), тот же расчёт, что
			// в карточке DNS мини-дашборда.
			"provider": trayDnsService(a.cfg.GetXboxDnsConfig()).Detail,
		},
		"socks":     map[string]interface{}{"on": a.SocksOn()},
		"tg":        map[string]interface{}{"on": a.TgOn()},
		"dashboard": a.cachedTrayDashboard(),
		"settings":  a.mcpTraySettingsState(),
	})
}

// ── tray_action: маршрутизация {name, arg}. Имена — канон (snake_case),
// параллельно принимаются имена host-протокола панели (setStrategy,
// quitSimple, quitFull, openUpdates, app+restart) — панель в MCP-режиме
// шлёт действия через window.__trayMcp.action с их нативными именами. ──

const (
	actEngine        = "engine"
	actDns           = "dns"
	actSocks         = "socks"
	actTg            = "tg"
	actStrategy      = "set_strategy"
	actAutostart     = "autostart"
	actOpen          = "open"
	actOpenUpdates   = "open_updates"
	actRestart       = "restart_app"
	actReinstall     = "reinstall"
	actFullReinstall = "full_reinstall"
	actQuitSimple    = "quit_simple"
	actQuitFull      = "quit_full"
)

type trayAct struct {
	kind    string
	arg     string
	on      bool
	confirm bool
}

// resolveTrayAction — канонизация имени и аргумента действия.
func resolveTrayAction(name, arg string) (trayAct, error) {
	t := trayAct{arg: strings.TrimSpace(arg)}
	switch name {
	case "engine":
		t.kind = actEngine
		switch t.arg {
		case "", "start", "stop":
		default:
			return t, fmt.Errorf("engine: arg start | stop | пусто (тумблер)")
		}
		return t, nil
	case actDns, actSocks, actTg:
		t.kind = name
		switch t.arg {
		case "":
		case "on":
			t.on = true
		case "off":
		default:
			return t, fmt.Errorf("%s: arg on | off | пусто (тумблер)", name)
		}
		return t, nil
	case "set_strategy", "setStrategy":
		if t.arg == "" {
			return t, fmt.Errorf("set_strategy: arg — имя файла стратегии")
		}
		t.kind = actStrategy
		return t, nil
	case "autostart":
		t.kind = actAutostart
		return t, nil
	case "open":
		t.kind = actOpen
		return t, nil
	case "open_updates", "openUpdates":
		t.kind = actOpenUpdates
		return t, nil
	case "updateZapret":
		t.kind = actOpenUpdates
		t.arg = "zapret"
		return t, nil
	case "restart_app", "restartApp", "app":
		if t.arg != "" && t.arg != "restart" {
			return t, fmt.Errorf("restart_app: arg restart или пусто")
		}
		t.kind = actRestart
		return t, nil
	case actReinstall:
		t.kind = actReinstall
		return t, nil
	case actFullReinstall:
		t.kind = actFullReinstall
		return t, nil
	case "quit_simple", "quitSimple":
		t.kind = actQuitSimple
		return t, nil
	case "quit_full", "quitFull":
		t.kind = actQuitFull
		return t, nil
	case "":
		return t, fmt.Errorf("аргумент name обязателен")
	default:
		return t, fmt.Errorf("неизвестное действие: %s", name)
	}
}

// quitFullConfirm — подтверждение quit_full из arg: панель присылает
// {confirm: true} (свой React-confirm, нативный диалог не нужен). Отсутствие
// arg / не-объект / нет ключа — подтверждения нет.
func quitFullConfirm(arg interface{}) bool {
	m, ok := arg.(map[string]interface{})
	if !ok {
		return false
	}
	b, _ := m["confirm"].(bool)
	return b
}

// mcpTrayAction — исполнение tray_action поверх существующих методов (те же
// пути, что у host-трея и других MCP-инструментов). Медленные применения
// (DNS/стратегия/автозапуск) — в фоне: свежее состояние подтянется на
// ближайшем опросе tray_get_state.
func (a *App) mcpTrayAction(args map[string]interface{}) (interface{}, error) {
	name, _ := args["name"].(string)
	arg, _ := args["arg"].(string)
	t, err := resolveTrayAction(name, arg)
	if err != nil {
		return nil, err
	}
	if t.kind == actQuitFull {
		t.confirm = quitFullConfirm(args["arg"])
	}
	return a.runTrayAction(t), nil
}

func (a *App) runTrayAction(t trayAct) map[string]interface{} {
	switch t.kind {
	case actEngine:
		stop := t.arg == "stop" || (t.arg == "" && a.EngineState() == "running")
		if stop {
			a.StopEngine()
		} else {
			a.StartEngine()
		}
		return okResp()
	case actDns, actSocks, actTg:
		on := t.on
		if t.arg == "" {
			switch t.kind {
			case actDns:
				on = !a.DnsOn()
			case actSocks:
				on = !a.SocksOn()
			default:
				on = !a.TgOn()
			}
		}
		go func() {
			var err error
			switch t.kind {
			case actDns:
				err = a.DnsSetEnabled(on)
			case actSocks:
				err = a.ProxySetEnabled(on)
			default:
				err = a.TgSetEnabled(on)
			}
			if err != nil {
				a.log.Warn("tray", fmt.Sprintf("%s -> %v: %v", t.kind, on, err))
			}
		}()
		return okResp()
	case actStrategy:
		return a.SetStrategy(t.arg)
	case actAutostart:
		go func() {
			if err := a.ToggleAutostart(); err != nil {
				a.log.Warn("tray", "autostart toggle: "+err.Error())
			}
		}()
		return okResp()
	case actOpen:
		a.ShowWindow()
		return okResp()
	case actOpenUpdates:
		component := "ZPUI"
		if t.arg == "zapret" {
			component = "zapret"
		}
		a.StartTrayUpdate(component)
		return okResp()
	case actRestart:
		a.RestartAppTray()
		return okResp()
	case actReinstall:
		// Установка/обновление движка (скачивание+распаковка+служба): сам
		// InstallZapretEngine асинхронный (возвращает сразу), прогресс —
		// события; отклонение («уже идёт») логируем.
		if res := a.InstallZapretEngine(); res["error"] != nil {
			a.log.Warn("tray", fmt.Sprintf("reinstall rejected: %v", res["error"]))
		}
		return okResp()
	case actFullReinstall:
		// Полная переустановка (снос папки движка + свежее скачивание) —
		// блокирующая: в фоновой горутине, как другие медленные применения.
		go a.FullReinstall()
		return okResp()
	case actQuitSimple:
		a.CloseApp()
		return okResp()
	case actQuitFull:
		// Разрушительное действие: confirm из панели — сразу честный полный
		// выход; без него — то же нативное подтверждение, что у классического
		// меню трея. В фоне — MCP-вызов не должен ждать ответа диалога.
		go func() {
			if t.confirm || tray.ConfirmEngineStop() {
				a.FullExit()
			}
		}()
		return okResp()
	}
	return errResp("неизвестное действие")
}
