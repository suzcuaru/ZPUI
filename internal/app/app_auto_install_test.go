package app

import (
	"testing"

	"zpui/internal/components"
	"zpui/internal/config"
)

// Авто-установка при флаге (моки): splitAutoInstallPolicy — при выключенном
// тумблере auto-записи уходят в ручной показ, force остаётся экстренным
// каналом; при включённом — всё как спланировано.
func TestSplitAutoInstallPolicy(t *testing.T) {
	auto := []components.Manifest{
		{Component: "tgproxy", Version: "1.1.0"},
		{Component: "service", Version: "2.0.0", Force: true},
	}
	manual := []components.Manifest{
		{Component: "tray", Version: "1.1.0"},
	}

	stillAuto, newManual := splitAutoInstallPolicy(auto, manual)
	if len(stillAuto) != 1 || stillAuto[0].Component != "service" || !stillAuto[0].Force {
		t.Errorf("off: only force stays auto, got %v", stillAuto)
	}
	if len(newManual) != 2 {
		t.Fatalf("off: manual = %v, want tgproxy+tray", newManual)
	}
	seen := map[string]bool{}
	for _, mf := range newManual {
		seen[mf.Component] = true
	}
	if !seen["tgproxy"] || !seen["tray"] {
		t.Errorf("off: manual must contain tgproxy and tray, got %v", newManual)
	}

	forced, kept := splitAutoInstallPolicy([]components.Manifest{
		{Component: "service", Version: "2.0.0", Force: true},
	}, nil)
	if len(forced) != 1 || !forced[0].Force {
		t.Errorf("force manifest must stay auto when off, got %v", forced)
	}
	if len(kept) != 0 {
		t.Errorf("kept = %v", kept)
	}

	// Включённый тумблер: PlanUpdates-результат не трогается (проверяем саму
	// семантику gate: их ветка просто очищает режимы — проверяем константы).
	if config.ComponentUpdateAuto != "auto" || config.ComponentUpdateManual != "manual" {
		t.Error("mode constants changed")
	}
}
