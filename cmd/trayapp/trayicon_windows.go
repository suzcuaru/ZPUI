//go:build windows

package main

// Иконка трея тонкого клиента: своё message-only окно-приёмник событий
// Shell_NotifyIcon, LL-хук мыши (закрытие панели кликом вне её) и позиция
// панели возле курсора. Образец — internal/tray (host-трей ZPUI).

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"zpui/internal/tray"
)

const (
	wmTrayCallback = 0x8000 + 1 // WM_APP+1: события мыши на иконке
	wmOutsideClick = 0x8000 + 3 // WM_APP+3: клик вне панели (из LL-хука)
	wmDestroy      = 0x0002

	swHide = 0

	swpNoActivate = 0x0010
	swpShowWindow = 0x0040
	swRestore     = 9

	nimAdd    = 0
	nimModify = 1
	nimDelete = 2

	nifMessage = 1
	nifIcon    = 2
	nifTip     = 4

	monitorDefaultToNearest = 2

	whMouseLL = 14

	// HWND_TOPMOST = (HWND)-1, HWND_MESSAGE = (HWND)-3
	hwndTopmost = ^uintptr(0)
	hwndMessage = ^uintptr(2)

	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmRButtonDown = 0x0204
	wmRButtonUp   = 0x0205
	mButtonDown   = 0x0207
	xButtonDown   = 0x020B

	trayClassName = "ZPUITrayApp"
)

type point struct{ X, Y int32 }

type rect struct{ Left, Top, Right, Bottom int32 }

type msg struct {
	Hwnd     uintptr
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       point
	lPrivate uint32
}

type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  uintptr
	LpszClassName uintptr
	HIconSm       uintptr
}

type monitorInfo struct {
	CbSize    uint32
	RcMonitor rect
	RcWork    rect
	DwFlags   uint32
}

type notifyIconData struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         [16]byte
}

var (
	modUser32  = syscall.NewLazyDLL("user32.dll")
	modShell32 = syscall.NewLazyDLL("shell32.dll")
	modKernel  = syscall.NewLazyDLL("kernel32.dll")

	procRegisterClassExW    = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW     = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW      = modUser32.NewProc("DefWindowProcW")
	procGetMessageW         = modUser32.NewProc("GetMessageW")
	procTranslateMessage    = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW    = modUser32.NewProc("DispatchMessageW")
	procPostQuitMessage     = modUser32.NewProc("PostQuitMessage")
	procGetCursorPos        = modUser32.NewProc("GetCursorPos")
	procGetWindowRect       = modUser32.NewProc("GetWindowRect")
	procGetDpiForWindow     = modUser32.NewProc("GetDpiForWindow")
	procGetSystemMetrics    = modUser32.NewProc("GetSystemMetrics")
	procMonitorFromPoint    = modUser32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW     = modUser32.NewProc("GetMonitorInfoW")
	procSetWindowPos        = modUser32.NewProc("SetWindowPos")
	procShowWindow          = modUser32.NewProc("ShowWindow")
	procIsWindowVisible     = modUser32.NewProc("IsWindowVisible")
	procSetForegroundWindow = modUser32.NewProc("SetForegroundWindow")
	procGetWindowLongPtrW  = modUser32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW = modUser32.NewProc("SetWindowLongPtrW")
	procFindWindowW         = modUser32.NewProc("FindWindowW")
	procSetWindowsHookExW   = modUser32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx = modUser32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx      = modUser32.NewProc("CallNextHookEx")
	procPostMessageW        = modUser32.NewProc("PostMessageW")
	procDestroyIcon         = modUser32.NewProc("DestroyIcon")
	procGetModuleHandleW    = modKernel.NewProc("GetModuleHandleW")
	procShellNotifyIcon     = modShell32.NewProc("Shell_NotifyIconW")
)

func getModuleHandle() uintptr {
	h, _, _ := procGetModuleHandleW.Call(0)
	return h
}

func utf16Ptr(s string) uintptr {
	p, _ := syscall.UTF16PtrFromString(s)
	return uintptr(unsafe.Pointer(p))
}

func postMessage(hwnd uintptr, m uint32, wp, lp uintptr) {
	procPostMessageW.Call(hwnd, uintptr(m), wp, lp)
}

func getCursorPos() (point, bool) {
	var pt point
	ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	return pt, ok != 0
}

