//go:build windows

package tray

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"zpui/internal/config"
	"zpui/internal/executil"
	"zpui/internal/logger"
	"zpui/internal/power"
	"zpui/internal/traybridge"

	"golang.org/x/sys/windows"
)

const (
	// tipRefreshEvery — период обновления тултипа иконки.
	tipRefreshEvery = 5 * time.Second

	trayClassName = "ZPUITray"

	// panelMutex — именованный мьютекс процесса панели (internal/traypanel,
	// keepalive-хэндл до конца процесса): по его наличию иконка решает —
	// pipe-toggle панели или спавн ZPUI.exe --traypanel. Стабильный
	// межпроцессный контракт (дублируется константой в traypanel).
	panelMutex = `Local\ZPUI-Tray-Panel`

	// panelWarmupDelay — прогрев панели спустя столько после старта (после
	// стартовой очереди приложения), panelRelaunchEvery — подъём упавшего
	// процесса не чаще чем раз в такой срок.
	panelWarmupDelay   = 20 * time.Second
	panelRelaunchEvery = 30 * time.Second

	// panelCmdTimeout — срок команды панели; panelShowReadyFor — окно
	// ожидания её трубы при холодном старте.
	panelCmdTimeout   = 3 * time.Second
	panelShowReadyFor = 6 * time.Second

	// mainWindowTitle — заголовок главного окна (options.Title в main.go);
	// winToggleDebounce — окно двойного клика по значку (одно действие).
	mainWindowTitle   = "ZPUI"
	winToggleDebounce = 250 * time.Millisecond
)

// Controller — данные для тултипа иконки, ход завершения приложения и
// переключение главного окна (честный путь приложения: события
// window:shown/window:hidden и флаг видимости). Полный набор действий панели
// живёт в мосте (mcpTray*-обработчики, pipe internal/traybridge).
type Controller interface {
	GetCachedResourcePercent() int
	EngineState() string
	ShuttingDown() bool
	ShowWindow()
	HideWindow()
}

// Strategy — пункт списка стратегий (используется MCP-мостом tray_get_state).
type Strategy struct {
	Name     string
	Filename string
	Current  bool
	Score    float64
	HasScore bool
}

// DashSeries — серия графика доступности (как «Доступность ресурсов» на
// дашборде): точки-бакеты за час (-1 — нет данных), текущий процент и
// счётчик ok/total для легенды.
type DashSeries struct {
	ID     string    `json:"id"`
	Points []float64 `json:"points"`
	Pct    int       `json:"pct"`
	OK     int       `json:"ok"`
	Total  int       `json:"total"`
}

// DashService — строка секции «Состояние» панели.
type DashService struct {
	On     bool   `json:"on"`
	Detail string `json:"detail"`
}

// Dashboard — данные мини-дашборда: три серии доступности
// (standard/key/user — как на дашборде приложения) и статусы сервисов.
type Dashboard struct {
	Series []DashSeries `json:"series"`
	Engine DashService  `json:"engine"`
	DNS    DashService  `json:"dns"`
	Socks  DashService  `json:"socks"`
	Tg     DashService  `json:"tg"`
}

type App struct {
	cfg        *config.Config
	log        *logger.Logger
	controller Controller
	version    string
	iconData   []byte
	exeDir     string

	mu       sync.Mutex
	hwnd     uintptr
	hicon    uintptr
	iconUp   bool
	quitting atomic.Bool

	taskbarCreatedMsg uint32

	// winToggleAt — момент последнего ЛКМ-тоггла окна (поток цикла сообщений).
	winToggleAt time.Time
}

// activeTray — единственный экземпляр трея в процессе (нужен WndProc).
var activeTray *App

var trayWndProcPtr = syscall.NewCallback(trayWndProc)

