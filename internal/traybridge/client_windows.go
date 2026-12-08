//go:build windows

package traybridge

import (
	"errors"
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ErrOffline — трубы нет: процесс по ту сторону не запущен. Отличается от
// таймаута/обрыва I/O: там приложение живо, но отвечает медленно (переустановка
// службы идёт 5–10 с) — это НЕ офлайн, и локальные фолбэки панели не включаются.
var ErrOffline = errors.New("труба недоступна")

// errEmptyResp — соединение закрыто без ответа (приложение завершилось посреди
// вызова — так выглядит успешный quit: процесс уходит раньше ответа).
var errEmptyResp = errors.New("pipe: пустой ответ")

// Call — один roundtrip: открыть трубу, написать строку запроса, прочитать
// строку ответа. Stateless — как MCP-вызовы панели, только pipe вместо HTTP.
// timeout — общий срок на весь roundtrip.
func Call(pipeName string, req []byte, timeout time.Duration) ([]byte, error) {
	name, err := windows.UTF16PtrFromString(pipeName)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	h, err := openPipe(name, deadline)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)

	req = append(req, '\n')
	if err := writeAllTO(h, req, deadline); err != nil {
		return nil, err
	}
	line, err := readLineTO(h, deadline)
	if err != nil {
		return nil, err
	}
	if len(line) == 0 {
		return nil, errEmptyResp
	}
	return line, nil
}

// openPipe — CreateFile с терпением к занятой трубе. Офлайн (ErrOffline)
// только когда трубы нет вовсе — процесса по ту сторону не запущен;
// «все экземпляры заняты» означает, что сервер жив и обслуживает: ждём
// слушателя до срока, в срок — обычная ошибка, не офлайн.
func openPipe(name *uint16, deadline time.Time) (windows.Handle, error) {
	const openWait = 250 * time.Millisecond
	for {
		// FILE_FLAG_OVERLAPPED обязателен: синхронный дескриптор превращает
		// ReadFile в блокирующий вызов — сроки roundtrip перестают действовать.
		h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0)
		if err == nil {
			return h, nil
		}
		if err == windows.ERROR_FILE_NOT_FOUND {
			return 0, fmt.Errorf("%w: %w", ErrOffline, err)
		}
		if err != windows.ERROR_PIPE_BUSY {
			return 0, err
		}
		remain := time.Until(deadline)
		if remain <= 0 {
			return 0, fmt.Errorf("труба занята: %w", err)
		}
		// WaitNamedPipe: труба исчезла — вернётся сразу, следующая CreateFile
		// даст NOT_FOUND → офлайн; слушатель появился (или короткий таймаут
		// при сплочённой конкуренции) — пробуем снова.
		_, _, _ = procWaitNamedPipeW.Call(uintptr(unsafe.Pointer(name)), uintptr(uint32(min(openWait, remain)/time.Millisecond)))
	}
}

var procWaitNamedPipeW = windows.NewLazySystemDLL("kernel32.dll").NewProc("WaitNamedPipeW")

// PanelRunning — жив ли процесс панели по его instance-мьютексу
// (Local\ZPUI-Tray-Panel; keepalive-хэндл в панели держится до конца процесса).
func PanelRunning() bool {
	name, err := windows.UTF16PtrFromString(`Local\ZPUI-Tray-Panel`)
	if err != nil {
		return false
	}
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
	if err == nil {
		windows.CloseHandle(h)
	}
	return err == nil
}
