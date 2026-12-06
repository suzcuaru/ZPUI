package zapret

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Lua-списки zapret2 (спека 2026-12-06, R5): каталог <zapret>\lua
// (blobs.lua, zapret-lib.lua, ... — подключаются через --lua-init="%LUA%...").
// Видим и управляем из UI только на движке zapret2 ≥ 2.0.0; дистрибутивные
// файлы защищены от удаления и перезаписи.

// LuaDirName — имя каталога lua в папке запрета (%LUA% в стратегиях).
const LuaDirName = "lua"

// builtinLuaFiles — дистрибутивный набор zapret2: помечаются «из дистрибутива»
// и защищены от удаления/перезаписи. Появление в списке — по имени (владелец
// дистрибутива может добавлять файлы; пользовательский файл с тем же именем
// не создаётся — LuaAdd отклонит перезапись).
var builtinLuaFiles = map[string]bool{
	"blobs.lua":            true,
	"zapret-lib.lua":       true,
	"zapret-antidpi.lua":   true,
	"wssize-compensate.lua": true,
	"wssize-retry.lua":     true,
}

// luaNameRe — безопасное имя пользовательского файла: без путей/..,
// читаемые символы, строгий суффикс .lua.
var luaNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._()-]{0,63}\.lua$`)

// LuaMaxFileSize — лимит пользовательского lua-файла (256 КБ).
const LuaMaxFileSize = 256 * 1024

// LuaFileInfo — запись списка каталога lua.
type LuaFileInfo struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
	Builtin  bool   `json:"builtin"`
}

// LuaDir — полный путь каталога lua.
func (m *Manager) LuaDir() string {
	return filepath.Join(m.cfg.GetZapretPath(), LuaDirName)
}

// LuaAvailable — гейт подвкладки: движок zapret2 и версия ≥ 2.0.0
// (парсер версий общий с гейтом 32-бит — compat.go).
func (m *Manager) LuaAvailable() bool {
	return engineIsNext(m.cfg) && VersionIsZapret2(m.GetVersion())
}

// LuaList — содержимое каталога (имя, размер, дата, метка «из дистрибутива»).
// Каталога нет — пустой список без ошибки (движок просто старше).
func (m *Manager) LuaList() (bool, []LuaFileInfo) {
	if !m.LuaAvailable() {
		return false, []LuaFileInfo{}
	}
	entries, err := os.ReadDir(m.LuaDir())
	if err != nil {
		return true, []LuaFileInfo{}
	}
	files := make([]LuaFileInfo, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".lua") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, LuaFileInfo{
			Name:     e.Name(),
			Size:     info.Size(),
			Modified: info.ModTime().Format("2006-01-02 15:04"),
			Builtin:  builtinLuaFiles[strings.ToLower(e.Name())],
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return true, files
}

// LuaInfo — блок zapret.lua для GetStatus: гейт без полного списка.
func (m *Manager) LuaInfo() map[string]interface{} {
	available, files := m.LuaList()
	return map[string]interface{}{
		"available":   available,
		"files_count": len(files),
	}
}

// LuaAdd — добавить пользовательский .lua. Перезапись существующего файла
// запрещена (и дистрибутивного, и пользовательского — сначала удалить).
func (m *Manager) LuaAdd(name, content string) error {
	name = strings.TrimSpace(name)
	if !luaNameRe.MatchString(name) {
		return fmt.Errorf("имя файла: только .lua, без путей и спецсимволов")
	}
	if len(content) > LuaMaxFileSize {
		return fmt.Errorf("файл больше 256 КБ")
	}
	path := filepath.Join(m.LuaDir(), name)
	if _, err := os.Stat(path); err == nil {
		if builtinLuaFiles[strings.ToLower(name)] {
			return fmt.Errorf("%s входит в дистрибутив — перезапись запрещена", name)
		}
		return fmt.Errorf("%s уже есть — удалите его перед заменой", name)
	}
	if err := os.MkdirAll(m.LuaDir(), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

// LuaRemove — удалить пользовательский .lua; дистрибутивные защищены.
func (m *Manager) LuaRemove(name string) error {
	name = strings.TrimSpace(name)
	if !luaNameRe.MatchString(name) {
		return fmt.Errorf("имя файла: только .lua, без путей и спецсимволов")
	}
	if builtinLuaFiles[strings.ToLower(name)] {
		return fmt.Errorf("%s входит в дистрибутив — удаление запрещено", name)
	}
	path := filepath.Join(m.LuaDir(), name)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("%s не найден", name)
	}
	return os.Remove(path)
}
