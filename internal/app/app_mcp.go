package app

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"zpui/internal/executil"
	"zpui/internal/extension"
	"zpui/internal/mcpserver"
	"zpui/internal/themes"
)

// MCP: локальный сервер управления ИИ-агентами и компонентами (спека
// Документы/Задачи/2026-11-12-mcp-server.md). Работает всегда (решение
// владельца 06.12); тумблер в модалке «MCP» — opt-out. Инструменты —
// тонкие обёртки над существующими биндингами: агент получает те же
// ответы, что и фронт (okResp/errResp).

func (a *App) buildMcpServer() *mcpserver.Server {
	return mcpserver.New(mcpserver.Options{
		Version:      a.mcpVersion(),
		Key:          a.cfg.GetMcpKey,
		ComponentKey: a.cfg.GetMcpComponentKey,
		ExtensionID:  extension.ID,
		Tools:       a.mcpTools,
		Dispatch:    a.mcpDispatch,
		Notify: func(level, msg string) {
			if level == "warn" {
				a.log.Warn("mcp", msg)
				return
			}
			a.log.Info("mcp", msg)
		},
	})
}

func (a *App) mcpVersion() string {
	if v, ok := a.GetVersions()["zpui"].(string); ok {
		return v
	}
	return ""
}

// mcpTools — реестр инструментов агентов (полный контроль без опасного:
// никаких обновлений, удаления, телеметрии и аккаунта).
func (a *App) mcpTools() []mcpserver.Tool {
	obj := func(props map[string]interface{}, required ...string) map[string]interface{} {
		if props == nil {
			// Строгие MCP-клиенты (zod) требуют properties-объект: null в JSON
			// отвергается валидацией tools/list.
			props = map[string]interface{}{}
		}
		m := map[string]interface{}{"type": "object", "properties": props}
		if len(required) > 0 {
			m["required"] = required
		}
		return m
	}
	str := func(desc string) map[string]interface{} {
		return map[string]interface{}{"type": "string", "description": desc}
	}
	return []mcpserver.Tool{
		{Name: "get_status", Description: "Полный статус ZPUI: движок обхода (zapret), SOCKS-прокси, DNS, канал данных.", InputSchema: obj(nil)},
		{Name: "engine_start", Description: "Запустить движок обхода блокировок.", InputSchema: obj(nil)},
		{Name: "engine_stop", Description: "Остановить движок обхода блокировок.", InputSchema: obj(nil)},
		{Name: "engine_restart", Description: "Перезапустить движок обхода (остановка + запуск).", InputSchema: obj(nil)},
		{Name: "list_strategies", Description: "Список доступных стратегий движка с пометкой активной.", InputSchema: obj(nil)},
		{Name: "set_strategy", Description: "Переключить стратегию движка по имени файла.", InputSchema: obj(map[string]interface{}{
			"name": str("имя файла стратегии, например general (ALT13).bat"),
		}, "name")},
		{Name: "smart_get", Description: "Конфиг конструктора SMART-стратегии: whitelist-поля (googlevideo/youtube-web приёмы, repeats, disorder-позиции, blob'ы), hash, applied-проверка, последний балл и результаты тестов (freeze/video/доступность).", InputSchema: obj(nil)},
		{Name: "smart_set", Description: "Сохранить конфиг конструктора SMART (применение — отдельным шагом smart_apply). config — JSON-объект: googlevideo_recipe (v3|off), youtube_web_recipe (v3|v4|vA|off), googlevideo_repeats (1-30), youtube_repeats (1-30), disorder_positions (строка), blob_quic_fake/blob_http_fake/blob_discord_fake/blob_game_fake (bool), freeze_probe (bool). Неизвестные поля — ошибка.", InputSchema: obj(map[string]interface{}{
			"config": map[string]interface{}{"type": "object", "description": "whitelist-конфиг конструктора"},
			"apply":  map[string]interface{}{"type": "boolean", "description": "true — сразу применить (эквивалент smart_apply)"},
		}, "config")},
		{Name: "smart_apply", Description: "Применить конструктор SMART: регенерация файла general (ZPUI SMART).bat из текущего конфига + установка стратегии штатным механизмом. Ответ — applied-проверка (applied/reason/detail).", InputSchema: obj(nil)},
		{Name: "smart_tune_start", Description: "Запустить авто-тюнер SMART (асинхронно): аудит блокировок ключевых ресурсов, генерация кандидатов-мутаций конструктора, замеры волнами (до 3), само-коррекция, полностью автоматическое применение лучшего, DNS-рекомендация в режиме auto. Повторный запуск во время работы — ошибка. Прогресс — smart_tune_status, готовность в UI.", InputSchema: obj(nil)},
		{Name: "smart_tune_status", Description: "Статус авто-тюнера SMART: running, phase, phase_index/phases_total, progress (0-100), живой log, last_result (итог последнего прогона: config_before/config_after, blocked, blocks_remain, strategies_top, applied).", InputSchema: obj(nil)},
		{Name: "smart_tune_cancel", Description: "Отменить прогон авто-тюнера SMART в любой фазе (конфиг возвращается к стартовому).", InputSchema: obj(nil)},
		{Name: "run_autoselect", Description: "Запустить автоподбор стратегии (асинхронно). Результат — события автоподбора; статус потом через get_status.", InputSchema: obj(map[string]interface{}{
			"mode": map[string]interface{}{"type": "string", "enum": []string{"smart", "full", "game", "startup"}, "description": "smart — умный подбор (по умолчанию), full — полный прогон, game — игровой, startup — стартовый"},
		})},
		{Name: "lua_list", Description: "Список lua-файлов каталога <zapret>\\lua движка zapret2 (≥ 2.0.0): {available, files:[{name,size,modified,builtin}]}. builtin=true — файл из дистрибутива, удалять/перезаписывать нельзя.", InputSchema: obj(nil)},
		{Name: "lua_add", Description: "Добавить пользовательский .lua в каталог lua движка. Только .lua без путей, до 256 КБ; перезапись существующего файла запрещена (сначала lua_remove). Файл подхватывается стратегиями через %LUA% при следующем старте движка.", InputSchema: obj(map[string]interface{}{
			"name":    str("имя файла, например my-list.lua"),
			"content": str("полный текст lua-скрипта"),
		}, "name", "content")},
		{Name: "lua_remove", Description: "Удалить пользовательский .lua из каталога lua. Файлы дистрибутива (blobs.lua, zapret-lib.lua, zapret-antidpi.lua, wssize-*.lua) удалить нельзя.", InputSchema: obj(map[string]interface{}{
			"name": str("имя файла из lua_list"),
		}, "name")},
		{Name: "get_availability", Description: "История доступности ресурсов: стандартные/пользовательские/ключевые за период.", InputSchema: obj(map[string]interface{}{
			"hours": map[string]interface{}{"type": "integer", "description": "сколько часов назад (по умолчанию 24)"},
		})},
		{Name: "dns_enable", Description: "Включить или выключить замену DNS в системе.", InputSchema: obj(map[string]interface{}{
			"enabled": map[string]interface{}{"type": "boolean"},
		}, "enabled")},
		{Name: "proxy_enable", Description: "Включить или выключить локальный SOCKS5-прокси.", InputSchema: obj(map[string]interface{}{
			"enabled": map[string]interface{}{"type": "boolean"},
		}, "enabled")},
		{Name: "get_logs", Description: "Хвост журнала событий программы.", InputSchema: obj(map[string]interface{}{
			"lines": map[string]interface{}{"type": "integer", "description": "сколько строк (по умолчанию 50, максимум 500)"},
		})},
		{Name: "add_user_hosts", Description: "Добавить хосты в пользовательский список обхода (list-general-user.txt). Движок перечитывает список автоматически — рестарт не нужен.", InputSchema: obj(map[string]interface{}{
			"hosts": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "хосты для добавления"},
		}, "hosts")},
		{Name: "get_user_list", Description: "Текущий пользовательский список обхода (list-general-user.txt).", InputSchema: obj(nil)},
		{Name: "get_socks_status", Description: "Статус SOCKS5-прокси: включён, запущен, порт.", InputSchema: obj(nil)},
		{Name: "tgproxy_status", Description: "Статус и настройки прокси для Telegram (MTProto): запущен, порт, ссылка подключения.", InputSchema: obj(nil)},
		{Name: "tgproxy_start", Description: "Запустить прокси для Telegram.", InputSchema: obj(nil)},
		{Name: "tgproxy_stop", Description: "Остановить прокси для Telegram.", InputSchema: obj(nil)},
		{Name: "tgproxy_set", Description: "Настройки прокси для Telegram: порт, автозапуск, домен маскировки.", InputSchema: obj(map[string]interface{}{
			"port":            map[string]interface{}{"type": "integer", "description": "порт"},
			"auto_start":      map[string]interface{}{"type": "boolean", "description": "запускать вместе с программой"},
			"fake_tls_domain": str("домен маскировки (Fake TLS)"),
		})},
		{Name: "get_dns_config", Description: "Настройки замены DNS: включена ли, серверы и режим.", InputSchema: obj(nil)},
		{Name: "get_doh_suffixes", Description: "Суффикс-лист DNS-антиподмены (домены, резолвимые только через DoH): merged из builtin + server + user. Формат плагина: suffixes/hosts — один и тот же список.", InputSchema: obj(nil)},
		{Name: "dns_suffix_add", Description: "Добавить домен в пользовательскую часть суффикс-листа DNS-антиподмены (домены из списка резолвятся только через DoH). Записи builtin/server не меняются; список перекладывается в живой прокси без рестарта.", InputSchema: obj(map[string]interface{}{
			"domain": str("домен вида example.com — покрывает его и все сабдомены"),
		}, "domain")},
		{Name: "dns_suffix_remove", Description: "Убрать домен из пользовательской части суффикс-листа DNS-антиподмены. Записи builtin/server удалить нельзя (будет ошибка с указанием источника).", InputSchema: obj(map[string]interface{}{
			"domain": str("домен из user-части суффикс-листа"),
		}, "domain")},
		{Name: "add_doh_suffixes", Description: "Добавить домены в user-часть суффикс-листа антиподмены (формат плагина, зеркало add_user_hosts): suffixes (или hosts) — массив. Невалидный домен — ошибка; покрытые builtin/server и дубли — skipped. Применение мгновенное.", InputSchema: obj(map[string]interface{}{
			"suffixes": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "домены вида example.com"},
		}, "suffixes")},
		{Name: "remove_doh_suffixes", Description: "Убрать домены из user-части суффикс-листа антиподмены (формат плагина): suffixes (или hosts) — массив. builtin/server и отсутствующие — skipped, не удаляются.", InputSchema: obj(map[string]interface{}{
			"suffixes": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
		}, "suffixes")},
		{Name: "remove_user_hosts", Description: "Убрать хосты из пользовательского списка обхода.", InputSchema: obj(map[string]interface{}{
			"hosts": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
		}, "hosts")},
		{Name: "get_extension_info", Description: "Состояние браузерного плагина ZPUI: локальная и свежая версии, обновление, браузеры.", InputSchema: obj(nil)},
		{Name: "update_extension", Description: "Обновить браузерный плагин до выпуска на сервере и перерегистрировать в браузерах (ids — выбранные браузеры, пусто — где стоит). Прогресс — в приложении; после нужно перезапустить браузер.", InputSchema: obj(map[string]interface{}{
			"ids": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
		})},
		{Name: "check_resource", Description: "Проверка доступности URL с диагностикой блокировки (TCP/TLS/HTTP, тип блокировки, наличие в пользовательском списке).", InputSchema: obj(map[string]interface{}{
			"url": str("URL, например https://youtube.com"),
		}, "url")},
		{Name: "theme", Description: "Тема оформления приложения: активный пресет (light/dark/system/custom) и карта CSS-переменных активной темы (vars) — крась свой UI в стиле ZPUI.", InputSchema: obj(nil)},
		{Name: "tray_get_state", Description: "Состояние для трей-панели ZPUI-Tray: движок, стратегия, обновления, автозапуск, доступность, скорость, DNS/SOCKS/TG, язык и тема.", InputSchema: obj(nil)},
		{Name: "tray_action", Description: "Действие из трей-панели: engine (start/stop), dns/socks/tg (on/off), set_strategy (arg — имя файла), autostart, open, open_updates, restart_app, reinstall, full_reinstall, quit_simple, quit_full.", InputSchema: obj(map[string]interface{}{
			"name": str("действие: engine | dns | socks | tg | set_strategy | autostart | open | open_updates | restart_app | reinstall | full_reinstall | quit_simple | quit_full"),
			"arg":  str("аргумент действия: start/stop, on/off, имя стратегии; для quit_full — объект {confirm: bool}"),
		}, "name")},
		{Name: "tray_settings_set", Description: "Настройка из панели трея (вкладка «Управление»): lang (ru|en), sound, autostart, start_minimized, close_to_tray, auto_install_updates, socks_auto, tg_auto, power_saving (bool), check_interval (5m|10m|15m|30m). Читается обратно в tray_get_state.settings.", InputSchema: obj(map[string]interface{}{
			"key":   str("ключ: lang | sound | autostart | start_minimized | close_to_tray | auto_install_updates | socks_auto | tg_auto | power_saving | check_interval"),
			"value": map[string]interface{}{"description": "значение: boolean для тумблеров, строка для lang и check_interval"},
		}, "key")},
	}
}

