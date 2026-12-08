package traybridge

import (
	"encoding/json"
	"strings"
	"testing"
)

// inMemoryDispatch — имитация тонкого диспетчера internal/app
// (mcpTrayState/mcpTrayAction/mcpTraySettingsSet одним свитчем).
func inMemoryDispatch(method string, args map[string]interface{}) (interface{}, error) {
	switch method {
	case "get_state":
		return map[string]interface{}{"status": "ok", "engine": map[string]interface{}{"state": "running"}}, nil
	case "action":
		name, _ := args["name"].(string)
		if name == "" {
			return nil, errTest("аргумент name обязателен")
		}
		return map[string]interface{}{"status": "ok", "acted": name}, nil
	case "settings_set":
		key, _ := args["key"].(string)
		if key == "" {
			return nil, errTest("аргумент key обязателен")
		}
		return map[string]interface{}{"status": "ok"}, nil
	}
	return nil, errTest("неизвестный метод: " + method)
}

type errTest string

func (e errTest) Error() string { return string(e) }

func respMap(t *testing.T, raw []byte) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("response not JSON: %v (%q)", err, string(raw))
	}
	return m
}

func TestBridgeGetState(t *testing.T) {
	out := HandleBridgeLine(inMemoryDispatch, []byte(`{"method":"get_state"}`))
	m := respMap(t, out)
	if m["status"] != "ok" {
		t.Fatalf("status: %v", m["status"])
	}
	eng, _ := m["engine"].(map[string]interface{})
	if eng == nil || eng["state"] != "running" {
		t.Fatalf("engine shape mismatch: %v", m)
	}
}

func TestBridgeAction(t *testing.T) {
	out := HandleBridgeLine(inMemoryDispatch, []byte(`{"method":"action","args":{"name":"engine","arg":"stop"}}`))
	m := respMap(t, out)
	if m["acted"] != "engine" {
		t.Fatalf("action args lost: %v", m)
	}

	out = HandleBridgeLine(inMemoryDispatch, []byte(`{"method":"action"}`))
	m = respMap(t, out)
	if m["error"] == nil {
		t.Fatalf("expected error for missing name: %v", m)
	}
}

func TestBridgeSettingsSet(t *testing.T) {
	out := HandleBridgeLine(inMemoryDispatch, []byte(`{"method":"settings_set","args":{"key":"lang","value":"ru"}}`))
	m := respMap(t, out)
	if m["status"] != "ok" {
		t.Fatalf("settings_set failed: %v", m)
	}
}

func TestBridgeUnknownMethod(t *testing.T) {
	out := HandleBridgeLine(inMemoryDispatch, []byte(`{"method":"hack"}`))
	m := respMap(t, out)
	if m["error"] == nil {
		t.Fatalf("expected error for unknown method: %v", m)
	}
}

func TestBridgeBadLine(t *testing.T) {
	out := HandleBridgeLine(inMemoryDispatch, []byte(`not-json`))
	m := respMap(t, out)
	if m["error"] == nil {
		t.Fatalf("expected error for bad line: %v", m)
	}
}

func TestRequestBuildersShape(t *testing.T) {
	req := ActionRequest("dns", "on")
	var m map[string]interface{}
	if err := json.Unmarshal(req, &m); err != nil {
		t.Fatalf("ActionRequest: %v", err)
	}
	args, _ := m["args"].(map[string]interface{})
	if args["name"] != "dns" || args["arg"] != "on" {
		t.Fatalf("ActionRequest shape: %v", m)
	}

	req = SettingsRequest("sound", ParseValue("true"))
	if err := json.Unmarshal(req, &m); err != nil {
		t.Fatalf("SettingsRequest: %v", err)
	}
	args, _ = m["args"].(map[string]interface{})
	if args["value"] != true {
		t.Fatalf("ParseValue bool: %v", args)
	}
	if ParseValue("15m") != "15m" {
		t.Fatalf("ParseValue passthrough broken")
	}
	if v := ParseValue(`{"confirm":true}`); v == nil {
		t.Fatalf("ParseValue JSON object lost")
	}
	if v := ParseValue(`{"a":1}`); v == nil {
		t.Fatalf("ParseValue JSON object lost")
	} else {
		if _, ok := v.(map[string]interface{}); !ok {
			t.Fatalf("ParseValue JSON object type: %T", v)
		}
	}
	if ParseValue("") != "" {
		t.Fatalf("ParseValue empty passthrough broken")
	}
}

func TestPanelCommandRoundtrip(t *testing.T) {
	cmd, x, y, err := ParsePanelCommand(PanelToggle(1200, 340))
	if err != nil {
		t.Fatalf("toggle parse: %v", err)
	}
	if cmd != "toggle" || x != 1200 || y != 340 {
		t.Fatalf("toggle: %s %v %v", cmd, x, y)
	}
	cmd, _, _, err = ParsePanelCommand(PanelHide())
	if err != nil || cmd != "hide" {
		t.Fatalf("hide: %v %s", err, cmd)
	}
	cmd, _, _, err = ParsePanelCommand(PanelQuit())
	if err != nil || cmd != "quit" {
		t.Fatalf("quit: %v %s", err, cmd)
	}
	if _, _, _, err := ParsePanelCommand([]byte(`{"cmd":"boom"}`)); err == nil || !strings.Contains(err.Error(), "неизвестная команда") {
		t.Fatalf("unknown cmd accepted: %v", err)
	}
}
