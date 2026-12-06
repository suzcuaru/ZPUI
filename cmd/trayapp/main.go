// ZPUI-Tray — тонкий клиент трея (спеки
// Документы/Задачи/2026-12-05-tray-thin-client.md и
// Документы/Задачи/2026-12-06-tray-plugin-redesign.md).
// Отдельное малое приложение: иконка в трее + панель 350×450 (embed —
// internal/tray PanelHTML, либо стенд -panel-url), живёт в трее даже когда
// ZPUI закрыт. Данные и действия — через локальный MCP-сервер ZPUI
// (127.0.0.1:<порт>/mcp, Bearer-ключ из config.json); офлайн — панель
// «ZPUI не запущен» с запуском ZPUI и выходом трея.

package main

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"io/fs"
	"log/slog"
	"runtime/debug"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	wailswindows "github.com/wailsapp/wails/v2/pkg/options/windows"
	winsys "golang.org/x/sys/windows"

	"zpui/internal/tray"

	"github.com/wailsapp/go-webview2/webviewloader"
)

//go:embed all:assets
var assetsFS embed.FS

const windowTitle = "ZPUI-Tray"

// Окно трея — ровно 350×450 (спека tray-plugin-redesign, DisableResize).
const panelW, panelH = 350, 450

// flPanelURL — стенд разработки: панель грузится с URL, а не из embed
// (точка MCP подмешивается в query — см. panelHandler).
var flPanelURL = flag.String("panel-url", "", "загрузить панель с URL стенда разработки вместо embed")

func main() {
	exePath, err := os.Executable()
	if err != nil {
		return
	}
	exeDir := filepath.Dir(exePath)
	flag.Parse()

	log := newTrayLog(exeDir)
	redirectNativeLogs(exeDir)
	// Крах до строки «starting» (WebView2/иконка/паника) не должен быть
	// молчаливым: лог раньше мьютекса, recover на весь цикл окна.
	defer func() {
		if r := recover(); r != nil {
			log.Error("trayapp: panic", "detail", fmt.Sprintf("%v\n%s", r, debug.Stack()))
		}
	}()
	log.Info("trayapp: boot", "exe", exePath)

	// Вторая иконка в трее недопустима: один экземпляр трея на сеанс
	// (мьютекс — общий контракт с базовым треем ZPUI, handoff).
	if alreadyRunning() {
		log.Info("trayapp: already running - exit")
		return
	}

	cfg := loadTrayConfig(exeDir)
	conn := NewConnector(cfg.mcpPort(), cfg.mcpToken())
	host := newApp(exeDir, cfg, log)

	iconData, err := fs.ReadFile(assetsFS, "assets/appicon.ico")
	if err != nil {
		log.Warn("trayapp: icon asset missing", "error", err.Error())
	}
	app := &uiApp{conn: conn, host: host, cfg: cfg, log: log, panelURL: strings.TrimSpace(*flPanelURL)}
	app.icon = newTrayIcon(app, cfg.Language, iconData, log)

	stub, err := fs.Sub(assetsFS, "assets")
	if err != nil {
		log.Error("trayapp: assets fs", "error", err.Error())
		return
	}

	log.Info("trayapp: starting", "mcp", conn.Endpoint(), "key", cfg.mcpToken() != "")

	// Собственный preflight: та же нативная функция лоадера, что зовёт Wails
	// в PreflightChecks. Если процесс валит именно она — в лог попадает место.
	wvVer, wvErr := webviewloader.GetAvailableCoreWebView2BrowserVersionString("")
	if wvErr != nil {
		log.Warn("trayapp: webview2 probe error", "detail", wvErr.Error())
	} else {
		log.Info("trayapp: webview2 runtime", "version", wvVer)
	}

	err = wails.Run(&options.App{
		Title:     windowTitle,
		Width:     panelW,
		Height:    panelH,
		Frameless: true,
		// Панель — не диалог: ресайз и крест не нужны (закрытие — иконка/клик вне).
		DisableResize:     true,
		StartHidden:       true,
		HideWindowOnClose: true,
		// Фон = фон панели тёмной темы: без вспышки до первой отрисовки.
		BackgroundColour: &options.RGBA{R: 0x14, G: 0x14, B: 0x18, A: 0xff},
		AssetServer: &assetserver.Options{
			// injectedFS: index.html отдаётся С __TRAY_MCP (статический
			// stub перехватывал / раньше Handler — панель вечно офлайн).
			Assets: injectedFS{
				inner: stub,
				index: func() []byte {
					return []byte(trayMcpHTML(cfg.mcpPort(), cfg.mcpToken()))
				},
			},
			Handler: app.panelHandler(),
		},
		Logger:     wailsLogAdapter{log},
		OnStartup:  app.onStartup(),
		OnShutdown: app.onShutdown,
		Bind:       []interface{}{host},
		Windows: &wailswindows.Options{
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			// Дефолт Wails — %APPDATA%\<имя exe> (= «...\ZPUI-Tray.exe», путь
			// с расширением файла) — WebView2 с ним падает сразу (exit 1,
			// browser process exited). Явный изолированный профиль.
			WebviewUserDataPath: webviewUserDataPath(),
		},
	})
	log.Info("trayapp: window exited", "err", err != nil)
	if err != nil {
		log.Error("trayapp: wails", "error", err.Error())
	}
}