func getWindowRect(hwnd uintptr) (rect, bool) {
	var r rect
	ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	return r, ok != 0
}

func monitorWorkArea(pt point) monitorInfo {
	mi := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	hmon, _, _ := procMonitorFromPoint.Call(uintptr(*(*uint64)(unsafe.Pointer(&pt))), monitorDefaultToNearest)
	if hmon == 0 {
		return mi
	}
	ok, _, _ := procGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi)))
	if ok == 0 {
		mi.CbSize = 0
	}
	return mi
}

func windowScaleDPI(hwnd uintptr) float64 {
	dpi, _, _ := procGetDpiForWindow.Call(hwnd)
	if dpi == 0 {
		return 1.0
	}
	return float64(dpi) / 96.0
}

func ptInRect(r rect, pt point) bool {
	return pt.X >= r.Left && pt.X < r.Right && pt.Y >= r.Top && pt.Y < r.Bottom
}

func inflateRect(r rect, dx, dy int32) rect {
	return rect{r.Left - dx, r.Top - dy, r.Right + dx, r.Bottom + dy}
}

// trayWndProcPtr / activeTrayIcon — WndProc должен быть callback'ом уровня
// пакета (Go-замыкание в syscall.NewCallback тоже допустимо, но единый
// экземпляр трея в процессе — тот же контракт, что у internal/tray).
var activeTrayIcon *trayIcon

var trayWndProcPtr = syscall.NewCallback(trayWndProc)

func trayWndProc(hwnd, m, wp, lp uintptr) uintptr {
	t := activeTrayIcon
	if t != nil {
		switch m {
		case uintptr(wmTrayCallback):
			t.onTrayMouse(uint32(lp))
		case uintptr(wmOutsideClick):
			t.app.hidePanel()
		case uintptr(wmDestroy):
			t.removeIcon()
			t.unhook()
			procPostQuitMessage.Call(0)
		}
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, m, wp, lp)
	return r
}

// ── LL-хук мыши: закрытие панели кликом вне её клиентской области ──

var (
	hookHandle uintptr
	hookMu     sync.Mutex
	hookRect   rect
	hookZone   rect
	hookTarget uintptr
)

var mouseHookProc = syscall.NewCallback(func(nCode int, wp, lp uintptr) uintptr {
	if nCode >= 0 && hookTarget != 0 {
		switch uint32(wp) {
		case wmLButtonDown, wmRButtonDown, mButtonDown, xButtonDown:
			// «Внешний клик» значим только при видимой панели: при скрытой
			// ложный wmOutsideClick глушил последующие клики.
			t := activeTrayIcon
			if t != nil {
				t.app.mu.Lock()
				visib := t.app.visib
				t.app.mu.Unlock()
				if pt, ok := getCursorPos(); ok && visib && !clickInsidePanel(pt) {
					postMessage(hookTarget, wmOutsideClick, 0, 0)
				}
			}
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, uintptr(int32(nCode)), wp, lp)
	return r
})

// clickInsidePanel — клик по панели или по иконке трея не считается «внешним».
func clickInsidePanel(pt point) bool {
	hookMu.Lock()
	defer hookMu.Unlock()
	return ptInRect(hookRect, pt) || ptInRect(hookZone, pt)
}

func installHook() {
	hookMu.Lock()
	defer hookMu.Unlock()
	if hookHandle != 0 {
		return
	}
	h, _, _ := procSetWindowsHookExW.Call(whMouseLL, mouseHookProc, 0, 0)
	hookHandle = h
}

func (t *trayIcon) unhook() {
	hookMu.Lock()
	defer hookMu.Unlock()
	if hookHandle != 0 {
		procUnhookWindowsHookEx.Call(hookHandle)
		hookHandle = 0
	}
	hookTarget = 0
}

func (t *trayIcon) refreshHookRect() {
	h := t.app.ensureHWND()
	if h == 0 {
		return
	}
	cr, ok := getWindowRect(h)
	if !ok {
		return
	}
	hookMu.Lock()
	hookTarget = t.hwnd
	hookRect = cr
	hookZone = inflateRect(rect{t.hoverPt.X, t.hoverPt.Y, t.hoverPt.X, t.hoverPt.Y},
		int32(24*t.scale()), int32(24*t.scale()))
	hookMu.Unlock()
}

// ── trayIcon ──

type trayIcon struct {
	app      *uiApp
	log      *slog.Logger
	lang     string
	iconData []byte

	hwnd    uintptr
	hicon   uintptr
	hoverPt point

	mu sync.Mutex
}

func newTrayIcon(app *uiApp, lang string, iconData []byte, log *slog.Logger) *trayIcon {
	return &trayIcon{app: app, log: log, lang: lang, iconData: iconData}
}

func (t *trayIcon) scale() float64 { return windowScaleDPI(t.hwnd) }

// run — поток трея: message-only окно + иконка + хук + цикл сообщений.
// Блокирует горутину до завершения процесса (LockOSThread).
func (t *trayIcon) run() error {
	runtime.LockOSThread()
	activeTrayIcon = t

	cn := utf16Ptr(trayClassName)
	wc := wndClassEx{
		CbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		LpfnWndProc:   trayWndProcPtr,
		HInstance:     getModuleHandle(),
		LpszClassName: cn,
	}
	if r, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return fmt.Errorf("trayapp: RegisterClassEx failed")
	}
	hwnd, _, _ := procCreateWindowExW.Call(
		0, cn, cn, 0,
		0, 0, 0, 0,
		hwndMessage, 0, getModuleHandle(), 0)
	if hwnd == 0 {
		return fmt.Errorf("trayapp: CreateWindowEx failed")
	}
	t.hwnd = hwnd

	if !t.addIcon() {
		t.log.Warn("trayapp: tray icon add failed", "class", trayClassName)
	}
	installHook()
	t.refreshHookRect()

	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if r == 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	return nil
}

