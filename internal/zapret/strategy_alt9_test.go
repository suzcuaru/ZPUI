package zapret

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// alt9Path — реальная стратегия general (ALT9).bat из дистрибутива
// Flowseal zapret-discord-youtube 2.0.0 (копия в testdata).
func alt9Path(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("testdata", "general (ALT9).bat"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("testdata missing: %v", err)
	}
	return p
}

// seedLua создаёт lua-каталог дистрибутива с wssize-скриптами (нужны для
// %YoutubeWSOptions%/%YoutubeWSProfile%).
func seedLua(t *testing.T, zapretDir string) {
	t.Helper()
	luaDir := filepath.Join(zapretDir, "lua")
	if err := os.MkdirAll(luaDir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"blobs.lua", "zapret-lib.lua", "zapret-antidpi.lua", "wssize-compensate.lua", "wssize-retry.lua"} {
		if err := os.WriteFile(filepath.Join(luaDir, name), []byte("-- lua"), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func writeYoutubeWSMode(t *testing.T, zapretDir, mode string) {
	t.Helper()
	utilsDir := filepath.Join(zapretDir, "utils")
	if err := os.MkdirAll(utilsDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(utilsDir, "youtube_ws.enabled"), []byte("mode="+mode+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
}

// Полный прогон ALT9 2.0.0 через наш конвейер bat→аргументы: все макросы
// шапки (load_game_filter/load_youtube_ws/load_user_lists) должны
// раскрыться, пустые строки между секциями не рвать набор, хвост доплыть.
func TestParseStrategyArgs_ALT9_RealDistro(t *testing.T) {
	m, cfg, _ := newTestManagerNext(t)
	seedLua(t, cfg.GetZapretPath())
	writeYoutubeWSMode(t, cfg.GetZapretPath(), "ws-disorder2")
	// Пользовательские списки (аналог :load_user_lists).
	if err := m.EnsureUserLists(); err != nil {
		t.Fatal(err)
	}

	got, err := parseStrategyArgs(alt9Path(t), cfg.BinDir(), cfg.ListsDir(), "1024-65535", "50000-50100", "loaded")
	if err != nil {
		t.Fatal(err)
	}

	if strings.ContainsAny(got, "^%") {
		t.Errorf("unexpanded macros or caret remains:\n%s", got)
	}
	// 11 сепараторов самого ALT9 + 1 из хвоста %YoutubeWSProfile% (--new).
	if n := strings.Count(got, "--new"); n != 12 {
		t.Errorf("--new count = %d, want 12 (11 ALT9 + 1 WS-профиля):\n%s", n, got)
	}

	luaBS := strings.ReplaceAll(filepath.ToSlash(filepath.Join(filepath.Dir(cfg.ListsDir()), "lua"))+"/", "/", `\`)
	binBS := strings.ReplaceAll(filepath.ToSlash(cfg.BinDir())+"/", "/", `\`)
	listsBS := strings.ReplaceAll(filepath.ToSlash(cfg.ListsDir())+"/", "/", `\`)
	for _, want := range []string{
		// шапка: --wf-out + GameFilter
		"--wf-tcp-out=80,443,2053,2083,2087,2096,8443,1024-65535",
		"--wf-udp-out=443,19294-19344,50000-50100,50000-50100",
		// lua-init из %LUA%
		`--lua-init=@"` + luaBS + `blobs.lua"`,
		`--lua-init=@"` + luaBS + `zapret-lib.lua"`,
		`--lua-init=@"` + luaBS + `zapret-antidpi.lua"`,
		// новые токены 2.0.0
		"--template=i",
		"--template=h",
		"--import=i",
		"--import=h",
		"--payload=quic_initial",
		"--blob=zero4:0x00000000",
		"--payload=tls_client_hello,http_req",
		// пользовательские списки из load_user_lists (--ipset-exclude —
		// spaceValueFlag, нормализуется в "--flag value")
		`--ipset-exclude "` + listsBS + `ipset-exclude.txt"`,
		`--ipset-exclude "` + listsBS + `ipset-exclude-user.txt"`,
		`--hostlist-exclude="` + listsBS + `list-exclude.txt"`,
		`--hostlist-exclude="` + listsBS + `list-exclude-user.txt"`,
		`--hostlist="` + listsBS + `list-general.txt"`,
		`--hostlist="` + listsBS + `list-general-user.txt"`,
		// GameFilter-профили
		"--filter-tcp 1024-65535",
		"--filter-udp 50000-50100",
		"--out-range=-n3",
		"--out-range=-n2",
		"--lua-desync=hostfakesplit:host=ozon.ru:tcp_ts=-600000:tcp_md5:repeats=4",
		"--lua-desync=fake:blob=ACTIVE_DISCORD:repeats=6",
		// хвост файла доплыл через пустые строки
		"--lua-desync=fake:blob=ACTIVE_GAME:repeats=12:payload=all",
		// %BIN% в стратегии ALT9 не участвует, но токен с bin-путём быть не должен
	} {
		if !strings.Contains(got, want) {
			t.Errorf("parsed args missing %q:\n%s", want, got)
		}
	}

	// --name="Domain Quic" — единый токен (кавычки снимаются при старте
	// дочернего процесса, в выводе parseStrategyArgs они остаются).
	if n := strings.Count(got, `--name="Domain Quic"`); n != 1 {
		t.Errorf(`--name="Domain Quic" count = %d, want 1`, n)
	}
	if strings.Contains(got, binBS) {
		t.Errorf("ALT9 must not reference BIN macro in args:\n%s", got)
	}
}

// %YoutubeWSOptions%/%YoutubeWSProfile% по режимам (семантика
// :youtube_ws_status из service.bat 2.0.0).
func TestYoutubeWSStrings_Modes(t *testing.T) {
	_, cfg, _ := newTestManager(t)
	seedLua(t, cfg.GetZapretPath())
	zapretDir := cfg.GetZapretPath()

	cases := []struct {
		mode    string
		want    []string
		notWant []string
	}{
		{"ws-disorder", []string{"--wf-tcp-empty=1", "--ipcache-hostname=1", `--lua-init=@"`, "wssize-compensate.lua", "--name=GooglevideoWS", "--lua-desync=multidisorder:pos=1,midsld-1:ip_id=zero", "--lua-desync=wssize:wsize=1:scale=1", "--new"}, nil},
		{"ws-disorder2", []string{"--lua-desync=multidisorder:pos=1,sld+2,midsld+2,endhost-3:ip_id=zero"}, []string{"pos=1,midsld-1"}},
		{"ws-fake", []string{"--blob=gz:0x00000000", "--lua-desync=fake:blob=gz:tcp_seq=-10000:tcp_ack=-66000:ip_id=zero:repeats=5"}, nil},
		{"disabled", []string{}, []string{"--wf-tcp-empty=1", "GooglevideoWS", "wssize"}},
		{"bogus-mode", []string{}, []string{"--wf-tcp-empty=1", "GooglevideoWS"}},
	}
	for _, c := range cases {
		t.Run(c.mode, func(t *testing.T) {
			writeYoutubeWSMode(t, zapretDir, c.mode)
			opts, prof := youtubeWSStrings(zapretDir)
			joined := opts + " " + prof
			for _, w := range c.want {
				if c.mode == "disabled" || c.mode == "bogus-mode" {
					if strings.Contains(opts, w) || strings.Contains(prof, w) {
						t.Errorf("mode %s: unexpected %q (opts=%q prof=%q)", c.mode, w, opts, prof)
					}
					continue
				}
				if !strings.Contains(joined, w) {
					t.Errorf("mode %s: missing %q (opts=%q prof=%q)", c.mode, w, opts, prof)
				}
			}
			for _, nw := range c.notWant {
				if strings.Contains(joined, nw) {
					t.Errorf("mode %s: unexpected %q (opts=%q prof=%q)", c.mode, nw, opts, prof)
				}
			}
		})
	}

	// Файла нет — дефолт ws-disorder (как в service.bat).
	os.Remove(filepath.Join(zapretDir, "utils", "youtube_ws.enabled"))
	opts, prof := youtubeWSStrings(zapretDir)
	if !strings.Contains(prof, "--name=GooglevideoWS") || !strings.Contains(opts, "--wf-tcp-empty=1") {
		t.Errorf("missing file must default to ws-disorder, got opts=%q prof=%q", opts, prof)
	}

	// lua-каталога нет (zapret1/ранний zapret2) — нейтральное пустое значение.
	_ = os.RemoveAll(filepath.Join(zapretDir, "lua"))
	opts, prof = youtubeWSStrings(zapretDir)
	if opts != "" || prof != "" {
		t.Errorf("no lua dir must degrade to empty strings, got opts=%q prof=%q", opts, prof)
	}
}

// Списки ALT9 находятся verify-обходом (VerifyStrategyLists) в новом
// caret-формате, включая пользовательские *-user.txt.
func TestStrategyListPaths_ALT9(t *testing.T) {
	data, err := os.ReadFile(alt9Path(t))
	if err != nil {
		t.Fatal(err)
	}
	paths := strategyListPaths(string(data))
	joined := strings.Join(paths, "|")
	for _, want := range []string{
		`lists\ipset-exclude.txt`, `lists\ipset-exclude-user.txt`,
		`lists\list-exclude.txt`, `lists\list-exclude-user.txt`,
		`lists\list-general.txt`, `lists\list-general-user.txt`,
		`lists\ipset-all.txt`, `lists\list-google.txt`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("strategyListPaths missing %q, got %v", want, paths)
		}
	}
}
