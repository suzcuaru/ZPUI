package main

// trayConfig — только то, что тонкий клиент читает из config.json ZPUI
// (лежит рядом с ZPUI-Tray.exe). Файл только читается, не пишется.

import (
	"encoding/json"
	"os"
	"path/filepath"

	"zpui/internal/config"
)

type trayConfig struct {
	Language string `json:"language"`
	Mcp struct {
		Enabled bool   `json:"enabled"`
		Port    int    `json:"port"`
		Key     string `json:"key"`
	} `json:"mcp"`
	Tray struct {
		ZpuiPath string `json:"zpui_path"`
	} `json:"tray"`
}

func loadTrayConfig(exeDir string) trayConfig {
	var c trayConfig
	b, err := os.ReadFile(filepath.Join(exeDir, "config.json"))
	if err == nil {
		_ = json.Unmarshal(b, &c)
	}
	return c
}

func (c trayConfig) mcpPort() int {
	if c.Mcp.Port > 0 && c.Mcp.Port <= 65535 {
		return c.Mcp.Port
	}
	return config.McpDefaultPort
}

// zpuiPath — путь к основному приложению: явный override из конфига
// (tray.zpui_path) или ZPUI.exe рядом с треем (одна папка установки).
func (c trayConfig) zpuiPath(exeDir string) string {
	if c.Tray.ZpuiPath != "" {
		return c.Tray.ZpuiPath
	}
	return filepath.Join(exeDir, "ZPUI.exe")
}
