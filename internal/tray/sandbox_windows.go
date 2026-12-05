//go:build windows

package tray

import (
	"os"
	"path/filepath"
	"runtime"
)

// Песочница панели трея: ZPUI.exe -tray-panel-test открывает панель с
// фейковыми данными без админа, БД и движка. Клик вне — закрытие; выход —
// кнопки выхода/«Перезапустить приложение»; чип «Мини-панель» (только в
// песочнице) переключает compact-режим.

type sandboxController struct{}

func (sandboxController) GetCachedResourcePercent() int  { return 87 }
func (sandboxController) ShowWindow()                    {}
func (sandboxController) ToggleWindow()                  {}
func (sandboxController) CloseApp()                      {}
func (sandboxController) HasZPUIUpdateAvailable() bool   { return false }
func (sandboxController) HasZapretUpdateAvailable() bool { return true }
func (sandboxController) StartTrayUpdate(string)         {}
func (sandboxController) EngineState() string            { return "running" }
func (sandboxController) EngineStrategy() string         { return "general (ALT13)" }
func (sandboxController) StartEngine()                   {}
func (sandboxController) StopEngine()                    {}
func (sandboxController) RestartAppTray()                { procPostQuitMessage.Call(0) }
func (sandboxController) Strategies() []Strategy {
	return []Strategy{
		{Name: "general (ALT13)", Filename: "general (ALT13).bat", Current: true, Score: 87.4, HasScore: true},
		{Name: "general (ALT2)", Filename: "general (ALT2).bat", Current: false, Score: 92.1, HasScore: true},
		{Name: "general (ALT6)", Filename: "general (ALT6).bat", Current: false},
		{Name: "general (ALT9)", Filename: "general (ALT9).bat", Current: false, Score: 64, HasScore: true},
	}
}
func (sandboxController) ApplyStrategy(string) error { return nil }
func (sandboxController) AutostartEnabled() bool     { return true }
func (sandboxController) ToggleAutostart() error     { return nil }
func (sandboxController) TrafficSpeed() (float64, float64) {
	return 1_610_000, 228_000
}
func (sandboxController) ResolvedTheme() string { return "dark" }

func (sandboxController) TrayDashboard() Dashboard {
	mk := func(seed int) []float64 {
		pts := make([]float64, 48)
		for i := range pts {
			if (i+seed)%17 == 3 {
				pts[i] = -1
				continue
			}
			pts[i] = float64(60 + (40+i*seed*7)%38)
		}
		return pts
	}
	return Dashboard{
		Series: []DashSeries{
			{ID: "standard", Points: mk(1), Pct: 86, OK: 36, Total: 42},
			{ID: "key", Points: mk(2), Pct: 90, OK: 19, Total: 21},
			{ID: "user", Points: mk(3), Pct: 88, OK: 7, Total: 8},
		},
		Engine: DashService{On: true, Detail: "general (ALT13) · 87"},
		DNS:    DashService{On: true, Detail: "Cloudflare"},
		Socks:  DashService{On: false},
		Tg:     DashService{On: true},
	}
}

func (sandboxController) DnsOn() bool   { return true }
func (sandboxController) SocksOn() bool { return false }
func (sandboxController) TgOn() bool    { return true }

func (sandboxController) DnsSetEnabled(bool) error   { return nil }
func (sandboxController) ProxySetEnabled(bool) error { return nil }
func (sandboxController) TgSetEnabled(bool) error    { return nil }

// sandbox Quit: закрывает окно панели и завершает процесс.
func (sandboxController) Quit() { procPostQuitMessage.Call(0) }

func (a *App) sandboxDataPath() string {
	return filepath.Join(os.TempDir(), "zpui-tray-panel-sandbox")
}

// RunPanelSandbox — вход режима отладки панели. Блокирует поток, пока панель
// не закроют (ESC/клик вне/кнопка Выход); тогда main завершает процесс.
func RunPanelSandbox(version string) error {
	runtime.LockOSThread()

	a := New(nil, nil, sandboxController{}, version, nil)
	a.sandbox = true

	pt, ok := getCursorPos()
	if !ok {
		pt = point{X: 200, Y: 200}
	}
	a.anchor = pt

	return a.Run()
}