// wailsLogAdapter — мост slog → Wails logger.Logger: внутренние ошибки
// Wails (WebView2, preflight, frontend) больше не уходят в невидимый stdout.
type wailsLogAdapter struct{ l *slog.Logger }

func (w wailsLogAdapter) Print(m string)   { w.l.Info("wails " + m) }
func (w wailsLogAdapter) Trace(m string)   {}
func (w wailsLogAdapter) Debug(m string)   {}
func (w wailsLogAdapter) Info(m string)    { w.l.Info("wails " + m) }
func (w wailsLogAdapter) Warning(m string) { w.l.Warn("wails " + m) }
func (w wailsLogAdapter) Error(m string)   { w.l.Error("wails " + m) }
func (w wailsLogAdapter) Fatal(m string)   { w.l.Error("wails FATAL " + m) }

// webviewUserDataPath — профиль WebView2 тонкого клиента: изолированная
// папка в %LOCALAPPDATA%\ZPUI-Tray (как у основного приложения —
// %LOCALAPPDATA%\ZPUI). Дефолт Wails непригоден: %APPDATA%\ZPUI-Tray.exe.
func webviewUserDataPath() string {
	p := filepath.Join(os.Getenv("LOCALAPPDATA"), "ZPUI-Tray", "WebView2")
	_ = os.MkdirAll(p, 0o755)
	return p
}

// mutexKeepAlive — handle мьютекса держится до конца процесса: закрытие
// последнего handle уничтожает объект, и проверка «уже запущен» перестаёт
// работать (наблюдалось 06.12: два экземпляра ZPUI-Tray.exe).
var mutexKeepAlive winsys.Handle

// alreadyRunning — именованный мьютекс единственного экземпляра трея
// (имя — общий контракт internal/tray.TrayInstanceMutex, handoff базового
// трея ZPUI снимает свою иконку по его появлению).
func alreadyRunning() bool {
	name, _ := winsys.UTF16PtrFromString(tray.TrayInstanceMutex)
	h, err := winsys.CreateMutex(nil, false, name)
	if h != 0 {
		mutexKeepAlive = h
	}
	return err == winsys.ERROR_ALREADY_EXISTS
}

