//go:build windows

package tray

import (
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

	"golang.org/x/sys/windows"
)

// TrayInstanceMutex — именованный мьютекс единственного экземпляра тонкого
// клиента ZPUI-Tray.exe. Стабильный контракт между процессами: плагин им
// гарантирует единственность (cmd/trayapp), базовый трей ZPUI по нему
// снимает/возвращает свою иконку (handoffLoop).
const TrayInstanceMutex = `Local\ZPUI-Tray-Instance`

const (
	// handoffEvery — период проверки мьютекса плагина (спека: раз в 3 с).
	handoffEvery = 3 * time.Second
	// tipRefreshEvery — период обновления тултипа иконки.
	tipRefreshEvery = 5 * time.Second

	trayClassName = "ZPUITray"

	// id пунктов нативного меню (см. menuItems / menuAction).
	menuCmdOpen       = 1
	menuCmdRestart    = 2
	menuCmdQuitSimple = 3
	menuCmdQuitFull   = 4
)

// Controller — интерфейс управления приложением из трея (нативное меню,
// тултип). Реализуется internal/app.App (Wails runtime); полный набор данных
// и действий панели живёт в MCP-мосте (internal/app/app_tray_mcp.go).
type Controller interface {
	GetCachedResourcePercent() int
	ShowWindow()
	EngineState() string
	RestartAppTray()
	CloseApp()
	FullExit()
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

	pluginExeExists bool  // компонент tray установлен (components/tray/ZPUI-Tray.exe)
	pluginLaunches  int32 // неудачных перезапусков плагина подряд (≥3 → вернуть свой значок)
	pluginLastLaunch atomic.Int64 // unix-сек последней попытки запуска плагина

	taskbarCreatedMsg uint32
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
	pluginExe := ""
	if exeDir != "" {
		pluginExe = filepath.Join(exeDir, "components", "tray", "ZPUI-Tray.exe")
	}
	return &App{
		cfg:             cfg,
		log:             log,
		controller:      controller,
		version:         version,
		iconData:        iconData,
		exeDir:          exeDir,
		pluginExeExists: func() bool { _, err := os.Stat(pluginExe); return err == nil }(),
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
	if !a.pluginExeExists {
		a.addTrayIcon()
	}
	a.mu.Unlock()
	if a.pluginExeExists {
		a.logf("tray: plugin component installed - own icon suppressed until plugin gives up")
	}
	a.logf("tray: classic tray started (v%s)", a.version)

	go a.tipLoop()
	go a.handoffLoop()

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
			// Перезапуск explorer / смена DPI: иконку, стоявшую до этого,
			// надо поставить заново (если она снята handoff'ом — не трогаем).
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

// onTrayMouse — базовый классический трей (спека tray-plugin-redesign §2.3):
// ЛКМ — показать окно ZPUI, ПКМ — нативное меню.
func (a *App) onTrayMouse(ev uint32) {
	switch ev {
	case wmLButtonUp:
		a.controller.ShowWindow()
	case wmRButtonUp:
		pt, ok := getCursorPos()
		if !ok {
			return
		}
		a.showMenu(pt)
	}
}

// ── Нативное меню ПКМ ──

// menuItem — пункт нативного меню; ID 0 — разделитель.
type menuItem struct {
	ID      uint32
	Label   string
	Default bool
}

// menuItems — подписи пунктов по языку приложения (локалей Go-стороны для
// этих строк нет — локальный мини-словарь).
func menuItems(lang string) []menuItem {
	if lang == "en" {
		return []menuItem{
			{ID: menuCmdOpen, Label: "Open ZPUI", Default: true},
			{ID: menuCmdRestart, Label: "Restart"},
			{ID: 0},
			{ID: menuCmdQuitSimple, Label: "Quit"},
			{ID: menuCmdQuitFull, Label: "Full exit"},
		}
	}
	return []menuItem{
		{ID: menuCmdOpen, Label: "Открыть ZPUI", Default: true},
		{ID: menuCmdRestart, Label: "Перезапустить"},
		{ID: 0},
		{ID: menuCmdQuitSimple, Label: "Выход"},
		{ID: menuCmdQuitFull, Label: "Полный выход"},
	}
}

// menuAction — действие по id пункта (чистая функция — покрыта тестами).
func menuAction(id uint32) string {
	switch id {
	case menuCmdOpen:
		return "open"
	case menuCmdRestart:
		return "restart"
	case menuCmdQuitSimple:
		return "quit_simple"
	case menuCmdQuitFull:
		return "quit_full"
	}
	return ""
}

// showMenu — нативное Win32-меню у курсора: TrackPopupMenu с TPM_RETURNCMD.
// SetForegroundWindow + WM_NULL — классический трюк MSDN: без перевода
// фокуса меню не закрывается по клику вне, без WM_NULL второй показ
// залипает.
func (a *App) showMenu(pt point) {
	hMenu := createPopupMenu()
	if hMenu == 0 {
		return
	}
	for _, it := range menuItems(a.lang()) {
		if it.ID == 0 {
			appendMenu(hMenu, mfSeparator, 0, "")
			continue
		}
		appendMenu(hMenu, mfString, it.ID, it.Label)
	}
	setMenuDefaultItem(hMenu, menuCmdOpen)

	setForegroundWindow(a.hwnd)
	cmd := trackPopupMenu(hMenu, tpmRightButton|tpmRightAlign|tpmBottomAlign|tpmRetCmd, pt, a.hwnd)
	destroyMenu(hMenu)
	postMessage(a.hwnd, 0, 0, 0) // WM_NULL
	if cmd != 0 {
		a.handleMenuCommand(cmd)
	}
}

// handleMenuCommand — исполнение выбранного пункта. Выход/перезапуск убивают
// процесс — в фоне, чтобы не блокировать message-поток трея.
func (a *App) handleMenuCommand(id uint32) {
	switch menuAction(id) {
	case "open":
		a.controller.ShowWindow()
	case "restart":
		go a.controller.RestartAppTray()
	case "quit_simple":
		go a.controller.CloseApp()
	case "quit_full":
		go func() {
			if ConfirmEngineStop() {
				a.controller.FullExit()
			}
		}()
	}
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

// tipLoop — периодическое обновление тултипа; при снятой handoff'ом иконке
// ничего не делает (не спамит Shell_NotifyIcon).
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

// ── Handoff с плагином ZPUI-Tray ──

// TrayPluginRunning — запущен ли тонкий клиент ZPUI-Tray.exe (по его
// instance-мьютексу). Экспорт для автозапуска плагина при старте приложения.
func TrayPluginRunning() bool {
	return trayInstanceRunning(TrayInstanceMutex)
}

// EnsureTrayPluginLaunched — запустить установленный трей-плагин
// (components\tray\ZPUI-Tray.exe), если он есть и ещё не запущен.
// Вызывается при старте приложения (владелец 06.12: плагин — основной трей);
// handoff-цикл после его старта снимет встроенный значок.
func EnsureTrayPluginLaunched(exeDir string, logf func(level, msg string)) {
	exe := filepath.Join(exeDir, "components", "tray", "ZPUI-Tray.exe")
	if _, err := os.Stat(exe); err != nil {
		return
	}
	if TrayPluginRunning() {
		return
	}
	cmd := executil.DetachedCmd(exe)
	if err := cmd.Start(); err != nil {
		if logf != nil {
			logf("warn", "tray plugin launch failed: " + err.Error())
		}
		return
	}
	if logf != nil {
		logf("info", "tray plugin launched")
	}
}

// trayInstanceRunning — жив ли плагин по его instance-мьютексу (OpenMutex:
// существование объекта — единственный факт, который нужен).
func trayInstanceRunning(name string) bool {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return false
	}
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, p)
	if h != 0 {
		windows.CloseHandle(h)
	}
	return err == nil
}

// handoffIconState — целевое состояние своей иконки (чистая функция —
// покрыта тестами): компонент плагина установлен → свой значок не возвращаем
// вообще (владелец 06.12: базовый значок — только когда плагина нет вовсе;
// упавший плагин перезапустит maybeRelaunchPlugin); компонента нет → плагин
// запущен → снимаем, плагин закрыт → возвращаемся. changed=false — состояние
// не менялось, Shell_NotifyIcon не дёргаем.
func handoffIconState(pluginRunning, iconUp, pluginExeExists bool) (wantUp, changed bool) {
	if pluginExeExists {
		return false, iconUp
	}
	wantUp = !pluginRunning
	return wantUp, wantUp != iconUp
}

// handoffLoop — горутина handoff: раз в 3 с сверяет факт жизни плагина со
// своей иконкой и приводит их в соответствие. Плагин установлен, но не
// запущен (умер/не стартовал) — перезапускаем с кулдауном 60 с: плагин —
// основной трей (решение владельца 06.12), молча потерять его нельзя.
func (a *App) handoffLoop() {
	for !a.quitting.Load() {
		plugin := trayInstanceRunning(TrayInstanceMutex)
		if !plugin {
			a.maybeRelaunchPlugin()
		}
		a.mu.Lock()
		want, changed := handoffIconState(plugin, a.iconUp, a.pluginExeExists)
		if changed {
			if want {
				a.addTrayIcon()
			} else {
				a.removeTrayIcon()
				a.logf("tray: icon handed off to ZPUI-Tray plugin")
			}
		}
		a.mu.Unlock()
		time.Sleep(handoffEvery)
	}
}

// maybeRelaunchPlugin — перезапуск установленного плагина не чаще раза в
// 60 с (полужирный спам-гард: сломанный exe не должен долбить запуски).
func (a *App) maybeRelaunchPlugin() {
	if a.exeDir == "" {
		return
	}
	now := time.Now().Unix()
	last := a.pluginLastLaunch.Load()
	if last != 0 && now-last < 60 {
		return
	}
	a.pluginLastLaunch.Store(now)
	EnsureTrayPluginLaunched(a.exeDir, func(level, msg string) {
		if a.log != nil {
			a.log.Warn("tray", msg)
		}
	})
}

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
// выхода (MCP tray_action quit_full и классическое меню зовут её).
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
