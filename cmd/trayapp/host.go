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
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"zpui/internal/executil"
	"zpui/internal/zsvc"
)

// zpuiMutexName — именованный мьютекс единственного экземпляра ZPUI
// (internal/singleinstance); имя — стабильный контракт между процессами.
const zpuiMutexName = "Local\\ZPUI-Instance-Mutex"

// fullExitServiceTimeout — гард ожидания стопа службы ZPUI (тот же, что в
// internal/app FullExit: graceful-стоп сам ограничен 10 с + запас).
const fullExitServiceTimeout = 15 * time.Second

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

// FullExitZPUI — нативный «Выключить всё» без MCP (владелец 06.12: кнопки
// панели должны отрабатывать даже при отсутствии связи): стоп службы ZPUI
// (watchdog иначе оживит winws через ~30 с) → стоп службы движка (SCM) →
// taskkill winws2/winws/ZPUI. Асинхронно — UI кнопки не ждёт.
func (a *App) FullExitZPUI() map[string]interface{} {
	a.log.Info("trayapp: full exit ZPUI requested")
	go a.fullExitZPUI()
	return map[string]interface{}{"ok": true}
}

func (a *App) fullExitZPUI() {
	if installed, err := zsvc.IsInstalled(); err == nil && installed {
		done := make(chan struct{})
		go func() {
			defer close(done)
			if err := zsvc.Stop(); err != nil {
				a.log.Warn("trayapp: full exit: stop service: " + err.Error())
			}
		}()
		select {
		case <-done:
		case <-time.After(fullExitServiceTimeout):
			a.log.Warn("trayapp: full exit: service stop timed out — continuing")
		}
	}
	for _, name := range []string{"winws2", "zapret"} {
		stopSystemService(name)
	}
	for _, exe := range []string{"winws2.exe", "winws.exe", "ZPUI.exe"} {
		kill := exec.Command("taskkill", "/IM", exe, "/F")
		kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := kill.Run(); err != nil {
			a.log.Debug("trayapp: taskkill " + exe + ": " + err.Error())
		}
	}
}

// stopSystemService — остановка службы движка через SCM, best-effort
// (копия логики internal/app/app_exit.go: службы может не быть).
func stopSystemService(name string) {
	m, err := mgr.Connect()
	if err != nil {
		return
	}
	defer m.Disconnect()
	s, err := m.OpenService(name)
	if err != nil {
		return
	}
	defer s.Close()
	st, err := s.Query()
	if err != nil {
		return
	}
	if st.State != svc.Stopped {
		_, _ = s.Control(svc.Stop)
	}
}
