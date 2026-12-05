package themes

// vars.go — резолв CSS-переменных темы для внешних клиентов (MCP-инструмент
// theme, браузерное расширение). Пресеты — зеркало CSS-переменных
// web/src/styles/base.css (:root и [data-theme="dark"]). Кастомная тема —
// точный порт фронтового движка web/src/themeCustom.js (normalizeTheme +
// resolveTokens): та же математика производных (HSL-сдвиги, контраст, альфы
// поверхностей, тени), чтобы клиент красился 1:1 с приложением.

import (
	"math"
	"strconv"
	"strings"
)

// PresetVars — компактный набор основных токенов пресета для popup'а:
// поверхности, три уровня текста, акцент, статусы, радиусы, шрифты.
func PresetVars(kind string) map[string]string {
	if kind == "dark" {
		return map[string]string{
			"--bg-page":        "#141418",
			"--bg-section":     "#1c1c24",
			"--bg-card":        "#20202a",
			"--bg-hover":       "rgba(255,255,255,0.06)",
			"--bg-active":      "rgba(107,163,255,0.10)",
			"--bg-inset":       "#16161e",
			"--border":         "#2e2e38",
			"--border-light":   "#262630",
			"--text-primary":   "#e5e5ed",
			"--text-secondary": "#9ea3b3",
			"--text-tertiary":  "#8a8fa0",
			"--accent":         "#6ba3ff",
			"--accent-hover":   "#82b3ff",
			"--accent-soft":    "rgba(107,163,255,0.12)",
			"--accent-text":    "#ffffff",
			"--success":        "#34d058",
			"--success-bg":     "rgba(52,208,88,0.12)",
			"--danger":         "#f55e5e",
			"--danger-bg":      "rgba(245,94,94,0.10)",
			"--warning":        "#ffcc33",
			"--warning-bg":     "rgba(255,204,51,0.12)",
			"--shadow-sm":      "0 1px 4px rgba(0,0,0,0.28)",
			"--shadow-md":      "0 4px 14px rgba(0,0,0,0.35)",
			"--tooltip-bg":     "#3a3a48",
			"--tooltip-text":   "#f0f0f5",
			"--radius-sm":      "6px",
			"--radius-md":      "10px",
			"--radius-lg":      "14px",
			"--font":           "'Inter', -apple-system, BlinkMacSystemFont, 'Segoe UI', system-ui, sans-serif",
			"--font-mono":      "'JetBrains Mono', 'Cascadia Code', 'Consolas', monospace",
		}
	}
	return map[string]string{
		"--bg-page":        "#e9edf3",
		"--bg-section":     "#f3f5f9",
		"--bg-card":        "#f5f7fa",
		"--bg-hover":       "rgba(0,0,0,0.04)",
		"--bg-active":      "rgba(43,103,212,0.08)",
		"--bg-inset":       "#e7ebf1",
		"--border":         "#dde1e9",
		"--border-light":   "#e7eaf0",
		"--text-primary":   "#1a1a22",
		"--text-secondary": "#5b606e",
		"--text-tertiary":  "#6b7080",
		"--accent":         "#2b67d4",
		"--accent-hover":   "#2258c2",
		"--accent-soft":    "rgba(43,103,212,0.10)",
		"--accent-text":    "#ffffff",
		"--success":        "#127544",
		"--success-bg":     "rgba(18,117,68,0.10)",
		"--danger":         "#c02b2b",
		"--danger-bg":      "rgba(192,43,43,0.08)",
		"--warning":        "#8f6400",
		"--warning-bg":     "rgba(255,184,0,0.12)",
		"--shadow-sm":      "0 1px 3px rgba(16,20,30,0.07)",
		"--shadow-md":      "0 4px 12px rgba(16,20,30,0.10)",
		"--tooltip-bg":     "#2a2a35",
		"--tooltip-text":   "#f0f0f5",
		"--radius-sm":      "6px",
		"--radius-md":      "10px",
		"--radius-lg":      "14px",
		"--font":           "'Inter', -apple-system, BlinkMacSystemFont, 'Segoe UI', system-ui, sans-serif",
		"--font-mono":      "'JetBrains Mono', 'Cascadia Code', 'Consolas', monospace",
	}
}

