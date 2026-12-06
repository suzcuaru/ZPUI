package app

import (
	"time"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"zpui/internal/executil"
	"zpui/internal/zsvc"
)

// fullExitServiceTimeout — гард на остановку службы ZPUI: graceful-стоп в
// zsvc.Stop сам ограничен 10 с, плюс запас на ожидание входа в RUNNING из
// START_PENDING. Дольше ждать нельзя — пользователь нажал «Выход».
const fullExitServiceTimeout = 15 * time.Second

// FullExit — честный полный выход (спека tray-plugin-redesign §2.5): гасит
// всё, что иначе продолжит работать после закрытия окна. Последовательность:
// svcNotifying("exiting") → zsvc.Stop() (если служба ZPUI установлена;
// watchdog иначе оживит winws через ~30 с) → стоп службы движка (SCM) и
// taskkill winws2/winws → keepEngineOnQuit=false → Quit(). Ошибки не fatal:
// система может быть уже чистой — логируем и продолжаем.
func (a *App) FullExit() {
	a.log.Info("app", "Full exit requested")
	a.svcNotifying("exiting")

	if installed, err := zsvc.IsInstalled(); err == nil && installed {
		a.stopZpuiServiceGuarded()
	}

	if a.HasSystemZapretService() {
		for _, name := range []string{"winws2", "zapret"} {
			stopSystemService(name)
		}
		for _, exe := range []string{"winws2.exe", "winws.exe"} {
			if err := executil.HiddenCmd("taskkill", "/IM", exe, "/F").Run(); err != nil {
				a.log.Debug("app", "taskkill "+exe+": "+err.Error())
			}
		}
	}

	a.keepEngineOnQuit.Store(false)
	a.Quit()
}

// stopZpuiServiceGuarded — zsvc.Stop() с таймаутом-гардом: зависшая служба
// не должна задерживать выход процесса.
func (a *App) stopZpuiServiceGuarded() {
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := zsvc.Stop(); err != nil {
			a.log.Warn("service", "full exit: stop service: "+err.Error())
		}
	}()
	select {
	case <-done:
	case <-time.After(fullExitServiceTimeout):
		a.log.Warn("service", "full exit: service stop timed out — continuing")
	}
}

// stopSystemService — остановка службы движка через SCM (mgr). Best-effort:
// службы может не быть; Control(svc.Stop) асинхронный и возвращает сразу,
// остатки процессов добивает taskkill в FullExit.
func stopSystemService(name string) {
	m, err := mgr.Connect()
	if err != nil {
		return
	}
	defer m.Disconnect()
	s, err := m.OpenService(name)
	if err != nil {
		return
	}
	defer s.Close()
	st, err := s.Query()
	if err != nil {
		return
	}
	if st.State != svc.Stopped {
		_, _ = s.Control(svc.Stop)
	}
}