// newTrayLog — файловый slog тонкого клиента (logs/tray.log рядом с exe).
func newTrayLog(exeDir string) *slog.Logger {
	dir := filepath.Join(exeDir, "logs")
	_ = os.MkdirAll(dir, 0o755)
	f, err := os.OpenFile(filepath.Join(dir, "tray.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return slog.New(slog.NewTextHandler(f, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

// ── uiApp: связка окна Wails, иконки трея и MCP-опроса ──

type uiApp struct {
	conn     *Connector
	host     *App
	cfg      trayConfig
	log      *slog.Logger
	icon     *trayIcon
	panelURL string
	ctx      context.Context
	mu       sync.Mutex
	hwnd     uintptr
	visib    bool
}



// applyPanelToolWindowStyle — панель вне панели задач и alt-tab.
func applyPanelToolWindowStyle(hwnd uintptr) {
	const gwlExstyle = ^uintptr(19) // GWL_EXSTYLE = -20
	const wsExToolWindow = 0x00000080
	const wsExAppWindow = 0x00040000
	ex, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExstyle)
	procSetWindowLongPtrW.Call(hwnd, gwlExstyle, (ex&^wsExAppWindow)|wsExToolWindow)
}

// redirectNativeLogs — stdout/stderr (windowsgui: невидимые хендлы) и std
// log.go в файл: туда падают Printf/log.Fatal нативного go-webview2 и
// стектрейсы крэшей WebView2 — иначе смерть окна немая.
func redirectNativeLogs(exeDir string) {
	dir := filepath.Join(exeDir, "logs")
	_ = os.MkdirAll(dir, 0o755)
	f, err := os.OpenFile(filepath.Join(dir, "native.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	os.Stdout = f
	os.Stderr = f
	log.SetOutput(f)
}

func (a *uiApp) onStartup() func(context.Context) {
	return func(ctx context.Context) {
		a.ctx = ctx
		a.host.setContext(ctx)
		go a.watchHWND()
		go func() {
			if err := a.icon.run(); err != nil {
				a.log.Warn("trayapp: icon loop stopped", "error", err.Error())
			}
		}()
		// Опрос для тултипа иконки. Панель опрашивает MCP сама
		// (mcp-tray-client.js) — свой интервал и свой офлайн-бэкофф.
		go a.conn.Run(ctx, a.onState())
	}
}

func (a *uiApp) onState() func(bool, json.RawMessage) {
	return func(online bool, st json.RawMessage) {
		a.icon.applyTip(st, online)
	}
}

func (a *uiApp) onShutdown(ctx context.Context) {
	err := ctx.Err()
	a.log.Warn("trayapp: shutdown called", "ctx_err", err)
	a.hidePanel()
	a.icon.removeIcon()
}

// watchHWND — HWND окна Wails (панель) появляется после создания окна;
// ищем по заголовку до готовности.
func (a *uiApp) watchHWND() {
	for i := 0; i < 100; i++ {
		if hwnd := a.ensureHWND(); hwnd != 0 {
			a.log.Info("trayapp: panel window found", "hwnd", hwnd)
			// Панель не должна появляться в панели задач и alt-tab:
			// TOOLWINDOW ставим и APPWINDOW снимаем, повторяем при каждом
			// показе (владелец 06.12: миниатюра всё равно появлялась).
			applyPanelToolWindowStyle(hwnd)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	a.log.Warn("trayapp: panel window not found", "title", windowTitle)
}

func (a *uiApp) ensureHWND() uintptr {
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

func (a *uiApp) showPanelAt(pt point) {
	h := a.ensureHWND()
	if h == 0 {
		return
	}
	layoutPanelNear(h, pt, panelW, panelH)
	applyPanelToolWindowStyle(h)
	a.mu.Lock()
	a.visib = true
	a.mu.Unlock()
	a.icon.refreshHookRect()
}

func (a *uiApp) hidePanel() {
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

func (a *uiApp) togglePanel() {
	a.mu.Lock()
	visib := a.visib
	a.mu.Unlock()
	if visib {
		a.hidePanel()
		return
	}
	pt, ok := getCursorPos()
	if !ok {
		return
	}
	a.showPanelAt(pt)
}

// panelHandler — раздаёт панель и MCP-адаптер, пробрасывая точку MCP
// (порт+ключ из config.json). С флагом -panel-url корень отдаёт 302 на
// стенд разработки, добавляя в query mcpPort/mcpToken (те же значения, что
// в режиме embed инжектятся в window.__TRAY_MCP); клиентский скрипт
// mcp-tray-client.js раздаётся всегда из embed.
func (a *uiApp) panelHandler() http.Handler {
	html := trayMcpHTML(a.cfg.mcpPort(), a.cfg.mcpToken())
	js := tray.PanelClientJS()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.Trim(r.URL.Path, "/") {
		case "", "index.html":
			if a.panelURL != "" {
				http.Redirect(w, r, withMcpQuery(a.panelURL, a.cfg.mcpPort(), a.cfg.mcpToken()), http.StatusFound)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store, must-revalidate")
			_, _ = io.WriteString(w, html)
		case "mcp-tray-client.js":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = io.WriteString(w, js)
		default:
			http.NotFound(w, r)
		}
	})
}

// withMcpQuery — добавляет (или перезаписывает) в URL стенда query-параметры
// точки MCP; протокол парсинга панели — window.__TRAY_MCP / URL-параметры.
func withMcpQuery(rawURL string, port int, token string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	q.Set("mcpPort", strconv.Itoa(port))
	q.Set("mcpToken", token)
	u.RawQuery = q.Encode()
	return u.String()
}

// trayMcpHTML — панель с инжектом window.__TRAY_MCP перед клиентским
// скриптом: явный режим 'mcp' (в Wails window.chrome.webview есть, детект
// по его отсутствию не сработал бы) + актуальные порт и Bearer-ключ.
func trayMcpHTML(port int, token string) string {
	cfg := fmt.Sprintf(`<script>window.__TRAY_MCP={mode:'mcp',port:%d,token:%q};</script>`, port, token)
	html := tray.PanelHTML()
	// Инжект перед ПЕРВЫМ <script>: работает и для старого HTML (якорь
	// mcp-tray-client.js), и для React-бандла (модульный script в конце
	// body исполняется после парсинга — __TRAY_MCP уже определён).
	if i := strings.Index(html, "<script"); i >= 0 {
		return html[:i] + cfg + html[i:]
	}
	return strings.Replace(html, "<head>", "<head>"+cfg, 1)
}
