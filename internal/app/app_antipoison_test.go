package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"zpui/internal/config"
	"zpui/internal/database"
	"zpui/internal/dnsproxy"
	"zpui/internal/logger"
)

// Синглтон БД держит файл открытым — TempDir вне t.TempDir (паттерн
// score_live_test.go), один экземпляр на тест-бинарник.
var antiDBOnce bool

func initAntipoisonTestDB(t *testing.T) {
	t.Helper()
	if antiDBOnce {
		return
	}
	dir, err := os.MkdirTemp("", "zpui-antipoison-tests")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	if err := database.Init(filepath.Join(dir, "antipoison.db")); err != nil {
		t.Fatalf("db init: %v", err)
	}
	antiDBOnce = true
}

func newAntipoisonTestApp(t *testing.T) (*App, *config.Config) {
	t.Helper()
	t.Setenv("ZPUI_TEST_NO_SYSTEM", "1")
	initAntipoisonTestDB(t)

	dir := t.TempDir()
	cfg := config.Load(filepath.Join(dir, "c.json"), filepath.Join(dir, "zapret"))
	logDir, err := os.MkdirTemp("", "zpui-anti-logdb")
	if err != nil {
		t.Fatalf("logdb dir: %v", err)
	}
	logMgr, err := logger.New(dir, logDir)
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	t.Cleanup(func() { logMgr.Close() })

	a := &App{cfg: cfg, log: logMgr, dnsProxy: dnsproxy.New(logMgr)}
	return a, cfg
}

// Слияние builtin + server + user: порядок источников при дубле —
// builtin → server → user; объединение без дубликатов.
func TestAntipoisonEntriesMerge(t *testing.T) {
	a, cfg := newAntipoisonTestApp(t)

	// Сервер: дублирует builtin (googlevideo.com) + новый домен.
	blob, _ := json.Marshal(serverSuffixList{Version: 1, Items: []string{
		"googlevideo.com", "extra.server.example",
	}})
	if err := database.SetFlag(dnsPoisonSuffixesFlag, string(blob)); err != nil {
		t.Fatal(err)
	}

	// Пользователь: новый домен + дубль серверного.
	if err := cfg.SetDnsAntipoisonSuffixes([]string{"my.user.example", "extra.server.example"}); err != nil {
		t.Fatal(err)
	}

	entries := a.dnsAntipoisonEntries()
	byDomain := map[string]dnsSuffixEntry{}
	for _, e := range entries {
		if _, dup := byDomain[e.Domain]; dup {
			t.Fatalf("duplicate domain in merge: %+v", entries)
		}
		byDomain[e.Domain] = e
	}

	if e := byDomain["googlevideo.com"]; e.Source != SuffixSourceBuiltin {
		t.Fatalf("builtin googlevideo.com: %+v", e)
	}
	if e := byDomain["extra.server.example"]; e.Source != SuffixSourceServer {
		t.Fatalf("server entry must win over user at same domain: %+v", e)
	}
	if e := byDomain["my.user.example"]; e.Source != SuffixSourceUser {
		t.Fatalf("user entry: %+v", e)
	}
	if e := byDomain["youtube.com"]; e.Source != SuffixSourceBuiltin {
		t.Fatalf("builtin youtube.com must stay: %+v", e)
	}

	// Объединённый список для прокси: домены без дублей.
	merged := a.dnsAntipoisonMergedSuffixes()
	seen := map[string]bool{}
	for _, d := range merged {
		if seen[d] {
			t.Fatalf("merged list has duplicate %q: %v", d, merged)
		}
		seen[d] = true
	}
	if !seen["extra.server.example"] || !seen["youtube.com"] {
		t.Fatalf("merged list must include all sources: %v", merged)
	}
}

