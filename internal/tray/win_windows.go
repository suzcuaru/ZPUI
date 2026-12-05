//go:build windows

package tray

import (
	"encoding/binary"
	"syscall"
	"unsafe"
)

const (
	wmTrayCallback = 0x8000 + 1 // WM_APP+1: события мыши на иконке трея
	wmOutsideClick = 0x8000 + 3 // WM_APP+3: клик вне панели (из LL-хука)
	wmHidePanel    = 0x8000 + 4 // WM_APP+4: отложенное скрытие после fade-out

	timerTick = 1

	swHide           = 0
	swShowNoActivate = 5

	swpNoActivate = 0x0010
	swpShowWindow = 0x0040
	swpHideWindow = 0x0080

	wsPopup        = 0x80000000
	wsExNoActivate = 0x08000000
	// WS_EX_TOPMOST и WS_EX_TOOLWINDOW — одно и то же значение 0x80 в Win32.
	wsExTopMostTool = 0x00000080

	nimAdd    = 0
	nimModify = 1
	nimDelete = 2

	nifMessage = 1
	nifIcon    = 2
	nifTip     = 4

	monitorDefaultToNearest = 2

	whMouseLL = 14

	// HWND_TOPMOST = (HWND)-1
	hwndTopmost = ^uintptr(0)

	dwmwaWindowCornerPreference = 33
	dwmwcpRound                 = 2

	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmRButtonDown = 0x0204
	wmRButtonUp   = 0x0205
	mButtonDown   = 0x0207
	xButtonDown   = 0x020B

	wmDestroy = 0x0002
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
	modDwmapi  = syscall.NewLazyDLL("dwmapi.dll")
	modKernel  = syscall.NewLazyDLL("kernel32.dll")
	modOle32   = syscall.NewLazyDLL("ole32.dll")

	procCoInitializeEx = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize = modOle32.NewProc("CoUninitialize")

	procRegisterClassExW      = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW       = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW        = modUser32.NewProc("DefWindowProcW")
	procDestroyWindow         = modUser32.NewProc("DestroyWindow")
	procGetMessageW           = modUser32.NewProc("GetMessageW")
	procTranslateMessage      = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW      = modUser32.NewProc("DispatchMessageW")
	procPostQuitMessage       = modUser32.NewProc("PostQuitMessage")
	procSetTimer              = modUser32.NewProc("SetTimer")
	procKillTimer             = modUser32.NewProc("KillTimer")
	procSetWindowPos          = modUser32.NewProc("SetWindowPos")
	procGetWindowRect         = modUser32.NewProc("GetWindowRect")
	procGetCursorPos          = modUser32.NewProc("GetCursorPos")
	procMonitorFromPoint      = modUser32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW       = modUser32.NewProc("GetMonitorInfoW")
	procGetDpiForWindow       = modUser32.NewProc("GetDpiForWindow")
	procGetSystemMetrics      = modUser32.NewProc("GetSystemMetrics")
	procRegisterWindowMsg     = modUser32.NewProc("RegisterWindowMessageW")
	procPostMessageW          = modUser32.NewProc("PostMessageW")
	procSetWindowsHookExW     = modUser32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx   = modUser32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx        = modUser32.NewProc("CallNextHookEx")
	procGetClientRect         = modUser32.NewProc("GetClientRect")
	procClientToScreen        = modUser32.NewProc("ClientToScreen")
	procCreateIconFromResEx   = modUser32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon           = modUser32.NewProc("DestroyIcon")
	procGetModuleHandleW      = modKernel.NewProc("GetModuleHandleW")
	procShellNotifyIcon       = modShell32.NewProc("Shell_NotifyIconW")
	procSHQueryNotifState     = modShell32.NewProc("SHQueryUserNotificationState")
	procDwmSetWindowAttribute = modDwmapi.NewProc("DwmSetWindowAttribute")
)

func getModuleHandle() uintptr {
	h, _, _ := procGetModuleHandleW.Call(0)
	return h
}

// coinitApartmentThreaded — COINIT_APARTMENTTHREADED: WebView2 (панель трея)
// требует STA. Поток трея создаётся Go, а не CRT, и COM на нём не поднят.
const coinitApartmentThreaded = 0x2

// comInitialize поднимает STA на текущем потоке. true — поток инициализирован
// (S_OK/S_FALSE), вызов нужно парно закрыть comUninitialize.
func comInitialize() bool {
	r, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	return int32(r) >= 0
}

func comUninitialize() { procCoUninitialize.Call() }

func registerWindowMessage(name string) uint32 {
	p, _ := syscall.UTF16PtrFromString(name)
	id, _, _ := procRegisterWindowMsg.Call(uintptr(unsafe.Pointer(p)))
	return uint32(id)
}

func registerPanelClass(name string, wndProc uintptr) bool {
	cn, _ := syscall.UTF16PtrFromString(name)
	wc := wndClassEx{
		CbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		LpfnWndProc:   wndProc,
		HInstance:     getModuleHandle(),
		LpszClassName: uintptr(unsafe.Pointer(cn)),
	}
	r, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	return r != 0
}

func createPanelWindow(className string, w, h int32) uintptr {
	cn, _ := syscall.UTF16PtrFromString(className)
	hwnd, _, _ := procCreateWindowExW.Call(
		uintptr(wsExTopMostTool|wsExNoActivate),
		uintptr(unsafe.Pointer(cn)), uintptr(unsafe.Pointer(cn)),
		uintptr(wsPopup),
		0, 0, uintptr(w), uintptr(h),
		0, 0, getModuleHandle(), 0)
	return hwnd
}

func shellNotifyIcon(action uint32, nid *notifyIconData) bool {
	r, _, _ := procShellNotifyIcon.Call(uintptr(action), uintptr(unsafe.Pointer(nid)))
	return r != 0
}

