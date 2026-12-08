//go:build windows

package traypanel

// Win32-слой панели (порт cmd/trayapp/trayicon_windows.go без иконки трея —
// иконка всегда живёт в главном ZPUI.exe): message-only окно-приёмник,
// LL-хук мыши «клик вне → hide», позиция панели возле курсора, TOOLWINDOW
// при каждом показе.

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	winsys "golang.org/x/sys/windows"
)

const (
	wmOutsideClick = 0x8000 + 3 // WM_APP+3: клик вне панели (из LL-хука)
	wmDestroy      = 0x0002

	swHide    = 0
	swRestore = 9

	swpNoActivate = 0x0010
	swpShowWindow = 0x0040

	monitorDefaultToNearest = 2

	whMouseLL = 14

	// HWND_TOPMOST = (HWND)-1, HWND_MESSAGE = (HWND)-3
	hwndTopmost = ^uintptr(0)
	hwndMessage = ^uintptr(2)

	wmLButtonDown = 0x0201
	wmRButtonDown = 0x0204
	mButtonDown   = 0x0207
	xButtonDown   = 0x020B

	hookClassName = "ZPUIPanelHook"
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

var (
	modUser32 = syscall.NewLazyDLL("user32.dll")
	modKernel = syscall.NewLazyDLL("kernel32.dll")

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
	procMonitorFromPoint    = modUser32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW     = modUser32.NewProc("GetMonitorInfoW")
	procSetWindowPos        = modUser32.NewProc("SetWindowPos")
	procShowWindow          = modUser32.NewProc("ShowWindow")
	procIsWindowVisible     = modUser32.NewProc("IsWindowVisible")
	procSetForegroundWindow = modUser32.NewProc("SetForegroundWindow")
	procGetWindowLongPtrW   = modUser32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW   = modUser32.NewProc("SetWindowLongPtrW")
	procFindWindowW         = modUser32.NewProc("FindWindowW")
	procSetWindowsHookExW   = modUser32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx = modUser32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx      = modUser32.NewProc("CallNextHookEx")
	procPostMessageW        = modUser32.NewProc("PostMessageW")
	procGetModuleHandleW    = modKernel.NewProc("GetModuleHandleW")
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

func hideWindow(hwnd uintptr) {
	procShowWindow.Call(hwnd, uintptr(swHide))
}

// applyPanelToolWindowStyle — панель вне панели задач и alt-tab; ре-апплится
// при каждом показе (владелец 06.12: миниатюра всё равно появлялась).
func applyPanelToolWindowStyle(hwnd uintptr) {
	const gwlExstyle = ^uintptr(19) // GWL_EXSTYLE = -20
	const wsExToolWindow = 0x00000080
	const wsExAppWindow = 0x00040000
	ex, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExstyle)
	procSetWindowLongPtrW.Call(hwnd, gwlExstyle, (ex&^wsExAppWindow)|wsExToolWindow)
}

// ── message-only окно-приёмник + LL-хук: закрытие панели кликом вне её ──

var (
	activePanel *panelApp

	hookHWND   uintptr
	hookHandle uintptr
	hookMu     sync.Mutex
	hookRect   rect
	hookZone   rect
)

var hookWndProcPtr = syscall.NewCallback(func(hwnd, m, wp, lp uintptr) uintptr {
	switch m {
	case uintptr(wmOutsideClick):
		if p := activePanel; p != nil {
			p.hidePanel()
		}
		return 0
	case uintptr(wmDestroy):
		procPostQuitMessage.Call(0)
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, m, wp, lp)
	return r
})

var mouseHookProc = syscall.NewCallback(func(nCode int, wp, lp uintptr) uintptr {
	if nCode >= 0 && hookHWND != 0 {
		switch uint32(wp) {
		case wmLButtonDown, wmRButtonDown, mButtonDown, xButtonDown:
			// «Внешний клик» значим только при видимой панели: при скрытой
			// ложный wmOutsideClick глушил последующие клики.
			p := activePanel
			if p != nil {
				p.mu.Lock()
				visib := p.visib
				p.mu.Unlock()
				if pt, ok := getCursorPos(); ok && visib && !clickInsidePanel(pt) {
					postMessage(hookHWND, wmOutsideClick, 0, 0)
				}
			}
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, uintptr(int32(nCode)), wp, lp)
	return r
})

// clickInsidePanel — клик по панели или по якорю (иконка трея в чужом
// процессе не видна как rect — якорь компактной зоной 24*dpi вокруг точки).
func clickInsidePanel(pt point) bool {
	hookMu.Lock()
	defer hookMu.Unlock()
	return ptInRect(hookRect, pt) || ptInRect(hookZone, pt)
}

// runHookThread — message-only окно + LL-хук + цикл сообщений на одном
// залоченном OS-потоке (колбэк хука приходит в message pump его потока).
// Блокирует горутину до завершения процесса.
func (a *panelApp) runHookThread() error {
	runtime.LockOSThread()
	activePanel = a

	cn := utf16Ptr(hookClassName)
	wc := wndClassEx{
		CbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		LpfnWndProc:   hookWndProcPtr,
		HInstance:     getModuleHandle(),
		LpszClassName: cn,
	}
	if r, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return fmt.Errorf("traypanel: RegisterClassEx failed")
	}
	hwnd, _, _ := procCreateWindowExW.Call(
		0, cn, cn, 0,
		0, 0, 0, 0,
		hwndMessage, 0, getModuleHandle(), 0)
	if hwnd == 0 {
		return fmt.Errorf("traypanel: CreateWindowEx failed")
	}
	hookHWND = hwnd

	h, _, _ := procSetWindowsHookExW.Call(whMouseLL, mouseHookProc, 0, 0)
	hookMu.Lock()
	hookHandle = h
	hookMu.Unlock()

	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if r == 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	hookMu.Lock()
	if hookHandle != 0 {
		procUnhookWindowsHookEx.Call(hookHandle)
		hookHandle = 0
	}
	hookMu.Unlock()
	return nil
}

func (a *panelApp) refreshHookRect() {
	h := a.ensureHWND()
	if h == 0 {
		return
	}
	a.mu.Lock()
	anchor := a.anchor
	a.mu.Unlock()
	cr, ok := getWindowRect(h)
	if !ok {
		return
	}
	hookMu.Lock()
	hookRect = cr
	hookZone = inflateRect(rect{anchor.X, anchor.Y, anchor.X, anchor.Y},
		int32(24*windowScaleDPI(h)), int32(24*windowScaleDPI(h)))
	hookMu.Unlock()
}

// layoutPanelNear — панель у точки-якоря (иконка трея), не вылезая за
// рабочую область монитора.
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

// ── мьютекс единственного экземпляра панели ──

// mutexKeepAlive — handle мьютекса держится до конца процесса: закрытие
// последнего handle уничтожает объект, и проверка «уже запущен» перестаёт
// работать (наблюдалось 06.12: два экземпляра трея).
var mutexKeepAlive winsys.Handle

func acquirePanelMutex() bool {
	name, _ := winsys.UTF16PtrFromString(panelInstanceMutex)
	h, err := winsys.CreateMutex(nil, false, name)
	if h != 0 {
		mutexKeepAlive = h
	}
	return err != winsys.ERROR_ALREADY_EXISTS
}
