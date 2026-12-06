package config

import "encoding/json"

// McpConfig — локальный MCP-сервер (Model Context Protocol): управление
// ZPUI ИИ-агентами (ZCode, Claude Desktop, локальные мини-LLM). Слушает
// только 127.0.0.1, доступ по Bearer-ключу. Работает ВСЕГДА — безусловно
// (решение владельца 06.12, уточнение 06.12 вечера: «MCP должен быть всегда
// включённым»); поле Disabled сохранено в структуре для чистки конфигов,
// но нигде не читается.
type McpConfig struct {
	// Disabled — легаси/не используется: сервер всегда работает, миграция
	// Load чистит это поле из конфига (migrateMcpDisabled).
	Disabled     bool   `json:"disabled,omitempty"`
	Port         int    `json:"port"` // по умолчанию 8930
	Key          string `json:"key"`  // агентский, 32 hex; генерируется при первом обращении
	ComponentKey string `json:"component_key,omitempty"` // ключ компонентов (трей/панель), 32 hex; отдельный от агентского
}

const McpDefaultPort = 8930

// GetMcpConfig возвращает конфиг MCP, при необходимости генерируя ключи
// (32 hex) и сохраняя их.
func (c *Config) GetMcpConfig() McpConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Mcp.Key == "" {
		c.Mcp.Key = generateHexSecret(16)
		_ = c.save()
	}
	if c.Mcp.ComponentKey == "" {
		c.Mcp.ComponentKey = generateHexSecret(16)
		_ = c.save()
	}
	if c.Mcp.Port == 0 {
		c.Mcp.Port = McpDefaultPort
	}
	return c.Mcp
}

// GetMcpKey — только агентский ключ, без блокировки на запись (горячий путь HTTP).
func (c *Config) GetMcpKey() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Mcp.Key
}

// GetMcpComponentKey — ключ компонентов протокола (трей/панель), горячий
// путь HTTP. Пуст (до первой генерации через GetMcpConfig).
func (c *Config) GetMcpComponentKey() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Mcp.ComponentKey
}

// GetMcpEnabled — «сервер включён?»: всегда true — MCP работает безусловно
// (решение владельца 06.12 вечером: «MCP должен быть всегда включённым»).
func (c *Config) GetMcpEnabled() bool {
	return true
}

// SetMcpEnabled — no-op: выключения не существует; поле Disabled чистится
// из конфига миграцией Load.
func (c *Config) SetMcpEnabled(on bool) error {
	return nil
}

func (c *Config) SetMcpPort(port int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if port < 1 || port > 65535 {
		port = McpDefaultPort
	}
	c.Mcp.Port = port
	return c.save()
}

// RegenerateMcpKey выдаёт новый агентский ключ и сохраняет его; старые
// сессии агентов с прежним ключом перестают проходить авторизацию.
// ComponentKey не трогается — компоненты (трей/панель) не ломаются.
func (c *Config) RegenerateMcpKey() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Mcp.Key = generateHexSecret(16)
	_ = c.save()
	return c.Mcp.Key
}

// migrateMcpDisabled — чистка конфига: MCP работает всегда (владелец 06.12:
// «MCP должен быть всегда включённым»), поле Disabled не существует, легаси
// enabled удаляется. Возвращает true, если файл надо переписать.
func migrateMcpDisabled(raw []byte, c *Config) bool {
	changed := false
	if c.Mcp.Disabled {
		c.Mcp.Disabled = false
		changed = true
	}
	var probe struct {
		Mcp struct {
			Enabled *bool `json:"enabled"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(raw, &probe); err == nil && probe.Mcp.Enabled != nil {
		changed = true
	}
	return changed
}
