package app

import (
	"zpui/internal/zapret"
)

// Wails-биндинги конструктора SMART-стратегии (маршруты api.js:
// GET /api/zapret/smart, POST /api/zapret/smart/set, POST /api/zapret/smart/apply).
// Тот же payload, что у MCP smart_get/smart_set/smart_apply.

// SmartGet — снапшот конструктора: {status:'ok', available, config (whitelist
// + version/hash), schema, applied, applied_reason, score, tests}.
func (a *App) SmartGet() map[string]interface{} {
	return okRespWithData(a.zapret.SmartSnapshot())
}

// SmartSet — сохранить whitelist-конфиг (неизвестные поля/значения — ошибка).
// Применение — отдельным SmartApply, либо "apply": true в конфиге.
func (a *App) SmartSet(configMap map[string]interface{}) map[string]interface{} {
	if configMap == nil {
		return errResp("config обязателен (whitelist-объект конструктора)")
	}
	res, err := a.mcpSmartSet(map[string]interface{}{"config": configMap})
	if err != nil {
		return errResp(err.Error())
	}
	out, ok := res.(map[string]interface{})
	if !ok {
		return errResp("unexpected smart_set result")
	}
	return okRespWithData(out)
}

// SmartApply — регенерация general (ZPUI SMART).bat из конфига + установка
// стратегии штатным SetStrategy. Ответ — applied-проверка.
func (a *App) SmartApply() map[string]interface{} {
	if err := a.zapret.EnsureCustomStrategy(); err != nil {
		return errResp(err.Error())
	}
	if err := a.zapret.SetStrategy(zapret.CustomStrategyFileName); err != nil {
		return errResp(err.Error())
	}
	applied := a.zapret.SmartAppliedCheck()
	return okRespWithData(map[string]interface{}{
		"applied":        applied.Applied,
		"applied_reason": zapret.AppliedReasonCoarse(applied),
		"applied_detail": applied.Detail,
		"hash":           applied.Hash,
		"file_hash":      applied.FileHash,
		"file_version":   applied.FileVersion,
	})
}
