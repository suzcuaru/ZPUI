package themes

import (
	"strings"
	"testing"
)

func TestPresetVars(t *testing.T) {
	light := PresetVars("light")
	if light["--bg-page"] != "#e9edf3" || light["--accent"] != "#2b67d4" || light["--radius-md"] != "10px" {
		t.Fatalf("light preset drifted from base.css: %+v", light)
	}
	dark := PresetVars("dark")
	if dark["--bg-page"] != "#141418" || dark["--accent"] != "#6ba3ff" {
		t.Fatalf("dark preset drifted from base.css: %+v", dark)
	}
	if PresetVars("other")["--bg-page"] != "#e9edf3" {
		t.Fatal("unknown kind must fall back to light")
	}
}

func TestResolveCustomDefaults(t *testing.T) {
	vars, base := ResolveCustom(nil)
	if base != "dark" {
		t.Fatalf("base = %q, want dark", base)
	}
	if vars["--accent"] != "#6ba3ff" || vars["--bg-page"] != "#141418" {
		t.Fatalf("dark engine defaults broken: accent=%q bg-page=%q", vars["--accent"], vars["--bg-page"])
	}
	if vars["--radius-md"] != "10px" || vars["--radius-lg"] != "14px" || vars["--shell-radius"] != "12px" {
		t.Fatalf("radius defaults broken: %+v", vars)
	}
	if !strings.Contains(vars["--font"], "Inter") || vars["--fs-scale"] != "1" || vars["--fw-heading"] != "600" {
		t.Fatalf("typography defaults broken: %+v", vars)
	}
	if _, hasImg := vars["--custom-bg-image"]; hasImg {
		t.Fatal("no bg url expected by default")
	}
}

func TestResolveCustomBaseLight(t *testing.T) {
	vars, base := ResolveCustom(map[string]any{"base": "light"})
	if base != "light" {
		t.Fatalf("base = %q, want light", base)
	}
	if vars["--bg-card"] != "#ffffff" || vars["--accent"] != "#2b67d4" {
		t.Fatalf("light engine defaults broken: %+v", vars)
	}
}

func TestResolveCustomAccentOverride(t *testing.T) {
	vars, _ := ResolveCustom(map[string]any{
		"base":   "dark",
		"colors": map[string]any{"accent": "#ff0000"},
	})
	if vars["--accent"] != "#ff0000" {
		t.Fatalf("accent = %q, want #ff0000", vars["--accent"])
	}
	// --accent-hover: тёмная база → lightness +8; светлый текст на тёмном акценте.
	if vars["--accent-hover"] == vars["--accent"] || !strings.HasPrefix(vars["--accent-hover"], "#") {
		t.Fatalf("accent-hover = %q", vars["--accent-hover"])
	}
	if vars["--accent-text"] != "#ffffff" {
		t.Fatalf("accent-text = %q, want #ffffff", vars["--accent-text"])
	}
	if vars["--accent-soft"] != "rgba(255,0,0,0.12)" || vars["--danger-bg"] != "rgba(245,94,94,0.1)" {
		t.Fatalf("alpha derivation broken: %+v", vars)
	}
}

func TestResolveCustomSurfaceAlpha(t *testing.T) {
	vars, _ := ResolveCustom(map[string]any{
		"base": "light",
		"bgImage": map[string]any{
			"url": "/bg/wall.jpg", "panelOpacity": 50, "shellOpacity": 80,
		},
	})
	if vars["--bg-card"] != "rgba(255,255,255,0.5)" {
		t.Fatalf("panel alpha = %q", vars["--bg-card"])
	}
	if vars["--bg-page"] != "rgba(245,246,248,0.8)" {
		t.Fatalf("shell alpha = %q", vars["--bg-page"])
	}
	if vars["--custom-bg-image"] != `url("/bg/wall.jpg")` || vars["--custom-bg-size"] != "cover" {
		t.Fatalf("bg image vars broken: %+v", vars)
	}
}

func TestResolveCustomShadowStrength(t *testing.T) {
	vars, _ := ResolveCustom(map[string]any{"effects": map[string]any{"shadowStrength": 0}})
	if vars["--shadow-sm"] != "none" || vars["--shadow-lg"] != "none" {
		t.Fatalf("shadow off broken: %+v", vars)
	}
	vars, _ = ResolveCustom(map[string]any{"effects": map[string]any{"shadowStrength": 50}})
	if vars["--shadow-sm"] != "0 1px 3px rgba(0,0,0,0.1)" {
		t.Fatalf("shadow scale = %q", vars["--shadow-sm"])
	}
}

func TestScaleShadowFormat(t *testing.T) {
	got := scaleShadow("0 1px 3px rgba(16,20,30,0.07)", 2)
	if got != "0 1px 3px rgba(16,20,30,0.14)" {
		t.Fatalf("scaleShadow = %q", got)
	}
	if scaleShadow("0 1px 3px rgba(0,0,0,0.2)", 1) != "0 1px 3px rgba(0,0,0,0.2)" {
		t.Fatal("mult=1 must keep the string unchanged")
	}
}

func TestColorMath(t *testing.T) {
	if r, g, b, ok := hexToRGB("#f00"); !ok || r != 255 || g != 0 || b != 0 {
		t.Fatalf("hexToRGB 3-digit broken: %v %v %v %v", r, g, b, ok)
	}
	if h, s, l, ok := hexToHSL("#ff0000"); !ok || h != 0 || s != 100 || l != 50 {
		t.Fatalf("hexToHSL broken: %v %v %v %v", h, s, l, ok)
	}
	if hex := hslToHex(0, 100, 50); hex != "#ff0000" {
		t.Fatalf("hslToHex = %q", hex)
	}
	if normHex("ABC", "#000000") != "#aabbcc" {
		t.Fatalf("normHex = %q", normHex("ABC", "#000000"))
	}
	if normHex("zzz", "#123456") != "#123456" {
		t.Fatal("normHex fallback broken")
	}
}

// TestResolveCustomScrimPassthrough — скрим-ключ панели проходит в MCP vars
// из любого источника конфига темы: готовая CSS-строка — как есть, число —
// непрозрачность.
func TestResolveCustomScrimPassthrough(t *testing.T) {
	vars, _ := ResolveCustom(map[string]any{
		"effects": map[string]any{"panelScrim": "rgba(10,10,10,0.5)"},
	})
	if vars["--panel-scrim"] != "rgba(10,10,10,0.5)" {
		t.Fatalf("effects.panelScrim = %q", vars["--panel-scrim"])
	}

	vars, _ = ResolveCustom(map[string]any{
		"colors": map[string]any{"panel-scrim": 40},
	})
	if vars["--panel-scrim"] != "rgba(0,0,0,0.4)" {
		t.Fatalf("colors.panel-scrim numeric = %q", vars["--panel-scrim"])
	}

	vars, _ = ResolveCustom(map[string]any{"--panel-scrim": "#123456"})
	if vars["--panel-scrim"] != "#123456" {
		t.Fatalf("top-level var = %q", vars["--panel-scrim"])
	}

	vars, _ = ResolveCustom(map[string]any{"base": "light"})
	if _, ok := vars["--panel-scrim"]; ok {
		t.Fatal("no scrim key expected when theme has none")
	}
}
