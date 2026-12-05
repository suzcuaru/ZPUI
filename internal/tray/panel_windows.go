//go:build windows

package tray

import (
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

//go:embed assets/index.html
var panelHTML string

// loadPanelHTML — HTML панели: дисковый ассет компонента tray
// (<install>\components\tray\index.html, R11), если файл есть и валиден;
// иначе embed-фолбэк.
func (a *App) loadPanelHTML() string {
	exe, err := os.Executable()
	if err != nil {
		return panelHTML
	}
	return panelHTMLFromDir(filepath.Join(filepath.Dir(exe), "components", "tray"))
}

func panelHTMLFromDir(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil || !validPanelHTML(data) {
		return panelHTML
	}
	return string(data)
}

func validPanelHTML(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	lower := strings.ToLower(string(data))
	return strings.Contains(lower, "<html") || strings.Contains(lower, "<!doctype html")
}

// mouseHookProc — глобальный LL-хук мыши: закрывает панель по клику вне её
// клиентской области (окно панели не активируемое, foreground не меняется).
// Позицию берём GetCursorPos'ом, а не из MSLLHOOKSTRUCT — чтобы не таскать
// uintptr→pointer конверсию в хуке.
var mouseHookProc = syscall.NewCallback(func(nCode int, wp, lp uintptr) uintptr {
	if nCode >= 0 && hookTarget != 0 {
		switch uint32(wp) {
		case wmLButtonDown, wmRButtonDown, mButtonDown, xButtonDown:
			if pt, ok := getCursorPos(); ok && !hookClickInside(pt) {
				postMessage(hookTarget, wmOutsideClick, 0, 0)
			}
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, uintptr(int32(nCode)), wp, lp)
	return r
})

var (
	hookTarget uintptr
	hookRect   rect
	hookZone   rect
	hookMu     sync.Mutex
)

// hookClickInside — клик по панели или по иконке трея не считается «внешним»
// (клик по иконке обрабатывает тумблер onTrayMouse).
func hookClickInside(pt point) bool {
	hookMu.Lock()
	defer hookMu.Unlock()
	return ptInRect(hookRect, pt) || ptInRect(hookZone, pt)
}

func (a *App) installHook() {
	if a.mouseHook != 0 {
		return
	}
	h, _, _ := procSetWindowsHookExW.Call(whMouseLL, mouseHookProc, 0, 0)
	a.mouseHook = h

	cr, _ := clientRectScreen(a.hwnd)
	hookMu.Lock()
	hookTarget = a.hwnd
	hookRect = cr
	hookZone = a.hoverZone()
	hookMu.Unlock()
}

func (a *App) refreshHookRect() {
	if a.mouseHook == 0 {
		return
	}
	cr, ok := clientRectScreen(a.hwnd)
	if !ok {
		return
	}
	hookMu.Lock()
	hookRect = cr
	hookMu.Unlock()
}

func (a *App) removeHook() {
	if a.mouseHook == 0 {
		return
	}
	procUnhookWindowsHookEx.Call(a.mouseHook)
	a.mouseHook = 0
	hookMu.Lock()
	hookTarget = 0
	hookMu.Unlock()
}

// initPanel создаёт WebView2 в окне панели. Блокирует поток, пока идёт
// создание (внутри Embed качается цикл сообщений); при недоступном рантайме
// остаётся в вечном пампе — трей при этом продолжает работать. Панель
// прогревается на старте приложения: к клику по иконке страница уже готова.
func (a *App) initPanel() {
	p := edge.NewChromium()
	p.SetErrorCallback(func(err error) { a.logf("webview: %v", err) })
	if a.sandbox {
		// Песочница не должна трогать профиль основного окна.
		p.DataPath = a.sandboxDataPath()
	} else if dir, err := os.UserCacheDir(); err == nil {
		// Свой профиль в пользовательском %LOCALAPPDATA%: папка установки
		// (Program Files) для WebView2 не writable, а профиль основного окна
		// (AppData\ZPUI) занят другим окружением.
		p.DataPath = filepath.Join(dir, "ZPUI", "tray-panel")
	}
	p.MessageCallback = func(message string, _ *edge.ICoreWebView2, _ *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		a.panelMessage(message)
	}
	a.panel = p
	t0 := time.Now()
	if !p.Embed(a.hwnd) {
		return
	}
	a.logf("panel: webview embedded in %s", time.Since(t0).Round(time.Millisecond))
	a.panelReady = true
	a.panelScale = windowScale(a.hwnd)
	roundCorners(a.hwnd)
	p.SetBackgroundColour(0x14, 0x14, 0x18, 0xff)
	if !a.sandbox {
		a.statePath = a.panelStatePath()
		a.lastState = loadPanelState(a.statePath)
	}
	p.NavigateToString(a.loadPanelHTML())
}

// ── Кэш состояния панели (память + диск): мгновенный показ из последнего
// снимка, свежие данные подтягиваются сразу после открытия. ──

func (a *App) panelStatePath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "ZPUI", stateFile)
}

