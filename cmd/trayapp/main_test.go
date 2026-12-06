package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zpui/internal/config"
)

// TestWithMcpQuery — query точки MCP добавляется к URL стенда, существующие
// параметры сохраняются, mcpPort/mcpToken перезаписываются, битый URL — как есть.
func TestWithMcpQuery(t *testing.T) {
	got := withMcpQuery("http://localhost:3005", 8930, "abc")
	if got != "http://localhost:3005?mcpPort=8930&mcpToken=abc" {
		t.Fatalf("plain: %q", got)
	}
	got = withMcpQuery("http://localhost:3005/?x=1&mcpPort=1", 8940, "k")
	if !strings.Contains(got, "x=1") || !strings.Contains(got, "mcpPort=8940") || strings.Contains(got, "mcpPort=1") {
		t.Fatalf("existing query: %q", got)
	}
	if got := withMcpQuery("://bad", 1, "k"); got != "://bad" {
		t.Fatalf("bad url must pass through: %q", got)
	}
}

// TestPanelHandlerRedirect — с -panel-url корень отдаёт 302 на стенд с
// mcpPort/mcpToken; без флага — embed с инжектом __TRAY_MCP; клиентский
// скрипт раздаётся в обоих режимах (Ф3, поведение без флага не меняется).
func TestPanelHandlerRedirect(t *testing.T) {
	app := &uiApp{panelURL: "http://localhost:3005", cfg: trayConfig{}}
	rec := httptest.NewRecorder()
	app.panelHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("redirect code: %d", rec.Code)
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, "http://localhost:3005?") ||
		!strings.Contains(loc, "mcpPort=") || !strings.Contains(loc, "mcpToken=") {
		t.Fatalf("location: %q", loc)
	}

	embed := &uiApp{cfg: trayConfig{}}
	rec2 := httptest.NewRecorder()
	embed.panelHandler().ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), "window.__TRAY_MCP") {
		t.Fatalf("embed mode broken: code %d", rec2.Code)
	}

	for _, a := range []*uiApp{app, embed} {
		rec := httptest.NewRecorder()
		a.panelHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/mcp-tray-client.js", nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "javascript") {
			t.Fatalf("client js broken: code %d", rec.Code)
		}
	}
}

// TestTrayConfigMcpToken — трей берёт ключ компонентов (mcp.component_key,
// решение владельца 06.12); фолбэк — легаси агентский mcp.key, пустой
// конфиг — пустой токен и дефолтный порт.
func TestTrayConfigMcpToken(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	write := func(content string) trayConfig {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return loadTrayConfig(dir)
	}

	c := write(`{"mcp":{"port":8940,"key":"agentkey","component_key":"compkey"}}`)
	if got := c.mcpToken(); got != "compkey" {
		t.Fatalf("component key expected, got %q", got)
	}

	c = write(`{"mcp":{"port":8940,"key":"agentkey"}}`)
	if got := c.mcpToken(); got != "agentkey" {
		t.Fatalf("legacy fallback to mcp.key expected, got %q", got)
	}

	c = write(`{}`)
	if got := c.mcpToken(); got != "" {
		t.Fatalf("empty config: got %q", got)
	}
	if got := c.mcpPort(); got != config.McpDefaultPort {
		t.Fatalf("default port: got %d", got)
	}
}
