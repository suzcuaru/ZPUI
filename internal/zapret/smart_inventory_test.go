package zapret

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zpui/internal/config"
)

// A5 (R7–R9): инвентарь — классификация ролей, builtin-lua, kind и строки
// списков, исключение собственных артефактов ZPUI, кэш в smart.json.
func TestScanInventoryClassification(t *testing.T) {
	m, cfg, dir := newTestManagerNext(t)
	root := dir

	// bin: по одному файлу каждой роли.
	writeAll(t, filepath.Join(root, "bin"),
		"quic_initial_www_google_com.bin", "tls_clienthello_www_sferum_ru.bin",
		"ACTIVE_DISCORD_UDP.bin", "stun_magic.bin", "custom_udp.bin")
	// lua: дистрибутивный и пользовательский.
	writeAll(t, filepath.Join(root, LuaDirName), "zapret-lib.lua", "my-script.lua")
	// lists: ipset / exclude / user / list + исключаемые артефакты ZPUI.
	writeAll(t, filepath.Join(root, "lists"),
		"ipset-all.txt", "list-general.txt", "list-exclude.txt", "list-general-user.txt",
		"ipset-mode-none.txt", "list-exclude-system.txt")
	os.WriteFile(filepath.Join(root, "lists", "ipset-all.txt"), []byte("1\n2\n3\n"), 0o644)
	// Корень: стратегии + собственные артефакты.
	writeAll(t, root, "general (ALT2).bat", "service.bat", customStrategyFile, "smart-mismatch.log")

	inv := m.ScanInventory()

	roles := map[string]string{}
	for _, b := range inv.Blobs {
		roles[b.Name] = b.Role
	}
	if roles["quic_initial_www_google_com.bin"] != "quic" ||
		roles["tls_clienthello_www_sferum_ru.bin"] != "tls" ||
		roles["stun_magic.bin"] != "stun" ||
		roles["ACTIVE_DISCORD_UDP.bin"] != "udp" ||
		roles["custom_udp.bin"] != "udp" {
		t.Fatalf("blob roles: %+v", roles)
	}

	luaBuiltin := map[string]bool{}
	for _, l := range inv.Lua {
		luaBuiltin[l.Name] = l.Builtin
	}
	if !luaBuiltin["zapret-lib.lua"] || luaBuiltin["my-script.lua"] {
		t.Fatalf("lua builtin flags: %+v", luaBuiltin)
	}

	kinds := map[string]string{}
	var ipsetLines int
	for _, l := range inv.Lists {
		kinds[l.Name] = l.Kind
		if l.Name == "ipset-all.txt" {
			ipsetLines = l.Lines
		}
	}
	if kinds["ipset-all.txt"] != "ipset" || kinds["list-general.txt"] != "list" ||
		kinds["list-exclude.txt"] != "exclude" || kinds["list-general-user.txt"] != "user" {
		t.Fatalf("list kinds: %+v", kinds)
	}
	if ipsetLines != 3 {
		t.Fatalf("lines counted = %d, want 3", ipsetLines)
	}
	for _, excluded := range []string{"ipset-mode-none.txt", "list-exclude-system.txt"} {
		if _, ok := kinds[excluded]; ok {
			t.Fatalf("own artifact %q leaked into inventory", excluded)
		}
	}

	strats := map[string]bool{}
	for _, s := range inv.Strategies {
		strats[s.Name] = true
	}
	if !strats["general (ALT2).bat"] || !strats["service.bat"] {
		t.Fatalf("strategies: %+v", inv.Strategies)
	}
	if strats[customStrategyFile] {
		t.Fatal("own strategy file must be excluded")
	}

	// Кэш в smart.json (SmartFiles без скана отдаёт его же).
	if cached := cfg.SmartInventoryCached(); cached == nil || len(cached.Blobs) != len(inv.Blobs) {
		t.Fatalf("inventory not cached: %+v", cfg.SmartInventoryCached())
	}
	payload := m.SmartInventoryPayload(false)
	if payload["status"] != "ok" || payload["zapret_path"] == "" {
		t.Fatalf("payload: %+v", payload)
	}
	if counts, ok := payload["counts"].(map[string]int); !ok || counts["blob"] != len(inv.Blobs) {
		t.Fatalf("counts: %+v", payload["counts"])
	}
}

