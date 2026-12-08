// Package traybridge — локальный IPC панели трея с приложением (спека
// 2026-12-07-tray-smarttune-foldin, R2): два named pipe вместо MCP HTTP.
//
//	\\.\pipe\zpui-tray-bridge — сервер в главном ZPUI.exe, клиент в панели:
//	  данные и действия (get_state / action / settings_set). Ответы — те же
//	  JSON-shape, что у MCP-инструментов tray_get_state/tray_action/
//	  tray_settings_set (content[0].text) — диспетчер реюзует обработчики
//	  mcpTray* из internal/app без дублирования логики.
//	\\.\pipe\zpui-tray-panel — сервер в панели, клиент в главном приложении:
//	  управление окном (toggle/show/hide/quit).
//
// Формат обеих труб: newline-delimited JSON (одна строка запроса — одна
// строка ответа), один roundtrip на соединение. Без токенов: локальная
// сессия, доступ ограничен DACL (SYSTEM + администраторы).
package traybridge

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// BridgePipeName — канал данных (сервер в главном приложении).
const BridgePipeName = `\\.\pipe\zpui-tray-bridge`

// PanelPipeName — канал управления (сервер в процессе панели).
const PanelPipeName = `\\.\pipe\zpui-tray-panel`

// Dispatch — тонкий диспетчер данных моста. Реализуется internal/app
// (реюз mcpTrayState/mcpTrayAction/mcpTraySettingsSet); ответ — JSON-карта
// того же shape, что у MCP-инструментов.
type Dispatch func(method string, args map[string]interface{}) (interface{}, error)

// bridgeRequest — строка запроса канала данных.
type bridgeRequest struct {
	Method string                 `json:"method"`
	Args   map[string]interface{} `json:"args,omitempty"`
}

// HandleBridgeLine — разбор одной строки запроса и ответ (готовая JSON-строка
// без '\n'). Ошибка диспетчера → {"error":"..."} — тот же контракт, что у
// MCP-инструментов (фронт проверяет поле error). Портабельная функция —
// покрыта тестами без реальной системы.
func HandleBridgeLine(d Dispatch, line []byte) []byte {
	var req bridgeRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return respErr("bad request: " + err.Error())
	}
	switch req.Method {
	case "get_state":
	case "action", "settings_set":
		if req.Args == nil {
			req.Args = map[string]interface{}{}
		}
	default:
		return respErr("неизвестный метод: " + req.Method)
	}
	res, err := d(req.Method, req.Args)
	if err != nil {
		return respErr(err.Error())
	}
	b, err := json.Marshal(res)
	if err != nil {
		return respErr(err.Error())
	}
	return b
}

func respErr(msg string) []byte {
	b, _ := json.Marshal(map[string]string{"error": msg})
	return b
}

// StateRequest / ActionRequest / SettingsRequest — сборщики строк запроса
// канала данных (клиентская сторона — панель).
func StateRequest() []byte { return []byte(`{"method":"get_state"}`) }

func ActionRequest(name string, arg interface{}) []byte {
	args := map[string]interface{}{"name": name}
	if arg != nil && arg != "" {
		args["arg"] = arg
	}
	return mustJSON(map[string]interface{}{"method": "action", "args": args})
}

func SettingsRequest(key string, value interface{}) []byte {
	return mustJSON(map[string]interface{}{"method": "settings_set", "args": map[string]interface{}{"key": key, "value": value}})
}

// ParseValue — значение настройки приходит строкой (фронт сериализует не-строки
// сам): JSON-текст («true», «5», '{"confirm":true}') разворачивается в
// значение, не-JSON — трактуется как плоская строка. Только для settings_set:
// его обработчик ждёт bool/string.
func ParseValue(v string) interface{} {
	s := strings.TrimSpace(v)
	if s == "" {
		return ""
	}
	if s[0] == '{' || s[0] == '[' || s[0] == '"' {
		var parsed interface{}
		if json.Unmarshal([]byte(s), &parsed) == nil {
			return parsed
		}
		return v
	}
	switch strings.ToLower(s) {
	case "true":
		return true
	case "false":
		return false
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return v
}

// ParseArg — аргумент действия: строка уходит дословно (имя стратегии,
// 'on'/'off', 'zapret'), разворачивается только JSON-объект (quit_full
// {confirm:true}). Числа/булевы НЕ coerсятся: «123» — это имя, не число.
func ParseArg(v string) interface{} {
	s := strings.TrimSpace(v)
	if s != "" && (s[0] == '{' || s[0] == '[') {
		var parsed interface{}
		if json.Unmarshal([]byte(s), &parsed) == nil {
			return parsed
		}
	}
	return v
}

// ── протокол канала управления (панель) ──

type panelCommand struct {
	Cmd string  `json:"cmd"`
	X   float64 `json:"x,omitempty"`
	Y   float64 `json:"y,omitempty"`
}

// PanelToggle / PanelShow / PanelHide / PanelQuit — сборщики команд панели.
// Координаты — точка курсора (якорь показа); 0,0 — панель сама возьмёт курсор.
func PanelToggle(x, y int32) []byte {
	return mustJSON(panelCommand{Cmd: "toggle", X: float64(x), Y: float64(y)})
}
func PanelShow(x, y int32) []byte {
	return mustJSON(panelCommand{Cmd: "show", X: float64(x), Y: float64(y)})
}
func PanelHide() []byte { return mustJSON(panelCommand{Cmd: "hide"}) }
func PanelQuit() []byte { return mustJSON(panelCommand{Cmd: "quit"}) }

// ParsePanelCommand — разбор строки команды (серверная сторона — панель).
func ParsePanelCommand(line []byte) (cmd string, x, y float64, err error) {
	var pc panelCommand
	if err := json.Unmarshal(line, &pc); err != nil {
		return "", 0, 0, fmt.Errorf("bad command: %w", err)
	}
	switch pc.Cmd {
	case "toggle", "show", "hide", "quit":
	default:
		return "", 0, 0, fmt.Errorf("неизвестная команда: %s", pc.Cmd)
	}
	return pc.Cmd, pc.X, pc.Y, nil
}

func mustJSON(v interface{}) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte(`{"error":"marshal"}`)
	}
	return b
}
