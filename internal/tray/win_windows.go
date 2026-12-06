//go:build windows

package tray

import (
	"encoding/binary"
	"syscall"
	"unsafe"
)

const (
	// WM_APP+1: события мыши на иконке трея.
	wmTrayCallback = 0x8000 + 1

	wmDestroy = 0x0002

	wmLButtonUp = 0x0202
	wmRButtonUp = 0x0205

	nimAdd    = 0
	nimModify = 1
	nimDelete = 2

	nifMessage = 1
	nifIcon    = 2
	nifTip     = 4

	mfString    = 0x0000
	mfSeparator = 0x0800

	tpmRightButton = 0x0002
	tpmRightAlign  = 0x0008
	tpmBottomAlign = 0x0020
	tpmRetCmd      = 0x0100
)

type point struct{ X, Y int32 }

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

	procRegisterClassExW  = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW   = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW    = modUser32.NewProc("DefWindowProcW")
	procGetMessageW       = modUser32.NewProc("GetMessageW")
	procTranslateMessage  = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW  = modUser32.NewProc("DispatchMessageW")
	procPostQuitMessage   = modUser32.NewProc("PostQuitMessage")
	procPostMessageW      = modUser32.NewProc("PostMessageW")
	procGetCursorPos      = modUser32.NewProc("GetCursorPos")
	procRegisterWindowMsg = modUser32.NewProc("RegisterWindowMessageW")
	procDestroyIcon       = modUser32.NewProc("DestroyIcon")

	procCreatePopupMenu      = modUser32.NewProc("CreatePopupMenu")
	procAppendMenuW          = modUser32.NewProc("AppendMenuW")
	procSetMenuDefaultItem   = modUser32.NewProc("SetMenuDefaultItem")
	procTrackPopupMenu       = modUser32.NewProc("TrackPopupMenu")
	procDestroyMenu          = modUser32.NewProc("DestroyMenu")
	procSetForegroundWindow  = modUser32.NewProc("SetForegroundWindow")

	procGetSystemMetrics      = modUser32.NewProc("GetSystemMetrics")
	procCreateIconFromResEx   = modUser32.NewProc("CreateIconFromResourceEx")
	procGetModuleHandleW      = modKernel.NewProc("GetModuleHandleW")
	procShellNotifyIcon       = modShell32.NewProc("Shell_NotifyIconW")
)

func getModuleHandle() uintptr {
	h, _, _ := procGetModuleHandleW.Call(0)
	return h
}

func registerWindowMessage(name string) uint32 {
	p, _ := syscall.UTF16PtrFromString(name)
	id, _, _ := procRegisterWindowMsg.Call(uintptr(unsafe.Pointer(p)))
	return uint32(id)
}

func registerTrayClass(name string, wndProc uintptr) bool {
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

// createTrayWindow — скрытое popup-окно-приёмник: колбэки Shell_NotifyIcon,
// broadcast TaskbarCreated (message-only окна broadcast не получают) и
// владелец TrackPopupMenu. Окно никогда не показывается.
func createTrayWindow(className string) uintptr {
	cn, _ := syscall.UTF16PtrFromString(className)
	hwnd, _, _ := procCreateWindowExW.Call(
		0, uintptr(unsafe.Pointer(cn)), uintptr(unsafe.Pointer(cn)),
		0, // WS_OVERLAPPED: окно только приёмник сообщений
		0, 0, 0, 0,
		0, 0, getModuleHandle(), 0)
	return hwnd
}

func shellNotifyIcon(action uint32, nid *notifyIconData) bool {
	r, _, _ := procShellNotifyIcon.Call(uintptr(action), uintptr(unsafe.Pointer(nid)))
	return r != 0
}

func postMessage(hwnd uintptr, m uint32, wp, lp uintptr) {
	procPostMessageW.Call(hwnd, uintptr(m), wp, lp)
}

func defWindowProc(hwnd, m, wp, lp uintptr) uintptr {
	r, _, _ := procDefWindowProcW.Call(hwnd, m, wp, lp)
	return r
}

func getCursorPos() (point, bool) {
	var pt point
	ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	return pt, ok != 0
}

// ── Нативное меню ПКМ ──

func createPopupMenu() uintptr {
	h, _, _ := procCreatePopupMenu.Call()
	return h
}

func appendMenu(hMenu uintptr, flags uintptr, id uint32, label string) bool {
	var p *uint16
	if label != "" {
		p, _ = syscall.UTF16PtrFromString(label)
	}
	var lp uintptr
	if p != nil {
		lp = uintptr(unsafe.Pointer(p))
	}
	r, _, _ := procAppendMenuW.Call(hMenu, flags, uintptr(id), lp)
	return r != 0
}

func setMenuDefaultItem(hMenu uintptr, id uint32) {
	procSetMenuDefaultItem.Call(hMenu, uintptr(id), 0)
}

func trackPopupMenu(hMenu uintptr, flags uint32, pt point, hwnd uintptr) uint32 {
	r, _, _ := procTrackPopupMenu.Call(
		uintptr(hMenu), uintptr(flags),
		uintptr(pt.X), uintptr(pt.Y),
		0, hwnd, 0)
	return uint32(r)
}

func destroyMenu(hMenu uintptr) {
	procDestroyMenu.Call(hMenu)
}

func setForegroundWindow(hwnd uintptr) {
	procSetForegroundWindow.Call(hwnd)
}

// ── Иконка из .ico ──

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
