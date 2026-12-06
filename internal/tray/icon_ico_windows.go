package tray

import (
	"encoding/binary"
	"syscall"
	"unsafe"
)

var procCreateIconFromResourceEx = syscall.NewLazyDLL("user32.dll").NewProc("CreateIconFromResourceEx")

// TrayIconFromICO парсит ICO-файл и создаёт HICON из лучшей записи
// (приоритет: больше глубина цвета, затем больший размер; до 256px).
// Используется тонким клиентом ZPUI-Tray (иконка из build/appicon.ico).
func TrayIconFromICO(data []byte) (uintptr, bool) {
	if len(data) < 6 || data[0] != 0 || data[1] != 0 {
		return 0, false
	}
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	if count == 0 || len(data) < 6+16*count {
		return 0, false
	}
	bestOff, bestSize := -1, 0
	bestBpp, bestW := 0, 0
	for i := 0; i < count; i++ {
		e := 6 + 16*i
		w := int(data[e])
		if w == 0 {
			w = 256
		}
		bpp := int(binary.LittleEndian.Uint16(data[e+6 : e+8]))
		size := int(binary.LittleEndian.Uint32(data[e+8 : e+12]))
		off := int(binary.LittleEndian.Uint32(data[e+12 : e+16]))
		if size == 0 || off+size > len(data) {
			continue
		}
		if bpp > bestBpp || (bpp == bestBpp && w > bestW) {
			bestOff, bestSize, bestBpp, bestW = off, size, bpp, w
		}
	}
	if bestOff < 0 {
		return 0, false
	}
	img := data[bestOff : bestOff+bestSize]
	// Сигнатура CreateIconFromResourceEx: (presbits, dwSize, fIcon, dwVer,
	// cx, cy, Flags) — 7 аргументов; dwVer = 0x00030000. Прежний вызов
	// терял Flags и передавал dwVer=0 → CreateIcon всегда возвращал 0
	// (плагин не мог добавить значок, «tray icon add failed»).
	hicon, _, err := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&img[0])), uintptr(len(img)),
		1, 0x00030000, 0, 0, 0)
	if hicon == 0 {
		return 0, false
	}
	_ = err // errno 0 при успехе
	return hicon, true
}