// Движковые базы кастомных тем — зеркало LIGHT_TOKENS/DARK_TOKENS
// web/src/themeCustom.js (НЕ совпадают 1:1 с CSS-пресетами: у движка свои
// светлые поверхности и тени — так красится и приложение в режиме custom).
var engineTokens = map[bool]map[string]string{
	false: { // light
		"bgPage": "#f5f6f8", "bgSection": "#ffffff", "bgCard": "#ffffff",
		"bgHover": "rgba(0,0,0,0.04)", "bgActive": "rgba(43,103,212,0.08)", "bgInset": "#f0f1f4",
		"border": "#e2e4ea", "borderLight": "#eceef2",
		"textPrimary": "#1a1a22", "textSecondary": "#5b606e", "textTertiary": "#6b7080",
		"accent": "#2b67d4", "accentSoft": "rgba(43,103,212,0.10)",
		"success": "#127544", "danger": "#c02b2b", "warning": "#8f6400",
		"shadowSm": "0 1px 3px rgba(0,0,0,0.04)", "shadowMd": "0 4px 12px rgba(0,0,0,0.06)", "shadowLg": "0 8px 24px rgba(0,0,0,0.08)",
		"tooltipBg": "#2a2a35", "tooltipText": "#f0f0f5",
	},
	true: { // dark
		"bgPage": "#141418", "bgSection": "#1c1c24", "bgCard": "#20202a",
		"bgHover": "rgba(255,255,255,0.06)", "bgActive": "rgba(107,163,255,0.10)", "bgInset": "#16161e",
		"border": "#2e2e38", "borderLight": "#262630",
		"textPrimary": "#e5e5ed", "textSecondary": "#9ea3b3", "textTertiary": "#8a8fa0",
		"accent": "#6ba3ff", "accentSoft": "rgba(107,163,255,0.12)",
		"success": "#34d058", "danger": "#f55e5e", "warning": "#ffcc33",
		"shadowSm": "0 1px 3px rgba(0,0,0,0.2)", "shadowMd": "0 4px 12px rgba(0,0,0,0.25)", "shadowLg": "0 8px 24px rgba(0,0,0,0.3)",
		"tooltipBg": "#3a3a48", "tooltipText": "#f0f0f5",
	},
}

var fontStacks = map[string]string{
	"system":  "'Inter', -apple-system, BlinkMacSystemFont, 'Segoe UI', system-ui, sans-serif",
	"segoe":   "'Segoe UI', 'Inter', system-ui, sans-serif",
	"roboto":  "'Roboto', 'Segoe UI', system-ui, sans-serif",
	"arial":   "Arial, 'Helvetica Neue', Helvetica, sans-serif",
	"georgia": "Georgia, 'Times New Roman', serif",
}

var fontMonoStacks = map[string]string{
	"jetbrains": "'JetBrains Mono', 'Cascadia Code', 'Consolas', monospace",
	"consolas":  "'Consolas', 'Cascadia Mono', 'JetBrains Mono', monospace",
}

// ---------- извлечение полей map[string]any (JSON-декод) ----------

func vStr(v any, def string) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return def
}

func vNum(v any, def float64) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	}
	return def
}

func vBool(v any) bool {
	b, _ := v.(bool)
	return b
}

func vMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// scrimStr — значение скрима панели: строка (готовое CSS-значение) уходит
// в переменные как есть; число — непрозрачность 0..100 (значение <=1 —
// доля), цвет скрима — чёрный.
func scrimStr(v any) string {
	switch x := v.(type) {
	case string:
		s := strings.TrimSpace(x)
		if s == "" || len(s) > 120 {
			return ""
		}
		return s
	case float64:
		a := clampF(x, 0, 100)
		if a <= 1 {
			a *= 100
		}
		return rgbaStr("#000000", math.Round(a)/100)
	case int:
		return scrimStr(float64(x))
	case int64:
		return scrimStr(float64(x))
	}
	return ""
}

// ---------- цветовая математика (порт themeCustom.js) ----------

func clampF(v, lo, hi float64) float64 {
	return math.Min(hi, math.Max(lo, v))
}

