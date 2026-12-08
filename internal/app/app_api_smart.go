package app

import (
	"zpui/internal/config"
	"zpui/internal/zapret"
)

// Wails-биндинги конструктора SMART-стратегии (маршруты api.js:
// GET /api/zapret/smart, GET /api/zapret/smart/files, POST /api/zapret/smart/scan,
// POST /api/zapret/smart/set, POST /api/zapret/smart/apply).
// Тот же payload, что у MCP smart_get/smart_set/smart_apply.

// SmartGet — снапшот конструктора: {status:'ok', available, config (whitelist
// + version/hash + файловые поля), schema, applied, applied_reason,
// applied_strategy, passport, files, tuner_last, score, tests, dns}.
func (a *App) SmartGet() map[string]interface{} {
	return okRespWithData(a.zapret.SmartSnapshot())
}

// SmartFiles — инвентарь файлов движка из кэша smart.json, без сканирования
// (пересканировать — SmartScan).
func (a *App) SmartFiles() map[string]interface{} {
	return a.zapret.SmartInventoryPayload(false)
}

// SmartScan — пересканировать папку движка и вернуть свежий инвентарь
// (снимок сохраняется в smart.json).
func (a *App) SmartScan() map[string]interface{} {
	return a.zapret.SmartInventoryPayload(true)
}

// SmartSet — сохранить whitelist-конфиг (неизвестные поля/значения — ошибка).
// rebuild:true — принудительная запись файла стратегии с новым паспортом
// (причина manual). Применение к службе — отдельный SmartApply.
func (a *App) SmartSet(configMap map[string]interface{}, rebuild bool) map[string]interface{} {
	if configMap == nil {
		return errResp("config обязателен (whitelist-объект конструктора)")
	}
	args := map[string]interface{}{"config": configMap}
	if rebuild {
		args["rebuild"] = true
	}
	res, err := a.mcpSmartSet(args)
	if err != nil {
		return errResp(err.Error())
	}
	out, ok := res.(map[string]interface{})
	if !ok {
		return errResp("unexpected smart_set result")
	}
	return okRespWithData(out)
}

// SmartApply — регенерация general (ZPUI SMART).bat из конфига с новым
// паспортом (manual) + установка стратегии штатным SetStrategy. Ответ —
// applied-проверка с паспортом и applied_strategy.
func (a *App) SmartApply() map[string]interface{} {
	res, err := a.mcpSmartApply()
	if err != nil {
		return errResp(err.Error())
	}
	applied, ok := res.(zapret.SmartApplied)
	if !ok {
		return errResp("unexpected smart_apply result")
	}
	out := map[string]interface{}{
		"applied":          applied.Applied,
		"applied_reason":   zapret.AppliedReasonCoarse(applied),
		"applied_detail":   applied.Detail,
		"applied_strategy": applied.AppliedStrategy,
		"hash":             applied.Hash,
		"file_hash":        applied.FileHash,
		"file_version":     applied.FileVersion,
		"passport":         nil,
	}
	if applied.Passport != nil {
		out["passport"] = *applied.Passport
	}
	return okRespWithData(out)
}

// smartApplyPassport — паспорт последней записи файла (для ответов, где
// applied-проверка уже прошла в SetStrategy-пути).
func (a *App) smartApplyPassport() *config.SmartBuild {
	builds := a.cfg.SmartBuilds()
	if len(builds) == 0 {
		return nil
	}
	b := builds[0]
	return &b
}
