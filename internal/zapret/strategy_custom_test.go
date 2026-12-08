package zapret

import (
	"os"
	"strconv"
	"path/filepath"
	"strings"
	"testing"

	"zpui/internal/config"
)

// newTestManagerNext — тестовый менеджер с движком zapret2 (bin/winws2.exe)
// и дистрибутивными дефолтами ролей blob-файлов (конструктор резолвит файлы
// по наличию на диске, как на живой машине).
func newTestManagerNext(t *testing.T) (*Manager, *config.Config, string) {
	t.Helper()
	m, cfg, dir := newTestManager(t)
	bin := cfg.BinDir()
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, nextEngineExe), nil, 0644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		config.SmartDefaultQuicBlob, config.SmartDefaultHttpBlob,
		config.SmartDefaultDiscordBlob, config.SmartDefaultGameBlob,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return m, cfg, dir
}

func TestEnsureCustomStrategy_CreatesAndParses(t *testing.T) {
	m, cfg, _ := newTestManager(t)

	if err := m.EnsureCustomStrategy(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.GetZapretPath(), customStrategyFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if customStrategyVersionOf(string(data), customStrategyMarker) != customStrategyVersion {
		t.Fatalf("marker version = %d, want %d", customStrategyVersionOf(string(data), customStrategyMarker), customStrategyVersion)
	}
	// На zapret1 маркер zapret2-шаблона появляться не должен.
	if strings.Contains(string(data), customStrategyMarkerNext) {
		t.Fatal("legacy engine got zapret2 template")
	}

	// Стратегия обязана попадать в список и парситься стандартным путём —
	// иначе она невидима для UI/автоподбора.
	list := m.ListStrategies()
	found := false
	for _, s := range list {
		if s.Filename == customStrategyFile {
			found = true
		}
	}
	if !found {
		t.Fatalf("%s not listed in %d strategies", customStrategyFile, len(list))
	}

	args, err := parseStrategyArgs(path, cfg.BinDir(), cfg.ListsDir(), "12", "12", "loaded")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"hostfakesplit", "--filter-l7=discord,stun", "--dpi-desync-cutoff=n3", "sni=ya.ru", "--dpi-desync-fake-tls-mod=rnd,dupsid"} {
		if !strings.Contains(args, want) {
			t.Errorf("args missing %q", want)
		}
	}
	if strings.Count(args, "--new") != 8 {
		t.Errorf("--new count = %d, want 8 (9 профилей)", strings.Count(args, "--new"))
	}
}

