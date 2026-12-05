package config

import (
	"fmt"
	"strconv"
	"strings"
)

// SmartConfig — белый список полей конструктора SMART-стратегии (вкладка
// «Запрет», MCP smart_set). Значения рецептов — только протестированные
// варианты: youtube-web «v4» (hostfakesplit ALT9, живой замер 04.12.2026 —
// рабочий), «v3» (fake_default_tls+hostfakesplit — на Ростелекоме замораживал
// TLS www.youtube.com, оставлен для A/B), «off»; googlevideo «v3»
// (blob=zero4 + multidisorder, рабочий) | «off». Неизвестные поля/значения —
// ошибка (конструктор не молчит на мусор).
//
// FreezeProbe — тумблер freeze-пробы из проверок стратегий. Хранится в общем
// config.json (freeze_probe), в канон-текст и хеш стратегии НЕ входит — смена
// тестовой опции не должна делать файл «устаревшим».
type SmartConfig struct {
	GooglevideoRecipe  string `json:"googlevideo_recipe"`
	YoutubeWebRecipe   string `json:"youtube_web_recipe"`
	GooglevideoRepeats int    `json:"googlevideo_repeats"`
	YoutubeRepeats     int    `json:"youtube_repeats"`
	DisorderPositions  string `json:"disorder_positions"`
	BlobQuicFake       bool   `json:"blob_quic_fake"`
	BlobHttpFake       bool   `json:"blob_http_fake"`
	BlobDiscordFake    bool   `json:"blob_discord_fake"`
	BlobGameFake       bool   `json:"blob_game_fake"`
	FreezeProbe        *bool  `json:"freeze_probe,omitempty"`
}

// DefaultSmartConfig — текущий рабочий набор (v4): googlevideo v3 +
// youtube-web v4, повторы из живых замеров 04.12.2026.
func DefaultSmartConfig() SmartConfig {
	return SmartConfig{
		GooglevideoRecipe:  "v3",
		YoutubeWebRecipe:   "v4",
		GooglevideoRepeats: 11,
		YoutubeRepeats:     4,
		DisorderPositions:  "1,sld+2,midsld+2,endhost-3",
		BlobQuicFake:       true,
		BlobHttpFake:       true,
		BlobDiscordFake:    true,
		BlobGameFake:       true,
	}
}

// ValidateSmartConfig — проверка значений и нормализация. Неизвестный
// рецепт/плохие повторы/битые позиции — ошибка с текстом причины.
func ValidateSmartConfig(c SmartConfig) (SmartConfig, error) {
	switch c.GooglevideoRecipe {
	case "v3", "off":
	default:
		return c, fmt.Errorf("googlevideo_recipe: допустимо v3 | off, получено %q", c.GooglevideoRecipe)
	}
	switch c.YoutubeWebRecipe {
	case "v3", "v4", "vA", "off":
	case "":
		return c, fmt.Errorf("youtube_web_recipe не задан")
	default:
		return c, fmt.Errorf("youtube_web_recipe: допустимо v3 | v4 | vA | off, получено %q", c.YoutubeWebRecipe)
	}
	if c.YoutubeWebRecipe == "vA" {
		c.YoutubeWebRecipe = "v4" // vA — рабочее имя того же приёма ALT9
	}
	if c.GooglevideoRepeats < 1 || c.GooglevideoRepeats > 30 {
		return c, fmt.Errorf("googlevideo_repeats: допустимо 1..30, получено %d", c.GooglevideoRepeats)
	}
	if c.YoutubeRepeats < 1 || c.YoutubeRepeats > 30 {
		return c, fmt.Errorf("youtube_repeats: допустимо 1..30, получено %d", c.YoutubeRepeats)
	}
	pos := strings.TrimSpace(c.DisorderPositions)
	if pos == "" {
		return c, fmt.Errorf("disorder_positions не заданы")
	}
	if !validDisorderPositions(pos) {
		return c, fmt.Errorf("disorder_positions: недопустимый синтаксис %q (числа и sld/midsld/endhost/pos с ±смещением, через запятую)", pos)
	}
	c.DisorderPositions = pos
	return c, nil
}

// validDisorderPositions — «1,sld+2,midsld+2,endhost-3»: элементы — число
// или именованная позиция (sld/midsld/endhost/pos) с необязательным ±числом.
func validDisorderPositions(s string) bool {
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return false
		}
		named := ""
		for _, p := range []string{"sld", "midsld", "endhost", "pos"} {
			if strings.HasPrefix(part, p) {
				named = p
				break
			}
		}
		rest := part
		if named != "" {
			rest = part[len(named):]
		}
		if rest == "" {
			continue // голая именованная позиция (sld)
		}
		if rest[0] == '+' || rest[0] == '-' {
			rest = rest[1:]
		} else if named != "" {
			return false // «sld2» — нет такого
		}
		if _, err := strconv.Atoi(rest); err != nil || rest == "" {
			return false
		}
	}
	return true
}

// GetSmartConfig — конфиг конструктора; не задан (nil) — дефолт.
func (c *Config) GetSmartConfig() SmartConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.Smart == nil {
		return DefaultSmartConfig()
	}
	return *c.Smart
}

// SetSmartConfig — валидировать и сохранить конфиг конструктора.
func (c *Config) SetSmartConfig(sc SmartConfig) error {
	norm, err := ValidateSmartConfig(sc)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Smart = &norm
	return c.save()
}
