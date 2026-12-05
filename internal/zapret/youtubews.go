package zapret

import (
	"os"
	"path/filepath"
	"strings"
)

// YouTube WS — режим из настроек дистрибутива Flowseal 2.0.0 (utils\youtube_ws.enabled,
// строка mode=<имя>). Стратегии 2.0.0 подставляют %YoutubeWSOptions% и
// %YoutubeWSProfile% в аргументы winws2; их содержимое считает подпрограмма
// :youtube_ws_status его service.bat. Мы резолвим те же значения, но с
// абсолютными путями lua (служба у нас стартует без cd в bin).
//
// Режимы: disabled | ws-fake | ws-disorder (дефолт) | ws-disorder2.
// Файла нет → ws-disorder (так же в service.bat); mode не распознан → disabled
// (fallback на первый «disabled» в переборе :youtube_ws_mode).

// youtubeWSStrings возвращает подстановки для %YoutubeWSOptions% и
// %YoutubeWSProfile%. lua-файлов в дистрибутиве нет (zapret1/ранний zapret2) —
// оба значения пустые: нераскрытых %VAR% и мёртвых --lua-init не остаётся.
func youtubeWSStrings(zapretDir string) (options, profile string) {
	mode := youtubeWSModeFromFile(filepath.Join(zapretDir, "utils", "youtube_ws.enabled"))
	if mode == "disabled" {
		return "", ""
	}
	luaDir := filepath.Join(zapretDir, "lua")
	comp := filepath.Join(luaDir, "wssize-compensate.lua")
	retry := filepath.Join(luaDir, "wssize-retry.lua")
	if _, err := os.Stat(comp); err != nil {
		return "", ""
	}

	options = `--wf-tcp-empty=1 --ipcache-hostname=1 --lua-init=@"` + comp + `" --lua-init=@"` + retry + `"`
	if mode == "ws-fake" {
		options += " --blob=gz:0x00000000"
	}
	profile = `--name=GooglevideoWS --filter-tcp=443 --hostlist-domains=googlevideo.com --payload=all --in-range=-s1` +
		` --lua-desync=wssize_first_retry --lua-desync=wssize_compensate --in-range=x --lua-desync=wssize:wsize=1:scale=1` +
		` --payload=tls_client_hello ` + youtubeWSActions(mode) + ` --new`
	return options, profile
}

// youtubeWSModeFromFile читает mode= из utils\youtube_ws.enabled.
func youtubeWSModeFromFile(path string) string {
	const (
		defaultMode  = "ws-disorder"
		disabledMode = "disabled"
		wsFake       = "ws-fake"
		wsDisorder2  = "ws-disorder2"
	)
	data, err := os.ReadFile(path)
	if err != nil {
		return defaultMode
	}
	mode := ""
	for _, line := range strings.Split(string(data), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(k), "mode") {
			mode = strings.ToLower(strings.TrimSpace(v))
		}
	}
	switch mode {
	case disabledMode, wsFake, defaultMode, wsDisorder2:
		return mode
	}
	return disabledMode
}

// youtubeWSActions — действия ClientHello профиля GooglevideoWS (значение
// %YoutubeWSActions% в service.bat).
func youtubeWSActions(mode string) string {
	switch mode {
	case "ws-fake":
		return `--lua-desync=fake:blob=gz:tcp_seq=-10000:tcp_ack=-66000:ip_id=zero:repeats=5 --lua-desync=multidisorder:pos=1,midsld:ip_id=zero`
	case "ws-disorder2":
		return `--lua-desync=multidisorder:pos=1,sld+2,midsld+2,endhost-3:ip_id=zero`
	default:
		return `--lua-desync=multidisorder:pos=1,midsld-1:ip_id=zero`
	}
}