func TestEnsureCustomStrategy_KeepsCurrentAndUpgradesStale(t *testing.T) {
	m, cfg, _ := newTestManager(t)

	if err := m.EnsureCustomStrategy(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.GetZapretPath(), customStrategyFile)

	// Файл текущей версии не перезаписывается (mtime не меняется).
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.EnsureCustomStrategy(); err != nil {
		t.Fatal(err)
	}
	st2, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !st.ModTime().Equal(st2.ModTime()) {
		t.Fatal("current version rewritten")
	}

	// Устаревшая версия обновляется.
	stale := strings.Replace(customStrategyContent, customStrategyMarker+"2", customStrategyMarker+"0", 1)
	if stale == customStrategyContent {
		t.Fatal("stale marker replace did not fire")
	}
	if err := os.WriteFile(path, []byte(stale), 0644); err != nil {
		t.Fatal(err)
	}
	if err := m.EnsureCustomStrategy(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if customStrategyVersionOf(string(data), customStrategyMarker) != customStrategyVersion {
		t.Fatal("stale version not upgraded")
	}

	// Файл без маркера (чужая правка) — тоже обновляется до эталона.
	if err := os.WriteFile(path, []byte("@echo off\nwinws.exe --filter-tcp=443\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := m.EnsureCustomStrategy(); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if customStrategyVersionOf(string(data), customStrategyMarker) != customStrategyVersion {
		t.Fatal("markerless file not restored")
	}
}

func TestEnsureCustomStrategy_NextEngineTemplate(t *testing.T) {
	m, cfg, _ := newTestManagerNext(t)

	if err := m.EnsureCustomStrategy(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.GetZapretPath(), customStrategyFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if customStrategyVersionOf(content, customStrategyMarkerNext) != customStrategyVersionNext {
		t.Fatalf("next marker version = %d, want %d", customStrategyVersionOf(content, customStrategyMarkerNext), customStrategyVersionNext)
	}
	// Пустая строка после строки winws2.exe обрывает сбор аргументов парсером.
	if i := strings.Index(content, nextEngineExe); i >= 0 {
		if strings.Contains(content[i:], "\n\n") {
			t.Fatal("blank line inside args region breaks parseStrategyArgs")
		}
	}

	// Запрещённый zapret1-синтаксис недопустим (в zapret2 удалён).
	for _, banned := range []string{"--wf-tcp=", "--wf-udp=", "--dpi-desync", "--ip-id="} {
		if strings.Contains(content, banned) {
			t.Errorf("zapret2 template contains banned flag %q", banned)
		}
	}

	// Обязательный zapret2-синтаксис и плейсхолдеры.
	for _, want := range []string{
		"--wf-tcp-out=", "--wf-udp-out=", "--lua-desync=", "--blob=", "--new",
		"--lua-init=@\"" + "%LUA%zapret-lib.lua\"", "--lua-init=@\"" + "%LUA%zapret-antidpi.lua\"",
		"%GameFilterTCP%", "%GameFilterUDP%", "%BIN%", "%LISTS%",
		// v3: выделенный googlevideo-профиль (приём ALT9 2.0.0).
		"--blob=zero4:0x00000000",
		"--hostlist-domains=googlevideo.com",
		"--lua-desync=fake:blob=zero4:tcp_ts=-600000:ip_id=zero:repeats=11",
		"--lua-desync=multidisorder:pos=1,sld+2,midsld+2,endhost-3:ip_id=zero",
		// v4: youtube-web профиль ALT9 (hostfakesplit без fake, живой замер
		// 04.12.2026 — TLS www.youtube.com под v3 замирал).
		"--lua-desync=hostfakesplit:host=www.google.com:tcp_ts=-600000:ip_id=zero:repeats=4",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("zapret2 template missing %q", want)
		}
	}
	if n := strings.Count(content, "--new"); n != 9 {
		t.Errorf("--new count = %d, want 9 (10 профилей)", n)
	}

	// Стратегия видима UI и парсится стандартным путём.
	list := m.ListStrategies()
	found := false
	for _, s := range list {
		if s.Filename == customStrategyFile {
			found = true
		}
	}
	if !found {
		t.Fatalf("%s not listed in %d strategies", customStrategyFile, len(list))
	}
	args, err := parseStrategyArgs(path, cfg.BinDir(), cfg.ListsDir(), "1024-65535", "50000-50100", "loaded")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"--wf-tcp-out=80,443,2053,2083,2087,2096,8443,1024-65535",
		"--wf-udp-out=443,19294-19344,50000-50100,50000-50100",
		"--filter-tcp 1024-65535",
		"--lua-desync=fake:blob=quic_fake:repeats=6",
		"--lua-desync=hostfakesplit:host=ya.ru:disorder_after=-1:tcp_ts=-600000",
		"--lua-desync=multisplit:pos=1,midsld:tcp_seq=-10000:repeats=6:payload=all",
		"--out-range=-n3",
		"--payload=quic_initial",
		"--payload=discord_ip_discovery,stun",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("parsed args missing %q:\n%s", want, args)
		}
	}
	for _, banned := range []string{"--wf-tcp=", "--wf-udp=", "--dpi-desync", "%LUA%", "%BIN%", "%LISTS%", "%GameFilter"} {
		if strings.Contains(args, banned) {
			t.Errorf("parsed args contain %q:\n%s", banned, args)
		}
	}

	// Смена ядра обратно на zapret1 переписывает файл на zapret1-шаблон.
	if err := os.Remove(filepath.Join(cfg.BinDir(), nextEngineExe)); err != nil {
		t.Fatal(err)
	}
	if err := m.EnsureCustomStrategy(); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if customStrategyVersionOf(string(data), customStrategyMarker) != customStrategyVersion {
		t.Fatal("downgrade to legacy engine did not rewrite template")
	}
	if strings.Contains(string(data), "--lua-desync") {
		t.Fatal("legacy template must not contain --lua-desync")
	}
}