func (a *App) mcpDispatch(name string, args map[string]interface{}) (interface{}, error) {
	switch name {
	case "get_status":
		return a.GetStatus(), nil
	case "engine_start":
		return a.ZapretStart(), nil
	case "engine_stop":
		return a.ZapretStop(), nil
	case "engine_restart":
		if res := a.ZapretStop(); isErrorResp(res) {
			return res, nil
		}
		return a.ZapretStart(), nil
	case "list_strategies":
		return a.GetStrategies(), nil
	case "set_strategy":
		n, _ := args["name"].(string)
		if n == "" {
			return nil, fmt.Errorf("аргумент name обязателен")
		}
		return a.SetStrategy(n), nil
	case "smart_get":
		return a.mcpSmartGet(), nil
	case "smart_set":
		return a.mcpSmartSet(args)
	case "smart_apply":
		return a.mcpSmartApply()
	case "smart_tune_start":
		return a.SmartTuneStart(), nil
	case "smart_tune_status":
		return a.SmartTuneStatus(), nil
	case "smart_tune_cancel":
		return a.SmartTuneCancel(), nil
	case "run_autoselect":
		mode, _ := args["mode"].(string)
		if mode == "" {
			mode = "smart"
		}
		switch mode {
		case "smart", "full", "game", "startup":
		default:
			return nil, fmt.Errorf("mode: smart | full | game | startup")
		}
		a.RunAutoSelectStream(mode, "", false, false, "")
		return map[string]interface{}{"started": true, "mode": mode}, nil
	case "lua_list":
		return a.LuaList(), nil
	case "lua_add":
		name, _ := args["name"].(string)
		content, _ := args["content"].(string)
		if name == "" || content == "" {
			return nil, fmt.Errorf("аргументы name и content обязательны")
		}
		return a.LuaAdd(name, content), nil
	case "lua_remove":
		name, _ := args["name"].(string)
		if name == "" {
			return nil, fmt.Errorf("аргумент name обязателен")
		}
		return a.LuaRemove(name), nil
	case "get_availability":
		hours := 24
		if v, ok := args["hours"].(float64); ok && v > 0 && v <= 720 {
			hours = int(v)
		}
		out := map[string]interface{}{}
		for _, typ := range []string{"standard", "user", "key"} {
			out[typ] = a.GetAvailabilityHistory(hours, typ)
		}
		return out, nil
	case "dns_enable":
		on, ok := args["enabled"].(bool)
		if !ok {
			return nil, fmt.Errorf("аргумент enabled обязателен (boolean)")
		}
		return a.SetDnsConfig(map[string]interface{}{"enabled": on}), nil
	case "proxy_enable":
		on, ok := args["enabled"].(bool)
		if !ok {
			return nil, fmt.Errorf("аргумент enabled обязателен (boolean)")
		}
		return a.SetSocksEnabled(on), nil
	case "get_logs":
		lines := 50
		if v, ok := args["lines"].(float64); ok && v > 0 && v <= 500 {
			lines = int(v)
		}
		return a.GetAllLogs("", lines, 0), nil
	case "add_user_hosts":
		hosts, ok := args["hosts"].([]interface{})
		if !ok || len(hosts) == 0 {
			return nil, fmt.Errorf("аргумент hosts обязателен (непустой массив)")
		}
		for _, h := range hosts {
			s, isStr := h.(string)
			if !isStr || !validMcpHost(s) {
				return nil, fmt.Errorf("некорректный хост: %v", h)
			}
		}
		return a.AddHostsToUserList(hosts), nil
	case "get_user_list":
		return a.getUserList(), nil
	case "get_socks_status":
		return a.GetSocksStatus(), nil
	case "check_resource":
		u, _ := args["url"].(string)
		if u == "" {
			return nil, fmt.Errorf("аргумент url обязателен")
		}
		return a.CheckResource(u), nil
	case "theme":
		return a.mcpTheme(), nil
	case "tgproxy_status":
		st := a.GetTgProxyStatus()
		if c, ok := a.GetTgProxyConfig().(map[string]interface{}); ok {
			for _, k := range []string{"port", "auto_start", "fake_tls_domain"} {
				if v, ok := c[k]; ok {
					st[k] = v
				}
			}
		}
		return st, nil
	case "tgproxy_start":
		return a.TgProxyStart(), nil
	case "tgproxy_stop":
		return a.TgProxyStop(), nil
	case "tgproxy_set":
		opts := map[string]interface{}{}
		if v, ok := args["port"].(float64); ok && v >= 1024 && v <= 65535 {
			opts["port"] = v
		}
		if v, ok := args["auto_start"].(bool); ok {
			opts["auto_start"] = v
		}
		if v, ok := args["fake_tls_domain"].(string); ok && v != "" {
			opts["fake_tls_domain"] = v
		}
		if len(opts) == 0 {
			return nil, fmt.Errorf("нет настроек: port | auto_start | fake_tls_domain")
		}
		return a.SetTgProxyConfig(opts), nil
	case "get_dns_config":
		return a.GetDnsConfig(), nil
	case "get_doh_suffixes":
		return a.mcpGetDohSuffixes(), nil
	case "add_doh_suffixes":
		items, ok := mcpSuffixListArg(args)
		if !ok {
			return nil, fmt.Errorf("аргумент suffixes обязателен (непустой массив; допустим ключ hosts)")
		}
		return a.mcpAddDohSuffixes(items)
	case "remove_doh_suffixes":
		items, ok := mcpSuffixListArg(args)
		if !ok {
			return nil, fmt.Errorf("аргумент suffixes обязателен (непустой массив; допустим ключ hosts)")
		}
		return a.mcpRemoveDohSuffixes(items)
	case "dns_suffix_add":
		d, _ := args["domain"].(string)
		if strings.TrimSpace(d) == "" {
			return nil, fmt.Errorf("аргумент domain обязателен")
		}
		return a.addUserPoisonSuffix(d), nil
	case "dns_suffix_remove":
		d, _ := args["domain"].(string)
		if strings.TrimSpace(d) == "" {
			return nil, fmt.Errorf("аргумент domain обязателен")
		}
		return a.removeUserPoisonSuffix(d), nil
	case "remove_user_hosts":
		hosts, ok := args["hosts"].([]interface{})
		if !ok || len(hosts) == 0 {
			return nil, fmt.Errorf("аргумент hosts обязателен (непустой массив)")
		}
		gone := map[string]bool{}
		for _, h := range hosts {
			if s, isStr := h.(string); isStr && validMcpHost(s) {
				gone[strings.TrimSpace(s)] = true
			}
		}
		if len(gone) == 0 {
			return nil, fmt.Errorf("нет корректных хостов")
		}
		cur := a.getUserList()
		keep := []string{}
		removed := 0
		for _, h := range cur["hosts"].([]string) {
			if gone[h] {
				removed++
				continue
			}
			keep = append(keep, h)
		}
		if res := a.SaveList("list-general-user.txt", strings.Join(keep, "\n")+"\n"); isErrorResp(res) {
			return res, nil
		}
		a.log.Info("lists", fmt.Sprintf("user list: removed %d hosts from plugin", removed))
		return map[string]interface{}{"removed": removed, "count": len(keep), "hosts": keep}, nil
	case "get_extension_info":
		return a.GetExtensionInfo(), nil
	case "update_extension":
		ids := []interface{}{}
		if v, ok := args["ids"].([]interface{}); ok {
			ids = v
		}
		return a.UpdateExtension(ids), nil
	case "tray_get_state":
		return a.mcpTrayState(), nil
	case "tray_action":
		return a.mcpTrayAction(args)
	case "tray_settings_set":
		return a.mcpTraySettingsSet(args)
	}
	return nil, fmt.Errorf("неизвестный инструмент: %s", name)
}

