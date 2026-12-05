package app

import (
	"testing"
	"time"

	"zpui/internal/config"
)

// testerFromPayload: признак «тестировщик» разбирается из всех форм, в которых
// его отдавали/могут отдавать сборки сервера: bool, строка, массив строк,
// массив объектов, флэт-поле верхнего уровня, опция тарифа. Нет поля — false.
func TestTesterFromPayload(t *testing.T) {
	cases := []struct {
		name string
		data map[string]any
		want bool
	}{
		{"missing", map[string]any{}, false},
		{"nil", nil, false},
		{"account bool true", map[string]any{"account": map[string]any{"is_tester": true}}, true},
		{"account bool false", map[string]any{"account": map[string]any{"is_tester": false}}, false},
		{"flat top-level true", map[string]any{"is_tester": true, "account": map[string]any{"nick": "ivan"}}, true},
		{"account string true", map[string]any{"account": map[string]any{"is_tester": "true"}}, true},
		{"account string 1", map[string]any{"account": map[string]any{"is_tester": "1"}}, true},
		{"account string false", map[string]any{"account": map[string]any{"is_tester": "false"}}, false},
		{"roles array of strings", map[string]any{"account": map[string]any{"roles": []any{"user", "tester"}}}, true},
		{"roles array no tester", map[string]any{"account": map[string]any{"roles": []any{"user", "admin"}}}, false},
		{"roles array of objects", map[string]any{"account": map[string]any{"roles": []any{map[string]any{"name": "tester"}}}}, true},
		{"roles array of objects other", map[string]any{"account": map[string]any{"roles": []any{map[string]any{"name": "admin"}}}}, false},
		{"roles plain string", map[string]any{"roles": "tester"}, true},
		{"roles plain string other", map[string]any{"roles": "user"}, false},
		{"roles top-level array", map[string]any{"roles": []any{"tester"}}, true},
		{"subscription tariff flag", map[string]any{"account": map[string]any{"nick": "ivan"}, "subscription": map[string]any{"is_tester": true}}, true},
		{"subscription flag false", map[string]any{"subscription": map[string]any{"is_tester": false}}, false},
		{"bad types ignored", map[string]any{"account": map[string]any{"is_tester": 7.5}, "roles": 3}, true},
		{"account number only", map[string]any{"account": map[string]any{"nick": 1}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := testerFromPayload(c.data); got != c.want {
				t.Fatalf("testerFromPayload = %v, want %v", got, c.want)
			}
		})
	}
}

// AccountMe: account.is_tester=true из ответа сервера → is_tester в ответе
// биндинга и в локальном кеше профиля.
func TestAccountMeIsTester(t *testing.T) {
	a, _ := newTestApp(t)
	if err := a.cfg.UpdateServerConfig(func(s *config.ServerConfig) {
		s.AccountToken = "tok-t"
	}); err != nil {
		t.Fatalf("seed token: %v", err)
	}
	srv := syncMockServer(t, nil, func(body map[string]any) map[string]any {
		if body["op"] != "account.get" {
			return syncErr("unknown_op", nil)
		}
		return syncOK(map[string]any{
			"account": map[string]any{
				"nick": "tester1", "email": "t@mail.ru", "is_tester": true,
				"subscription_id": "1", "created_at": "2026-10-01T00:00:00Z",
			},
			"subscription": map[string]any{"id": 1, "name": "Plus", "price": 150},
		})
	})
	defer srv.Close()
	prev := ServerURL
	ServerURL = srv.URL
	defer func() { ServerURL = prev }()

	res := a.AccountMe()
	if isErrorResp(res) {
		t.Fatalf("AccountMe: %v", res["error"])
	}
	if res["is_tester"] != true {
		t.Fatalf("is_tester = %v, want true", res["is_tester"])
	}
	sc := a.cfg.GetServerConfig()
	if sc.Profile == nil || !sc.Profile.IsTester {
		t.Fatalf("cached profile is_tester not persisted: %+v", sc.Profile)
	}
}

// Dev-обход: сервер не отдаёт признак, но dev_tester=true в config.json —
// гейт открыт.
func TestAccountMeDevTesterGate(t *testing.T) {
	a, _ := newTestApp(t)
	if err := a.cfg.Update(func(c *config.Config) { c.DevTester = true }); err != nil {
		t.Fatalf("seed dev_tester: %v", err)
	}
	if err := a.cfg.UpdateServerConfig(func(s *config.ServerConfig) {
		s.AccountToken = "tok-d"
	}); err != nil {
		t.Fatalf("seed token: %v", err)
	}
	srv := syncMockServer(t, nil, func(body map[string]any) map[string]any {
		if body["op"] != "account.get" {
			return syncErr("unknown_op", nil)
		}
		return syncOK(map[string]any{
			"account": map[string]any{"nick": "ivan", "email": "i@mail.ru"},
		})
	})
	defer srv.Close()
	prev := ServerURL
	ServerURL = srv.URL
	defer func() { ServerURL = prev }()

	res := a.AccountMe()
	if isErrorResp(res) {
		t.Fatalf("AccountMe: %v", res["error"])
	}
	if res["is_tester"] != true {
		t.Fatalf("dev_tester gate: is_tester = %v, want true", res["is_tester"])
	}
	sc := a.cfg.GetServerConfig()
	if sc.Profile == nil || !sc.Profile.IsTester {
		t.Fatalf("dev flag not persisted into profile cache: %+v", sc.Profile)
	}
}

// Офлайн: сервер недоступен — признак берётся из кеша профиля; dev-флаг
// усиливает кеш. Без кеша и без dev-флага гейт закрыт.
func TestAccountMeOfflineTesterCache(t *testing.T) {
	a, _ := newTestApp(t)
	if err := a.cfg.UpdateServerConfig(func(s *config.ServerConfig) {
		s.AccountToken = "tok-o"
		s.Profile = &config.CachedProfile{
			Nick: "ivan", Email: "i@mail.ru", IsTester: true,
			Subscription: &config.CachedSubscription{
				ID: 1, Name: "Plus", Price: 150,
				Until: time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339),
			},
		}
	}); err != nil {
		t.Fatalf("seed cache: %v", err)
	}

	prev := ServerURL
	ServerURL = "http://127.0.0.1:1"
	defer func() { ServerURL = prev }()

	res := a.AccountMe()
	if isErrorResp(res) {
		t.Fatalf("offline AccountMe: %v", res["error"])
	}
	if res["cached"] != true || res["is_tester"] != true {
		t.Fatalf("offline tester: cached=%v is_tester=%v", res["cached"], res["is_tester"])
	}

	// Кеш без признака и без dev-флага — false.
	a2, _ := newTestApp(t)
	if err := a2.cfg.UpdateServerConfig(func(s *config.ServerConfig) {
		s.AccountToken = "tok-o"
		s.Profile = &config.CachedProfile{Nick: "ivan", Email: "i@mail.ru"}
	}); err != nil {
		t.Fatalf("seed cache: %v", err)
	}
	res2 := a2.AccountMe()
	if isErrorResp(res2) {
		t.Fatalf("offline AccountMe: %v", res2["error"])
	}
	if res2["is_tester"] != false {
		t.Fatalf("offline no-flag: is_tester = %v, want false", res2["is_tester"])
	}
}
