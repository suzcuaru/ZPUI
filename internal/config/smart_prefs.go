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

	// Схема v6 (спека 2026-12-07, R10–R12): выбор blob-файлов по ролям и
	// дополнительные lua-скрипты. Пустое значение = дистрибутивный дефолт
	// (константы ниже); omitempty обязателен — конфиг без новых полей даёт
	// прежний канон-текст и прежний хеш стратегии.
	QuicBlob    string   `json:"quic_blob,omitempty"`
	HttpBlob    string   `json:"http_blob,omitempty"`
	DiscordBlob string   `json:"discord_blob,omitempty"`
	GameBlob    string   `json:"game_blob,omitempty"`
	LuaInitExtra []string `json:"lua_init_extra,omitempty"`
}

// Дистрибутивные дефолты ролей (шаблон v5/v6) и обязательные lua-скрипты.
const (
	SmartDefaultQuicBlob    = "quic_initial_www_google_com.bin"
	SmartDefaultHttpBlob    = "tls_clienthello_www_sferum_ru.bin"
	SmartDefaultDiscordBlob = "ACTIVE_DISCORD_UDP.bin"
	SmartDefaultGameBlob    = "ACTIVE_GAME_UDP.bin"
	SmartBuiltinLuaMain     = "zapret-lib.lua"
	SmartBuiltinLuaAntiDpi  = "zapret-antidpi.lua"
)

// safeSmartFileName — имя файла движка без путей: буквы/цифры/пробел/точка/
// дефис/подчёркивание/скобки, без разделителей и «..».
func safeSmartFileName(name string) bool {
	if name == "" || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return false
	}
	if strings.HasPrefix(name, ".") {
		return false
	}
	for _, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			r == '.' || r == '-' || r == '_' || r == ' ' || r == '(' || r == ')'
		if !ok {
			return false
		}
	}
	return true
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
	for field, name := range map[string]string{
		"quic_blob":    c.QuicBlob,
		"http_blob":    c.HttpBlob,
		"discord_blob": c.DiscordBlob,
		"game_blob":    c.GameBlob,
	} {
		if name == "" {
			continue
		}
		if !safeSmartFileName(name) || !strings.HasSuffix(name, ".bin") {
			return c, fmt.Errorf("%s: недопустимое имя файла %q (ожидается *.bin без путей)", field, name)
		}
	}
	seen := map[string]bool{}
	for _, l := range c.LuaInitExtra {
		if !safeSmartFileName(l) || !strings.HasSuffix(l, ".lua") {
			return c, fmt.Errorf("lua_init_extra: недопустимое имя файла %q (ожидается *.lua без путей)", l)
		}
		if l == SmartBuiltinLuaMain || l == SmartBuiltinLuaAntiDpi {
			return c, fmt.Errorf("lua_init_extra: %q подключается шаблоном всегда и не выбирается вручную", l)
		}
		if seen[l] {
			return c, fmt.Errorf("lua_init_extra: дубликат %q", l)
		}
		seen[l] = true
	}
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

// GetSmartConfig — конфиг конструктора. Источник — smart.json (хранилище
// smart_store.go); секции нет — дефолт. Сигнатура сохранена для всех
// вызывателей (zapret, smarttune, app, MCP).
func (c *Config) GetSmartConfig() SmartConfig {
	return c.smartConfig()
}

// SetSmartConfig — валидировать и сохранить конфиг конструктора в smart.json.
func (c *Config) SetSmartConfig(sc SmartConfig) error {
	norm, err := ValidateSmartConfig(sc)
	if err != nil {
		return err
	}
	return c.setSmartConfig(norm)
}

// SmartDnsState — связка SMART ↔ DNS (спека 2026-12-06, R11): mode "auto" —
// при применении SMART (в том числе при старте/после перезагрузки) включается
// рекомендованный тюнером набор провайдеров; "user" — пользователь менял DNS
// вручную, его выбор не перезаписывается. Applied — набор, включённый в
// режиме auto (последняя применённая рекомендация).
type SmartDnsState struct {
	Mode    string   `json:"mode"`
	Applied []string `json:"applied,omitempty"`
}

