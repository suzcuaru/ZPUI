package app

import (
	"fmt"

	"zpui/internal/traybridge"
)

// Мост панели трея (спека 2026-12-07-tray-smarttune-foldin, T1): named-pipe
// сервер в главном ZPUI.exe, диспетчер — тонкая маршрутизация на те же
// обработчики, что питают MCP tray-инструменты (без дублирования логики).
// Ответы — те же JSON-shape, что у MCP content[0].text.

// TrayBridgeDispatch — диспетчер моста (реюз mcpTrayState/mcpTrayAction/
// mcpTraySettingsSet); метода ровно три — контракт PROTOCOL.md §4.
func (a *App) TrayBridgeDispatch(method string, args map[string]interface{}) (interface{}, error) {
	switch method {
	case "get_state":
		return a.mcpTrayState(), nil
	case "action":
		return a.mcpTrayAction(args)
	case "settings_set":
		return a.mcpTraySettingsSet(args)
	}
	return nil, fmt.Errorf("неизвестный метод: %s", method)
}

// startTrayBridge — запуск pipe-сервера моста (рядом с mcp-сервером).
func (a *App) startTrayBridge() {
	a.trayBridgeSrv = traybridge.NewServer(traybridge.BridgePipeName,
		func(line []byte) []byte {
			return traybridge.HandleBridgeLine(a.TrayBridgeDispatch, line)
		}, func(level, msg string) {
			a.log.Warn("tray", msg)
		})
	a.trayBridgeSrv.Run()
}
