//go:build windows

package tray

import (
	"encoding/json"
	"fmt"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"zpui/internal/config"
	"zpui/internal/logger"
	"zpui/internal/power"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

// HoverPanelEnabled — сборочный флаг hover-превью иконки (мини-панель при
// наведении). По решению владельца дефолт OFF: при наведении показывается
// только классический текстовый тултип (NIF_TIP). Включается инъекцией
// ldflags: -X zpui/internal/tray.HoverPanelEnabled=true
var HoverPanelEnabled = false

// Controller — интерфейс управления окном и состоянием приложения.
// Реализуется main.App / internal/app.App (Wails runtime).
type Controller interface {
	GetCachedResourcePercent() int
	ShowWindow()
	ToggleWindow()
	Quit()
	CloseApp()
	HasZPUIUpdateAvailable() bool
	HasZapretUpdateAvailable() bool
	StartTrayUpdate(component string)

	// Данные и действия меню трея (спека tray-menu-rework R1–R5).
	EngineState() string
	EngineStrategy() string
	StartEngine()
	StopEngine()
	RestartAppTray()
	Strategies() []Strategy
	ApplyStrategy(filename string) error
	AutostartEnabled() bool
	ToggleAutostart() error
	TrafficSpeed() (down, up float64)
	ResolvedTheme() string

	// Мини-дашборд и быстрые тумблеры вкладки «Запрет» (tray-mini-dashboard).
	TrayDashboard() Dashboard
	DnsOn() bool
	SocksOn() bool
	TgOn() bool
	DnsSetEnabled(enabled bool) error
	ProxySetEnabled(enabled bool) error
	TgSetEnabled(enabled bool) error
}

// Strategy — пункт подменю «Смена стратегии» меню трея. Score валиден
// только при HasScore (нет замера — строка с «—» в конце списка).
type Strategy struct {
	Name     string
	Filename string
	Current  bool
	Score    float64
	HasScore bool
}

// DashSeries — серия графика доступности (как «Доступность ресурсов» на
// дашборде): точки-бакеты за 24ч (-1 — нет данных), текущий процент и
// счётчик ok/total для легенды.
type DashSeries struct {
	ID     string    `json:"id"`
	Points []float64 `json:"points"`
	Pct    int       `json:"pct"`
	OK     int       `json:"ok"`
	Total  int       `json:"total"`
}

// DashService — строка секции «Состояние» и тумблер вкладки «Запрет».
type DashService struct {
	On     bool   `json:"on"`
	Detail string `json:"detail"`
}

// Dashboard — данные мини-дашборда панели: три серии доступности
// (standard/key/user — как на дашборде приложения) и статусы сервисов.
type Dashboard struct {
	Series []DashSeries `json:"series"`
	Engine DashService  `json:"engine"`
	DNS    DashService  `json:"dns"`
	Socks  DashService  `json:"socks"`
	Tg     DashService  `json:"tg"`
}

const (
	panelHideFade = 160 * time.Millisecond
	modeHidden = 0
	modeMini   = 1
	modeFull   = 2

	viewMenu       = 0
	viewStrategies = 1

	panelClassName = "ZPUIPanel"

	// Логические размеры (масштабируются по DPI окна). panelW/panelH —
	// стартовый размер окна до первого resize-сообщения от HTML меню.
	panelW, panelH = 380, 560
	menuW          = 340
	menuHDefault   = 420
	menuHMax       = 640
	miniW, miniH   = 400, 68

	hoverDelay = 450 * time.Millisecond
	pushEvery  = 3 * time.Second

	// hideFade — длительность fade-out панели; реальное скрытие окна
	// откладывается на это время (после показа — мгновенно из кэша).
	hideFade = 160 * time.Millisecond
	// pendingTTL — клик по иконке до готовности панели открывается, когда
	// WebView прогрузится, если клик был не старше этого окна.
	pendingTTL = 2 * time.Second
	// cacheEvery — базовый интервал пересборки кэша состояния и данных
	// дашборда при скрытой панели (растягивается экономным режимом).
	cacheEvery = time.Minute

	stateFile = "tray-panel-state.json"
)

type App struct {
	cfg        *config.Config
	log        *logger.Logger
	controller Controller
	version    string
	iconData   []byte
	sandbox    bool
	quitting   atomic.Bool

	hwnd              uintptr
	hicon             uintptr
	taskbarCreatedMsg uint32

	panel      *edge.Chromium
	panelReady bool
	pageReady  bool
	panelMode  int
	panelScale float64
	panelTheme string
	anchor     point
	lastPush   time.Time
	mouseHook  uintptr
	menuH      int

	startedAt   time.Time
	firstShow   bool
	view        int
	pendingShow point
	pendingAt   time.Time
	hideTimer   *time.Timer

	// lastState — последний отрисованный снимок состояния (память + диск):
	// панель открывается мгновенно из него, свежие данные подтягиваются
	// сразу после показа.
	lastState   map[string]interface{}
	statePath   string
	stateSaving atomic.Bool

	dash      Dashboard
	dashAt    time.Time
	lastCache time.Time

	hoverPt    point
	hoverValid bool
	hoverSince time.Time
}

// activeTray — единственный экземпляр трея в процессе; нужен WndProc и хуку.
var activeTray *App

var trayWndProcPtr = syscall.NewCallback(trayWndProc)

func New(
	cfg *config.Config,
	log *logger.Logger,
	controller Controller,
	version string,
	iconData []byte,
) *App {
	return &App{
		cfg:        cfg,
		log:        log,
		controller: controller,
		version:    version,
		iconData:   iconData,
		panelMode:  modeHidden,
		menuH:      menuHDefault,
	}
}

// Run блокирует поток до завершения процесса. Вызывать на залоченном
// OS-потоке (main.go делает LockOSThread).
func (a *App) Run() error {
	if !comInitialize() {
		a.logf("COM already initialized with another threading model — WebView2 panel may fail")
	} else {
		defer comUninitialize()
	}
	activeTray = a
	a.startedAt = time.Now()
	a.taskbarCreatedMsg = registerWindowMessage("TaskbarCreated")

	if !registerPanelClass(panelClassName, trayWndProcPtr) {
		return fmt.Errorf("tray: RegisterClassEx failed")
	}
	a.hwnd = createPanelWindow(panelClassName, int32(panelW), int32(panelH))
	if a.hwnd == 0 {
		return fmt.Errorf("tray: CreateWindowEx failed")
	}
	if !a.addTrayIcon() {
		a.logf("tray icon add failed")
	}
	setTimer(a.hwnd, timerTick, 150)

	go a.updateInfoLoop()

	a.initPanel() // пампит сообщения, пока WebView2 создаётся; при фейле не возвращается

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
		case uintptr(wmOutsideClick):
			a.onOutsideClick()
		case uintptr(wmHidePanel):
			a.finishHide()
		case uintptr(a.taskbarCreatedMsg):
			// Перезапуск explorer / смена DPI — иконку надо поставить заново.
			a.destroyTrayIcon()
			a.addTrayIcon()
		case 0x0113: // WM_TIMER
			if wp == timerTick {
				a.tick()
			}
		case 0x0005: // WM_SIZE
			if a.panel != nil && a.panelReady {
				a.panel.Resize()
			}
		case uintptr(wmDestroy):
			a.removeHook()
			a.destroyTrayIcon()
			killTimer(hwnd, timerTick)
			a.stopHideTimer()
			procPostQuitMessage.Call(0)
		}
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, m, wp, lp)
	return r
}

