package main

// App — Wails-биндинги ZPUI-Tray.exe (имя типа = пространство window.go.main.App,
// панель зовёт биндинги именно оттуда). Нужны только офлайн-действиям панели
// (MCP недоступен — ZPUI закрыт, HTTP-командовать некому) и выходу трея.
// Формат ответов — тот же, что у основного приложения (okResp/errResp).

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"syscall"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"

	"zpui/internal/executil"
)

// zpuiMutexName — именованный мьютекс единственного экземпляра ZPUI
// (internal/singleinstance); имя — стабильный контракт между процессами.
const zpuiMutexName = "Local\\ZPUI-Instance-Mutex"

type App struct {
	exeDir string
	cfg    trayConfig
	log    *slog.Logger
	ctx    context.Context
}

func newApp(exeDir string, cfg trayConfig, log *slog.Logger) *App {
	return &App{exeDir: exeDir, cfg: cfg, log: log}
}

func (a *App) setContext(ctx context.Context) { a.ctx = ctx }

func okResp() map[string]interface{} {
	return map[string]interface{}{"status": "ok"}
}

func errResp(msg string) map[string]interface{} {
	return map[string]interface{}{"error": msg}
}

func okRespWithData(data map[string]interface{}) map[string]interface{} {
	res := map[string]interface{}{"status": "ok"}
	for k, v := range data {
		res[k] = v
	}
	return res
}

// zpuiRunning — живой ли ZPUI по его instance-мьютексу.
func zpuiRunning() bool {
	name, _ := windows.UTF16PtrFromString(zpuiMutexName)
	h, err := windows.CreateMutex(nil, false, name)
	if h != 0 {
		windows.CloseHandle(h)
	}
	return err == windows.ERROR_ALREADY_EXISTS
}

// LaunchZPUI — запуск ZPUI.exe (путь из конфига или рядом с треем).
// Уже запущенный ZPUI не трогаем: повторный спавн подхватывает
// singleinstance-диалог «закрыть и перезапустить?» — не то, что нужно кнопке.
func (a *App) LaunchZPUI() map[string]interface{} {
	path := a.cfg.zpuiPath(a.exeDir)
	if _, err := os.Stat(path); err != nil {
		return errResp("ZPUI.exe не найден: " + path)
	}
	if zpuiRunning() {
		return okRespWithData(map[string]interface{}{"running": true})
	}
	cmd := executil.HiddenCmd(path)
	if err := cmd.Start(); err != nil {
		return errResp(err.Error())
	}
	_ = cmd.Process.Release()
	a.log.Info("trayapp: launched "+path, "path", path)
	return okRespWithData(map[string]interface{}{"path": path})
}

// QuitTray — выход тонкого клиента (иконка и окно закрываются, ZPUI не трогается).
func (a *App) QuitTray() map[string]interface{} {
	if a.ctx != nil {
		go wailsruntime.Quit(a.ctx)
	}
	return okResp()
}

// RestartZPUI — жёстко перезапустить ZPUI (taskkill + запуск), работает
// даже когда MCP-коннекта нет (панель офлайн; владелец 06.12).
func (a *App) RestartZPUI() map[string]interface{} {
	kill := exec.Command("taskkill", "/IM", "ZPUI.exe", "/F")
	kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = kill.Run()
	go func() {
		time.Sleep(800 * time.Millisecond)
		a.LaunchZPUI()
	}()
	return map[string]interface{}{"ok": true}
}

// CloseZPUI — закрыть ZPUI (taskkill), движок/службу не трогает.
func (a *App) CloseZPUI() map[string]interface{} {
	kill := exec.Command("taskkill", "/IM", "ZPUI.exe", "/F")
	kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = kill.Run()
	return map[string]interface{}{"ok": true}
}