// A5 (R7): отсутствие папок — пустой инвентарь без ошибки; zapret1 — пусто.
func TestScanInventoryMissingDirsAndLegacy(t *testing.T) {
	m, cfg, dir := newTestManagerNext(t)
	// Убираем каталоги движка целиком: скан не должен падать на их отсутствии.
	for _, d := range []string{cfg.BinDir(), filepath.Join(dir, LuaDirName), cfg.ListsDir()} {
		if err := os.RemoveAll(d); err != nil {
			t.Fatal(err)
		}
	}
	inv := m.ScanInventory()
	if len(inv.Blobs) != 0 || len(inv.Lua) != 0 || len(inv.Lists) != 0 || len(inv.Strategies) != 0 {
		t.Fatalf("missing dirs must give empty inventory: %+v", inv)
	}

	m1, _, _ := newTestManager(t) // zapret1
	inv1 := m1.ScanInventory()
	if len(inv1.Blobs) != 0 || len(inv1.Strategies) != 0 {
		t.Fatalf("zapret1 must give empty inventory: %+v", inv1)
	}
	payload := m1.SmartInventoryPayload(true)
	if payload["available"] != false {
		t.Fatalf("zapret1 payload available: %+v", payload["available"])
	}
}

// A6 (R12): явно выбранный файл отсутствует при ручной сборке — ошибка с
// именем файла, файл стратегии не портится.
func TestSmartResolveMissingExplicitFile(t *testing.T) {
	m, cfg, dir := newTestManagerNext(t)
	path := filepath.Join(dir, customStrategyFile)
	pp, err := m.WriteSmartStrategy("manual")
	if err != nil {
		t.Fatal(err)
	}
	before := mustReadFile(t, path)

	c := cfg.GetSmartConfig()
	c.QuicBlob = "missing_blob.bin"
	if err := cfg.SetSmartConfig(c); err != nil {
		t.Fatal(err)
	}
	_, err = m.WriteSmartStrategy("manual")
	if err == nil || !strings.Contains(err.Error(), "missing_blob.bin") {
		t.Fatalf("manual build must name the missing file, got %v", err)
	}
	if after := mustReadFile(t, path); after != before {
		t.Fatal("failed build must not touch the strategy file")
	}

	// auto-сборка при отсутствии явного файла: запасной файл роли, файл
	// стратегии пишется.
	if _, err := m.ensureSmartFile(path, c); err != nil {
		t.Fatalf("auto regen: %v", err)
	}
	after := mustReadFile(t, path)
	if !strings.Contains(after, "--blob=quic_fake") || strings.Contains(after, "missing_blob.bin") {
		t.Fatal("auto regen must fall back to a role file, not reference the missing one")
	}
	if !strings.Contains(after, config.SmartDefaultQuicBlob) {
		t.Fatalf("fallback must be the existing default blob, got content with: %.200s", after)
	}
	_ = pp
}

// A6 (R12): утеря дефолта роли — запасной файл той же роли по алфавиту;
// файлов роли нет — секция пропускается.
func TestSmartResolveDefaultLossFallback(t *testing.T) {
	m, cfg, dir := newTestManagerNext(t)
	quicDefault := config.SmartDefaultQuicBlob
	if err := os.Remove(filepath.Join(cfg.BinDir(), quicDefault)); err != nil {
		t.Fatal(err)
	}
	// Запасной: ещё один quic-файл, по алфавиту раньше остальных.
	writeAll(t, cfg.BinDir(), "quic_initial_a_fallback.bin")

	path := filepath.Join(dir, customStrategyFile)
	if _, err := m.ensureSmartFile(path, cfg.GetSmartConfig()); err != nil {
		t.Fatal(err)
	}
	content := mustReadFile(t, path)
	if !strings.Contains(content, "quic_initial_a_fallback.bin") {
		t.Fatal("default loss must fall back to an alphabetical role file")
	}
	if strings.Contains(content, quicDefault) {
		t.Fatal("file must not reference the lost default")
	}

	// Файлов роли нет совсем — секция пропускается,_strategy валидна.
	m2, cfg2, dir2 := newTestManagerNext(t)
	for _, name := range []string{config.SmartDefaultQuicBlob, "quic_initial_a_fallback.bin"} {
		_ = os.Remove(filepath.Join(cfg2.BinDir(), name))
	}
	path2 := filepath.Join(dir2, customStrategyFile)
	if _, err := m2.ensureSmartFile(path2, cfg2.GetSmartConfig()); err != nil {
		t.Fatal(err)
	}
	content2 := mustReadFile(t, path2)
	if strings.Contains(content2, "--blob=quic_fake") {
		t.Fatal("no role files — quic sections must be skipped")
	}
	if !strings.Contains(content2, "winws2.exe") {
		t.Fatal("strategy file must remain parseable")
	}
}

