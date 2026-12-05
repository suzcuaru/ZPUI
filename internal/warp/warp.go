//go:build windows

package warp

// Cloudflare WARP для ZPUI: регистрация устройства через API Cloudflare
// (wgcf-стиль — свой WireGuard-ключ и конфиг, официальный клиент не обязателен)
// и управление туннелем через доступный бэкенд:
//   - wireguard.exe (официальный WireGuard): /installtunnelservice по нашему
//     .conf — свой сервис WireGuardTunnel$ZPUI-WARP;
//   - warp-cli (официальный клиент Cloudflare WARP): registration new + connect.
//
// Автовключение туннеля НЕ делается намеренно: VPN меняет маршрутизацию всего
// трафика — только ручной тумблер пользователя.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/curve25519"

	"zpui/internal/executil"
)

const (
	// cloudAPI — эндпоинт регистрации WARP (wgcf-совместимый).
	cloudAPI   = "https://api.cloudflareclient.com/v0a2158/reg"
	cloudUA    = "1.1.1.1/6.25"
	warpDNS    = "1.1.1.1, 1.0.0.1"
	wgEndpoint = "engage.cloudflareclient.com:2408"

	// TunnelName — имя туннеля/сервиса WireGuardTunnel$<name>.
	TunnelName = "ZPUI-WARP"

	registerTimeout = 15 * time.Second
	probeTimeout    = 6 * time.Second
)

// Log — минимальный интерфейс логгера (как у xboxdns).
type Log interface {
	Info(category, msg string)
	Warn(category, msg string)
}

// Config — зарегистрированный туннель (персистится в БД клиента).
type Config struct {
	PrivateKey string   `json:"private_key"`
	Addresses  []string `json:"addresses"`           // v4/32 + v6/128 интерфейса
	PeerKey    string   `json:"peer_key"`            // публичный ключ сервера Cloudflare
	Endpoint   string   `json:"endpoint"`            // host:port
	DNS        string   `json:"dns"`                 // резолверы внутри туннеля
	DeviceID   string   `json:"device_id,omitempty"` // id регистрации
}

// Status — снимок для UI.
type Status struct {
	Available  bool   `json:"available"`   // найден хоть один бэкенд
	Backend    string `json:"backend"`     // wireguard | warp-cli | ""
	Registered bool   `json:"registered"`  // конфиг зарегистрирован
	Connected  bool   `json:"connected"`   // туннель поднят
	Detail     string `json:"detail"`      // статусная строка бэкенда
	ConfigHint string `json:"config_hint"` // краткая сводка конфига (адрес)
}

// Manager — состояние и операции над туннелем.
type Manager struct {
	mu      sync.Mutex
	cfg     *Config
	log     Log
	confDir string
}

func New(log Log) *Manager {
	return &Manager{log: log}
}

// SetConfDir — каталог для .conf туннеля (DataDir/warp приложения).
func (m *Manager) SetConfDir(dir string) {
	m.confDir = dir
}

// SetSaved — восстановить сохранённый конфиг (флаг БД warp_cfg_json).
func (m *Manager) SetSaved(data []byte) {
	if len(data) == 0 {
		return
	}
	var c Config
	if json.Unmarshal(data, &c) != nil || c.PrivateKey == "" {
		return
	}
	m.mu.Lock()
	m.cfg = &c
	m.mu.Unlock()
}

// Saved — конфиг для персистенции (nil — не зарегистрирован).
func (m *Manager) Saved() []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg == nil {
		return nil
	}
	b, _ := json.Marshal(m.cfg)
	return b
}

// generateKeyPair — WireGuard-пара ключей (base64, как в wg-quick).
func generateKeyPair() (priv, pub string, err error) {
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return "", "", err
	}
	pubBytes, err := curve25519.X25519(raw, curve25519.Basepoint)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(raw),
		base64.StdEncoding.EncodeToString(pubBytes), nil
}

