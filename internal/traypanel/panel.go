//go:build windows

// Package traypanel — host панели трея внутри ZPUI.exe (спека
// 2026-12-07-tray-smarttune-foldin, T1/T2): ZPUI.exe --traypanel запускает
// ТОЛЬКО окно панели (350×450, frameless, StartHidden, HideWindowOnClose) —
// второй процесс того же exe. Данные — named pipe мост (internal/traybridge,
// window.go.traybridge.TrayBridge вместо MCP HTTP); управление — control-pipe
// \\.\pipe\zpui-tray-panel (toggle/show/hide/quit от иконки в главном exe).
// Панель переживает смерть приложения (DetachedCmd-спавн): офлайн-режим с
// LaunchZPUI, восстановление моста — без перезапуска панели (R4).
package traypanel

import (
	"context"
	"embed"
	"fmt"
	"io"
	"io/fs"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	wailswindows "github.com/wailsapp/wails/v2/pkg/options/windows"

	"zpui/internal/executil"
	"zpui/internal/traybridge"
)

//go:embed all:assets
var assetsFS embed.FS

// Окно панели — ровно 350×450 (без ресайза и креста: закрытие — клик вне).
const (
	panelW = 350
	panelH = 450

	windowTitle = "ZPUI-Tray"

	// panelInstanceMutex — единственный экземпляр панели на сеанс; по нему
	// иконка в главном exe решает «pipe-toggle или спавн», keepalive-хэндл
	// держится до конца процесса (ловушка 06.12: закрытый handle уничтожает
	// объект — два экземпляра).
	panelInstanceMutex = `Local\ZPUI-Tray-Panel`

	// bridgeDownExitAfter — мост недоступен дольше этого И окно скрыто →
	// процесс панели завершается (видимая панель остаётся в офлайн-виде).
	bridgeDownExitAfter = 60 * time.Second

	// bridgeProbeEvery — такт lifecycle-опроса моста (фронт опрашивает сам
	// через биндинги 200 мс; хосту достаточно редкого пинга).
	bridgeProbeEvery = 15 * time.Second
)

// panelApp — состояние окна (hwnd/видимость/якорь) и контекст Wails.
type panelApp struct {
	log *slog.Logger

	bridge *traybridge.TrayBridge
	srv    *traybridge.Server

	ctx context.Context

	mu     sync.Mutex
	hwnd   uintptr
	visib  bool
	anchor point

	bridgeOKAt time.Time
}

// Run — точка входа ветки --traypanel (main.go). Возврат = процесс панели
// завершён (Wails-окно закрыто/quit).
func Run() int {
	exePath, err := os.Executable()
	if err != nil {
		return 1
	}
	exeDir := filepath.Dir(exePath)

	appLog := newPanelLog(exeDir)
	redirectNativeLogs(exeDir)
	defer func() {
		if r := recover(); r != nil {
			appLog.Error("traypanel: panic", "detail", fmt.Sprintf("%v\n%s", r, debug.Stack()))
		}
	}()

	// Не takes AppID "ZPUI": панель — отдельное окно, в таскбаре её нет.
	executil.SetProcessAppID("ZPUI-Tray")

	if !acquirePanelMutex() {
		appLog.Info("traypanel: already running - exit")
		return 0
	}
	appLog.Info("traypanel: boot", "exe", exePath)

	app := &panelApp{log: appLog, bridgeOKAt: time.Now()}
	app.bridge = traybridge.NewTrayBridge(func() { app.quit() }, func() { app.hidePanel() })
	app.srv = traybridge.NewServer(traybridge.PanelPipeName, app.controlHandler,
		func(level, msg string) { appLog.Warn(msg) })

	stub, err := fs.Sub(assetsFS, "assets")
	if err != nil {
		appLog.Error("traypanel: assets fs", "error", err.Error())
		return 1
	}

	err = wails.Run(&options.App{
		Title:             windowTitle,
		Width:             panelW,
		Height:            panelH,
		Frameless:         true,
		DisableResize:     true,
		StartHidden:       true,
		HideWindowOnClose: true,
		// Фон = фон панели тёмной темы: без вспышки до первой отрисовки.
		BackgroundColour: &options.RGBA{R: 0x14, G: 0x14, B: 0x18, A: 0xff},
		AssetServer: &assetserver.Options{
			Assets: stub,
		},
		Logger:     wailsLogAdapter{appLog},
		OnStartup:  app.onStartup(),
		OnShutdown: app.onShutdown,
		Bind:       []interface{}{app.bridge},
		Windows: &wailswindows.Options{
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			// Дефолт Wails непригоден (путь с именем exe-файла валит WebView2):
			// изолированный профиль, общий с прежним ZPUI-Tray.exe.
			WebviewUserDataPath: webviewUserDataPath(),
		},
	})
	if err != nil {
		appLog.Error("traypanel: wails", "error", err.Error())
		return 1
	}
	return 0
}

