//go:build windows && (amd64 || arm64)

package tray

import "unsafe"

// POINT по Win64/ARM64 ABI помещается в один регистр.
func callMonitorFromPoint(pt point, nearest uintptr) uintptr {
	r, _, _ := procMonitorFromPoint.Call(uintptr(*(*uint64)(unsafe.Pointer(&pt))), nearest)
	return r
}