// validMcpHost — базовая проверка хоста для add_user_hosts: буквы/цифры,
// точки, дефисы, префикс «^» (синтаксис zapret: хост без сабдоменов).
var mcpHostRe = regexp.MustCompile(`^[A-Za-z0-9._^-]+$`)

func validMcpHost(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && len(s) <= 253 && mcpHostRe.MatchString(s)
}

// mcpTheme — payload инструмента theme: активный пресет темы оформления
// (config.theme: light/dark/system/custom) и карта CSS-переменных активной
// темы. custom — полный резолв активного слота themes.Store; system —
// разрешённая тема Windows; light/dark — пресет-карта. Ключи vars — имена
// CSS custom properties («--bg-page»), значения — готовые CSS-значения.
func (a *App) mcpTheme() map[string]interface{} {
	out := map[string]interface{}{"status": "ok"}
	switch a.cfg.GetTheme() {
	case "custom":
		act := a.themes.Active()
		if act == nil {
			out["preset"] = "light"
			out["resolved"] = "light"
			out["warning"] = "custom slot missing, light preset substituted"
			out["vars"] = themes.PresetVars("light")
			return out
		}
		vars, base := themes.ResolveCustom(act.Theme)
		out["preset"] = "custom"
		out["theme_id"] = act.ID
		out["theme_name"] = act.Name
		out["resolved"] = base
		out["vars"] = vars
	case "light", "dark":
		out["preset"] = a.cfg.GetTheme()
		out["resolved"] = a.cfg.GetTheme()
		out["vars"] = themes.PresetVars(a.cfg.GetTheme())
	default:
		sys := a.GetSystemTheme()
		out["preset"] = "system"
		out["resolved"] = sys
		out["vars"] = themes.PresetVars(sys)
	}
	return out
}

