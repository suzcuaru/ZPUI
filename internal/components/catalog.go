// Package components — декларативный каталог компонентов ZPUI
// (спека component-updates, R6/R13): состав, папки, версии.
// Установленная версия компонента — version.txt в его папке;
// VERSIONINFO/ldflags — только фолбэки чтения.
package components

import (
	"os"
	"path/filepath"
	"strings"
)

const VersionFile = "version.txt"

// Component — запись каталога: идентификатор, папка относительно корня
// установки, ключевые файлы (достаточно любого одного для «установлен»),
// обязательность в дереве установки. Preserve — пользовательские пути
// внутри папки, переносимые инсталлятором при замене (zapret/lists).
type Component struct {
	ID       string   `json:"id"`
	Dir      string   `json:"dir"`
	Files    []string `json:"files"`
	Required bool     `json:"required"`
	Preserve []string `json:"preserve,omitempty"`
}

// catalog R6. core — монолит (exe + фронт + служба) в корне; zapret живёт в своей
// папке и ставится отдельно; tray — дисковый ассет панели трея (R11);
// skills/themes — ресурсные папки без exe.
var catalog = []Component{
	{ID: "core", Dir: "", Files: []string{"ZPUI.exe"}, Required: true},
	{ID: "tgproxy", Dir: filepath.Join("components", "tgproxy"), Files: []string{"ZPUI-TgProxy.exe"}, Required: false},
	{ID: "zapret", Dir: "zapret", Files: []string{filepath.Join("bin", "winws2.exe"), filepath.Join("bin", "winws.exe"), "service.bat"}, Required: true, Preserve: []string{"lists"}},
	{ID: "extension", Dir: filepath.Join("components", "extension"), Files: []string{"zpui-extension.crx"}, Required: false},
	{ID: "wintun", Dir: filepath.Join("components", "wintun"), Files: []string{"wintun_386.dll", "wintun_amd64.dll"}, Required: true},
	{ID: "tray", Dir: filepath.Join("components", "tray"), Files: []string{"index.html"}, Required: false},
	{ID: "smarttune", Dir: filepath.Join("components", "smarttune"), Files: []string{"ZPUI-SmartTune.exe", "rules.json"}, Required: false},
	{ID: "skills", Dir: "skills", Files: []string{filepath.Join("zpui-mcp", "SKILL.md")}, Required: false},
	{ID: "themes", Dir: "themes", Files: nil, Required: false},
}

// Catalog возвращает каталог компонентов в порядке объявления (R6).
func Catalog() []Component {
	out := make([]Component, len(catalog))
	copy(out, catalog)
	return out
}

// ByID ищет компонент каталога по идентификатору.
func ByID(id string) (Component, bool) {
	for _, c := range catalog {
		if c.ID == id {
			return c, true
		}
	}
	return Component{}, false
}

// DirPath — абсолютная папка компонента: root + Dir. Для zapret можно
// передать переопределение (кастомный путь установки движка).
func DirPath(root, id string) string {
	c, ok := ByID(id)
	if !ok {
		return ""
	}
	if c.Dir == "" {
		return root
	}
	return filepath.Join(root, filepath.FromSlash(c.Dir))
}

// IsInstalled — на месте хоть один из ключевых файлов компонента
// (папки без файлов — themes — считаются установленными при существовании).
func IsInstalled(root, id string) bool {
	dir := DirPath(root, id)
	if dir == "" {
		return false
	}
	c, _ := ByID(id)
	if len(c.Files) == 0 {
		st, err := os.Stat(dir)
		return err == nil && st.IsDir()
	}
	for _, f := range c.Files {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err == nil {
			return true
		}
	}
	return false
}

// ReadVersionAt — версия из version.txt конкретной папки ("" — файла нет).
func ReadVersionAt(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, VersionFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// WriteVersionAt — запись version.txt в конкретную папку.
func WriteVersionAt(dir, version string) error {
	if strings.TrimSpace(version) == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, VersionFile), []byte(strings.TrimSpace(version)+"\n"), 0o644)
}

// EnsureVersionAt — пишет version.txt только если его нет или версия
// отличается; пустая версия ничего не пишет.
func EnsureVersionAt(dir, version string) error {
	if strings.TrimSpace(version) == "" {
		return nil
	}
	if ReadVersionAt(dir) == strings.TrimSpace(version) {
		return nil
	}
	return WriteVersionAt(dir, version)
}

// ReadVersion — версия компонента из каталога (version.txt его папки).
func ReadVersion(root, id string) string {
	return ReadVersionAt(DirPath(root, id))
}

// WriteVersion — запись версии компонента из каталога.
func WriteVersion(root, id, version string) error {
	dir := DirPath(root, id)
	if dir == "" {
		return os.ErrNotExist
	}
	return WriteVersionAt(dir, version)
}