func New(
	cfg *config.Config,
	log *logger.Logger,
	controller Controller,
	version string,
	iconData []byte,
	exeDir string,
) *App {
	return &App{
		cfg:        cfg,
		log:        log,
		controller: controller,
		version:    version,
		iconData:   iconData,
		exeDir:     exeDir,
	}
}

// Run блокирует поток до завершения процесса. Вызывать на залоченном
// OS-потоке (main.go делает LockOSThread).
func (a *App) Run() error {
	activeTray = a
	a.taskbarCreatedMsg = registerWindowMessage("TaskbarCreated")

	if !registerTrayClass(trayClassName, trayWndProcPtr) {
		return fmt.Errorf("tray: RegisterClassEx failed")
	}
	a.mu.Lock()
	a.hwnd = createTrayWindow(trayClassName)
	hwnd := a.hwnd
	a.mu.Unlock()
	if hwnd == 0 {
		return fmt.Errorf("tray: CreateWindowEx failed")
	}
	a.mu.Lock()
	a.addTrayIcon()
	a.mu.Unlock()
	a.logf("tray: tray started (v%s)", a.version)

	go a.tipLoop()
	go a.panelLoop()

	for {
		var m msg
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if r == 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	return nil
}

func trayWndProc(hwnd, m, wp, lp uintptr) uintptr {
	a := activeTray
	if a != nil {
		switch m {
		case uintptr(wmTrayCallback):
			a.onTrayMouse(uint32(lp))
		case uintptr(a.taskbarCreatedMsg):
			// Перезапуск explorer / смена DPI: иконку надо поставить заново.
			a.mu.Lock()
			if a.iconUp {
				a.addTrayIcon()
			}
			a.mu.Unlock()
		case uintptr(wmDestroy):
			a.mu.Lock()
			a.removeTrayIcon()
			a.mu.Unlock()
			procPostQuitMessage.Call(0)
		}
	}
	return defWindowProc(hwnd, m, wp, lp)
}

// onTrayMouse — семантика 06.12 (решение владельца): ЛКМ — тоггл окна ZPUI,
// ПКМ — тоггл панели трея. Нативного меню нет (действия — в панели).
func (a *App) onTrayMouse(ev uint32) {
	switch ev {
	case wmLButtonUp:
		a.toggleZPUIWindow()
	case wmRButtonUp:
		a.toggleTrayPanel()
	}
}

// toggleZPUIWindow — ЛКМ по значку: главное окно показано → скрыть в трей;
// скрыто/свёрнуто → показать с фокусом; окна нет → ничего (приложение не
// запущено — трей и не существует в таком состоянии, иконка мертва вместе
// с процессом).
func (a *App) toggleZPUIWindow() {
	// Двойной клик — одно действие: показ применяется в потоке окна
	// асинхронно, и второй клик успевает заехать по прежнему состоянию.
	if time.Since(a.winToggleAt) < winToggleDebounce {
		return
	}
	hwnd, _, _ := procFindWindowW.Call(0, utf16Ptr(mainWindowTitle))
	if hwnd == 0 {
		return
	}
	a.winToggleAt = time.Now()
	st := mainWindowState{
		found:     true,
		visible:   winBool(procIsWindowVisible, hwnd),
		minimised: winBool(procIsIconic, hwnd),
	}
	applyWindowToggle(a.controller, st,
		func() { nativeShowWindow(hwnd) },
		func() { nativeHideWindow(hwnd) })
}

// mainWindowState — фактическое состояние главного окна (Win32).
type mainWindowState struct{ found, visible, minimised bool }

// windowToggleCmd — показанное окно прячется; скрытое или свёрнутое (для
// IsWindowVisible оно «видимо») — показывается.
func windowToggleCmd(st mainWindowState) (show, hide bool) {
	if !st.found {
		return false, false
	}
	if st.visible && !st.minimised {
		return false, true
	}
	return true, false
}

// applyWindowToggle — переключение идёт через приложение (ShowWindow/
// HideWindow: фронт узнаёт о нём событиями, флаг видимости не врёт).
// Нативные вызовы — только запасной выход без контроллера.
func applyWindowToggle(c Controller, st mainWindowState, nativeShow, nativeHide func()) {
	show, hide := windowToggleCmd(st)
	switch {
	case show && c != nil:
		c.ShowWindow()
	case hide && c != nil:
		c.HideWindow()
	case show && nativeShow != nil:
		nativeShow()
	case hide && nativeHide != nil:
		nativeHide()
	}
}

func nativeShowWindow(hwnd uintptr) {
	procShowWindow.Call(hwnd, uintptr(swRestore))
	setForegroundWindow(hwnd)
}

func nativeHideWindow(hwnd uintptr) {
	procShowWindow.Call(hwnd, uintptr(swHide))
}

func winBool(proc *syscall.LazyProc, hwnd uintptr) bool {
	r, _, _ := proc.Call(hwnd)
	return r != 0
}

// toggleTrayPanel — ПКМ по значку: панель жива → pipe-toggle (позиционирует
// себя у курсора сама); панели нет → спавн ZPUI.exe --traypanel (detached —
// переживает смерть родителя, R4).
func (a *App) toggleTrayPanel() {
	pt, ok := getCursorPos()
	if !ok {
		return
	}
	if traybridge.PanelRunning() {
		if _, err := traybridge.Call(traybridge.PanelPipeName, traybridge.PanelToggle(pt.X, pt.Y), panelCmdTimeout); err == nil {
			return
		}
	} else {
		a.spawnPanel()
	}
	// Процесс панели есть, но её труба ещё не слушает (холодный старт):
	// показать, как только поднимется — повторный клик не нужен, и тоггл
	// по второму клику не закрывает только что открывшееся окно.
	go a.showPanelWhenReady(pt)
}

func (a *App) showPanelWhenReady(pt point) {
	deadline := time.Now().Add(panelShowReadyFor)
	for time.Now().Before(deadline) && !a.controller.ShuttingDown() {
		_, err := traybridge.Call(traybridge.PanelPipeName, traybridge.PanelShow(pt.X, pt.Y), panelCmdTimeout)
		if err == nil {
			return
		}
		if !errors.Is(err, traybridge.ErrOffline) {
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// panelLoop — панель всегда готова к открытию: прогрев после старта (первый
// ПКМ открывает её сразу, без холодного старта WebView2) и подъём упавшего
// процесса. В экономном режиме панель не греем — запускается по ПКМ.
func (a *App) panelLoop() {
	time.Sleep(power.Stretch(panelWarmupDelay))
	for !a.controller.ShuttingDown() {
		if !power.Active() && !traybridge.PanelRunning() {
			a.spawnPanel()
		}
		time.Sleep(power.Stretch(panelRelaunchEvery))
	}
}

func (a *App) spawnPanel() {
	exe := a.exePath()
	if exe == "" {
		return
	}
	cmd := executil.DetachedCmd(exe, "--traypanel")
	if err := cmd.Start(); err != nil {
		a.logf("tray: panel launch failed: %v", err)
		return
	}
	a.logf("tray: panel launched")
}

// exePath — собственный exe: панель — второй процесс того же файла.
func (a *App) exePath() string {
	if p, err := os.Executable(); err == nil {
		return p
	}
	return filepath.Join(a.exeDir, "ZPUI.exe")
}

// ── Иконка и тултип ──

// addTrayIcon ставит иконку и отмечает iconUp. Вызов под a.mu.
func (a *App) addTrayIcon() bool {
	hicon, ok := createIconFromData(a.iconData)
	if !ok {
		return false
	}
	destroyIconSafe(a.hicon)
	a.hicon = hicon

	nid := notifyIconData{
		CbSize:           uint32(unsafe.Sizeof(notifyIconData{})),
		HWnd:             a.hwnd,
		UID:              1,
		UFlags:           nifMessage | nifIcon | nifTip,
		UCallbackMessage: wmTrayCallback,
		HIcon:            a.hicon,
	}
	a.setTipText(&nid)
	a.iconUp = shellNotifyIcon(nimAdd, &nid)
	return a.iconUp
}

// removeTrayIcon снимает иконку (Shell_NotifyIcon NIM_DELETE). Вызов под a.mu.
func (a *App) removeTrayIcon() {
	if a.hwnd == 0 {
		return
	}
	nid := notifyIconData{
		CbSize: uint32(unsafe.Sizeof(notifyIconData{})),
		HWnd:   a.hwnd,
		UID:    1,
	}
	shellNotifyIcon(nimDelete, &nid)
	destroyIconSafe(a.hicon)
	a.hicon = 0
	a.iconUp = false
}

func (a *App) lang() string {
	if a.cfg == nil {
		return "ru"
	}
	return a.cfg.GetLanguage()
}

// setTipText заполняет SzTip нидаты: классический тултип иконки —
// состояние движка + доступность.
func (a *App) setTipText(nid *notifyIconData) {
	tip := "ZPUI — " + engineStateLabel(a.controller.EngineState(), a.lang())
	if pct := a.controller.GetCachedResourcePercent(); pct >= 0 {
		tip += fmt.Sprintf(" · %d%%", pct)
	}
	copyUTF16(nid.SzTip[:], tip)
}

// tipLoop — периодическое обновление тултипа.
func (a *App) tipLoop() {
	for !a.quitting.Load() {
		time.Sleep(tipRefreshEvery)
		a.mu.Lock()
		if a.iconUp && a.hwnd != 0 {
			nid := notifyIconData{
				CbSize: uint32(unsafe.Sizeof(notifyIconData{})),
				HWnd:   a.hwnd,
				UID:    1,
				UFlags: nifTip,
				HIcon:  a.hicon,
			}
			a.setTipText(&nid)
			shellNotifyIcon(nimModify, &nid)
		}
		a.mu.Unlock()
	}
}

// Живость панели (мьютекс/труба) решает traybridge.PanelRunning — локальных
// проверок здесь больше нет.

func (a *App) logf(format string, args ...interface{}) {
	if a.log != nil {
		a.log.Info("tray", fmt.Sprintf(format, args...))
	}
}

func copyUTF16(dst []uint16, s string) {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return
	}
	n := len(dst) - 1
	if len(u) > n {
		u = u[:n]
	}
	copy(dst, u)
	dst[len(u)] = 0
}

// confirmEngineStop — подтверждение полного выхода: диалог предупреждает,
// что движок запрета будет выключен. true — пользователь согласился.
// ConfirmEngineStop — экспортированная обёртка подтверждения полного
// выхода (MCP tray_action quit_full зовёт её).
func ConfirmEngineStop() bool {
	title, _ := windows.UTF16PtrFromString("ZPUI — Выход")
	msg, _ := windows.UTF16PtrFromString(
		"Полный выход выключит движок Запрета — обход блокировок остановится.\n\n" +
			"Если нужно оставить работающий Запрет — просто закройте приложение.\n\n" +
			"Закрыть ZPUI и выключить движок?",
	)
	btn, err := windows.MessageBox(windows.HWND(0), msg, title,
		windows.MB_YESNO|windows.MB_ICONWARNING|windows.MB_TOPMOST|windows.MB_SETFOREGROUND)
	const idYes = 6
	return err == nil && btn == idYes
}

func engineStateLabel(state, lang string) string {
	ru := [...]string{"Работает", "Остановлен", "Запускается", "Перезапуск", "Ошибка"}
	en := [...]string{"Running", "Stopped", "Starting", "Restarting", "Error"}
	l := ru
	if lang == "en" {
		l = en
	}
	switch state {
	case "running":
		return l[0]
	case "starting":
		return l[2]
	case "restarting":
		return l[3]
	case "error":
		return l[4]
	default:
		return l[1]
	}
}