// Register — регистрация устройства в WARP через API Cloudflare.
func Register(ctx context.Context) (*Config, error) {
	priv, pub, err := generateKeyPair()
	if err != nil {
		return nil, fmt.Errorf("keypair: %w", err)
	}
	body := map[string]any{
		"key":           pub,
		"install_id":    "",
		"fcm_token":     "",
		"tos":           time.Now().UTC().Format(time.RFC3339Nano),
		"model":         "PC",
		"serial_number": randomHex(16),
		"locale":        "en_US",
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cloudAPI, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", cloudUA)
	client := &http.Client{Timeout: registerTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("register: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("register: статус %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return parseRegistration(priv, data)
}

// parseRegistration — конфиг из ответа API. Формы ответа различаются между
// версиями API: interface.addresses (новые) или peers[0].config.addresses.
func parseRegistration(priv string, data []byte) (*Config, error) {
	var r struct {
		ID     string `json:"id"`
		Config *struct {
			Interface *struct {
				Addresses struct {
					V4 string `json:"v4"`
					V6 string `json:"v6"`
				} `json:"addresses"`
			} `json:"interface"`
			Peers []struct {
				PublicKey string `json:"public_key"`
				Endpoint  struct {
					V4 string `json:"v4"`
					V6 string `json:"v6"`
				} `json:"endpoint"`
				Config *struct {
					Addresses struct {
						V4 string `json:"v4"`
						V6 string `json:"v6"`
					} `json:"addresses"`
				} `json:"config"`
			} `json:"peers"`
		} `json:"config"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("register parse: %w", err)
	}
	if r.Config == nil || (r.Config.Interface == nil && len(r.Config.Peers) == 0) {
		return nil, errors.New("register: unexpected response shape")
	}
	c := &Config{PrivateKey: priv, Endpoint: wgEndpoint, DNS: warpDNS, DeviceID: r.ID}
	if r.Config.Interface != nil {
		if a := r.Config.Interface.Addresses; a.V4 != "" {
			c.Addresses = append(c.Addresses, a.V4)
		}
		if a := r.Config.Interface.Addresses; a.V6 != "" {
			c.Addresses = append(c.Addresses, a.V6)
		}
	}
	if len(r.Config.Peers) > 0 {
		p := r.Config.Peers[0]
		c.PeerKey = p.PublicKey
		if p.Endpoint.V4 != "" {
			c.Endpoint = p.Endpoint.V4
		} else if p.Endpoint.V6 != "" {
			c.Endpoint = p.Endpoint.V6
		}
		// старая форма адресов — в peers[0].config
		if len(c.Addresses) == 0 && p.Config != nil {
			if p.Config.Addresses.V4 != "" {
				c.Addresses = append(c.Addresses, p.Config.Addresses.V4)
			}
			if p.Config.Addresses.V6 != "" {
				c.Addresses = append(c.Addresses, p.Config.Addresses.V6)
			}
		}
	}
	if len(c.Addresses) == 0 || c.PeerKey == "" {
		return nil, errors.New("register: missing addresses or peer key")
	}
	return c, nil
}

// randomHex — случайный hex (serial_number регистрации).
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%x", b)
}

// WgQuickConf — конфиг в формате wg-quick (для wireguard.exe).
func (c *Config) WgQuickConf() string {
	var b strings.Builder
	b.WriteString("[Interface]\n")
	b.WriteString("PrivateKey = " + c.PrivateKey + "\n")
	if len(c.Addresses) > 0 {
		b.WriteString("Address = " + strings.Join(c.Addresses, ", ") + "\n")
	}
	b.WriteString("DNS = " + c.DNS + "\n\n")
	b.WriteString("[Peer]\n")
	b.WriteString("PublicKey = " + c.PeerKey + "\n")
	b.WriteString("AllowedIPs = 0.0.0.0/0, ::/0\n")
	b.WriteString("Endpoint = " + c.Endpoint + "\n")
	return b.String()
}

// ---------- бэкенды ----------

// warpCLIPath — warp-cli в PATH или стандартная установка Cloudflare WARP.
func warpCLIPath() string {
	if p, err := exec.LookPath("warp-cli"); err == nil {
		return p
	}
	for _, p := range []string{
		`C:\Program Files\Cloudflare\Cloudflare WARP\warp-cli.exe`,
		`C:\Program Files (x86)\Cloudflare\Cloudflare WARP\warp-cli.exe`,
	} {
		if fileExists(p) {
			return p
		}
	}
	return ""
}

// wireguardExePath — wireguard.exe в PATH или стандартная установка.
func wireguardExePath() string {
	if p, err := exec.LookPath("wireguard.exe"); err == nil {
		return p
	}
	for _, p := range []string{
		`C:\Program Files\WireGuard\wireguard.exe`,
		`C:\Program Files (x86)\WireGuard\wireguard.exe`,
	} {
		if fileExists(p) {
			return p
		}
	}
	return ""
}

func fileExists(p string) bool {
	if p == "" {
		return false
	}
	if _, err := os.Stat(p); err != nil {
		return false
	}
	return true
}

// probeBackend — найденный бэкенд и его строка статуса.
func (m *Manager) probeBackend() (backend, exe string) {
	if p := wireguardExePath(); p != "" {
		return "wireguard", p
	}
	if p := warpCLIPath(); p != "" {
		return "warp-cli", p
	}
	return "", ""
}

var warpStatusRe = regexp.MustCompile(`(?i)^\s*Status:\s*(\w+)`)

// runCmd — внешний процесс с таймаутом (executil).
func runCmd(timeout time.Duration, name string, args ...string) (string, error) {
	return executil.RunWithTimeout(timeout, name, args...)
}

// wgServiceRunning — сервис WireGuardTunnel$ZPUI-WARP запущен (sc query).
func wgServiceRunning() bool {
	out, err := runCmd(probeTimeout, "sc", "query", "WireGuardTunnel$"+TunnelName)
	return err == nil && strings.Contains(out, "RUNNING")
}

// Status — снимок состояния туннеля для UI.
func (m *Manager) Status(ctx context.Context) Status {
	st := Status{}
	backend, exe := m.probeBackend()
	if backend == "" {
		st.Detail = "не найден ни WireGuard, ни Cloudflare WARP"
		return st
	}
	st.Available = true
	st.Backend = backend

	m.mu.Lock()
	cfg := m.cfg
	m.mu.Unlock()
	st.Registered = cfg != nil
	if cfg != nil && len(cfg.Addresses) > 0 {
		st.ConfigHint = cfg.Addresses[0]
	}

	switch backend {
	case "wireguard":
		st.Connected = wgServiceRunning()
		if !st.Connected {
			st.Detail = "туннель " + TunnelName + " не запущен"
		} else {
			st.Detail = "сервис WireGuardTunnel$" + TunnelName + " активен"
		}
	case "warp-cli":
		out, err := runCmd(probeTimeout, exe, "--accept-tos", "status")
		if err != nil {
			st.Detail = "warp-cli: " + err.Error()
			return st
		}
		if mm := warpStatusRe.FindStringSubmatch(out); mm != nil {
			phrase := strings.ToLower(mm[1])
			st.Connected = strings.Contains(phrase, "connect") && !strings.Contains(phrase, "dis")
			st.Detail = strings.TrimSpace(mm[0])
		} else {
			st.Detail = strings.TrimSpace(firstLine(out))
		}
	}
	return st
}

// SetEnabled — включить/выключить туннель. При включении без регистрации —
// регистрация через API Cloudflare. Возвращает статус после операции.
func (m *Manager) SetEnabled(ctx context.Context, on bool) (Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	backend, exe := m.probeBackend()
	if backend == "" {
		return Status{}, errors.New("не найден ни WireGuard, ни Cloudflare WARP — установите один из них")
	}

	if on {
		if m.cfg == nil {
			cfg, err := Register(ctx)
			if err != nil {
				return Status{}, err
			}
			m.cfg = cfg
			m.log.Info("warp", "registered new WARP device (id="+cfg.DeviceID+")")
		}
		switch backend {
		case "wireguard":
			if err := m.wgInstall(exe); err != nil {
				return Status{}, err
			}
		case "warp-cli":
			// регистрация клиента может уже быть (или нужен новый); mode + connect
			_, _ = runCmd(probeTimeout, exe, "--accept-tos", "registration", "new")
			_, _ = runCmd(probeTimeout, exe, "--accept-tos", "mode", "warp")
			if _, err := runCmd(registerTimeout, exe, "--accept-tos", "connect"); err != nil {
				return Status{}, fmt.Errorf("warp-cli connect: %w", err)
			}
		}
	} else {
		switch backend {
		case "wireguard":
			_, err := runCmd(registerTimeout, exe, "/uninstalltunnelservice", TunnelName)
			if err != nil && wgServiceRunning() {
				return Status{}, fmt.Errorf("uninstall tunnel: %w", err)
			}
		case "warp-cli":
			if _, err := runCmd(registerTimeout, exe, "--accept-tos", "disconnect"); err != nil {
				return Status{}, fmt.Errorf("warp-cli disconnect: %w", err)
			}
		}
	}
	return m.statusLocked(backend, exe), nil
}

// wgInstall — записать .conf и поставить туннель-сервис через wireguard.exe.
// Имя файла = имя туннеля (требование wireguard.exe /installtunnelservice).
func (m *Manager) wgInstall(exe string) error {
	if m.confDir == "" {
		return errors.New("conf dir not set")
	}
	if err := os.MkdirAll(m.confDir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(m.confDir, TunnelName+".conf")
	if err := os.WriteFile(path, []byte(m.cfg.WgQuickConf()), 0o600); err != nil {
		return fmt.Errorf("write conf: %w", err)
	}
	if _, err := runCmd(registerTimeout, exe, "/installtunnelservice", path); err != nil {
		return fmt.Errorf("install tunnel service: %w", err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if wgServiceRunning() {
			m.log.Info("warp", "tunnel service "+TunnelName+" is running")
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return errors.New("tunnel service did not start in time")
}

// statusLocked — Status без повторного захвата (вызывается из SetEnabled).
func (m *Manager) statusLocked(backend, exe string) Status {
	st := Status{Available: true, Backend: backend, Registered: m.cfg != nil}
	if m.cfg != nil && len(m.cfg.Addresses) > 0 {
		st.ConfigHint = m.cfg.Addresses[0]
	}
	switch backend {
	case "wireguard":
		st.Connected = wgServiceRunning()
	case "warp-cli":
		out, err := runCmd(probeTimeout, exe, "--accept-tos", "status")
		if err == nil {
			if mm := warpStatusRe.FindStringSubmatch(out); mm != nil {
				phrase := strings.ToLower(mm[1])
				st.Connected = strings.Contains(phrase, "connect") && !strings.Contains(phrase, "dis")
			}
		}
	}
	return st
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
