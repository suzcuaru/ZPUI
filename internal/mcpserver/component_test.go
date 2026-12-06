package mcpserver

import (
	"net/http"
	"testing"
)

// newComponentTestServer — сервер с двумя валидными Bearer-ключами:
// агентским и компонентным (трей/панель, решение владельца 06.12).
func newComponentTestServer() *Server {
	return New(Options{
		Version:      "test",
		Key:          func() string { return "agentkey" },
		ComponentKey: func() string { return "componentkey" },
		Dispatch: func(name string, args map[string]interface{}) (interface{}, error) {
			return map[string]interface{}{"ok": true}, nil
		},
	})
}

const initBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":"tray-panel"}}}`

// TestComponentKeyAuth — ключ компонентов проходит авторизацию наравне с
// агентским, неверный ключ отбит, агентские сессии для компонента не
// создаются (ни initialize, ни touch на tools/call).
func TestComponentKeyAuth(t *testing.T) {
	s := newComponentTestServer()

	if rr := post(s, "componentkey", initBody, nil); rr.Code != http.StatusOK {
		t.Fatalf("component key: want 200, got %d", rr.Code)
	}
	if rr := post(s, "wrong", initBody, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("wrong key: want 401, got %d", rr.Code)
	}
	if got := len(s.Sessions()); got != 0 {
		t.Fatalf("component key must not create agent sessions, got %d", got)
	}

	if rr := post(s, "agentkey", initBody, nil); rr.Code != http.StatusOK {
		t.Fatalf("agent key: want 200, got %d", rr.Code)
	}
	sess := s.Sessions()
	if len(sess) != 1 || sess[0].Name != "tray-panel" {
		t.Fatalf("agent session missing: %+v", sess)
	}

	if rr := post(s, "componentkey", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"anything"}}`, nil); rr.Code != http.StatusOK {
		t.Fatalf("component tools/call: want 200, got %d", rr.Code)
	}
	if got := len(s.Sessions()); got != 1 {
		t.Fatalf("component calls must not add agent sessions, got %d", got)
	}
}

// TestComponentKeySurvivesAgentKeyRotation — ротация агентского ключа
// (RegenerateMcpKey в модалке) не ломает компоненты.
func TestComponentKeySurvivesAgentKeyRotation(t *testing.T) {
	agentKey := "agentkey1"
	s := New(Options{
		Version:      "test",
		Key:          func() string { return agentKey },
		ComponentKey: func() string { return "componentkey" },
	})

	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	if rr := post(s, "agentkey1", ping, nil); rr.Code != http.StatusOK {
		t.Fatalf("agent key before rotation: want 200, got %d", rr.Code)
	}
	agentKey = "rotated"
	if rr := post(s, "agentkey1", ping, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("old agent key after rotation: want 401, got %d", rr.Code)
	}
	if rr := post(s, "componentkey", ping, nil); rr.Code != http.StatusOK {
		t.Fatalf("component key after agent rotation: want 200, got %d", rr.Code)
	}
}

// TestEmptyKeysRejected — пустые ключи (до первой генерации) ничего не
// открывают: Bearer с пустым значением отбит ещё на длине заголовка.
func TestEmptyKeysRejected(t *testing.T) {
	s := New(Options{
		Version:      "test",
		Key:          func() string { return "" },
		ComponentKey: func() string { return "" },
	})
	if rr := post(s, "", initBody, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("empty keys: want 401, got %d", rr.Code)
	}
}
