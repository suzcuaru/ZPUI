package app

import (
	"os"

	"zpui/internal/executil"
)

// Wails-биндинги lua-списков zapret2 (спека 2026-12-06, R5/R8; маршруты
// api.js — домен react-dev). Тот же payload у MCP lua_list/lua_add/lua_remove.

// LuaList — гейт + содержимое каталога <zapret>\lua:
// {status, available, files:[{name,size,modified,builtin}]}.
func (a *App) LuaList() map[string]interface{} {
	available, files := a.zapret.LuaList()
	return okRespWithData(map[string]interface{}{
		"available": available,
		"files":     files,
	})
}

// LuaAdd — добавить пользовательский .lua (≤256 КБ; перезапись запрещена).
func (a *App) LuaAdd(name, content string) map[string]interface{} {
	if err := a.zapret.LuaAdd(name, content); err != nil {
		return errResp(err.Error())
	}
	a.log.Info("lists", "lua added: "+name)
	return okResp()
}

// LuaRemove — удалить пользовательский .lua (дистрибутивные защищены).
func (a *App) LuaRemove(name string) map[string]interface{} {
	if err := a.zapret.LuaRemove(name); err != nil {
		return errResp(err.Error())
	}
	a.log.Info("lists", "lua removed: "+name)
	return okResp()
}

// LuaOpenFolder — открыть папку lua в проводнике (каталог создаётся при
// отсутствии — движок ≥2.0.0 его обычно уже имеет).
func (a *App) LuaOpenFolder() map[string]interface{} {
	dir := a.zapret.LuaDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return errResp(err.Error())
	}
	if err := executil.HiddenCmd("explorer.exe", dir).Start(); err != nil {
		return errResp(err.Error())
	}
	return okRespWithData(map[string]interface{}{"path": dir})
}