const SmartDnsModeAuto = "auto"
const SmartDnsModeUser = "user"

// GetSmartDns — состояние связки; не задано (nil) — auto (дефолт).
func (c *Config) GetSmartDns() SmartDnsState {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.SmartDns == nil {
		return SmartDnsState{Mode: SmartDnsModeAuto}
	}
	mode := c.SmartDns.Mode
	if mode != SmartDnsModeUser {
		mode = SmartDnsModeAuto
	}
	return SmartDnsState{Mode: mode, Applied: c.SmartDns.Applied}
}

// SetSmartDns — сохранить состояние связки.
func (c *Config) SetSmartDns(s SmartDnsState) error {
	if s.Mode != SmartDnsModeUser {
		s.Mode = SmartDnsModeAuto
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SmartDns = &s
	return c.save()
}

// SetSmartDnsUser — любое ручное изменение DNS пользователем: режим user,
// рекомендация SMART больше не перезаписывает набор.
func (c *Config) SetSmartDnsUser() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.SmartDns == nil {
		c.SmartDns = &SmartDnsState{Mode: SmartDnsModeUser}
		return c.save()
	}
	if c.SmartDns.Mode == SmartDnsModeUser {
		return nil
	}
	c.SmartDns.Mode = SmartDnsModeUser
	return c.save()
}

// SmartAutoConfig — правила авто-режима SMART (спека foldin 07.12, T3):
// авто-пилот тюнера — фоновая горутина приложения (SmartTune exe-компонент
// выведен). Значения по умолчанию = прежний auto.json компонента.
type SmartAutoConfig struct {
	CheckIntervalMin    int `json:"check_interval_min"`    // такт наблюдения, мин
	RetuneIntervalHours int `json:"retune_interval_hours"` // плановый переподбор не чаще, ч
	RetuneIfBelow       int `json:"retune_if_below"`       // внеочередной при доступности ниже, %
	QuietHours          []int `json:"quiet_hours"`         // окно тишины [from, to) по локальным часам
}

// DefaultSmartAuto — дефолт секции smart_auto (auto.json компонента).
func DefaultSmartAuto() SmartAutoConfig {
	return SmartAutoConfig{
		CheckIntervalMin:    15,
		RetuneIntervalHours: 48,
		RetuneIfBelow:       70,
		QuietHours:          []int{1, 7},
	}
}

// GetSmartAuto — правила авто-режима; секция не задана — дефолт.
func (c *Config) GetSmartAuto() SmartAutoConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.SmartAuto == nil {
		return DefaultSmartAuto()
	}
	return normalizeSmartAuto(*c.SmartAuto)
}

// SetSmartAuto — сохранить правила авто-режима (нормализация порогов).
func (c *Config) SetSmartAuto(s SmartAutoConfig) error {
	norm := normalizeSmartAuto(s)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.SmartAuto = &norm
	return c.save()
}

// normalizeSmartAuto — пороги вне разумного возвращаются к дефолтам
// (тот же контракт, что у auto.json exe-компонента).
func normalizeSmartAuto(s SmartAutoConfig) SmartAutoConfig {
	def := DefaultSmartAuto()
	if s.CheckIntervalMin < 1 {
		s.CheckIntervalMin = def.CheckIntervalMin
	}
	if s.RetuneIntervalHours < 1 {
		s.RetuneIntervalHours = def.RetuneIntervalHours
	}
	if s.RetuneIfBelow <= 0 || s.RetuneIfBelow > 100 {
		s.RetuneIfBelow = def.RetuneIfBelow
	}
	if len(s.QuietHours) != 2 || s.QuietHours[0] < 0 || s.QuietHours[0] > 23 || s.QuietHours[1] < 0 || s.QuietHours[1] > 23 {
		s.QuietHours = def.QuietHours
	}
	return s
}
