package app

import (
	"syscall"
	"unsafe"
)

// mainWindowTitle — заголовок главного окна (options.Title в main.go); по нему
// окно находит и иконка трея (internal/tray).
const mainWindowTitle = "ZPUI"

var (
	modUser32Window = syscall.NewLazyDLL("user32.dll")
	procFindWindowW = modUser32Window.NewProc("FindWindowW")
	procWndVisible  = modUser32Window.NewProc("IsWindowVisible")
)

// probeMainWindowVisible — видно ли главное окно по факту (IsWindowVisible).
// ok=false — окно ещё не создано или его уже нет.
var probeMainWindowVisible = func() (visible, ok bool) {
	title, _ := syscall.UTF16PtrFromString(mainWindowTitle)
	hwnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(title)))
	if hwnd == 0 {
		return false, false
	}
	vis, _, _ := procWndVisible.Call(hwnd)
	return vis != 0, true
}
