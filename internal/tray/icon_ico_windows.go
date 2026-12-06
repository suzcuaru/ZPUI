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
	// Приоритет — размер, ближайший к 32px (штатный размер значка в трее):
	// CreateIconFromResourceEx с 256px-записью давал «кривой» масштабированный
	// значок (владелец 06.12). При равной дистанции — большая глубина цвета.
	bestOff, bestSize := -1, 0
	bestBpp, bestDist := 0, 1<<30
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
		dist := w - 32
		if dist < 0 {
			dist = -dist
		}
		if dist < bestDist || (dist == bestDist && bpp > bestBpp) {
			bestOff, bestSize, bestBpp, bestDist = off, size, bpp, dist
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