// Серверный блок sync.pull доезжает до флага и merged-списка; Unchanged и
// пустой items не затирают серверную часть.
func TestApplyPullPoisonSuffixes(t *testing.T) {
	a, _ := newAntipoisonTestApp(t)

	data := json.RawMessage(`{"dns_antipoison_suffixes":{"version":3,"items":["new.server.example"]}}`)
	a.ApplyPull(data)

	raw, _ := database.GetFlag(dnsPoisonSuffixesFlag)
	if raw == "" {
		t.Fatal("server suffix list flag not written")
	}
	var sl serverSuffixList
	if err := json.Unmarshal([]byte(raw), &sl); err != nil {
		t.Fatalf("flag payload: %v", err)
	}
	if sl.Version != 3 || len(sl.Items) != 1 || sl.Items[0] != "new.server.example" {
		t.Fatalf("flag payload: %+v", sl)
	}
	found := false
	for _, e := range a.dnsAntipoisonEntries() {
		if e.Domain == "new.server.example" && e.Source == SuffixSourceServer {
			found = true
		}
	}
	if !found {
		t.Fatal("server entry missing from merged entries after ApplyPull")
	}
	if dnsPoisonSuffixesLocalVersion() != 3 {
		t.Fatalf("local version = %d, want 3", dnsPoisonSuffixesLocalVersion())
	}

	// Версия не изменилась (unchanged) — флаг не перезаписывается.
	a.ApplyPull(json.RawMessage(`{"dns_antipoison_suffixes":{"version":4,"items":[],"unchanged":true}}`))
	if dnsPoisonSuffixesLocalVersion() != 3 {
		t.Fatal("unchanged block must not bump local version")
	}

	// Пустой items с новой версией — серверная часть сохраняется (гвард).
	a.ApplyPull(json.RawMessage(`{"dns_antipoison_suffixes":{"version":5,"items":[]}}`))
	raw2, _ := database.GetFlag(dnsPoisonSuffixesFlag)
	var sl2 serverSuffixList
	if json.Unmarshal([]byte(raw2), &sl2) != nil || sl2.Version != 3 || len(sl2.Items) != 1 {
		t.Fatalf("empty items must keep previous server list, got %+v", sl2)
	}
}

// MCP dns_suffix_add / dns_suffix_remove: user-часть, валидация, гарды на
// builtin/server. Инструменты не имеют права менять builtin/server.
func TestMcpSuffixAddRemove(t *testing.T) {
	a, cfg := newAntipoisonTestApp(t)

	dispatch := func(name string, args map[string]interface{}) map[string]interface{} {
		v, err := a.mcpDispatch(name, args)
		if err != nil {
			return map[string]interface{}{"error": err.Error()}
		}
		m, _ := v.(map[string]interface{})
		return m
	}
	userList := func() []string {
		var out []string
		for _, s := range cfg.GetXboxDnsConfig().DnsAntipoisonSuffixes {
			out = append(out, s)
		}
		return out
	}

	// Валидный домен — добавлен в user-часть.
	res := dispatch("dns_suffix_add", map[string]interface{}{"domain": "MyUser.Example"})
	if isErrorResp(res) {
		t.Fatalf("add valid: %v", res)
	}
	if res["added"] != true || res["source"] != SuffixSourceUser {
		t.Fatalf("add valid response: %v", res)
	}
	if got := userList(); len(got) != 1 || got[0] != "myuser.example" {
		t.Fatalf("user list after add: %v", got)
	}

	// Повторно — уже в user-части, дубль не пишется.
	res = dispatch("dns_suffix_add", map[string]interface{}{"domain": "myuser.example"})
	if isErrorResp(res) {
		t.Fatalf("add duplicate: %v", res)
	}
	if res["added"] != false {
		t.Fatalf("duplicate add must be a no-op: %v", res)
	}
	if got := userList(); len(got) != 1 {
		t.Fatalf("duplicate add changed user list: %v", got)
	}

	// Домен builtin-части — в user-часть не пишется (уже покрыт).
	res = dispatch("dns_suffix_add", map[string]interface{}{"domain": "youtube.com"})
	if isErrorResp(res) {
		t.Fatalf("add builtin-covered: %v", res)
	}
	if res["added"] != false || res["source"] != SuffixSourceBuiltin {
		t.Fatalf("builtin-covered add must decline politely: %v", res)
	}
	if got := userList(); len(got) != 1 {
		t.Fatalf("builtin-covered add must not touch user list: %v", got)
	}

	// Мусор — ошибка.
	for _, bad := range []string{"https://x.com", "not a domain", "*.wild.example", ""} {
		if res := dispatch("dns_suffix_add", map[string]interface{}{"domain": bad}); !isErrorResp(res) {
			t.Fatalf("invalid domain %q must error, got %v", bad, res)
		}
	}
	if _, err := a.mcpDispatch("dns_suffix_add", map[string]interface{}{}); err == nil {
		t.Fatal("missing domain must be a transport error")
	}

	// Удаление из user-части.
	res = dispatch("dns_suffix_remove", map[string]interface{}{"domain": "myuser.example"})
	if isErrorResp(res) {
		t.Fatalf("remove user: %v", res)
	}
	if res["removed"] != true {
		t.Fatalf("remove response: %v", res)
	}
	if got := userList(); len(got) != 0 {
		t.Fatalf("user list after remove: %v", got)
	}

	// builtin/server домены удалить нельзя.
	if res := dispatch("dns_suffix_remove", map[string]interface{}{"domain": "youtube.com"}); !isErrorResp(res) {
		t.Fatalf("removing builtin must error, got %v", res)
	}
	blob, _ := json.Marshal(serverSuffixList{Version: 1, Items: []string{"srv.example"}})
	if err := database.SetFlag(dnsPoisonSuffixesFlag, string(blob)); err != nil {
		t.Fatal(err)
	}
	if res := dispatch("dns_suffix_remove", map[string]interface{}{"domain": "srv.example"}); !isErrorResp(res) {
		t.Fatalf("removing server entry must error, got %v", res)
	}
	// И user-часть не тронута этими неудачными попытками.
	if got := userList(); len(got) != 0 {
		t.Fatalf("failed removes must not touch user list: %v", got)
	}
}

