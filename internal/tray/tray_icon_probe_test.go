package tray

import (
	"os"
	"testing"
)

// Регресс 06.12: TrayIconFromICO звала CreateIconFromResourceEx с 6
// аргументами вместо 7 (потерян Flags, сдвинут dwVer) — CreateIcon всегда
// возвращал 0, иконка трея плагина не добавлялась («tray icon add failed»).
func TestTrayIconFromICOTrayAppAsset(t *testing.T) {
	data, err := os.ReadFile("../../cmd/trayapp/assets/appicon.ico")
	if err != nil {
		t.Skip("ico not found")
	}
	h, ok := TrayIconFromICO(data)
	if !ok || h == 0 {
		t.Fatalf("TrayIconFromICO failed: ok=%v hicon=%d", ok, h)
	}
}
