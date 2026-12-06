package main

// ZPUI Uninstall — деинсталлятор на Wails. Кладётся установщиком в каталог
// программы (uninstall.exe) и прописывается в «Установка и удаление программ».

import (
	"embed"
	"flag"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"zpui/internal/pkginst"
)

var version = "0.0.0"

//go:embed all:assets
var assetsFS embed.FS

var flagTarget = flag.String("target", "", "каталог установки (режим разработки, без реестра и UAC)")

func main() {
	flag.Parse()
	if version == "" || version == "0.0.0" {
		if v := os.Getenv("ZPUI_VERSION"); v != "" {
			version = v
		}
	}

	pkginst.CheckWebView2()

	dir := *flagTarget
	ver := version
	if dir == "" {
		if !pkginst.IsElevated() {
			pkginst.Elevate()
			os.Exit(0)
		}
		d, v, err := pkginst.FindInstall()
		if err != nil {
			d = exeDir()
			v = version
		}
		dir, ver = d, v
	}

	app := newApp(dir, ver)

	assets, err := fs.Sub(assetsFS, "assets")
	if err != nil {
		os.Exit(1)
	}

	err = wails.Run(&options.App{
		Title:            "Удаление ZPUI",
		Width:            760,
		Height:           480,
		DisableResize:    true,
		Frameless:        true,
		BackgroundColour: &options.RGBA{R: 0, G: 0, B: 0, A: 0}, // прозрачно: углы скругляет CSS (--radius-window), иначе тёмные квадраты за панелью
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		OnStartup: app.Startup,
		Bind:      []interface{}{app},
		Windows: &windows.Options{
			// Настоящая альфа: Wails ставит окну WS_EX_NOREDIRECTIONBITMAP,
			// BackdropType None (DWMSBT_NONE) убирает системную подложку
			// (mica/blur) — углы, прозрачные в CSS, показывают рабочий стол.
			WebviewIsTransparent: true,
			WindowIsTranslucent:  true,
			BackdropType:         windows.None,
			// Без decorations: Win11 сам скругляет окно (~8px) — получалась
			// вторая дуга поверх 24px CSS-панели. Окно квадратное, скругляет CSS.
			DisableFramelessWindowDecorations: true,
		},
	})
	if err != nil {
		os.Exit(1)
	}
}

func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}