func (a *panelApp) onStartup() func(context.Context) {
	return func(ctx context.Context) {
		a.ctx = ctx
		a.bridge.SetContext(ctx)
		go a.watchHWND()
		go func() {
			if err := a.runHookThread(); err != nil {
				a.log.Warn("traypanel: hook thread stopped", "error", err.Error())
			}
		}()
		go a.srv.Run()
		go a.bridgeWatchdog()
	}
}

func (a *panelApp) onShutdown(ctx context.Context) {
	a.hidePanel()
	a.srv.Stop()
}

func (a *panelApp) quit() {
	if a.ctx != nil {
		go func() {
			time.Sleep(200 * time.Millisecond)
			wailsruntime.Quit(a.ctx)
		}()
	}
}

// bridgeWatchdog — lifecycle (R4): мост жив → мостOK; мёртв дольше
// bridgeDownExitAfter И окно скрыто → процесс панели завершается (иконка
// главного exe перезапустит панель по следующему ПКМ). Видимая панель при
// мёртвом мосте остаётся: фронт сам показывает офлайн-вью, восстановление
// pipe → снова online без перезапуска.
func (a *panelApp) bridgeWatchdog() {
	for {
		time.Sleep(bridgeProbeEvery)
		if _, err := traybridge.Call(traybridge.BridgePipeName, traybridge.StateRequest(), 5*time.Second); err == nil {
			a.mu.Lock()
			a.bridgeOKAt = time.Now()
			a.mu.Unlock()
			continue
		}
		a.mu.Lock()
		down := time.Since(a.bridgeOKAt) > bridgeDownExitAfter
		vis := a.visib
		a.mu.Unlock()
		if down && !vis {
			a.log.Warn("traypanel: bridge down too long, hidden panel - exiting")
			a.quit()
			return
		}
	}
}

// controlHandler — команды control-pipe (toggle/show/hide/quit).
func (a *panelApp) controlHandler(line []byte) []byte {
	cmd, x, y, err := traybridge.ParsePanelCommand(line)
	if err != nil {
		return []byte(`{"ok":false,"error":"` + err.Error() + `"}`)
	}
	switch cmd {
	case "toggle":
		a.mu.Lock()
		vis := a.visib
		a.mu.Unlock()
		if vis {
			a.hidePanel()
		} else {
			a.showAt(int32(x), int32(y))
		}
	case "show":
		a.showAt(int32(x), int32(y))
	case "hide":
		a.hidePanel()
	case "quit":
		a.quit()
	}
	return []byte(`{"ok":true}`)
}

