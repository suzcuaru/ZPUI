//go:build windows

package traybridge

// TrayBridge — Wails-биндинги панели трея (спека 2026-12-07-tray-smarttune-
// foldin, T1): единый транспорт панели вместо MCP HTTP. Публикуются как
// window.go.traybridge.TrayBridge.<Method> (пакет.Структура.метод).
// Данные — roundtrip к мосту (pipe в главном ZPUI.exe).
//
// Два исхода нерабочего моста различаются (фронт после одной ошибки GetState
// показывает офлайн-вид): трубы нет — приложение не запущено, офлайн-маркер;
// труба есть, но ответ не пришёл — приложение живо и занято (переустановка
// службы), обычная ошибка, без офлайна и без локальных фолбэков.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"golang.org/x/sys/windows"

	"zpui/internal/executil"
)

// zpuiMutexName — именованный мьютекс единственного экземпляра ZPUI
// (internal/singleinstance); стабильный межпроцессный контракт.
const zpuiMutexName = `Local\ZPUI-Instance-Mutex`

// OfflineMarker — ответ биндинга при недоступном мосте. Топ-левел `error`
// сюда не кладём: для фронта это отдельный сигнал.
const OfflineMarker = `{"offline":true}`

// Сроки roundtrip: состояние — как CALL_TIMEOUT_MS фронта (8 с); действие —
// заведомо дольше ACTION_TIMEOUT_MS фронта (10 с), чтобы фронт отказывался
// первым — та же семантика, что была у MCP (медленное действие доводится
// приложением, свежее состояние подъедет опросом).
const (
	stateTimeout  = 8 * time.Second
	actionTimeout = 12 * time.Second

	// appGoneWait — сколько ждать ухода приложения после «Выхода»: полный
	// выход останавливает службы (до 15 с) и только затем завершается.
	appGoneWait = 25 * time.Second
)

// TrayBridge — биндинги панели.
type TrayBridge struct {
	ctx  context.Context
	quit func()
	hide func()
}

// NewTrayBridge — quit вызывается при QuitPanel и офлайн quit_simple, hide —
// когда окно панели закрывается по действию (перезапуск, выходы, запуск ZPUI).
func NewTrayBridge(quit, hide func()) *TrayBridge {
	return &TrayBridge{quit: quit, hide: hide}
}

// SetContext — контекст Wails-окна панели (для QuitPanel).
func (b *TrayBridge) SetContext(ctx context.Context) { b.ctx = ctx }

// GetState — снимок состояния (тот же shape, что MCP tray_get_state).
func (b *TrayBridge) GetState() string {
	raw, err := Call(BridgePipeName, StateRequest(), stateTimeout)
	if err != nil {
		return OfflineMarker
	}
	return string(raw)
}

// Action — действие (MCP tray_action); arg — строка, JSON-объект разворачивается.
func (b *TrayBridge) Action(name, arg string) string {
	parsed := ParseArg(arg)
	raw, err := Call(BridgePipeName, ActionRequest(name, parsed), actionTimeout)
	if errors.Is(err, ErrOffline) {
		return b.offlineAction(name)
	}
	// «Выход»/«Выключить всё»: иконка трея живёт в главном exe — ушло
	// приложение, уходит и панель (решение владельца 06.12: выходы панели
	// гасят и трей). Приложение завершается асинхронно и часто не успевает
	// ответить — ориентируемся на факт, а не на ответ.
	if isQuitAction(name) && !respHasError(raw) {
		go b.quitWhenAppGone()
	}
	// Перезапуск и выходы: окно панели закрывается сразу (решение владельца
	// 07.12) — иначе панель висит над перезапускаемым приложением с офлайн-видом.
	if isPanelCloseAction(name, parsed) && !respHasError(raw) {
		b.HidePanel()
	}
	if err != nil {
		return callError(err)
	}
	return string(raw)
}