func (a *App) onTrayMouse(ev uint32) {
	switch ev {
	case wmMouseMove:
		if pt, ok := getCursorPos(); ok {
			a.hoverPt = pt
			a.hoverValid = true
		}
	case wmLButtonUp:
		// ЛКМ открывает/закрывает главное окно (R3), панель при этом убираем.
		if a.panelMode != modeHidden {
			a.hidePanel()
		}
		a.controller.ToggleWindow()
	case wmRButtonUp:
		pt, ok := getCursorPos()
		if !ok {
			return
		}
		if !a.sandbox && notificationBlocked() {
			return
		}
		if a.panelMode == modeFull {
			a.hidePanel()
			return
		}
		a.showMenu(pt)
	}
}

func (a *App) onOutsideClick() {
	if a.panelMode != modeHidden {
		a.hidePanel()
	}
	a.hoverSince = time.Time{}
}

// tick — единый таймер 150 мс: закрытие меню по ESC, гейт fullscreen,
// периодическое обновление данных и (только при HoverPanelEnabled) ховер
// мини-панели.
func (a *App) tick() {
	if !a.panelReady {
		return
	}
	// В песочнице гейт fullscreen отключён: её задача — показывать UI
	// на любой машине, включая заблокированную консоль.
	if !a.sandbox && notificationBlocked() {
		if a.panelMode != modeHidden {
			a.hidePanel()
		}
		a.hoverSince = time.Time{}
		return
	}
	pt, ok := getCursorPos()
	switch a.panelMode {
	case modeMini:
		mini, _ := getWindowRect(a.hwnd)
		zone := a.hoverZone()
		if !ok || !(ptInRect(zone, pt) || ptInRect(mini, pt)) {
			a.hidePanel()
			a.hoverSince = time.Time{}
		}
	case modeFull:
		// Закрытие — только тумблер иконки и клик вне окна (политика
		// владельца): Esc панель не закрывает.
		if time.Since(a.lastPush) >= pushEvery {
			a.pushState()
		}
	default:
		a.maybeCacheState()
		if !HoverPanelEnabled {
			return
		}
		if a.hoverValid && ok && ptInRect(a.hoverZone(), pt) {
			if a.hoverSince.IsZero() {
				a.hoverSince = time.Now()
			} else if time.Since(a.hoverSince) >= hoverDelay {
				a.showMini(pt)
			}
		} else {
			a.hoverSince = time.Time{}
		}
	}
}