// Биндинги веб-модалки проверки ресурсов — тонкие обёртки над хелперами
// (тот же контракт, что MCP dns_suffix_add/remove).
func TestDnsPoisonSuffixBindings(t *testing.T) {
	a, cfg := newAntipoisonTestApp(t)

	res := a.AddDnsPoisonSuffix("binding.example")
	if isErrorResp(res) {
		t.Fatalf("AddDnsPoisonSuffix: %v", res)
	}
	if res["added"] != true || res["source"] != SuffixSourceUser {
		t.Fatalf("AddDnsPoisonSuffix response: %v", res)
	}
	if got := cfg.GetXboxDnsConfig().DnsAntipoisonSuffixes; len(got) != 1 || got[0] != "binding.example" {
		t.Fatalf("user list after binding add: %v", got)
	}

	res = a.RemoveDnsPoisonSuffix("binding.example")
	if isErrorResp(res) {
		t.Fatalf("RemoveDnsPoisonSuffix: %v", res)
	}
	if res["removed"] != true {
		t.Fatalf("RemoveDnsPoisonSuffix response: %v", res)
	}
	if got := cfg.GetXboxDnsConfig().DnsAntipoisonSuffixes; len(got) != 0 {
		t.Fatalf("user list after binding remove: %v", got)
	}

	// Гарды наследуются: builtin не удаляется, мусор — ошибка.
	if res := a.RemoveDnsPoisonSuffix("youtube.com"); !isErrorResp(res) {
		t.Fatalf("builtin remove must error, got %v", res)
	}
	if res := a.AddDnsPoisonSuffix("bad domain"); !isErrorResp(res) {
		t.Fatalf("invalid domain must error, got %v", res)
	}
}

// Массивные алиасы плагина get/add/remove_doh_suffixes: контракт
// {suffixes|hosts:[...]}, merged на чтение, user-часть на запись,
// те же валидация и гарды, что у одиночных инструментов.
func TestMcpDohSuffixAliasTools(t *testing.T) {
	a, cfg := newAntipoisonTestApp(t)

	dispatch := func(name string, args map[string]interface{}) map[string]interface{} {
		v, err := a.mcpDispatch(name, args)
		if err != nil {
			return map[string]interface{}{"error": err.Error()}
		}
		m, _ := v.(map[string]interface{})
		return m
	}
	asStrings := func(v interface{}) []string {
		// okRespWithData несёт нативный []string; MCP-слой сериализует как массив.
		switch raw := v.(type) {
		case []string:
			return append([]string(nil), raw...)
		case []interface{}:
			out := make([]string, 0, len(raw))
			for _, s := range raw {
				out = append(out, s.(string))
			}
			return out
		}
		return nil
	}

	// get: merged всех источников (builtin виден сразу).
	res := dispatch("get_doh_suffixes", map[string]interface{}{})
	merged := asStrings(res["suffixes"])
	if len(merged) == 0 || res["hosts"] == nil {
		t.Fatalf("get_doh_suffixes: %v", res)
	}
	same := asStrings(res["hosts"])
	if len(same) != len(merged) {
		t.Fatalf("suffixes/hosts must mirror each other: %v vs %v", merged, same)
	}

	// add: валидный добавляется, builtin и дубли — skipped.
	res = dispatch("add_doh_suffixes", map[string]interface{}{
		"suffixes": []interface{}{"plug.example", "youtube.com", "plug.example"},
	})
	if isErrorResp(res) {
		t.Fatalf("add_doh_suffixes: %v", res)
	}
	if res["added"] != 1 || res["skipped"] != 2 {
		t.Fatalf("add counters: %v", res)
	}
	user := cfg.GetXboxDnsConfig().DnsAntipoisonSuffixes
	if len(user) != 1 || user[0] != "plug.example" {
		t.Fatalf("user list after alias add: %v", user)
	}
	if got := asStrings(res["suffixes"]); len(got) != 1 || got[0] != "plug.example" {
		t.Fatalf("add response list: %v", res["suffixes"])
	}

	// Ключ hosts тоже принимается.
	res = dispatch("add_doh_suffixes", map[string]interface{}{
		"hosts": []interface{}{"plug2.example"},
	})
	if isErrorResp(res) || res["added"] != 1 {
		t.Fatalf("add via hosts key: %v", res)
	}

	// Невалидный домен — ошибка.
	if res := dispatch("add_doh_suffixes", map[string]interface{}{
		"suffixes": []interface{}{"https://bad.example"},
	}); !isErrorResp(res) {
		t.Fatalf("invalid entry must error, got %v", res)
	}

	// remove: user-часть удаляется, builtin и отсутствующие — skipped.
	res = dispatch("remove_doh_suffixes", map[string]interface{}{
		"suffixes": []interface{}{"plug.example", "youtube.com", "absent.example"},
	})
	if isErrorResp(res) {
		t.Fatalf("remove_doh_suffixes: %v", res)
	}
	if res["removed"] != 1 || res["skipped"] != 2 {
		t.Fatalf("remove counters: %v", res)
	}
	user = cfg.GetXboxDnsConfig().DnsAntipoisonSuffixes
	if len(user) != 1 || user[0] != "plug2.example" {
		t.Fatalf("user list after alias remove: %v", user)
	}
	// merged отражает удаление, builtin остаётся.
	merged = asStrings(dispatch("get_doh_suffixes", map[string]interface{}{})["suffixes"])
	for _, d := range merged {
		if d == "plug.example" {
			t.Fatalf("plug.example must be gone from merged: %v", merged)
		}
	}

	// Полный сброс user-части.
	res = dispatch("remove_doh_suffixes", map[string]interface{}{"suffixes": []interface{}{"plug2.example"}})
	if isErrorResp(res) || res["removed"] != 1 {
		t.Fatalf("final remove: %v", res)
	}
	if got := cfg.GetXboxDnsConfig().DnsAntipoisonSuffixes; len(got) != 0 {
		t.Fatalf("user list must be empty, got %v", got)
	}

	// Пустой/невалидный аргумент — транспортная ошибка.
	if _, err := a.mcpDispatch("add_doh_suffixes", map[string]interface{}{}); err == nil {
		t.Fatal("missing suffixes must be a transport error")
	}
	if _, err := a.mcpDispatch("remove_doh_suffixes", map[string]interface{}{"suffixes": []interface{}{"!!"}}); err == nil {
		t.Fatal("all-invalid suffixes must be a transport error")
	}
}

