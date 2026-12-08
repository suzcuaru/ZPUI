//go:build windows

package traybridge

// Минимальный own-listener named pipe поверх x/sys/windows (паттерн —
// internal/zsvc): overlapped ConnectNamedPipe + таймауты на ввод-вывод.

import (
	"bytes"
	"errors"
	"io"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	pipeBufferSize  = 64 * 1024
	pipeCmdTimeout  = 5 * time.Second
	pipeRespTimeout = 30 * time.Second
	pipeMaxLine     = 2 * 1024 * 1024
	pipePollMs      = 250
)

// DACL: локальная сессия — только SYSTEM и администраторы (приложение
// всегда elevated, панель наследует то же повышение); var — тесты
// подменяют на ACL владельца (неэлевированный тест-процесс).
var pipeSDDL = "D:P(A;;GA;;;SY)(A;;GA;;;BA)"

func createPipeInstance(name string) (windows.Handle, error) {
	var sa windows.SecurityAttributes
	saPtr := (*windows.SecurityAttributes)(nil)
	if sd, err := windows.SecurityDescriptorFromString(pipeSDDL); err == nil {
		sa.Length = uint32(unsafe.Sizeof(sa))
		sa.SecurityDescriptor = sd
		saPtr = &sa
	}
	return windows.CreateNamedPipe(
		windows.StringToUTF16Ptr(name),
		windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT,
		windows.PIPE_UNLIMITED_INSTANCES,
		pipeBufferSize, pipeBufferSize, 0, saPtr)
}

// cancelPending — отменить незавершённую overlapped-операцию и дождаться её
// фактического завершения: OVERLAPPED и событие живут на стеке и должны
// дожить до конца I/O (иначе ядро допишет статус в освободившийся фрейм).
func cancelPending(h windows.Handle, ol *windows.Overlapped) {
	var n uint32
	_ = windows.CancelIoEx(h, ol)
	_ = windows.GetOverlappedResult(h, ol, &n, true)
}

func waitClient(stop <-chan struct{}, h windows.Handle) (bool, error) {
	ev, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(ev)
	var ol windows.Overlapped
	ol.HEvent = ev
	err = windows.ConnectNamedPipe(h, &ol)
	if err == nil {
		return true, nil
	}
	if err == windows.ERROR_PIPE_CONNECTED {
		return true, nil
	}
	if err != windows.ERROR_IO_PENDING {
		return false, err
	}
	for {
		select {
		case <-stop:
			cancelPending(h, &ol)
			return false, errors.New("pipe server stopped")
		default:
		}
		code, werr := windows.WaitForSingleObject(ev, pipePollMs)
		if werr != nil {
			cancelPending(h, &ol)
			return false, werr
		}
		if code != windows.WAIT_OBJECT_0 {
			continue
		}
		var n uint32
		if gerr := windows.GetOverlappedResult(h, &ol, &n, false); gerr != nil {
			if gerr == windows.ERROR_PIPE_CONNECTED {
				return true, nil
			}
			return false, gerr
		}
		return true, nil
	}
}

func pipeTransfer(h windows.Handle, buf []byte, write bool, deadline time.Time) (int, error) {
	ev, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(ev)
	var ol windows.Overlapped
	ol.HEvent = ev
	var n uint32
	if write {
		err = windows.WriteFile(h, buf, &n, &ol)
	} else {
		err = windows.ReadFile(h, buf, &n, &ol)
	}
	if err == windows.ERROR_IO_PENDING {
		for {
			remain := time.Until(deadline)
			if remain <= 0 {
				cancelPending(h, &ol)
				return int(n), errors.New("pipe i/o timeout")
			}
			ms := uint32(remain / time.Millisecond)
			if ms > pipePollMs {
				ms = pipePollMs
			}
			if ms < 1 {
				ms = 1
			}
			code, werr := windows.WaitForSingleObject(ev, ms)
			if werr != nil {
				cancelPending(h, &ol)
				return int(n), werr
			}
			if code != windows.WAIT_OBJECT_0 {
				continue
			}
			err = windows.GetOverlappedResult(h, &ol, &n, false)
			break
		}
	}
	if err == windows.ERROR_BROKEN_PIPE {
		err = io.EOF
	}
	return int(n), err
}

func pipeRead(h windows.Handle, buf []byte, deadline time.Time) (int, error) {
	return pipeTransfer(h, buf, false, deadline)
}

func pipeWrite(h windows.Handle, buf []byte, deadline time.Time) (int, error) {
	return pipeTransfer(h, buf, true, deadline)
}

func readLineTO(h windows.Handle, deadline time.Time) ([]byte, error) {
	var line []byte
	buf := make([]byte, 4096)
	for {
		n, err := pipeRead(h, buf, deadline)
		if n > 0 {
			line = append(line, buf[:n]...)
			if i := bytes.IndexByte(line, '\n'); i >= 0 {
				return line[:i], nil
			}
			if len(line) > pipeMaxLine {
				return nil, errors.New("pipe: line too long")
			}
		}
		if err != nil {
			if err == io.EOF {
				return line, nil
			}
			return nil, err
		}
		if n == 0 {
			return line, nil
		}
	}
}

func writeAllTO(h windows.Handle, data []byte, deadline time.Time) error {
	for len(data) > 0 {
		n, err := pipeWrite(h, data, deadline)
		if err != nil {
			return err
		}
		if n == 0 {
			return errors.New("pipe: write stalled")
		}
		data = data[n:]
	}
	return nil
}

var procFlushFileBuffers = windows.NewLazySystemDLL("kernel32.dll").NewProc("FlushFileBuffers")

// flushPipe — дождаться, пока клиент вычитает записанное: для серверного
// конца трубы FlushFileBuffers не возвращает ничего, пока буфер не пуст.
// Исчезнувший клиент обрывает трубу — ожидание заканчивается сразу.
func flushPipe(h windows.Handle, deadline time.Time) {
	ev, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return
	}
	defer windows.CloseHandle(ev)
	var ol windows.Overlapped
	ol.HEvent = ev
	done, _, flushErr := procFlushFileBuffers.Call(uintptr(h), uintptr(unsafe.Pointer(&ol)))
	if done != 0 || flushErr != windows.ERROR_IO_PENDING {
		return
	}
	for time.Now().Before(deadline) {
		code, werr := windows.WaitForSingleObject(ev, pipePollMs)
		if werr != nil {
			break
		}
		if code == windows.WAIT_OBJECT_0 {
			var n uint32
			_ = windows.GetOverlappedResult(h, &ol, &n, false)
			return
		}
	}
	cancelPending(h, &ol)
}