// SettingsSet — настройка «Управления» (MCP tray_settings_set); value —
// строка (JSON/bool/плоская строка — см. ParseValue).
func (b *TrayBridge) SettingsSet(key, value string) string {
	raw, err := Call(BridgePipeName, SettingsRequest(key, ParseValue(value)), stateTimeout)
	if err != nil {
		return callError(err)
	}
	return string(raw)
}

func isQuitAction(name string) bool {
	return name == "quit_simple" || name == "quit_full" ||
		name == "quitSimple" || name == "quitFull"
}

// isPanelCloseAction — действия, после которых окно панели закрывается:
// перезапуск (приложение уходит и возвращается), «Выход». «Выключить всё»
// без confirm приложение спрашивает нативным диалогом — пока пользователь
// не согласился, панель остаётся на месте.
func isPanelCloseAction(name string, arg interface{}) bool {
	switch name {
	case "restart_app", "restartApp", "quit_simple", "quitSimple":
		return true
	case "quit_full", "quitFull":
		m, _ := arg.(map[string]interface{})
		on, _ := m["confirm"].(bool)
		return on
	}
	return false
}

func respHasError(raw []byte) bool {
	var m struct {
		Error json.RawMessage `json:"error"`
	}
	return json.Unmarshal(raw, &m) == nil && len(m.Error) > 0 && string(m.Error) != "null"
}

func callError(err error) string {
	b, _ := json.Marshal(map[string]string{"error": err.Error()})
	return string(b)
}

// quitWhenAppGone — дождаться ухода главного приложения (мьютекс экземпляра
// освобождён) и закрыть панель. Приложение живёт дольше appGoneWait — выход
// не состоялся, панель остаётся.
func (b *TrayBridge) quitWhenAppGone() {
	deadline := time.Now().Add(appGoneWait)
	for time.Now().Before(deadline) {
		if !zpuiRunning() {
			b.QuitPanel()
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// offlineAction — два имени, работающие при незапущенном приложении
// (офлайн-вью панели): restart_app поднимает ZPUI, quit_simple завершает
// саму панель. Остальные — офлайн-маркер.
func (b *TrayBridge) offlineAction(name string) string {
	switch name {
	case "restart_app", "restartApp":
		return b.launchAndHide()
	case "quit_simple", "quitSimple":
		return b.QuitPanel()
	}
	return OfflineMarker
}

// LaunchZPUI — запуск приложения тем же exe (панель — второй процесс того же
// ZPUI.exe) и закрытие панели: кнопка своё отработала, в онлайн панель
// вернётся сама, когда поднимется мост.
func (b *TrayBridge) LaunchZPUI() string {
	return b.launchAndHide()
}

func (b *TrayBridge) launchAndHide() string {
	res := b.launchZPUI()
	if !respHasError([]byte(res)) {
		b.HidePanel()
	}
	return res
}

func (b *TrayBridge) launchZPUI() string {
	exePath, err := os.Executable()
	if err != nil {
		return callError(err)
	}
	if zpuiRunning() {
		return `{"status":"ok","running":true}`
	}
	cmd := executil.HiddenCmd(exePath)
	if err := cmd.Start(); err != nil {
		return callError(err)
	}
	_ = cmd.Process.Release()
	return `{"status":"ok"}`
}

// HidePanel — скрыть окно панели; процесс живёт (панель переживает перезапуск
// приложения и открывается по ПКМ уже тёплой).
func (b *TrayBridge) HidePanel() {
	if b.hide != nil {
		b.hide()
	}
}

// QuitPanel — завершить панель; ZPUI/движок/службу не трогает.
func (b *TrayBridge) QuitPanel() string {
	if b.quit != nil {
		go b.quit()
	} else if b.ctx != nil {
		go wailsruntime.Quit(b.ctx)
	}
	return `{"status":"ok"}`
}

// zpuiRunning — жив ли главный ZPUI по его instance-мьютексу.
func zpuiRunning() bool {
	name, err := windows.UTF16PtrFromString(zpuiMutexName)
	if err != nil {
		return false
	}
	h, err := windows.CreateMutex(nil, false, name)
	if h != 0 {
		windows.CloseHandle(h)
	}
	return err == windows.ERROR_ALREADY_EXISTS
}
