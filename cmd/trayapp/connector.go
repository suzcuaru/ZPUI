package main

// Connector — MCP-клиент тонкого клиента трея: stateless JSON-RPC 2.0 поверх
// HTTP к локальному серверу ZPUI (internal/mcpserver, 127.0.0.1:<порт>/mcp,
// Bearer-ключ из config.json). Опрос tray_get_state: 200 мс при живом ZPUI,
// при недоступности — backoff 2с → 10с (офлайн-детект ZPUI-Tray.exe).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

var (
	pollInterval = 200 * time.Millisecond
	backoffStart = 2 * time.Second
	backoffMax   = 10 * time.Second
)

// Connector — точки MCP и состояние офлайна. goroutine-safe.
type Connector struct {
	endpoint string
	token    string
	client   *http.Client

	mu     sync.Mutex
	online bool
	last   json.RawMessage
	id     int64
}

func NewConnector(port int, token string) *Connector {
	return &Connector{
		endpoint: fmt.Sprintf("http://127.0.0.1:%d/mcp", port),
		token:    token,
		client:   &http.Client{Timeout: 3 * time.Second},
	}
}

func newConnectorFor(endpoint, token string, client *http.Client) *Connector {
	return &Connector{endpoint: endpoint, token: token, client: client}
}

func (c *Connector) Endpoint() string { return c.endpoint }

func (c *Connector) Online() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.online
}

// LastState — последний валидный снимок tray_get_state (тултип иконки).
func (c *Connector) LastState() json.RawMessage {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

func (c *Connector) setOnline(online bool, st json.RawMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.online = online
	if online && st != nil {
		c.last = st
	}
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

type rpcResponse struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      int64       `json:"id"`
	Result  *rpcResult  `json:"result"`
	Error   *rpcError   `json:"error"`
}

// callTool — tools/call; наружу отдаёт content[0].text (JSON инструмента).
func (c *Connector) callTool(name string, args map[string]interface{}) (json.RawMessage, error) {
	if args == nil {
		args = map[string]interface{}{}
	}
	body, err := json.Marshal(map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      atomic.AddInt64(&c.id, 1),
		"method":  "tools/call",
		"params":  map[string]interface{}{"name": name, "arguments": args},
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("mcp http %d", resp.StatusCode)
	}
	var msg rpcResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&msg); err != nil {
		return nil, err
	}
	if msg.Error != nil {
		return nil, fmt.Errorf("mcp: %s", msg.Error.Message)
	}
	if msg.Result == nil {
		return nil, fmt.Errorf("mcp: пустой результат")
	}
	if msg.Result.IsError {
		text := "mcp: ошибка инструмента"
		if len(msg.Result.Content) > 0 && msg.Result.Content[0].Text != "" {
			text = msg.Result.Content[0].Text
		}
		return nil, fmt.Errorf("%s", text)
	}
	if len(msg.Result.Content) == 0 || msg.Result.Content[0].Text == "" {
		return nil, fmt.Errorf("mcp: пустой контент")
	}
	return json.RawMessage(msg.Result.Content[0].Text), nil
}

// GetState — разовый tray_get_state; результат (успех/ошибка) держит
// офлайн-состояние коннектора свежим и вне Run-цикла.
func (c *Connector) GetState() (json.RawMessage, error) {
	st, err := c.callTool("tray_get_state", nil)
	if err != nil {
		c.setOnline(false, nil)
		return nil, err
	}
	c.setOnline(true, st)
	return st, nil
}

// Action — tray_action {name, arg}.
func (c *Connector) Action(name, arg string) error {
	args := map[string]interface{}{"name": name}
	if arg != "" {
		args["arg"] = arg
	}
	_, err := c.callTool("tray_action", args)
	return err
}

// backoffDelay — пауза опроса после fails неудач подряд: 2с → 4с → 8с → 10с
// (кап); ноль неудач — обычный интервал.
func backoffDelay(fails int) time.Duration {
	if fails <= 0 {
		return pollInterval
	}
	d := backoffStart
	for i := 1; i < fails && d < backoffMax; i++ {
		d *= 2
	}
	if d > backoffMax {
		d = backoffMax
	}
	return d
}

// Run — цикл опроса до отмены контекста. onEvent вызывается на каждый
// результат опроса: online=true с валидным снимком, online=false при
// недоступности MCP (бэкофф).
func (c *Connector) Run(ctx context.Context, onEvent func(online bool, st json.RawMessage)) {
	fails := 0
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		st, err := c.GetState()
		if err == nil {
			fails = 0
			c.setOnline(true, st)
			if onEvent != nil {
				onEvent(true, st)
			}
			sleepCtx(ctx, pollInterval)
			continue
		}
		fails++
		c.setOnline(false, nil)
		if onEvent != nil {
			onEvent(false, nil)
		}
		sleepCtx(ctx, backoffDelay(fails))
	}
}

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