// Полный сценарий «сервер обновил суффикс-лист + у пользователя свои записи»:
// user-часть переживает sync.pull, merged содержит оба источника; удаление
// домена на сервере доезжает, user-часть при этом не трогается.
func TestApplyPullKeepsUserSuffixes(t *testing.T) {
	a, cfg := newAntipoisonTestApp(t)

	// Пользователь добавил свой домен через MCP-инструмент.
	if v, err := a.mcpDispatch("dns_suffix_add", map[string]interface{}{"domain": "my.user.example"}); err != nil {
		t.Fatalf("user add: %v", err)
	} else if m, _ := v.(map[string]interface{}); isErrorResp(m) {
		t.Fatalf("user add: %v", m)
	}

	// Сервер прислал блок v10.
	a.ApplyPull(json.RawMessage(`{"dns_antipoison_suffixes":{"version":10,"items":["srv1.example","srv2.example"]}}`))

	user := cfg.GetXboxDnsConfig().DnsAntipoisonSuffixes
	if len(user) != 1 || user[0] != "my.user.example" {
		t.Fatalf("user part must survive ApplyPull, got %v", user)
	}
	sources := map[string]string{}
	for _, e := range a.dnsAntipoisonEntries() {
		sources[e.Domain] = e.Source
	}
	if sources["my.user.example"] != SuffixSourceUser {
		t.Fatalf("user entry missing after ApplyPull: %v", sources)
	}
	if sources["srv1.example"] != SuffixSourceServer || sources["srv2.example"] != SuffixSourceServer {
		t.Fatalf("server entries missing after ApplyPull: %v", sources)
	}
	merged := a.dnsAntipoisonMergedSuffixes()
	for _, want := range []string{"my.user.example", "srv1.example", "srv2.example", "youtube.com"} {
		found := false
		for _, d := range merged {
			if d == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("merged list missing %q after ApplyPull: %v", want, merged)
		}
	}

	// Сервер убрал srv2 (v11) — доезжает удаление, user-часть на месте.
	a.ApplyPull(json.RawMessage(`{"dns_antipoison_suffixes":{"version":11,"items":["srv1.example"]}}`))
	if user := cfg.GetXboxDnsConfig().DnsAntipoisonSuffixes; len(user) != 1 || user[0] != "my.user.example" {
		t.Fatalf("user part must survive server removal, got %v", user)
	}
	for _, e := range a.dnsAntipoisonEntries() {
		if e.Domain == "srv2.example" {
			t.Fatalf("srv2.example must be gone after server removal v11: %+v", a.dnsAntipoisonEntries())
		}
	}
	if src := a.suffixSourceOf("my.user.example"); src != SuffixSourceUser {
		t.Fatalf("user entry lost after server removal: %q", src)
	}
}