func TestEnsureCustomStrategy_NextEngineKeepsCurrent(t *testing.T) {
	m, cfg, _ := newTestManagerNext(t)

	if err := m.EnsureCustomStrategy(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.GetZapretPath(), customStrategyFile)

	// zapret1-файл на zapret2-движке (апгрейд бандла) — принудительная замена.
	if err := os.WriteFile(path, []byte(customStrategyContent), 0644); err != nil {
		t.Fatal(err)
	}
	if err := m.EnsureCustomStrategy(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if customStrategyVersionOf(string(data), customStrategyMarkerNext) != customStrategyVersionNext {
		t.Fatal("zapret1 file was not replaced on next engine")
	}

	// Файл текущей zapret2-версии не перезаписывается (mtime не меняется).
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.EnsureCustomStrategy(); err != nil {
		t.Fatal(err)
	}
	st2, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !st.ModTime().Equal(st2.ModTime()) {
		t.Fatal("current next-engine version rewritten")
	}
}

// Селект собственной стратегии обязан регенерировать файл в папке запрета:
// удалённый (снесён апдейтом дистрибутива) — создаётся, устаревший по маркеру
// — обновляется до актуальной версии. Кейс владельца «стратегия не
// генерируется при включении».
func TestSetStrategy_RegeneratesSmartOnSelect(t *testing.T) {
	m, cfg, zapretDir := newTestManagerNext(t)
	// минимальное ядро дистрибутива: verifyEssential в StartWithStrategy
	for _, rel := range engineEssentialFiles(cfg) {
		full := filepath.Join(zapretDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(zapretDir, customStrategyFile)

	// 1. Файл удалён — селект создаёт его заново.
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := m.SetStrategy(customStrategyFile); err != nil && !strings.Contains(err.Error(), "стратегия") {
		// дальше селекта может упасть старт фиктивного движка — это не ломает кейс
		_ = err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("smart file not regenerated on select: %v", err)
	}
	if customStrategyVersionOf(string(data), customStrategyMarkerNext) != customStrategyVersionNext {
		t.Fatalf("regenerated file has wrong version %d, want %d", customStrategyVersionOf(string(data), customStrategyMarkerNext), customStrategyVersionNext)
	}

	// 2. Устаревший маркер — селект обновляет.
	stale := strings.Replace(string(data), customStrategyMarkerNext+strconv.Itoa(customStrategyVersionNext), customStrategyMarkerNext+"0", 1)
	if stale == string(data) {
		t.Fatal("stale marker replace did not fire")
	}
	if err := os.WriteFile(path, []byte(stale), 0644); err != nil {
		t.Fatal(err)
	}
	if err := m.SetStrategy(customStrategyFile); err != nil {
		_ = err // старт фиктивного движка не входит в кейс
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if customStrategyVersionOf(string(data), customStrategyMarkerNext) != customStrategyVersionNext {
		t.Fatal("stale smart file not upgraded on select")
	}
}

func TestParseStrategyArgs_NextTemplate(t *testing.T) {
	_, cfg, _ := newTestManager(t)
	strategyPath := cfg.StrategyPath("general")
	content := "@echo off\n" +
		"set \"LUA=%~dp0lua\\\"\n" +
		"winws2.exe --wf-tcp-out=80,443,%GameFilterTCP% --wf-udp-out=443 ^\n" +
		"--lua-init=@\"%LUA%zapret-lib.lua\" ^\n" +
		"--lua-init=@\"%LUA%zapret-antidpi.lua\" ^\n" +
		"--blob=quic_fake:\"%BIN%quic.bin\" ^\n" +
		"--filter-udp=443 --hostlist=\"%LISTS%list-general.txt\" --payload=quic_initial --lua-desync=fake:blob=quic_fake:repeats=6 --new ^\n" +
		"--filter-tcp=80,443 --hostlist-exclude=\"%LISTS%list-exclude.txt\" --payload=tls_client_hello --lua-desync=hostfakesplit:host=ya.ru:disorder_after=-1:tcp_ts=-600000:ip_id=zero --new ^\n" +
		"--filter-tcp=%GameFilterTCP% --ipset=\"%LISTS%ipset-all.txt\" --out-range=-n3 --payload=all --lua-desync=multisplit:pos=1,midsld:tcp_seq=-10000:repeats=6\n"
	writeStrategyFile(t, strategyPath, content)

	got, err := parseStrategyArgs(strategyPath, cfg.BinDir(), cfg.ListsDir(), "1024-65535", "12", "loaded")
	if err != nil {
		t.Fatal(err)
	}

	luaBS := strings.ReplaceAll(filepath.ToSlash(filepath.Join(filepath.Dir(cfg.ListsDir()), "lua"))+"/", "/", `\`)
	binBS := strings.ReplaceAll(filepath.ToSlash(cfg.BinDir())+"/", "/", `\`)
	listsBS := strings.ReplaceAll(filepath.ToSlash(cfg.ListsDir())+"/", "/", `\`)
	for _, want := range []string{
		`--lua-init=@"` + luaBS + `zapret-lib.lua"`,
		`--lua-init=@"` + luaBS + `zapret-antidpi.lua"`,
		`--blob=quic_fake:"` + binBS + `quic.bin"`,
		`--hostlist="` + listsBS + `list-general.txt"`,
		`--ipset "` + listsBS + `ipset-all.txt"`,
		"--wf-tcp-out=80,443,1024-65535",
		"--wf-udp-out=443",
		"--lua-desync=fake:blob=quic_fake:repeats=6",
		"--lua-desync=hostfakesplit:host=ya.ru:disorder_after=-1:tcp_ts=-600000:ip_id=zero",
		"--lua-desync=multisplit:pos=1,midsld:tcp_seq=-10000:repeats=6",
		"--out-range=-n3",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("parsed args missing %q:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "--new"); n != 2 {
		t.Errorf("--new count = %d, want 2:\n%s", n, got)
	}
	if strings.ContainsAny(got, "^%") {
		t.Errorf("unexpanded macros or caret remains:\n%s", got)
	}
	// Все токены, кроме значений spaceValueFlags, не должны расщепляться:
	// значения с двоеточиями/запятыми/минусами остаются единым аргументом.
	for _, tok := range []string{"--lua-desync=multisplit:pos=1,midsld:tcp_seq=-10000:repeats=6", "--out-range=-n3", "--payload=quic_initial"} {
		n := strings.Count(got, tok)
		if n != 1 {
			t.Errorf("token %q count = %d, want 1:\n%s", tok, n, got)
		}
	}
}
