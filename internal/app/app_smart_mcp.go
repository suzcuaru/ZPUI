package app

import (
	"bytes"
	"encoding/json"
	"fmt"

	"zpui/internal/config"
	"zpui/internal/zapret"
)

// MCP-инструменты конструктора SMART-стратегии: smart_get (конфиг+hash+
// applied), smart_set (строгая валидация whitelist-конфига), smart_apply
// (регенерация файла + установка через штатный SetStrategy).

// smartGetPayload — тело ответа smart_get (и снапшот статуса).
func (a *App) mcpSmartGet() map[string]interface{} {
	return a.zapret.SmartSnapshot()
}

// mcpSmartSet — сохранить конфиг конструктора: strict-декод (неизвестные
// поля — ошибка, не молчание), валидация значений, freeze_probe — в общий
// config. Применение — отдельный шаг (smart_apply); args["apply"]=true —
// сразу применить; args["rebuild"]=true — принудительная запись файла
// стратегии с новым паспортом (manual) без установки службы.
func (a *App) mcpSmartSet(args map[string]interface{}) (interface{}, error) {
	raw, ok := args["config"]
	if !ok {
		return nil, fmt.Errorf("аргумент config обязателен (JSON-объект whitelist-полей)")
	}
	sc, err := a.decodeSmartConfig(raw)
	if err != nil {
		return nil, err
	}
	if err := a.cfg.SetSmartConfig(sc); err != nil {
		return nil, err
	}
	a.log.Info("zapret", "smart config updated (constructor)")
	out := map[string]interface{}{
		"saved":      true,
		"need_apply": true,
		"config":     a.cfg.GetSmartConfig(),
	}
	if v, ok := args["rebuild"].(bool); ok && v {
		pp, err := a.zapret.WriteSmartStrategy(config.SmartBuildReasonManual)
		if err != nil {
			return nil, err
		}
		out["rebuilt"] = true
		out["need_apply"] = true
		out["passport"] = pp
	}
	if v, ok := args["apply"].(bool); ok && v {
		return a.mcpSmartApply()
	}
	return out, nil
}

// decodeSmartConfig — произвольный JSON (map или строка) в SmartConfig.
// DisallowUnknownFields: поле вне whitelist — ошибка с именем поля.
func (a *App) decodeSmartConfig(raw interface{}) (config.SmartConfig, error) {
	var data []byte
	switch v := raw.(type) {
	case map[string]interface{}:
		// hash/version - read-only поля SmartSnapshot; игнорируем для GET->SET round-trip.
		clean := make(map[string]interface{}, len(v))
		for k, val := range v {
			if k == "hash" || k == "version" {
				continue
			}
			clean[k] = val
		}
		b, err := json.Marshal(clean)
		if err != nil {
			return config.SmartConfig{}, fmt.Errorf("config: %w", err)
		}
		data = b
	case string:
		data = []byte(v)
	default:
		return config.SmartConfig{}, fmt.Errorf("config: ожидается JSON-объект")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var sc config.SmartConfig
	if err := dec.Decode(&sc); err != nil {
		return config.SmartConfig{}, fmt.Errorf("config: %w (поля вне whitelist отклоняются)", err)
	}
	if sc.GooglevideoRecipe == "" {
		sc.GooglevideoRecipe = "v3"
	}
	if sc.YoutubeWebRecipe == "" {
		sc.YoutubeWebRecipe = "v4"
	}
	if sc.GooglevideoRepeats == 0 {
		sc.GooglevideoRepeats = 11
	}
	if sc.YoutubeRepeats == 0 {
		sc.YoutubeRepeats = 4
	}
	if sc.DisorderPositions == "" {
		sc.DisorderPositions = "1,sld+2,midsld+2,endhost-3"
	}
	norm, err := config.ValidateSmartConfig(sc)
	if err != nil {
		return config.SmartConfig{}, err
	}
	if sc.FreezeProbe != nil {
		if err := a.cfg.SetFreezeProbe(*sc.FreezeProbe); err != nil {
			return config.SmartConfig{}, err
		}
	}
	return norm, nil
}

// mcpSmartApply — регенерация файла из текущего конфига с новым паспортом
// (manual) и установка через штатный SetStrategy (служба переустановится с
// новыми аргументами). Ответ — applied-проверка после применения.
func (a *App) mcpSmartApply() (interface{}, error) {
	if _, err := a.zapret.WriteSmartStrategy(config.SmartBuildReasonManual); err != nil {
		return nil, err
	}
	if err := a.zapret.SetStrategy(zapret.CustomStrategyFileName); err != nil {
		return nil, err
	}
	return a.zapret.SmartAppliedCheck(), nil
}
