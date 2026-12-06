package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"zpui/internal/mcpserver"
)

func okHandler(mode *atomic.Int32) http.HandlerFunc {
	// mode: 0 = офлайн (503), 1 = живой MCP (tools/call → state)
	return func(w http.ResponseWriter, r *http.Request) {
		if mode.Load() != 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Method string `json:"method"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		if err := json.Unmarshal(body, &req); err != nil || req.Method != "tools/call" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		text := `{"status":"ok"}`
		if req.Params.Name == "tray_get_state" {
			text = `{"status":"ok","engine":{"state":"running","strategy":"general"},"availability":{"percent":82}}`
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":` +
			jsonQuote(text) + `}],"isError":false}}`))
	}
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func newTestConnector(t *testing.T, h http.Handler) *Connector {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return newConnectorFor(srv.URL, "testkey", srv.Client())
}

// TestConnectorOfflineDetect — недоступность MCP: вызов с ошибкой и офлайн;
// после оживления сервера — онлайн с последним снимком.
func TestConnectorOfflineDetect(t *testing.T) {
	var mode atomic.Int32
	mode.Store(0)
	c := newTestConnector(t, okHandler(&mode))

	if _, err := c.GetState(); err == nil {
		t.Fatal("offline server must fail GetState")
	}
	if c.Online() {
		t.Fatal("connector must be offline after failed call")
	}

	mode.Store(1)
	st, err := c.GetState()
	if err != nil {
		t.Fatalf("GetState after recovery: %v", err)
	}
	if !c.Online() {
		t.Fatal("connector must be online after success")
	}
	var m map[string]interface{}
	if err := json.Unmarshal(st, &m); err != nil {
		t.Fatalf("state not json: %v", err)
	}
	if m["status"] != "ok" {
		t.Fatalf("state: %v", m)
	}
	if !strings.Contains(string(c.LastState()), "engine") {
		t.Fatal("last state not cached")
	}

	// Ошибка инструмента (isError) — тоже офлайн-сигнал для вызывающего.
	mode.Store(0)
	if _, err := c.GetState(); err == nil {
		t.Fatal("http error must fail GetState")
	}
	if c.Online() {
		t.Fatal("connector must be offline again")
	}
}

// TestConnectorActionWire — tray_action уходит как tools/call {name, arg}
// с Bearer-ключом; arg не шлётся, если пустой.
func TestConnectorActionWire(t *testing.T) {
	var gotName, gotArg, gotAuth, gotMethod string
	var argSent bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Method string `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		_ = json.Unmarshal(body, &req)
		gotMethod = req.Method
		gotName, _ = req.Params.Arguments["name"].(string)
		gotArg, argSent = req.Params.Arguments["arg"].(string)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"{\"status\":\"ok\"}"}]}}`))
	}))
	defer srv.Close()

	c := newConnectorFor(srv.URL, "sekret", srv.Client())
	if err := c.Action("dns", "on"); err != nil {
		t.Fatalf("action: %v", err)
	}
	if gotMethod != "tools/call" || gotName != "dns" || gotArg != "on" {
		t.Fatalf("wire: method=%s name=%s arg=%s", gotMethod, gotName, gotArg)
	}
	if gotAuth != "Bearer sekret" {
		t.Fatalf("auth: %q", gotAuth)
	}

	c2 := newConnectorFor(srv.URL, "", srv.Client())
	if err := c2.Action("open", ""); err != nil {
		t.Fatalf("action: %v", err)
	}
	if argSent {
		t.Fatal("empty arg must not be sent")
	}
}

// TestBackoffDelay — пауза опроса при недоступности: 200мс → 2с → 4с → 8с →
// кап 10с; после нуля неудач — обычный интервал.
func TestBackoffDelay(t *testing.T) {
	cases := []struct {
		fails int
		want  time.Duration
	}{
		{0, pollInterval},
		{-1, pollInterval},
		{1, 2 * time.Second},
		{2, 4 * time.Second},
		{3, 8 * time.Second},
		{4, 10 * time.Second},
		{10, 10 * time.Second},
	}
	for _, c := range cases {
		if got := backoffDelay(c.fails); got != c.want {
			t.Errorf("backoffDelay(%d) = %v, want %v", c.fails, got, c.want)
		}
	}
}

// TestConnectorRunLoop — цикл Run: офлайн → бэкофф и офлайн-событие,
// оживление → онлайн-событие с снимком; контекст останавливает цикл.
func TestConnectorRunLoop(t *testing.T) {	oldInterval, oldStart, oldMax := pollInterval, backoffStart, backoffMax
	pollInterval, backoffStart, backoffMax = 5*time.Millisecond, 5*time.Millisecond, 20*time.Millisecond
	defer func() { pollInterval, backoffStart, backoffMax = oldInterval, oldStart, oldMax }()

	var mode atomic.Int32
	mode.Store(0)
	c := newTestConnector(t, okHandler(&mode))

	type ev struct {
		online bool
		n      int
	}
	events := make(chan ev, 64)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		c.Run(ctx, func(online bool, st json.RawMessage) {
			events <- ev{online: online, n: len(st)}
		})
		close(done)
	}()

	select {
	case e := <-events:
		if e.online {
			t.Fatal("must start offline")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no offline event")
	}

	mode.Store(1)
	select {
	case e := <-events:
		if !e.online || e.n == 0 {
			t.Fatalf("online event: %+v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no online event")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop on ctx")
	}
}

// TestConnectorAgainstRealMcpServer — полный провод: коннектор против
// живого internal/mcpserver (Bearer-авторизация, tools/call, достаётся
// content[0].text) — тот же стек, что принимает панель Tray.exe.
func TestConnectorAgainstRealMcpServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	srv := mcpserver.New(mcpserver.Options{
		Version: "test",
		Key:     func() string { return "hexkey" },
		Tools: func() []mcpserver.Tool {
			return []mcpserver.Tool{{
				Name:        "tray_get_state",
				Description: "test state",
				InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
			}}
		},
		Dispatch: func(name string, args map[string]interface{}) (interface{}, error) {
			if name != "tray_get_state" {
				return nil, nil
			}
			return map[string]interface{}{
				"status": "ok",
				"engine": map[string]interface{}{"state": "running"},
			}, nil
		},
	})
	if err := srv.Start(port); err != nil {
		t.Fatalf("mcp start: %v", err)
	}
	defer srv.Stop()

	c := NewConnector(port, "hexkey")
	st, err := c.GetState()
	if err != nil {
		t.Fatalf("GetState: %v", err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(st, &m); err != nil {
		t.Fatalf("state not json: %v", err)
	}
	if m["status"] != "ok" {
		t.Fatalf("state: %v", m)
	}
	if !c.Online() {
		t.Fatal("must be online")
	}

	// Неверный ключ — офлайн.
	bad := NewConnector(port, "wrong")
	if _, err := bad.GetState(); err == nil {
		t.Fatal("wrong key must fail")
	}
	if bad.Online() {
		t.Fatal("wrong key must be offline")
	}
}
