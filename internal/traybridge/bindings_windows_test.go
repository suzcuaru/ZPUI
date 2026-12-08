//go:build windows

package traybridge

import "testing"

// Аргумент действия — строка дословно: имя, похожее на число или булево,
// не должен превращаться в значение (через MCP аргумент тоже приходил строкой).
func TestParseArgStaysString(t *testing.T) {
	for _, s := range []string{"123", "true", "false", "0", "general (ZPUI SMART).bat", "on", "zapret", ""} {
		if v := ParseArg(s); v != s {
			t.Errorf("ParseArg(%q) = %#v, хотим строку дословно", s, v)
		}
	}
	v := ParseArg(`{"confirm":true}`)
	m, ok := v.(map[string]interface{})
	if !ok || m["confirm"] != true {
		t.Fatalf("ParseArg JSON object: %#v", v)
	}
	if v := ParseArg(`{"broken`); v != `{"broken` {
		t.Fatalf("битый JSON должен остаться строкой, got %#v", v)
	}
}

func TestRespHasError(t *testing.T) {
	if respHasError([]byte(`{"status":"ok"}`)) {
		t.Fatal("ok посчитан ошибкой")
	}
	if respHasError([]byte(`{"error":null}`)) {
		t.Fatal("error:null посчитан ошибкой")
	}
	if !respHasError([]byte(`{"error":"nope"}`)) {
		t.Fatal("ошибка не распознана")
	}
	if respHasError(nil) {
		t.Fatal("пустой ответ (соединение оборвано) — не отказ приложения")
	}
}

func TestIsQuitAction(t *testing.T) {
	for _, n := range []string{"quit_simple", "quit_full", "quitSimple", "quitFull"} {
		if !isQuitAction(n) {
			t.Errorf("%s — выход", n)
		}
	}
	for _, n := range []string{"restart_app", "engine", "open_updates"} {
		if isQuitAction(n) {
			t.Errorf("%s — не выход", n)
		}
	}
}

// Окно панели закрывается по перезапуску и выходам; «Выключить всё» — только
// с подтверждением из панели (иначе приложение спрашивает нативным диалогом,
// и пользователь может отказаться).
func TestIsPanelCloseAction(t *testing.T) {
	yes := map[string]interface{}{"confirm": true}
	no := map[string]interface{}{"confirm": false}
	cases := []struct {
		name string
		arg  interface{}
		want bool
	}{
		{"restart_app", "", true},
		{"restartApp", "", true},
		{"quit_simple", "", true},
		{"quitSimple", "", true},
		{"quit_full", yes, true},
		{"quit_full", no, false},
		{"quit_full", "", false},
		{"engine", "start", false},
		{"open", "", false},
	}
	for _, c := range cases {
		if got := isPanelCloseAction(c.name, c.arg); got != c.want {
			t.Errorf("isPanelCloseAction(%q, %#v) = %v, хотим %v", c.name, c.arg, got, c.want)
		}
	}
}

func TestHidePanelCallback(t *testing.T) {
	hidden := 0
	b := NewTrayBridge(nil, func() { hidden++ })
	b.HidePanel()
	if hidden != 1 {
		t.Fatalf("hide не вызван ( %d )", hidden)
	}
	NewTrayBridge(nil, nil).HidePanel()
}