func destroyWindow(hwnd uintptr) { procDestroyWindow.Call(hwnd) }

func postMessage(hwnd uintptr, m uint32, wp, lp uintptr) {
	procPostMessageW.Call(hwnd, uintptr(m), wp, lp)
}

func setTimer(hwnd uintptr, id uintptr, ms uint32) uintptr {
	t, _, _ := procSetTimer.Call(hwnd, id, uintptr(ms))
	return t
}

func killTimer(hwnd uintptr, id uintptr) { procKillTimer.Call(hwnd, id) }

func showWindow(hwnd uintptr, cmd int32) { procShowWindow.Call(hwnd, uintptr(cmd)) }

func setWindowPos(hwnd uintptr, x, y, w, h int32, flags uint32) {
	procSetWindowPos.Call(hwnd, hwndTopmost,
		uintptr(int32(x)), uintptr(int32(y)),
		uintptr(int32(w)), uintptr(int32(h)), uintptr(flags))
}

func getWindowRect(hwnd uintptr) (rect, bool) {
	var r rect
	ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	return r, ok != 0
}

// clientRectScreen — клиентская область окна в экранных координатах.
// Граница «клик внутри/вне панели» для LL-хука: неклиентские пиксели
// (рамка/тень DWM-скругления) трактируются как «вне».
func clientRectScreen(hwnd uintptr) (rect, bool) {
	var rc rect
	ok, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	if ok == 0 {
		return rect{}, false
	}
	origin := point{X: rc.Left, Y: rc.Top}
	procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&origin)))
	return rect{
		Left: origin.X, Top: origin.Y,
		Right: origin.X + rc.Right - rc.Left, Bottom: origin.Y + rc.Bottom - rc.Top,
	}, true
}

func getCursorPos() (point, bool) {
	var pt point
	ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	return pt, ok != 0
}

func monitorWorkArea(pt point) monitorInfo {
	mi := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	hmon := callMonitorFromPoint(pt, monitorDefaultToNearest)
	if hmon == 0 {
		return mi
	}
	ok, _, _ := procGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi)))
	if ok == 0 {
		mi.CbSize = 0
	}
	return mi
}

func windowScale(hwnd uintptr) float64 {
	dpi, _, _ := procGetDpiForWindow.Call(hwnd)
	if dpi == 0 {
		return 1.0
	}
	return float64(dpi) / 96.0
}

func roundCorners(hwnd uintptr) bool {
	pref := uint32(dwmwcpRound)
	r, _, _ := procDwmSetWindowAttribute.Call(
		hwnd, uintptr(dwmwaWindowCornerPreference), uintptr(unsafe.Pointer(&pref)), 4)
	return r == 0
}

// notificationBlocked — активное окно fullscreen (игра/презентация): панель
// показывать нельзя (A4). Разрешено только QUNS_ACCEPTS_NOTIFICATIONS.
func notificationBlocked() bool {
	var state uint32
	r, _, _ := procSHQueryNotifState.Call(uintptr(unsafe.Pointer(&state)))
	if r != 0 {
		return false // API недоступен — не блокируем
	}
	const qunsAcceptsNotifications = 5
	return state != qunsAcceptsNotifications
}

func ptInRect(r rect, pt point) bool {
	return pt.X >= r.Left && pt.X < r.Right && pt.Y >= r.Top && pt.Y < r.Bottom
}

func inflateRect(r rect, dx, dy int32) rect {
	return rect{r.Left - dx, r.Top - dy, r.Right + dx, r.Bottom + dy}
}

// pickIconImage выбирает лучший кадр .ico-контейнера (приоритет — 32×32 с
// большей глубиной) и возвращает сырой BMP/PNG-блоб для CreateIconFromResourceEx.
func pickIconImage(ico []byte) ([]byte, bool) {
	if len(ico) < 6 || binary.LittleEndian.Uint16(ico[0:2]) != 0 {
		return nil, false
	}
	count := int(binary.LittleEndian.Uint16(ico[4:6]))
	bestStart, bestSize, bestScore := 0, 0, -1
	for i := 0; i < count; i++ {
		off := 6 + i*16
		if off+16 > len(ico) {
			break
		}
		e := ico[off : off+16]
		w := int(e[0])
		if w == 0 {
			w = 256
		}
		bpp := int(binary.LittleEndian.Uint16(e[6:8]))
		size := int(binary.LittleEndian.Uint32(e[8:12]))
		start := int(binary.LittleEndian.Uint32(e[12:16]))
		if start+size > len(ico) || size == 0 {
			continue
		}
		var score int
		switch {
		case w == 32:
			score = 1000
		case w == 48:
			score = 700
		case w >= 16 && w <= 64:
			score = 500 - w
		default:
			score = 100
		}
		score += bpp
		if score > bestScore {
			bestScore, bestStart, bestSize = score, start, size
		}
	}
	if bestSize == 0 {
		return nil, false
	}
	return ico[bestStart : bestStart+bestSize], true
}

func createIconFromData(ico []byte) (uintptr, bool) {
	blob, ok := pickIconImage(ico)
	if !ok {
		return 0, false
	}
	cx, _, _ := procGetSystemMetrics.Call(11) // SM_CXICON (масштабируется с DPI процесса)
	cy, _, _ := procGetSystemMetrics.Call(12)
	h, _, _ := procCreateIconFromResEx.Call(
		uintptr(unsafe.Pointer(&blob[0])), uintptr(len(blob)),
		1, 0x00030000, cx, cy, 0)
	if h == 0 {
		return 0, false
	}
	return h, true
}

func destroyIconSafe(h uintptr) {
	if h != 0 {
		procDestroyIcon.Call(h)
	}
}