func loadPanelState(path string) map[string]interface{} {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var st map[string]interface{}
	if json.Unmarshal(b, &st) != nil {
		return nil
	}
	return st
}

func writePanelState(path string, st map[string]interface{}) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".part"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// persistState — запись кэша на диск без блокировки tray-потока (маршалинг
// маленький, файл пишется в фоне; параллельные записи схлопываются).
func (a *App) persistState() {
	st := a.lastState
	if st == nil || a.statePath == "" {
		return
	}
	if !a.stateSaving.CompareAndSwap(false, true) {
		return
	}
	path := a.statePath
	go func() {
		defer a.stateSaving.Store(false)
		_ = writePanelState(path, st)
	}()
}

// pendingFresh — есть свежий клик по иконке, сделанный до готовности панели.
func (a *App) pendingFresh() bool {
	return !a.pendingAt.IsZero() && time.Since(a.pendingAt) <= pendingTTL
}

func (a *App) clearPending() { a.pendingAt = time.Time{} }

func (a *App) stopHideTimer() {
	if a.hideTimer != nil {
		a.hideTimer.Stop()
		a.hideTimer = nil
	}
}

// showMenu — меню ПКМ (WebView2-окно в стиле приложения) возле иконки трея.
// Клик до готовности WebView не теряется: панель откроется, как только
// страница прогрузится (pendingTTL). Контент уже применён из кэша — окно
// рисуется мгновенно, без пустого кадра.
func (a *App) showMenu(pt point) {
	if !a.panelReady || !a.pageReady {
		a.pendingShow = pt
		a.pendingAt = time.Now()
		return
	}
	a.clearPending()
	a.stopHideTimer()
	a.anchor = pt
	a.panelMode = modeFull
	a.view = viewMenu
	t0 := time.Now()
	first := !a.firstShow
	a.panel.Eval("window.__panel.setMode('menu')")
	a.layoutPanel(menuW, a.menuH, pt)
	a.panel.Eval("window.__panel.shown(true)")
	a.firstShow = true
	a.pushState()
	a.installHook()
	if first {
		a.logf("panel: menu shown in %s", time.Since(t0).Round(time.Millisecond))
	}
}

func (a *App) showMini(pt point) {
	// Hover-превью по умолчанию выключено (tray-menu-rework): мини-панель
	// доступна только в песочнице или при сборке с HoverPanelEnabled=true.
	if !a.sandbox && !HoverPanelEnabled {
		return
	}
	if !a.panelReady || !a.pageReady {
		return
	}
	a.clearPending()
	a.stopHideTimer()
	a.anchor = pt
	a.panelMode = modeMini
	a.layoutPanel(miniW, miniH, pt)
	a.panel.Eval("window.__panel.setMode('mini')")
	a.panel.Eval("window.__panel.shown(true)")
	a.pushState()
	a.installHook()
}

