package app

import (
	"path/filepath"
	"testing"

	"zpui/internal/config"
	"zpui/internal/database"
)

// Автовход «запомненного устройства»: секрет меняется на сессию, новый
// секрет из ответа сохраняется поверх старого.
func TestDeviceLoginSync(t *testing.T) {
	a, _ := newTestApp(t)
	if err := database.Init(filepath.Join(t.TempDir(), "devlogin.db")); err != nil {
		t.Fatalf("db: %v", err)
	}
	a.cfg.SetDeviceSecret("dev-secret-1")

	var gotReq string
	srv := syncMockServer(t, &gotReq, func(body map[string]any) map[string]any {
		if body["op"] != "auth.device" {
			return syncErr("unknown_op", nil)
		}
		pl, _ := body["payload"].(map[string]any)
		if pl["device_token"] != "dev-secret-1" {
			return syncErr("auth_required", nil)
		}
		return syncOK(map[string]any{
			"session":      map[string]any{"token": "sess-dev", "expires_at": "2026-12-20T00:00:00Z"},
			"account":      map[string]any{"nick": "ivan", "email": "ivan@mail.ru", "created_at": "2026-10-01T00:00:00Z"},
			"device_token": "dev-secret-2",
		})
	})
	defer srv.Close()
	prev := ServerURL
	ServerURL = srv.URL
	defer func() { ServerURL = prev }()

	res := a.V4DeviceLogin()
	if isErrorResp(res) {
		t.Fatalf("device login: %v", res["error"])
	}
	if res["token"] != "sess-dev" {
		t.Fatalf("session: %v", res)
	}
	if a.cfg.GetServerConfig().AccountToken != "sess-dev" {
		t.Fatalf("session token not saved")
	}
	if got := a.cfg.GetDeviceSecret(); got != "dev-secret-2" {
		t.Fatalf("rotated secret = %q, want dev-secret-2", got)
	}
}

// Мёртвый секрет (auth_required) стирается: следующая попытка не долбит сервер.
func TestDeviceLoginRejectedClearsSecret(t *testing.T) {
	a, _ := newTestApp(t)
	if err := database.Init(filepath.Join(t.TempDir(), "devlogin.db")); err != nil {
		t.Fatalf("db: %v", err)
	}
	a.cfg.SetDeviceSecret("dead")
	srv := syncMockServer(t, nil, func(body map[string]any) map[string]any {
		return syncErr("auth_required", nil)
	})
	defer srv.Close()
	prev := ServerURL
	ServerURL = srv.URL
	defer func() { ServerURL = prev }()

	res := a.V4DeviceLogin()
	if !isErrorResp(res) {
		t.Fatalf("want error, got %v", res)
	}
	if got := a.cfg.GetDeviceSecret(); got != "" {
		t.Fatalf("dead secret kept: %q", got)
	}
}

// Уже авторизованное приложение не ходит на сервер и не трогает сессию.
func TestDeviceLoginAlreadyAuthorized(t *testing.T) {
	a, _ := newTestApp(t)
	if err := a.cfg.UpdateServerConfig(func(s *config.ServerConfig) { s.AccountToken = "tok" }); err != nil {
		t.Fatalf("seed token: %v", err)
	}
	a.cfg.SetDeviceSecret("secret")
	srv := syncMockServer(t, nil, func(body map[string]any) map[string]any {
		t.Errorf("server must not be called when a session exists")
		return syncErr("unexpected", nil)
	})
	defer srv.Close()
	prev := ServerURL
	ServerURL = srv.URL
	defer func() { ServerURL = prev }()

	res := a.V4DeviceLogin()
	if isErrorResp(res) || res["already"] != true {
		t.Fatalf("want already, got %v", res)
	}
	if a.cfg.GetDeviceSecret() != "secret" {
		t.Fatalf("secret changed while authorized")
	}
}