func (t *trayIcon) addIcon() bool {
	hicon, ok := tray.TrayIconFromICO(t.iconData)
	if !ok {
		return false
	}
	t.destroyHicon()
	t.hicon = hicon
	nid := notifyIconData{
		CbSize:           uint32(unsafe.Sizeof(notifyIconData{})),
		HWnd:             t.hwnd,
		UID:              1,
		UFlags:           nifMessage | nifIcon | nifTip,
		UCallbackMessage: wmTrayCallback,
		HIcon:            t.hicon,
	}
	t.fillTip(&nid, "ZPUI")
	return shellNotifyIcon(nimAdd, &nid)
}

func (t *trayIcon) removeIcon() {
	if t.hwnd == 0 {
		return
	}
	nid := notifyIconData{
		CbSize: uint32(unsafe.Sizeof(notifyIconData{})),
		HWnd:   t.hwnd,
		UID:    1,
	}
	shellNotifyIcon(nimDelete, &nid)
	t.destroyHicon()
}

func (t *trayIcon) destroyHicon() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.hicon != 0 {
		procDestroyIcon.Call(t.hicon)
		t.hicon = 0
	}
}

func (t *trayIcon) onTrayMouse(ev uint32) {
	switch ev {
	case wmMouseMove:
		if pt, ok := getCursorPos(); ok {
			t.hoverPt = pt
			t.refreshHookRect()
		}
	case wmLButtonUp:
		// ЛКМ — тоггл ПАНЕЛИ (владелец 06.12, уточнение: «ЛКМ открывает
		// трей и закрывает», а не управляет окном ZPUI).
		t.app.mu.Lock()
		visib := t.app.visib
		t.app.mu.Unlock()
		if visib {
			t.app.hidePanel()
			return
		}
		pt, ok := getCursorPos()
		if !ok {
			return
		}
		t.app.showPanelAt(pt)
	case wmRButtonUp:
		// ПКМ: закрыта → показать у курсора; открыта → закрыть (тоггл).
		t.app.mu.Lock()
		visib := t.app.visib
		t.app.mu.Unlock()
		if visib {
			t.app.hidePanel()
			return
		}
		pt, ok := getCursorPos()
		if !ok {
			return
		}
		t.app.showPanelAt(pt)
	}
}

// openZPUIWindow — поднять существующее главное окно ZPUI (по заголовку
// «ZPUI»); окна нет — запустить приложение.
func (a *uiApp) openZPUIWindow() {
	title, _ := windows.UTF16PtrFromString("ZPUI")
	hwnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(title)))
	if hwnd != 0 {
		procShowWindow.Call(hwnd, swRestore)
		procSetForegroundWindow.Call(hwnd)
		return
	}
	go a.host.LaunchZPUI()
}