// ---------- биндинги модалки ----------

// GetMcpInfo — состояние MCP-сервера для модалки: тумблер, порт, ключ,
// готовый JSON-конфиг для агента, активные сессии.
func (a *App) GetMcpInfo() map[string]interface{} {
	c := a.cfg.GetMcpConfig()
	running := a.mcp != nil && a.mcp.Running()
	port := c.Port
	if running {
		port = a.mcp.Port()
	}
	sessions := []map[string]interface{}{}
	if a.mcp != nil {
		for _, s := range a.mcp.Sessions() {
			sessions = append(sessions, map[string]interface{}{
				"name":     s.Name,
				"addr":     s.Addr,
				"since":    s.Since.Format("02.01 15:04"),
				"last":     s.Last.Format("15:04:05"),
				"requests": s.Requests,
			})
		}
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
	cfg := map[string]interface{}{
		"mcpServers": map[string]interface{}{
			"zpui": map[string]interface{}{
				"url":     url,
				"headers": map[string]string{"Authorization": "Bearer " + c.Key},
			},
		},
	}
	cfgJSON, _ := json.MarshalIndent(cfg, "", "  ")
	lastErr := ""
	if a.mcp != nil {
		lastErr = a.mcp.LastError()
	}
	skillPath, err := mcpserver.MaterializeSkill(a.exeDir)
	if err != nil {
		a.log.Warn("mcp", "skill materialize: "+err.Error())
	}
	return okRespWithData(map[string]interface{}{
		"enabled":     !c.Disabled,
		"running":     running,
		"port":        port,
		"key":         c.Key,
		"url":         url,
		"config_json": string(cfgJSON),
		"sessions":    sessions,
		"last_error":  lastErr,
		"skill_path":  skillPath,
		"skill_dir":   filepath.Dir(skillPath),
	})
}

// OpenMcpSkillFolder — открыть папку скилла в проводнике с выделенным
// SKILL.md (POST /api/mcp/open-skill-folder).
func (a *App) OpenMcpSkillFolder() map[string]interface{} {
	path, err := mcpserver.MaterializeSkill(a.exeDir)
	if err != nil {
		a.log.Warn("mcp", "skill materialize: "+err.Error())
		return errResp(err.Error())
	}
	if err := executil.HiddenCmd("explorer.exe", "/select,", path).Start(); err != nil {
		return errResp(err.Error())
	}
	return okRespWithData(map[string]interface{}{"path": path})
}

// SetMcpEnabled — тумблер сервера (POST /api/mcp/enabled {on}).
func (a *App) SetMcpEnabled(on bool) map[string]interface{} {
	if err := a.cfg.SetMcpEnabled(on); err != nil {
		return errResp(err.Error())
	}
	if on {
		if err := a.mcpStart(); err != nil {
			m := okResp()
			m["warning"] = err.Error()
			return m
		}
	} else if a.mcp != nil {
		a.mcp.Stop()
	}
	a.log.Info("mcp", "enabled: "+map[bool]string{true: "on", false: "off"}[on])
	return okResp()
}

// SetMcpPort — порт сервера; работающий сервер перезапускается.
func (a *App) SetMcpPort(port int) map[string]interface{} {
	if port < 1 || port > 65535 {
		return errResp("порт должен быть 1..65535")
	}
	if port == a.cfg.GetMcpConfig().Port {
		return okResp()
	}
	if err := a.cfg.SetMcpPort(port); err != nil {
		return errResp(err.Error())
	}
	if a.mcp != nil && a.mcp.Running() {
		if err := a.mcpStart(); err != nil {
			m := okResp()
			m["warning"] = err.Error()
			return m
		}
	}
	return okResp()
}

// RegenerateMcpKey — новый ключ: старые конфиги агентов сразу перестают
// работать, сессии сбрасываются.
func (a *App) RegenerateMcpKey() map[string]interface{} {
	key := a.cfg.RegenerateMcpKey()
	if a.mcp != nil {
		a.mcp.ClearSessions()
	}
	a.log.Info("mcp", "key regenerated")
	return okRespWithData(map[string]interface{}{"key": key})
}

// ---------- жизненный цикл ----------

// mcpStart — запуск с авто-сдвигом порта +10 при занятости (до 10 попыток),
// выбранный порт сохраняется в config.json.
func (a *App) mcpStart() error {
	if a.mcp == nil {
		a.mcp = a.buildMcpServer()
	}
	port := a.cfg.GetMcpConfig().Port
	try := port
	var err error
	for i := 0; i < 10; i++ {
		if err = a.mcp.Start(try); err == nil {
			break
		}
		try += 10
	}
	if err != nil {
		a.log.Warn("mcp", "start failed: "+err.Error())
		return err
	}
	if try != port {
		_ = a.cfg.SetMcpPort(try)
		a.log.Info("mcp", "port "+strconv.Itoa(port)+" busy, moved to "+strconv.Itoa(try))
	}
	return nil
}

// startMcp — стартовый хук: сервер работает всегда (решение владельца
// 06.12), кроме явного opt-out тумблером (mcp.disabled). Ключи (агентский
// и компонентов) генерируются при первом чтении конфига.
func (a *App) startMcp() {
	if _, err := mcpserver.MaterializeSkill(a.exeDir); err != nil {
		a.log.Warn("mcp", "skill materialize: "+err.Error())
	}
	if !a.cfg.GetMcpEnabled() {
		return
	}
	_ = a.mcpStart()
}
