package config

import "encoding/json"

// McpConfig — локальный MCP-сервер (Model Context Protocol): управление
// ZPUI ИИ-агентами (ZCode, Claude Desktop, локальные мини-LLM). Слушает
// только 127.0.0.1, доступ по Bearer-ключу. Работает всегда (решение
// владельца 06.12); тумблер модалки — opt-out (Disabled).
type McpConfig struct {
	// Disabled — явное выключение сервера пользователем; absent = работает.
	// Инверсия легаси-поля Enabled (дефолт false = выключен); миграция
	// чтения — migrateMcpDisabled в Load.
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

// GetMcpEnabled — «сервер включён?» для тумблера модалки MCP.
func (c *Config) GetMcpEnabled() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return !c.Mcp.Disabled
}

func (c *Config) SetMcpEnabled(on bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Mcp.Disabled = !on
	return c.save()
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

// migrateMcpDisabled — перенос легаси-поля Enabled (дефолт false = выключен)
// на Disabled (дефолт false = работает): явное enabled=false было решением
// юзера — уважаем как opt-out; enabled=true/absent — сервер работает.
func migrateMcpDisabled(raw []byte, c *Config) bool {
	var probe struct {
		Mcp struct {
			Enabled *bool `json:"enabled"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return false
	}
	if e := probe.Mcp.Enabled; e != nil && !*e && !c.Mcp.Disabled {
		c.Mcp.Disabled = true
		return true
	}
	return false
}