func numStr(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func hexToRGB(hex string) (r, g, b float64, ok bool) {
	h := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	if len(h) != 6 {
		return 0, 0, 0, false
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return 0, 0, 0, false
	}
	return float64(v >> 16 & 0xff), float64(v >> 8 & 0xff), float64(v & 0xff), true
}

func rgbToHex(r, g, b float64) string {
	p := func(n float64) string {
		s := strconv.FormatInt(int64(math.Round(clampF(n, 0, 255))), 16)
		if len(s) == 1 {
			s = "0" + s
		}
		return s
	}
	return "#" + p(r) + p(g) + p(b)
}

func hexToHSL(hex string) (h, s, l float64, ok bool) {
	r, g, b, ok2 := hexToRGB(hex)
	if !ok2 {
		return 0, 0, 0, false
	}
	r, g, b = r/255, g/255, b/255
	max, min := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	l = (max + min) / 2
	if max == min {
		return 0, 0, l * 100, true
	}
	d := max - min
	if l > 0.5 {
		s = d / (2 - max - min)
	} else {
		s = d / (max + min)
	}
	switch max {
	case r:
		h = (g - b) / d
		if g < b {
			h += 6
		}
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	return h * 60, s * 100, l * 100, true
}

func hslToHex(h, s, l float64) string {
	s, l = s/100, l/100
	k := func(n float64) float64 { return math.Mod(n+h/30, 12) }
	a := s * math.Min(l, 1-l)
	f := func(n float64) float64 {
		return l - a*math.Max(-1, math.Min(k(n)-3, math.Min(9-k(n), 1)))
	}
	return rgbToHex(f(0)*255, f(8)*255, f(4)*255)
}

func shiftLightness(hex string, delta float64) string {
	h, s, l, ok := hexToHSL(hex)
	if !ok {
		return hex
	}
	return hslToHex(h, s, clampF(l+delta, 0, 100))
}

func scaleLightness(hex string, mult float64) string {
	h, s, l, ok := hexToHSL(hex)
	if !ok {
		return hex
	}
	return hslToHex(h, s, clampF(l*mult, 3, 97))
}

func rgbaStr(hex string, a float64) string {
	r, g, b, ok := hexToRGB(hex)
	if !ok {
		return hex
	}
	return "rgba(" + numStr(r) + "," + numStr(g) + "," + numStr(b) + "," + numStr(a) + ")"
}

func brightnessF(hex string) float64 {
	r, g, b, ok := hexToRGB(hex)
	if !ok {
		return 0
	}
	return (0.299*r + 0.587*g + 0.114*b) / 255
}

// normHex — валидация/нормализация hex-цвета с фолбэком.
func normHex(v, fallback string) string {
	h := strings.TrimPrefix(strings.TrimSpace(v), "#")
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	if len(h) == 6 {
		if _, err := strconv.ParseUint(h, 16, 32); err == nil {
			return "#" + strings.ToLower(h)
		}
	}
	return fallback
}

// scaleShadow — множитель «Силы теней»: переписывает альфу каждого rgba();
// 0 → 'none' (тени выключены), 1 → строка без изменений.
func scaleShadow(shadow string, mult float64) string {
	if !(mult > 0) {
		return "none"
	}
	if mult == 1 {
		return shadow
	}
	var b strings.Builder
	for {
		i := strings.Index(shadow, "rgba(")
		if i < 0 {
			b.WriteString(shadow)
			break
		}
		j := strings.IndexByte(shadow[i:], ')')
		if j < 0 {
			b.WriteString(shadow)
			break
		}
		j += i
		inner := shadow[i+5 : j]
		parts := strings.Split(inner, ",")
		a, err := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64)
		if len(parts) < 4 || err != nil {
			b.WriteString(shadow[:j+1])
			shadow = shadow[j+1:]
			continue
		}
		parts[3] = numStr(math.Round(math.Min(1, a*mult)*1000) / 1000)
		b.WriteString(shadow[:i])
		b.WriteString("rgba(" + strings.Join(parts, ",") + ")")
		shadow = shadow[j+1:]
	}
	return b.String()
}

// ---------- резолв кастомной темы ----------

// ResolveCustom — полный резолв слота кастомной темы в CSS-переменные
// (порт resolveTokens из themeCustom.js). Возвращает карту переменных
// (ключи с «--», значения — готовые CSS-значения) и фактическую базу
// "light"/"dark".
func ResolveCustom(theme map[string]any) (map[string]string, string) {
	t := vMap(theme)
	dark := vStr(t["base"], "dark") != "light"
	base := engineTokens[dark]
	c := vMap(t["colors"])

	m := clampF(vNum(t["contrast"], 100), 50, 150) / 100

	accent := normHex(vStr(c["accent"], ""), base["accent"])
	success := normHex(vStr(c["success"], ""), base["success"])
	warning := normHex(vStr(c["warning"], ""), base["warning"])
	danger := normHex(vStr(c["danger"], ""), base["danger"])

	bg := vMap(t["bgImage"])
	fx := vMap(t["effects"])
	bgURL := vStr(bg["url"], "")
	fit := vStr(bg["fit"], "cover")
	if fit != "cover" && fit != "contain" && fit != "repeat" {
		fit = "cover"
	}

	surfaceAlpha, shellAlpha := 1.0, 1.0
	switch {
	case bgURL != "":
		surfaceAlpha = clampF(vNum(bg["panelOpacity"], 85), 0, 100) / 100
		shellAlpha = clampF(vNum(bg["shellOpacity"], 85), 0, 100) / 100
	case vBool(fx["translucent"]):
		surfaceAlpha = 1 - (clampF(vNum(fx["strength"], 60), 0, 100)/100)*0.55
	}
	surf := func(hex string) string {
		if surfaceAlpha < 1 {
			return rgbaStr(hex, math.Round(surfaceAlpha*100)/100)
		}
		return hex
	}
	shell := func(hex string) string {
		if shellAlpha < 1 {
			return rgbaStr(hex, math.Round(shellAlpha*100)/100)
		}
		return hex
	}

	modalAlpha := math.Round((clampF(vNum(fx["modalOpacity"], 100), 40, 100)/100)*surfaceAlpha*100) / 100

	shadowMult := clampF(vNum(fx["shadowStrength"], 100), 0, 200) / 100

	rad := vMap(t["radius"])
	radMD := clampF(vNum(rad["md"], 10), 4, 16)
	radLG := clampF(vNum(rad["lg"], 14), 4, 16)
	radShell := clampF(vNum(rad["shell"], 12), 0, 20)

	typ := vMap(t["typography"])
	fam := vStr(typ["family"], "system")
	if fontStacks[fam] == "" {
		fam = "system"
	}
	mono := vStr(typ["monoFamily"], "jetbrains")
	if fontMonoStacks[mono] == "" {
		mono = "jetbrains"
	}
	fsScale := numStr(math.Round(clampF(math.Round(vNum(typ["scale"], 100)), 90, 115)) / 100)
	fw := math.Round(vNum(typ["headingWeight"], 600))
	if fw != 500 && fw != 700 {
		fw = 600
	}
	lsAdj := numStr(math.Round(clampF(math.Round(vNum(typ["letterSpacing"], 0)*100)/100, -0.2, 0.8)*100)/100) + "px"

	bgPage := normHex(vStr(c["bgPage"], ""), base["bgPage"])
	bgCard := normHex(vStr(c["bgCard"], ""), base["bgCard"])

	vars := map[string]string{
		"--bg-page":        shell(bgPage),
		"--bg-section":     surf(base["bgSection"]),
		"--bg-card":        surf(bgCard),
		"--bg-inset":       surf(normHex(vStr(c["bgInset"], ""), base["bgInset"])),
		"--bg-hover":       base["bgHover"],
		"--bg-active":      rgbaStr(accent, map[bool]float64{true: 0.10, false: 0.08}[dark]),
		"--border":         normHex(vStr(c["border"], ""), base["border"]),
		"--border-light":   normHex(vStr(c["borderLight"], ""), base["borderLight"]),
		"--text-primary":   scaleLightness(normHex(vStr(c["textPrimary"], ""), base["textPrimary"]), m),
		"--text-secondary": scaleLightness(normHex(vStr(c["textSecondary"], ""), base["textSecondary"]), m),
		"--text-tertiary":  scaleLightness(normHex(vStr(c["textTertiary"], ""), base["textTertiary"]), m),
		"--accent":         accent,
		"--accent-hover":   shiftLightness(accent, map[bool]float64{true: 8, false: -8}[dark]),
		"--accent-soft":    rgbaStr(accent, map[bool]float64{true: 0.12, false: 0.10}[dark]),
		"--accent-text":    map[bool]string{true: "#16161e", false: "#ffffff"}[brightnessF(accent) > 0.62],
		"--success":        success,
		"--success-bg":     rgbaStr(success, map[bool]float64{true: 0.12, false: 0.10}[dark]),
		"--danger":         danger,
		"--danger-bg":      rgbaStr(danger, map[bool]float64{true: 0.10, false: 0.08}[dark]),
		"--danger-strong":  map[bool]string{true: shiftLightness(danger, -18), false: danger}[dark],
		"--warning":        warning,
		"--warning-bg":     rgbaStr(warning, 0.12),
		"--shadow-sm":      scaleShadow(base["shadowSm"], shadowMult),
		"--shadow-md":      scaleShadow(base["shadowMd"], shadowMult),
		"--shadow-lg":      scaleShadow(base["shadowLg"], shadowMult),
		"--tooltip-bg":     base["tooltipBg"],
		"--tooltip-text":   base["tooltipText"],
		"--radius-md":      numStr(radMD) + "px",
		"--radius-lg":      numStr(radLG) + "px",
		"--shell-radius":   numStr(radShell) + "px",
		"--content-radius": numStr(math.Max(0, radShell-2)) + "px",
		"--font":           fontStacks[fam],
		"--font-mono":      fontMonoStacks[mono],
		"--fs-scale":       fsScale,
		"--fw-heading":     numStr(fw),
		"--ls-adj":         lsAdj,
		"--custom-bg-dim":  numStr(clampF(vNum(bg["dim"], 30), 0, 90) / 100),
		// Непрозрачный цвет страницы: база для вуалей читаемости (сама
		// --bg-page при картинке полупрозрачна и для скримов не годится).
		"--custom-page-solid": bgPage,
		"--custom-glow-color": accent,
		"--custom-modal-bg":   rgbaStr(bgCard, modalAlpha),
	}
	if glow := normHex(vStr(fx["glowColor"], ""), ""); glow != "" {
		vars["--custom-glow-color"] = glow
	}
	if blur := math.Round(clampF(vNum(fx["modalBlur"], 0), 0, 24)); blur > 0 {
		vars["--custom-modal-blur"] = numStr(blur) + "px"
	}
	if bgURL != "" {
		vars["--custom-bg-image"] = `url("` + strings.ReplaceAll(bgURL, `"`, "%22") + `")`
		vars["--custom-bg-size"] = map[bool]string{true: "auto", false: fit}[fit == "repeat"]
		vars["--custom-bg-repeat"] = map[bool]string{true: "repeat", false: "no-repeat"}[fit == "repeat"]
		vars["--custom-bg-pos"] = numStr(clampF(vNum(bg["posX"], 50), 0, 100)) + "% " + numStr(clampF(vNum(bg["posY"], 50), 0, 100)) + "%"
		vars["--custom-bg-satur"] = numStr(math.Round(clampF(vNum(bg["satur"], 100), 0, 200)) / 100)
		vars["--custom-bg-bright"] = numStr(math.Round(clampF(vNum(bg["bright"], 100), 50, 150)) / 100)
		vig := 0.0
		if vBool(fx["vignette"]) {
			vig = math.Round(clampF(vNum(fx["vignetteStrength"], 50), 0, 100)) / 100
		}
		vars["--custom-bg-vig"] = numStr(vig)
	}
	// Прозрачный проход скрим-ключа панели: произвольный ключ из конфига
	// темы (--panel-scrim у react-движка) попадает в MCP vars без правки
	// резолва — первый непустой источник выигрывает (effects → colors →
	// верхний уровень).
	for _, src := range []struct {
		m    map[string]any
		keys []string
	}{
		{fx, []string{"panelScrim", "panel-scrim"}},
		{c, []string{"panelScrim", "panel-scrim"}},
		{t, []string{"panelScrim", "panel-scrim", "--panel-scrim"}},
	} {
		for _, k := range src.keys {
			if s := scrimStr(src.m[k]); s != "" {
				vars["--panel-scrim"] = s
				break
			}
		}
		if _, ok := vars["--panel-scrim"]; ok {
			break
		}
	}
	baseName := "dark"
	if !dark {
		baseName = "light"
	}
	return vars, baseName
}