// toggleZPUIWindow — ЛКМ по значку: главное окно видимо → скрыть в трей;
// скрыто/свёрнуто → показать с фокусом; окна нет → запустить ZPUI
// (владелец 06.12: «ЛКМ управляет основным окном приложения»).
func (a *uiApp) toggleZPUIWindow() {
	title, _ := windows.UTF16PtrFromString("ZPUI")
	hwnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(title)))
	if hwnd == 0 {
		go a.host.LaunchZPUI()
		return
	}
	var visible uintptr
	procIsWindowVisible.Call(hwnd, uintptr(unsafe.Pointer(&visible)))
	// GetWindowPlacement: развёрнутое из трея окно восстанавливаем
	const swRestore = 9
	const swHide = 0
	if visible != 0 {
		procShowWindow.Call(hwnd, uintptr(swHide))
		return
	}
	procShowWindow.Call(hwnd, uintptr(swRestore))
	procSetForegroundWindow.Call(hwnd)
}

// applyTip — тултип иконки из свежего состояния (горутина опроса).
func (t *trayIcon) applyTip(raw json.RawMessage, online bool) {
	var st tipState
	if online && raw != nil && json.Unmarshal(raw, &st) == nil {
		t.setTipText(tipText(st, t.lang))
		return
	}
	t.setTipText(offlineTip(t.lang))
}

type tipState struct {
	Engine struct {
		State string `json:"state"`
	} `json:"engine"`
	Availability struct {
		Percent int `json:"percent"`
	} `json:"availability"`
}

func engineLabel(state, lang string) string {
	ru := [...]string{"Работает", "Остановлен", "Запускается", "Перезапуск", "Ошибка"}
	en := [...]string{"Running", "Stopped", "Starting", "Restarting", "Error"}
	l := ru
	if lang == "en" {
		l = en
	}
	switch state {
	case "running":
		return l[0]
	case "starting":
		return l[2]
	case "restarting":
		return l[3]
	case "error":
		return l[4]
	default:
		return l[1]
	}
}

func tipText(st tipState, lang string) string {
	tip := "ZPUI — " + engineLabel(st.Engine.State, lang)
	if pct := st.Availability.Percent; pct >= 0 {
		tip += fmt.Sprintf(" · %d%%", pct)
	}
	return tip
}

func offlineTip(lang string) string {
	if lang == "en" {
		return "ZPUI is not running"
	}
	return "ZPUI не запущен"
}

func (t *trayIcon) setTipText(text string) {
	nid := notifyIconData{
		CbSize: uint32(unsafe.Sizeof(notifyIconData{})),
		HWnd:   t.hwnd,
		UID:    1,
		UFlags: nifTip,
		HIcon:  t.hicon,
	}
	copyUTF16Tip(&nid.SzTip, text)
	shellNotifyIcon(nimModify, &nid)
}

func (t *trayIcon) fillTip(nid *notifyIconData, text string) {
	copyUTF16Tip(&nid.SzTip, text)
}

func copyUTF16Tip(dst *[128]uint16, s string) {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return
	}
	n := len(dst) - 1
	if len(u) > n {
		u = u[:n]
	}
	copy(dst[:], u)
	dst[len(u)] = 0
}

func shellNotifyIcon(action uint32, nid *notifyIconData) bool {
	r, _, _ := procShellNotifyIcon.Call(uintptr(action), uintptr(unsafe.Pointer(nid)))
	return r != 0
}

// ── Панель: позиция возле курсора, показ без кражи фокуса ──

// layoutPanelNear — панель у точки-якоря (иконка трея), не вылезая за
// рабочую область монитора (логика host-трея).
func layoutPanelNear(hwnd uintptr, pt point, wDip, hDip int) {
	sc := windowScaleDPI(hwnd)
	W := int32(float64(wDip) * sc)
	H := int32(float64(hDip) * sc)

	var x, y int32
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
	procSetWindowPos.Call(hwnd, hwndTopmost,
		uintptr(x), uintptr(y), uintptr(W), uintptr(H),
		uintptr(swpNoActivate|swpShowWindow))
}

func hideWindow(hwnd uintptr) {
	procShowWindow.Call(hwnd, uintptr(swHide))
}
