package components

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Info — состояние одного компонента установки для биндинга/UI.
type Info struct {
	ID        string `json:"id"`
	Dir       string `json:"dir"`
	Version   string `json:"version"`
	Source    string `json:"source"`
	Installed bool   `json:"installed"`
	Required  bool   `json:"required"`
}

const (
	SourceVersionFile = "version.txt"
	SourceFallback    = "fallback"
)

// Options — параметры опроса каталога: переопределение папки zapret
// (кастомный путь установки движка) и фолбэки версий по id (VERSIONINFO,
// ldflags, IPC) — используются только при отсутствии version.txt (R13).
type Options struct {
	ZapretDir string
	Fallbacks map[string]func() string
}

// InstalledVersions — единый снимок «компонент → установленная версия».
// Порядок чтения: version.txt папки → фолбэк из Options → "" (для tray
// отсутствие версии допустимо — компонент новый).
func InstalledVersions(root string, opts Options) []Info {
	out := make([]Info, 0, len(catalog))
	for _, c := range catalog {
		dir := DirPath(root, c.ID)
		if c.ID == "zapret" && opts.ZapretDir != "" {
			dir = opts.ZapretDir
		}
		info := Info{
			ID:        c.ID,
			Dir:       filepath.ToSlash(dir),
			Version:   ReadVersionAt(dir),
			Installed: isComponentInstalled(dir, c),
			Required:  c.Required,
		}
		if info.Version != "" {
			info.Source = SourceVersionFile
		} else if fb, ok := opts.Fallbacks[c.ID]; ok && fb != nil {
			if v := fb(); v != "" {
				info.Version = v
				info.Source = SourceFallback
			}
		}
		out = append(out, info)
	}
	return out
}

func isComponentInstalled(dir string, c Component) bool {
	if dir == "" {
		return false
	}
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

// VersionInfoVersion — ProductVersion из VERSIONINFO exe (Win32 API);
// фолбэк-источник версии для компонентов без version.txt.
func VersionInfoVersion(exePath string) string {
	var zero windows.Handle
	size, err := windows.GetFileVersionInfoSize(exePath, &zero)
	if err != nil || size == 0 {
		return ""
	}
	buf := make([]byte, size)
	if err := windows.GetFileVersionInfo(exePath, 0, size, unsafe.Pointer(&buf[0])); err != nil {
		return ""
	}
	var trans *uint16
	var transLen uint32
	if err := windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\VarFileInfo\Translation`, unsafe.Pointer(&trans), &transLen); err != nil || trans == nil || transLen < 4 {
		return ""
	}
	lang := unsafe.Slice(trans, transLen/2)
	sub := fmt.Sprintf(`\StringFileInfo\%04x%04x\ProductVersion`, lang[0], lang[1])
	var str *uint16
	var strLen uint32
	if err := windows.VerQueryValue(unsafe.Pointer(&buf[0]), sub, unsafe.Pointer(&str), &strLen); err != nil || str == nil || strLen == 0 {
		return ""
	}
	return windows.UTF16PtrToString(str)
}

// EnsureFromVersionInfo — миграция писателя (R13): если в папке компонента
// нет version.txt, берёт версию из VERSIONINFO exe и пишет файл. Best-effort
// для установщиков: отсутствие ресурса — не ошибка.
func EnsureFromVersionInfo(dir, exeName string) error {
	if strings.TrimSpace(ReadVersionAt(dir)) != "" {
		return nil
	}
	v := VersionInfoVersion(filepath.Join(dir, exeName))
	if v == "" {
		return nil
	}
	return WriteVersionAt(dir, v)
}
