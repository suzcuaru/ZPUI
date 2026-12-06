package main

import (
	"strings"
	"testing"
)

func TestTrayMcpHTMLInjection(t *testing.T) {
	html := trayMcpHTML(8930, "tok123")
	if !strings.Contains(html, "__TRAY_MCP") {
		t.Fatal("__TRAY_MCP NOT injected")
	}
	// Инжект-скрипт целиком должен появиться ДО первого закрытия </script>
	// (модульный бандл исполняется после парсинга — ключ уже определён).
	m := strings.Index(html, "<script>window.__TRAY_MCP=")
	end := strings.Index(html, "</script>")
	if m == -1 || (end != -1 && m > end) {
		t.Fatalf("injected script after first </script>: inj=%d end=%d", m, end)
	}
	t.Logf("injected at %d, first </script> at %d", m, end)
}