// A6 (R10–R11): шаблон подставляет выбранные файлы ролей и дополнительные
// lua; обязательные lua остаются; конфиг без новых полей даёт прежний хеш.
func TestSmartTemplateV6FileSelection(t *testing.T) {
	cfg := config.DefaultSmartConfig()
	cfg.QuicBlob = "quic_initial_4pda_to.bin"
	cfg.HttpBlob = "tls_clienthello_mail_ru.bin"
	cfg.DiscordBlob = "stun_custom.bin"
	cfg.GameBlob = "ACTIVE_GAME_ALT.bin"
	cfg.LuaInitExtra = []string{"my-extra.lua"}
	files := smartFiles{
		quic: cfg.QuicBlob, http: cfg.HttpBlob,
		discord: cfg.DiscordBlob, game: cfg.GameBlob,
		luaExtra: cfg.LuaInitExtra,
	}
	content := buildSmartFile(cfg, simpleSmartPassport(), files)
	for _, want := range []string{
		`--blob=quic_fake:@"%BIN%quic_initial_4pda_to.bin"`,
		`--blob=http_fake:@"%BIN%tls_clienthello_mail_ru.bin"`,
		`--blob=discord_fake:@"%BIN%stun_custom.bin"`,
		`--blob=game_fake:@"%BIN%ACTIVE_GAME_ALT.bin"`,
		`--lua-init=@"%LUA%my-extra.lua"`,
		`--lua-init=@"%LUA%zapret-lib.lua"`,
		`--lua-init=@"%LUA%zapret-antidpi.lua"`,
	} {
		if !strings.Contains(content, want) {
			t.Errorf("template missing %q", want)
		}
	}

	// Прежний хеш: канон-текст конфига без новых полей не содержит их и
	// совпадает с фиксированным порядком старых полей.
	def := config.DefaultSmartConfig()
	canon := smartCanonical(def)
	if strings.Contains(canon, "quic_blob") || strings.Contains(canon, "lua_init_extra") {
		t.Fatalf("canonical text must not gain empty v6 fields: %s", canon)
	}
	if canon != `{"googlevideo_recipe":"v3","youtube_web_recipe":"v4","googlevideo_repeats":11,"youtube_repeats":4,"disorder_positions":"1,sld+2,midsld+2,endhost-3","blob_quic_fake":true,"blob_http_fake":true,"blob_discord_fake":true,"blob_game_fake":true}` {
		t.Fatalf("canonical text changed for configs without new fields: %s", canon)
	}
	if smartHash(def) != smartHashFromFile(buildSmartFileSimple(def)) {
		t.Fatal("hash marker must match the unchanged hash")
	}
}

// A6 (T4.7): MCP smart_set принимает новые поля; zapret-lib.lua в
// lua_init_extra отклоняется на валидации конфига.
func TestSmartConfigV6Validation(t *testing.T) {
	c := config.DefaultSmartConfig()
	c.LuaInitExtra = []string{config.SmartBuiltinLuaMain}
	if _, err := config.ValidateSmartConfig(c); err == nil {
		t.Fatal("builtin lua in lua_init_extra must be rejected")
	}
	c.LuaInitExtra = []string{"../evil.lua"}
	if _, err := config.ValidateSmartConfig(c); err == nil {
		t.Fatal("path traversal in lua_init_extra must be rejected")
	}
	c.QuicBlob = `bad\path.bin`
	if _, err := config.ValidateSmartConfig(c); err == nil {
		t.Fatal("path separators in blob name must be rejected")
	}
}

func writeAll(t *testing.T, dir string, names ...string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
