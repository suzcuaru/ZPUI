package extension

// Корректный перезапуск браузера (спека 2026-12-03-plugin-reliability, R3):
// WM_CLOSE всем видимым окнам верхнего уровня процессов браузера — как если
// пользователь нажал крестик в каждом окне. Браузер сам сохраняет сессию и
// закрывается. После закрытия браузер запускается заново: на старте он
// перечитывает реестр и политики и подхватывает плагин.
//
// Хром-браузеры с «работой в фоне»/startup boost после закрытия окон
// оставляют фоновые процессы — без их снятия waitExit ждёт вечно и
// перезапуск не происходил. Схема: WM_CLOSE (второй проход — для окон,
// появившихся после первого); если окон больше нет, а процессы остались —
// это фоновый хвост, он снимается принудительно (окна закрыты, риск для
// профиля минимален, Chromium переживает падение процесса штатно —
// максимум пузырь «Восстановить страницы?»). Если живые окна остались
// (диалог «закрыть все вкладки?») — честная ошибка, без форса.

import (
	"fmt"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"zpui/internal/executil"
)

const wmClose = 0x0010

var (
	user32              = syscall.NewLazyDLL("user32.dll")
	procEnumWindows     = user32.NewProc("EnumWindows")
	procPostMessage     = user32.NewProc("PostMessageW")
	procIsWinVisible    = user32.NewProc("IsWindowVisible")
	procGetWinThreadPID = user32.NewProc("GetWindowThreadProcessId")
)

// pidsOf — PID всех процессов с именем exe (без пути).
func pidsOf(exe string) map[uint32]bool {
	pids := map[uint32]bool{}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return pids
	}
	defer windows.CloseHandle(snap)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		if strings.EqualFold(syscall.UTF16ToString(entry.ExeFile[:]), exe) {
			pids[entry.ProcessID] = true
		}
	}
	return pids
}

// closeWindows — послать WM_CLOSE видимым окнам процессов браузера; вернуть
// число окон. Окна без владельца закрываются сами, всплывающие — вместе с ними.
func closeWindows(pids map[uint32]bool) int {
	sent := 0
	cb := syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		var pid uint32
		procGetWinThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if !pids[pid] {
			return 1
		}
		if vis, _, _ := procIsWinVisible.Call(hwnd); vis == 0 {
			return 1
		}
		procPostMessage.Call(hwnd, wmClose, 0, 0)
		sent++
		return 1
	})
	procEnumWindows.Call(cb, 0)
	return sent
}

// waitExit — ждать завершения всех процессов браузера. timeout <= 0 —
// одна проверка без ожидания.
func waitExit(exe string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if len(pidsOf(exe)) == 0 {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// terminatePids — принудительно снять процессы (фоновый хвост после закрытия
// всех окон). Возвращается число реально завершённых — по факту отсутствия
// PID в следующем снимке, TerminateProcess асинхронен.
func terminatePids(pids map[uint32]bool) {
	for pid := range pids {
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid)
		if err != nil {
			continue
		}
		_ = windows.TerminateProcess(h, 1)
		windows.CloseHandle(h)
	}
}

// shutdownBrowser — закрыть браузер: два прохода WM_CLOSE, ожидание выхода,
// фоновым хвостам без окон — TerminateProcess. Живые окна (диалог) — ошибка.
func shutdownBrowser(b Browser, wait time.Duration) error {
	deadline := time.Now().Add(wait)
	if waitExit(b.Exe, 0) {
		return nil
	}
	closeWindows(pidsOf(b.Exe))
	if waitExit(b.Exe, 6*time.Second) {
		return nil
	}
	// Второй проход: окна, появившиеся после первого (диалоги, уведомления).
	if closeWindows(pidsOf(b.Exe)) > 0 {
		// Окна ещё живы — возможно, браузер ждёт решения пользователя
		// («закрыть все вкладки?»): форсить нельзя, ждём до лимита.
		if waitExit(b.Exe, time.Until(deadline)) {
			return nil
		}
		return fmt.Errorf("%s не закрылся — закройте его вручную и попробуйте ещё раз", b.Name)
	}
	// Видимых окон нет, процессы остались: фоновый режим не даёт выйти.
	if waitExit(b.Exe, time.Until(deadline)) {
		return nil
	}
	terminatePids(pidsOf(b.Exe))
	if waitExit(b.Exe, 5*time.Second) {
		return nil
	}
	return fmt.Errorf("%s не закрылся — закройте его вручную и попробуйте ещё раз", b.Name)
}

// RestartBrowser — корректно закрыть браузер (если запущен) и запустить снова,
// чтобы он на старте перечитал реестр и политики. wait — лимит на
// graceful-выход; браузер, не запускавшийся, просто запускается.
func RestartBrowser(id string, wait time.Duration) error {
	b, ok := byID(id)
	if !ok {
		return fmt.Errorf("неизвестный браузер: %s", id)
	}
	exe := b.findExe()
	if exe == "" {
		return fmt.Errorf("%s не найден", b.Name)
	}
	if len(pidsOf(b.Exe)) > 0 {
		if err := shutdownBrowser(b, wait); err != nil {
			return err
		}
		// файлы профиля освобождаются с задержкой после выхода процессов
		time.Sleep(700 * time.Millisecond)
	}
	return executil.DetachedCmd(exe).Start()
}
