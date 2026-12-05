//go:build windows && 386

package tray

// POINT по x86 stdcall лежит на стеке двумя словами.
func callMonitorFromPoint(pt point, nearest uintptr) uintptr {
	r, _, _ := procMonitorFromPoint.Call(uintptr(pt.X), uintptr(pt.Y), nearest)
	return r
}