// showAt — показать панель у точки (якорь — курсор на иконке из главного
// exe; 0,0 — взять текущий курсор). Якорь же — зона LL-хука «клик по иконке
// не считается внешним».
func (a *panelApp) showAt(x, y int32) {
	h := a.ensureHWND()
	if h == 0 {
		return
	}
	pt := point{X: x, Y: y}
	if x == 0 && y == 0 {
		cur, ok := getCursorPos()
		if !ok {
			return
		}
		pt = cur
	}
	a.mu.Lock()
	a.anchor = pt
	a.mu.Unlock()
	layoutPanelNear(h, pt, panelW, panelH)
	applyPanelToolWindowStyle(h)
	a.mu.Lock()
	a.visib = true
	a.mu.Unlock()
	a.refreshHookRect()
}

func (a *panelApp) hidePanel() {
	a.mu.Lock()
	visib := a.visib
	h := a.hwnd
	a.mu.Unlock()
	if !visib || h == 0 {
		return
	}
	hideWindow(h)
	a.mu.Lock()
	a.visib = false
	a.mu.Unlock()
}

// watchHWND — HWND окна Wails появляется после создания окна; ищем по
// заголовку до готовности.
func (a *panelApp) watchHWND() {
	for i := 0; i < 100; i++ {
		if hwnd := a.ensureHWND(); hwnd != 0 {
			a.log.Info("traypanel: panel window found", "hwnd", hwnd)
			applyPanelToolWindowStyle(hwnd)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	a.log.Warn("traypanel: panel window not found", "title", windowTitle)
}

func (a *panelApp) ensureHWND() uintptr {
	a.mu.Lock()
	h := a.hwnd
	a.mu.Unlock()
	if h != 0 {
		return h
	}
	r, _, _ := procFindWindowW.Call(0, utf16Ptr(windowTitle))
	if r == 0 {
		return 0
	}
	a.mu.Lock()
	a.hwnd = r
	a.mu.Unlock()
	return r
}

// ── логи и хелперы (порт cmd/trayapp) ──

// newPanelLog — файловый slog панели (logs/tray.log рядом с exe).
func newPanelLog(exeDir string) *slog.Logger {
	dir := filepath.Join(exeDir, "logs")
	_ = os.MkdirAll(dir, 0o755)
	f, err := os.OpenFile(filepath.Join(dir, "tray.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return slog.New(slog.NewTextHandler(f, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

// redirectNativeLogs — stdout/stderr (windowsgui: невидимые хендлы) и std
// log в файл: туда падают Printf нативного go-webview2 и стектрейсы крэшей
// WebView2 — иначе смерть окна немая.
func redirectNativeLogs(exeDir string) {
	dir := filepath.Join(exeDir, "logs")
	_ = os.MkdirAll(dir, 0o755)
	f, err := os.OpenFile(filepath.Join(dir, "tray-native.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	os.Stdout = f
	os.Stderr = f
	log.SetOutput(f)
}

// wailsLogAdapter — мост slog → Wails logger.Logger.
type wailsLogAdapter struct{ l *slog.Logger }

func (w wailsLogAdapter) Print(m string)   { w.l.Info("wails " + m) }
func (w wailsLogAdapter) Trace(m string)   {}
func (w wailsLogAdapter) Debug(m string)   {}
func (w wailsLogAdapter) Info(m string)    { w.l.Info("wails " + m) }
func (w wailsLogAdapter) Warning(m string) { w.l.Warn("wails " + m) }
func (w wailsLogAdapter) Error(m string)   { w.l.Error("wails " + m) }
func (w wailsLogAdapter) Fatal(m string)   { w.l.Error("wails FATAL " + m) }

// webviewUserDataPath — профиль WebView2 панели: изолированная папка в
// %LOCALAPPDATA%\ZPUI-Tray (общая с прежним ZPUI-Tray.exe). Дефолт Wails
// (%APPDATA%\<имя exe>) валит WebView2 сразу.
func webviewUserDataPath() string {
	p := filepath.Join(os.Getenv("LOCALAPPDATA"), "ZPUI-Tray", "WebView2")
	_ = os.MkdirAll(p, 0o755)
	return p
}
