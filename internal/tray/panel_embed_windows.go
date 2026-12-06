//go:build windows

package tray

import _ "embed"

//go:embed assets/index.html
var panelHTML string

//go:embed assets/mcp-tray-client.js
var panelClientJS string

// PanelHTML — HTML панели (тот же embed, что ест host-режим): единый
// источник вёрстки для тонкого клиента cmd/trayapp (ZPUI-Tray.exe).
func PanelHTML() string { return panelHTML }

// PanelClientJS — MCP-адаптер панели: в Tray.exe (без window.chrome.webview
// протокола) сам опрашивает MCP-сервер ZPUI и раздаёт действия.
func PanelClientJS() string { return panelClientJS }