func (a *App) hidePanel() {
	if a.panelMode == modeHidden {
		return
	}
	a.panelMode = modeHidden
	a.removeHook()
	if a.panel != nil && a.pageReady {
		a.panel.Eval("window.__panel.shown(false)")
	}
	a.stopHideTimer()
	// Реальное скрытие — после fade-out (hideFade), на tray-потоке
	// (панель — STA COM: трогать её из таймерной горутины нельзя).
	a.hideTimer = time.AfterFunc(hideFade, func() {
		postMessage(a.hwnd, wmHidePanel, 0, 0)
	})
}

// finishHide — фактическое скрытие окна панели (wmHidePanel, tray-поток).
// modeFull в момент срабатывания — показ успел отменить скрытие.
func (a *App) finishHide() {
	if a.panelMode != modeHidden {
		return
	}
	showWindow(a.hwnd, swHide)
	if a.panel != nil {
		a.panel.Hide()
	}
}

// layoutPanel ставит панель возле точки-якоря (иконка трея), не вылезая за
// рабочую область монитора; в песочнице — по центру экрана.
func (a *App) layoutPanel(w, h int, pt point) {
	sc := a.panelScale
	W := int32(float64(w) * sc)
	H := int32(float64(h) * sc)

	var x, y int32
	if a.sandbox {
		mi := monitorWorkArea(pt)
		if mi.CbSize == 0 {
			x, y = 100, 100
		} else {
			x = mi.RcWork.Left + (mi.RcWork.Right-mi.RcWork.Left-W)/2
			y = mi.RcWork.Top + (mi.RcWork.Bottom-mi.RcWork.Top-H)/2
		}
	} else {
		mi := monitorWorkArea(pt)
		if mi.CbSize == 0 {
			x = pt.X - W + int32(24*sc)
			y = pt.Y - H - int32(14*sc)
		} else {
			wa := mi.RcWork
			x = pt.X - W + int32(24*sc)
			if x+W > wa.Right-8 {
				x = wa.Right - 8 - W
			}
			if x < wa.Left+8 {
				x = wa.Left + 8
			}
			y = pt.Y - H - int32(14*sc)
			if y < wa.Top+8 {
				y = pt.Y + int32(26*sc) // таскбар сверху: панель под курсором
			}
			if y+H > wa.Bottom-8 {
				y = wa.Bottom - 8 - H
			}
		}
	}

	showWindow(a.hwnd, swShowNoActivate)
	setWindowPos(a.hwnd, x, y, W, H, swpNoActivate|swpShowWindow)
	if a.panel != nil {
		a.panel.Resize()
		// WebView2 создавался на скрытом окне и его дочерние окна остались
		// невидимыми: после показа окна включаем видимость контроллера явно.
		a.panel.Show()
	}
	a.refreshHookRect()
}

// pushState отправляет свежий снимок состояния в HTML панели и обновляет кэш.
func (a *App) pushState() {
	if !a.pageReady || a.panel == nil {
		return
	}
	st := a.buildState()
	a.applyPanelTheme(st)
	a.lastState = st
	a.persistState()
	a.evalApply(st)
}

// evalApply применяет снимок состояния к HTML панели (панель может быть
// скрытой: контент готовится до показа окна).
func (a *App) evalApply(st map[string]interface{}) {
	if a.panel == nil {
		return
	}
	b, err := json.Marshal(st)
	if err != nil {
		return
	}
	js := strings.NewReplacer("\u2028", "\\u2028", "\u2029", "\\u2029").Replace(string(b))
	a.panel.Eval("window.__panel.apply(" + js + ")")
	a.lastPush = time.Now()
}

// applyPanelTheme — фон WebView под resolved-тему: до первой отрисовки HTML
// окно не должно мигать цветом чужой темы.
func (a *App) applyPanelTheme(st map[string]interface{}) {
	th, _ := st["theme"].(string)
	if th != "light" {
		th = "dark"
	}
	if th == a.panelTheme {
		return
	}
	a.panelTheme = th
	if th == "light" {
		a.panel.SetBackgroundColour(0xE9, 0xED, 0xF3, 0xff)
	} else {
		a.panel.SetBackgroundColour(0x14, 0x14, 0x18, 0xff)
	}
}