func (a *App) hoverZone() rect {
	return inflateRect(rect{a.hoverPt.X, a.hoverPt.Y, a.hoverPt.X, a.hoverPt.Y},
		int32(16*a.panelScale), int32(16*a.panelScale))
}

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
	return shellNotifyIcon(nimAdd, &nid)
}

func (a *App) destroyTrayIcon() {
	if a.hwnd == 0 {
		return
	}
	nid := notifyIconData{
		CbSize: uint32(unsafe.Sizeof(notifyIconData{})),
		HWnd:   a.hwnd,
		UID:    1,
	}
	shellNotifyIcon(nimDelete, &nid)
}

// setTipText заполняет SzTip нидаты: классический тултип иконки —
// состояние движка + доступность (hover-превью выключено, tray-menu-rework).
func (a *App) setTipText(nid *notifyIconData) {
	lang := "ru"
	if a.cfg != nil {
		lang = a.cfg.GetLanguage()
	}
	tip := "ZPUI — " + engineStateLabel(a.controller.EngineState(), lang)
	if pct := a.controller.GetCachedResourcePercent(); pct >= 0 {
		tip += fmt.Sprintf(" · %d%%", pct)
	}
	copyUTF16(nid.SzTip[:], tip)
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

// updateInfoLoop — периодическое обновление тултипа иконки.
func (a *App) updateInfoLoop() {
	for {
		if a.hwnd != 0 {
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
		time.Sleep(5 * time.Second)
	}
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
// выхода (тонкий клиент ZPUI-Tray через MCP tray_action quit_full).
func ConfirmEngineStop() bool {
	return confirmEngineStop()
}

// quitAfterFade — скрыть панель (fade 160 мс) и исполнить действие в фоне:
// тяжёлые quit/restart-операции не блокируют STA-поток панели (иначе
// Windows рисует ghost-копию — «серость»).
func (t *App) quitAfterFade(action func()) {
	t.quitting.Store(true)
	t.hidePanel()
	go func() {
		time.Sleep(panelHideFade)
		action()
	}()
}

func confirmEngineStop() bool {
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

// buildState — снимок состояния приложения для меню трея (R4: данные из
// internal, тот же процесс, без сети).
func (a *App) buildState() map[string]interface{} {
	lang := "ru"
	if a.cfg != nil {
		lang = a.cfg.GetLanguage()
	}

	dl, ul := a.controller.TrafficSpeed()
	return map[string]interface{}{
		"lang":    lang,
		"version": a.version,
		"sandbox": a.sandbox,
		"engine": map[string]interface{}{
			"state":    a.controller.EngineState(),
			"strategy": a.controller.EngineStrategy(),
		},
		"updates": map[string]interface{}{
			"zpui":   a.controller.HasZPUIUpdateAvailable(),
			"zapret": a.controller.HasZapretUpdateAvailable(),
		},
		"autostart":  a.controller.AutostartEnabled(),
		"strategies": a.controller.Strategies(),
		"theme":      a.controller.ResolvedTheme(),
		"availability": map[string]interface{}{
			"percent": a.controller.GetCachedResourcePercent(),
		},
		"speed": map[string]interface{}{
			"down": dl,
			"up":   ul,
		},
		"dns":       map[string]interface{}{"on": a.controller.DnsOn()},
		"socks":     map[string]interface{}{"on": a.controller.SocksOn()},
		"tg":        map[string]interface{}{"on": a.controller.TgOn()},
		"dashboard": a.dashData(),
	}
}

// dashData — снимок мини-дашборда с кэшем: DB-запросы истории доступности
// не должны идти на каждый pushState (раз в ~минуту, интервал растягивается
// экономным режимом).
func (a *App) dashData() Dashboard {
	if a.dashAt.IsZero() || time.Since(a.dashAt) >= power.Stretch(cacheEvery) {
		a.dash = a.controller.TrayDashboard()
		a.dashAt = time.Now()
	}
	return a.dash
}

// maybeCacheState — панель скрыта: освежаем кэш состояния, чтобы открытие
// рисовало свежие данные до первого pushState.
func (a *App) maybeCacheState() {
	if !a.lastCache.IsZero() && time.Since(a.lastCache) < power.Stretch(cacheEvery) {
		return
	}
	a.lastCache = time.Now()
	st := a.buildState()
	a.lastState = st
	a.persistState()
}

// panelMessage — колбэк WebMessageReceived: HTML панели присылает JSON
// {"type":"...","name":"...","arg":"..."} (выполняется на tray-потоке).
func (a *App) panelMessage(message string) {
	var m struct {
		Type string `json:"type"`
		Name string `json:"name"`
		Arg  string `json:"arg"`
		H    int    `json:"h"`
	}
	if json.Unmarshal([]byte(message), &m) != nil {
		return
	}
	switch m.Type {
	case "ready":
		a.pageReady = true
		a.logf("panel: page ready in %s", time.Since(a.startedAt).Round(time.Millisecond))
		if !a.sandbox && a.lastState != nil {
			// Мгновенный контент: последнее состояние рисуется до показа окна.
			a.applyPanelTheme(a.lastState)
			a.evalApply(a.lastState)
		}
		// Песочница показывает панель сразу после загрузки страницы; клик
		// по иконке до готовности — открываем, если он ещё свежий.
		if a.sandbox {
			a.showMenu(a.anchor)
		} else if a.pendingFresh() {
			a.showMenu(a.pendingShow)
			a.clearPending()
			return
		}
		a.pushState()
	case "action":
		a.panelAction(m.Name, m.Arg)
	case "view":
		// Любое подменю (strategies/zapret) — фиксированный размер окна:
		// resize из него игнорируется.
		if m.Name == "menu" {
			a.view = viewMenu
		} else {
			a.view = viewStrategies
		}
	case "resize":
		a.onMenuResize(m.H)
	}
}

// onMenuResize — HTML меню сообщает свою фактическую высоту (CSS px),
// окно подгоняется под контент. Подменю стратегий размер окна не меняет
// (список скроллится внутри фиксированной высоты).
func (a *App) onMenuResize(h int) {
	if a.view == viewStrategies {
		return
	}
	if h < 80 {
		h = 80
	}
	if h > menuHMax {
		h = menuHMax
	}
	if h == a.menuH {
		return
	}
	a.menuH = h
	if a.panelMode == modeFull {
		a.layoutPanel(menuW, a.menuH, a.anchor)
	}
}

func (a *App) panelAction(name, arg string) {
	switch name {
	case "open":
		// «Открыть ZPUI» из старого дискового HTML (components\tray) —
		// просто открыть окно.
		a.hidePanel()
		a.controller.ShowWindow()
	case "dns", "socks", "tg":
		// Тумблеры вкладки «Запрет»: применяются сразу, панель не закрывается.
		on := arg != "off"
		go func() {
			var err error
			switch name {
			case "dns":
				err = a.controller.DnsSetEnabled(on)
			case "socks":
				err = a.controller.ProxySetEnabled(on)
			case "tg":
				err = a.controller.TgSetEnabled(on)
			}
			if err != nil {
				a.logf("%s -> %v: %v", name, on, err)
			}
		}()
		// Свежие состояния подтянутся на ближайшем тике (150 мс).
		a.lastPush = time.Time{}
	case "engine":
		// Политика закрытия: панель остаётся открытой (закрывают только
		// тумблер иконки и клик вне окна).
		if a.controller.EngineState() == "running" {
			a.controller.StopEngine()
		} else {
			a.controller.StartEngine()
		}
		a.lastPush = time.Time{}
	case "app":
		if arg != "restart" {
			return
		}
		// Перезапуск закрывает процесс — панель уходит вместе с ним.
		a.hidePanel()
		a.controller.RestartAppTray()
	case "setStrategy":
		if arg == "" {
			return
		}
		go func() {
			if err := a.controller.ApplyStrategy(arg); err != nil {
				a.logf("strategy %s: %v", arg, err)
			}
		}()
		a.lastPush = time.Time{}
	case "updateZpui":
		a.controller.StartTrayUpdate("ZPUI")
	case "updateZapret":
		a.controller.StartTrayUpdate("zapret")
	case "autostart":
		go func() {
			if err := a.controller.ToggleAutostart(); err != nil {
				a.logf("autostart toggle failed: %v", err)
			}
		}()
		a.lastPush = time.Time{}
	case "quitSimple":
		// Простой выход: закрыть приложение, движок/служба продолжают работать.
		a.quitAfterFade(func() {
			if a.sandbox {
				a.controller.Quit()
			} else {
				a.controller.CloseApp()
			}
		})
	case "quitFull":
		// Полный выход: закрыть приложение, выключить движок, вернуть DNS.
		a.quitAfterFade(func() {
			if a.sandbox || confirmEngineStop() {
				a.controller.Quit()
			}
		})
	case "toggleMini":
		if !a.sandbox {
			return
		}
		if a.panelMode == modeMini {
			a.showMenu(a.anchor)
		} else {
			a.showMini(a.anchor)
		}
	}
}
