package zapret

import (
	"time"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/sys/windows/registry"

	"zpui/internal/config"
	"zpui/internal/database"
)

// Конструктор SMART-стратегии: конфиг (config.SmartConfig, белый список
// полей) → канонический текст → sha1 → .bat с маркером
// «REM ZPUI-SMART-HASH=<sha1>». Applied-проверка сверяет три слоя: файл в
// папке запрета ↔ ожидаемый конфиг ↔ ImagePath службы.

const smartHashMarker = "REM ZPUI-SMART-HASH="

// CustomStrategyFileName — имя файла собственной стратегии в папке запрета
// (для app-слоя: smart_apply выбирает её через штатный SetStrategy).
const CustomStrategyFileName = customStrategyFile

var smartHashLineRe = regexp.MustCompile(`^` + smartHashMarker + `([0-9a-f]{40})`)

// smartCanonical — канонический текст конфига: компактный JSON структуры
// (порядок полей фиксирован декларацией — текст детерминирован).
// FreezeProbe обнуляется: тестовая опция не участвует в код-сериализации
// стратегии, её смена не должна помечать файл устаревшим.
func smartCanonical(cfg config.SmartConfig) string {
	cfg.FreezeProbe = nil
	b, _ := json.Marshal(&cfg)
	return string(b)
}

// smartHash — sha1 канонического текста конфига (40 hex).
func smartHash(cfg config.SmartConfig) string {
	sum := sha1.Sum([]byte(smartCanonical(cfg)))
	return hex.EncodeToString(sum[:])
}

// smartHashFromFile — хеш из файла: строка «REM ZPUI-SMART-HASH=<40hex>».
// Маркера нет (старый файл / правка пользователя) — пусто.
func smartHashFromFile(content string) string {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if m := smartHashLineRe.FindStringSubmatch(line); m != nil {
			return m[1]
		}
	}
	return ""
}

// smartDisorderArgs — позиции multidisorder целиком («1,sld+2,midsld+2»):
// вся строка идёт после «pos=» в аргументе winws, элементы не префиксуются.
func smartDisorderArgs(cfg config.SmartConfig) string {
	return strings.TrimSpace(cfg.DisorderPositions)
}

// buildSmartTemplateNext — тело .bat из конфига (zapret2/winws2). Порядок и
// состав секций — рабочие из живых замеров 04.12.2026 (история v2..v4 в
// strategy_custom.go).
func buildSmartTemplateNext(cfg config.SmartConfig) string {
	var b strings.Builder
	b.WriteString(`@echo off
chcp 65001 > nul
:: 65001 - UTF-8
:: zpui-smart2:v5 - ядро zapret2 (winws2): генерация из конфига конструктора

cd /d "%~dp0"
call service.bat status_zapret
call service.bat check_updates
call service.bat load_game_filter
call service.bat load_user_lists
echo:

set "BIN=%~dp0bin\"
set "LISTS=%~dp0lists\"
set "LUA=%~dp0lua\"
cd /d %BIN%

start "zapret: %~n0" /min "%BIN%winws2.exe" --wf-tcp-out=80,443,2053,2083,2087,2096,8443,%GameFilterTCP% --wf-udp-out=443,19294-19344,50000-50100,%GameFilterUDP% ^
`)
	if cfg.GooglevideoRecipe == "v3" {
		b.WriteString("--blob=zero4:0x00000000 ^\n")
	}
	b.WriteString(`--lua-init=@"%LUA%zapret-lib.lua" ^
--lua-init=@"%LUA%zapret-antidpi.lua" ^
`)
	if cfg.BlobQuicFake {
		b.WriteString(`--blob=quic_fake:@"%BIN%quic_initial_www_google_com.bin" ^` + "\n")
	}
	if cfg.BlobHttpFake {
		b.WriteString(`--blob=http_fake:@"%BIN%tls_clienthello_www_sferum_ru.bin" ^` + "\n")
	}
	if cfg.BlobDiscordFake {
		b.WriteString(`--blob=discord_fake:@"%BIN%ACTIVE_DISCORD_UDP.bin" ^` + "\n")
	}
	if cfg.BlobGameFake {
		b.WriteString(`--blob=game_fake:@"%BIN%ACTIVE_GAME_UDP.bin" ^` + "\n")
	}

	// UDP 443: QUIC общий (нужен blob quic_fake)
	if cfg.BlobQuicFake {
		b.WriteString(`--filter-udp=443 --hostlist="%LISTS%list-general.txt" --hostlist="%LISTS%list-general-user.txt" --hostlist-exclude="%LISTS%list-exclude.txt" --hostlist-exclude="%LISTS%list-exclude-user.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --payload=quic_initial --lua-desync=fake:blob=quic_fake:repeats=6 --new ^` + "\n")
	}
	// Discord Voice
	if cfg.BlobDiscordFake {
		b.WriteString(`--filter-udp=19294-19344,50000-50100 --filter-l7=discord,stun --payload=discord_ip_discovery,stun --lua-desync=fake:blob=discord_fake:repeats=6 --new ^` + "\n")
	}
	// Discord Media
	b.WriteString(`--filter-tcp=2053,2083,2087,2096,8443 --hostlist-domains=discord.media --payload=tls_client_hello --lua-desync=fake:blob=fake_default_tls:tls_mod=rnd,dupsid,sni=www.google.com:tcp_ts=-600000:repeats=2 --lua-desync=hostfakesplit:host=www.google.com:disorder_after=-1:tcp_ts=-600000 --new ^` + "\n")
	// Googlevideo (v3: zero4 + multidisorder)
	if cfg.GooglevideoRecipe == "v3" {
		b.WriteString(fmt.Sprintf(`--filter-tcp=443 --hostlist-domains=googlevideo.com --payload=tls_client_hello --lua-desync=fake:blob=zero4:tcp_ts=-600000:ip_id=zero:repeats=%d --lua-desync=multidisorder:pos=%s:ip_id=zero --new ^`+"\n",
			cfg.GooglevideoRepeats, smartDisorderArgs(cfg)))
	}
	// Youtube web
	switch cfg.YoutubeWebRecipe {
	case "v4":
		b.WriteString(fmt.Sprintf(`--filter-tcp=443 --hostlist="%%LISTS%%list-google.txt" --payload=tls_client_hello --lua-desync=hostfakesplit:host=www.google.com:tcp_ts=-600000:ip_id=zero:repeats=%d --new ^`+"\n", cfg.YoutubeRepeats))
	case "v3":
		b.WriteString(`--filter-tcp=443 --hostlist="%LISTS%list-google.txt" --payload=tls_client_hello --lua-desync=fake:blob=fake_default_tls:tls_mod=rnd,dupsid,sni=www.google.com:tcp_ts=-600000:ip_id=zero:repeats=2 --lua-desync=hostfakesplit:host=www.google.com:disorder_after=-1:tcp_ts=-600000:ip_id=zero --new ^` + "\n")
	}
	// Domain TLS
	tlsDesync := `--lua-desync=fake:blob=fake_default_tls:tls_mod=rnd,dupsid,sni=ya.ru:tcp_ts=-600000:repeats=2 --lua-desync=hostfakesplit:host=ya.ru:disorder_after=-1:tcp_ts=-600000`
	httpTail := ""
	if cfg.BlobHttpFake {
		httpTail = ` --payload=http_req --lua-desync=fake:blob=http_fake:tcp_ts=-600000:repeats=2`
	}
	b.WriteString(`--filter-tcp=80,443 --hostlist="%LISTS%list-general.txt" --hostlist="%LISTS%list-general-user.txt" --hostlist-exclude="%LISTS%list-exclude.txt" --hostlist-exclude="%LISTS%list-exclude-user.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --payload=tls_client_hello ` + tlsDesync + httpTail + ` --new ^` + "\n")
	// IP Quic
	if cfg.BlobQuicFake {
		b.WriteString(`--filter-udp=443 --ipset="%LISTS%ipset-all.txt" --hostlist-exclude="%LISTS%list-exclude.txt" --hostlist-exclude="%LISTS%list-exclude-user.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --payload=quic_initial --lua-desync=fake:blob=quic_fake:repeats=6 --new ^` + "\n")
	}
	// IP TLS
	b.WriteString(`--filter-tcp=80,443,8443 --ipset="%LISTS%ipset-all.txt" --hostlist-exclude="%LISTS%list-exclude.txt" --hostlist-exclude="%LISTS%list-exclude-user.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --payload=tls_client_hello ` + tlsDesync + httpTail + ` --new ^` + "\n")
	// GameFilter TCP / UDP
	b.WriteString(`--filter-tcp=%GameFilterTCP% --ipset="%LISTS%ipset-all.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --out-range=-n3 --payload=all --lua-desync=multisplit:pos=1,midsld:tcp_seq=-10000:repeats=6:payload=all --new ^` + "\n")
	if cfg.BlobGameFake {
		b.WriteString(`--filter-udp=%GameFilterUDP% --ipset="%LISTS%ipset-all.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --payload=all --lua-desync=fake:blob=game_fake:repeats=5` + "\n")
	} else {
		b.WriteString(`--filter-udp=%GameFilterUDP% --ipset="%LISTS%ipset-all.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --payload=all` + "\n")
	}
	return b.String()
}

// buildSmartFile — полный .bat: тело + hash-маркер после строки версии.
func buildSmartFile(cfg config.SmartConfig) string {
	body := buildSmartTemplateNext(cfg)
	hash := smartHash(cfg)
	lines := strings.Split(body, "\n")
	out := make([]string, 0, len(lines)+2)
	for _, line := range lines {
		out = append(out, line)
		if strings.HasPrefix(line, ":: zpui-smart2:") {
			out = append(out, smartHashMarker+hash)
		}
	}
	return strings.Join(out, "\n")
}

// ensureSmartFileUpToDate — перегенерация файла SMART из конфига: устарел по
// маркеру версии ИЛИ хеш файла не равен ожидаемому от конфига (конструктор
// менялся) ИЛИ hash-маркера нет (старый формат/чужая правка).
func ensureSmartFileUpToDate(path string, cfg config.SmartConfig) error {
	want := smartHash(cfg)
	if data, err := os.ReadFile(path); err == nil {
		content := string(data)
		ver := customStrategyVersionOf(content, customStrategyMarkerNext)
		if ver >= customStrategyVersionNext && smartHashFromFile(content) == want {
			return nil
		}
	}
	return os.WriteFile(path, []byte(buildSmartFile(cfg)), 0644)
}

// Причины несовпадения applied-проверки (SmartApplied.Reason).
const (
	SmartReasonOK           = ""
	SmartReasonNoFile       = "no_file"
	SmartReasonStaleVersion = "file_stale_version"
	SmartReasonStale        = "file_stale"
	SmartReasonNoEngine     = "engine_missing"
	SmartReasonOtherStrat   = "service_other_strategy"
	SmartReasonArgsMismatch = "service_args_mismatch"
	SmartReasonNoService    = "service_missing"
	SmartReasonApplying     = "applying" // переустановка службы идёт прямо сейчас
)

// SmartApplied — результат проверки «конфиг == файл == служба».
type SmartApplied struct {
	Applied     bool   `json:"applied"`
	Hash        string `json:"hash"`                   // ожидаемый от текущего конфига
	FileHash    string `json:"file_hash,omitempty"`    // из файла в папке запрета
	FileVersion int    `json:"file_version,omitempty"` // маркер zpui-smart2:vN
	Reason      string `json:"reason,omitempty"`       // SmartReason*
	Detail      string `json:"detail,omitempty"`       // человекочитаемое уточнение
}

// serviceImagePath — ImagePath службы из реестра.
func serviceImagePath(svc string) (string, error) {
	if testNoSystem() {
		return "", fmt.Errorf("тестовый режим — реестр недоступен")
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `System\CurrentControlSet\Services\`+svc, registry.QUERY_VALUE)
	if err != nil {
		return "", fmt.Errorf("registry: %w", err)
	}
	defer k.Close()
	v, _, err := k.GetStringValue("ImagePath")
	if err != nil {
		return "", fmt.Errorf("ImagePath: %w", err)
	}
	return v, nil
}

// Точки подмены в тестах: ZPUI_TEST_NO_SYSTEM запрещает SCM/реестр —
// applied-тесты подставляют факт «служба есть» и ImagePath.
var (
	serviceExistsFn    = serviceExists
	serviceImagePathFn = serviceImagePath
)

// fileArgsLine — аргументы движка из файла стратегии одной строкой
// (нормализованные токены, как их получит служба/дочерний процесс).
// Порты игрового фильтра — РЕАЛЬНЫЕ активные (настройки + пер-стратегийный
// override), той же логикой, которой serviceCreate ставит службу: сверка
// с зашитыми 12/12 давала ложный service_mismatch на дефолтных портах.
func (m *Manager) fileArgsLine(strategyFile, strategyPath string) string {
	gfTCP, gfUDP := m.gameFilterPorts(strategyFile)
	args, err := parseStrategyArgs(strategyPath, m.cfg.BinDir(), m.cfg.ListsDir(), gfTCP, gfUDP, "loaded")
	if err != nil {
		return ""
	}
	tokens := splitArgs(args)
	for i := range tokens {
		tokens[i] = strings.ReplaceAll(tokens[i], `"`, "")
	}
	return strings.Join(tokens, " ")
}

// normalizeArgsLine — ImagePath → аргументы одной нормализованной строкой:
// обрезаем путь до exe (в кавычках или нет), кавычки снимаем целиком —
// CommandLineToArgvW даёт winws те же значения.
func normalizeArgsLine(imagePath string) string {
	s := strings.TrimSpace(imagePath)
	if strings.HasPrefix(s, `"`) {
		if i := strings.IndexByte(s[1:], '"'); i >= 0 {
			s = s[i+2:]
		}
	} else if i := strings.IndexAny(s, " \t"); i >= 0 {
		s = s[i:]
	}
	tokens := splitArgs(s)
	for i := range tokens {
		tokens[i] = strings.ReplaceAll(tokens[i], `"`, "")
	}
	return strings.Join(tokens, " ")
}


// writeSmartMismatchLog — слепок расхождения ImagePath/файла стратегии
// (диагностика цикла «Нужна переустановка», 06.12). Best-effort.
func (m *Manager) writeSmartMismatchLog(imagePath, svcArgs, fileArgs string) {
	path := filepath.Join(m.cfg.GetZapretPath(), "smart-mismatch.log")
	content := fmt.Sprintf("%s\n== ImagePath ==\n%s\n== Аргументы службы ==\n%s\n== Аргументы файла ==\n%s\n",
		time.Now().Format("2006-01-02 15:04:05"), imagePath, svcArgs, fileArgs)
	_ = os.WriteFile(path, []byte(content), 0o644)
	if m.log != nil {
		m.log.Warn("zapret", "SMART: ImagePath/файл аргументы разошлись — см. smart-mismatch.log")
	}
}


// SmartAppliedCheck — сверка: конфиг → файл в папке запрета → ImagePath
// службы (аргументы службы против аргументов файла). Службы нет — дочерний
// режим: сверка config↔файл + текущая стратегия.
func (m *Manager) SmartAppliedCheck() SmartApplied {
	res := SmartApplied{}
	if !engineIsNext(m.cfg) {
		res.Reason = SmartReasonNoEngine
		res.Detail = "движок zapret1 — конструктор применим только к zapret2"
		return res
	}
	// Переустановка службы идёт прямо сейчас: старый ImagePath ещё жив,
	// сравнение аргументов дало бы ложный service_mismatch.
	if m.IsApplying() {
		res.Reason = SmartReasonApplying
		res.Detail = "стратегия переустанавливается — проверка применения отложена"
		return res
	}

	cfg := m.cfg.GetSmartConfig()
	res.Hash = smartHash(cfg)

	path := filepath.Join(m.cfg.GetZapretPath(), customStrategyFile)
	data, err := os.ReadFile(path)
	if err != nil {
		res.Reason = SmartReasonNoFile
		res.Detail = err.Error()
		return res
	}
	content := string(data)
	res.FileVersion = customStrategyVersionOf(content, customStrategyMarkerNext)
	res.FileHash = smartHashFromFile(content)

	if res.FileVersion < customStrategyVersionNext {
		res.Reason = SmartReasonStaleVersion
		res.Detail = fmt.Sprintf("файл версии v%d, актуальная v%d", res.FileVersion, customStrategyVersionNext)
		return res
	}
	if res.FileHash == "" {
		res.Reason = SmartReasonStale
		res.Detail = "в файле нет hash-маркера (старый формат)"
		return res
	}
	if res.FileHash != res.Hash {
		res.Reason = SmartReasonStale
		res.Detail = "конфиг конструктора менялся после генерации файла"
		return res
	}

	if serviceExistsFn(engineSvcName(m.cfg)) {
		svcStrategy := m.GetInstalledServiceStrategy()
		if svcStrategy != "" && svcStrategy != strings.TrimSuffix(customStrategyFile, ".bat") {
			res.Reason = SmartReasonOtherStrat
			res.Detail = "служба установлена на стратегию " + svcStrategy
			return res
		}
		img, err := serviceImagePathFn(engineSvcName(m.cfg))
		if err != nil {
			res.Reason = SmartReasonArgsMismatch
			res.Detail = err.Error()
			return res
		}
		svcArgs := normalizeArgsLine(img)
		fileArgs := m.fileArgsLine(customStrategyFile, path)
		if svcArgs != fileArgs {
			res.Reason = SmartReasonArgsMismatch
			// Диагностика цикла 06.12: показать обе строки — по диффу видно,
			// какой аргумент разошёлся. Плюс файл-слепок рядом с логами.
			res.Detail = fmt.Sprintf("ImagePath даёт %d аргументов, файл — %d (см. zapret smart-mismatch.log)", len(strings.Fields(svcArgs)), len(strings.Fields(fileArgs)))
			m.writeSmartMismatchLog(img, svcArgs, fileArgs)
			return res
		}
		res.Applied = true
		return res
	}
	if m.cfg.GetCurrentStrategy() == customStrategyFile {
		res.Applied = true
		return res
	}
	res.Reason = SmartReasonNoService
	res.Detail = "служба не установлена, стратегия не выбрана"
	return res
}

// Причины applied в каноне фронта (SmartApplied.Reason — детальные).
const (
	AppliedReasonNone           = ""                // применено
	AppliedReasonFileStale      = "file_stale"      // файл устарел (версия/конфиг)
	AppliedReasonFileMissing    = "file_missing"    // файла нет
	AppliedReasonServiceDiffer  = "service_mismatch" // служба не на этом наборе аргументов
)

// Причины applied в каноне фронта ('' | file_stale | file_missing |
// service_mismatch | applying — краткоживущий статус переустановки).
const AppliedReasonApplying = "applying"

// appliedReasonCoarse — детальная причина → словарь фронта.
func appliedReasonCoarse(a SmartApplied) string {
	if a.Applied {
		return AppliedReasonNone
	}
	switch a.Reason {
	case SmartReasonNoFile:
		return AppliedReasonFileMissing
	case SmartReasonStaleVersion, SmartReasonStale:
		return AppliedReasonFileStale
	case SmartReasonApplying:
		return AppliedReasonApplying
	default:
		return AppliedReasonServiceDiffer
	}
}

// AppliedReasonCoarse — экспорт словаря причин для app-слоя.
func AppliedReasonCoarse(a SmartApplied) string { return appliedReasonCoarse(a) }

// SmartSchema — описание whitelist-полей для автопанели фронта:
// machine-ключи значений + человеческие labels (label поля, labels —
// карта значений select). Варианты — только протестированные приёмы.
func SmartSchema() []map[string]interface{} {
	return []map[string]interface{}{
		{
			"key": "googlevideo_recipe", "type": "select",
			"label":   "Googlevideo (доставка видео YouTube)",
			"options": []string{"v3", "off"},
			"labels": map[string]string{
				"v3":  "v3 — нулевой фейк + multidisorder (протестировано, рабочий)",
				"off": "выключить отдельный профиль",
			},
		},
		{
			"key": "youtube_web_recipe", "type": "select",
			"label":   "YouTube web (страницы и player API)",
			"options": []string{"v4", "v3", "off"},
			"labels": map[string]string{
				"v4": "v4 (ALT9) — hostfakesplit, рабочий",
				"v3": "v3 — fake + hostfakesplit (на Ростелекоме замораживал TLS)",
				"off": "выключить отдельный профиль",
			},
		},
		{"key": "googlevideo_repeats", "type": "int", "min": 1, "max": 30, "label": "Повторы googlevideo-фейка"},
		{"key": "youtube_repeats", "type": "int", "min": 1, "max": 30, "label": "Повторы youtube-web hostfakesplit"},
		{"key": "disorder_positions", "type": "string", "label": "Позиции multidisorder (напр. 1,sld+2,midsld+2,endhost-3)"},
		{"key": "blob_quic_fake", "type": "bool", "label": "QUIC-фейк (quic_initial_www_google_com.bin)"},
		{"key": "blob_http_fake", "type": "bool", "label": "HTTP-фейк (tls_clienthello_www_sferum_ru.bin)"},
		{"key": "blob_discord_fake", "type": "bool", "label": "Discord-фейк (ACTIVE_DISCORD_UDP.bin)"},
		{"key": "blob_game_fake", "type": "bool", "label": "Игровой UDP-фейк (ACTIVE_GAME_UDP.bin)"},
		{"key": "freeze_probe", "type": "bool", "label": "Freeze-проба «замирание на 16–20 КБ» в проверках"},
	}
}

// SmartSnapshot — снапшот конструктора для UI (App.SmartGet), MCP smart_get
// и блока status.zapret.smart. Контракт фронта 04.12.2026:
//   {status, available, config:{version,hash,...whitelist}, schema,
//    applied, applied_reason, applied_detail, score, tests}
func (m *Manager) SmartSnapshot() map[string]interface{} {
	cfg := m.cfg.GetSmartConfig()
	applied := m.SmartAppliedCheck()
	version := "v" + strconv.Itoa(customStrategyVersionNext)

	conf := map[string]interface{}{
		"version":             version,
		"hash":                applied.Hash,
		"googlevideo_recipe":  cfg.GooglevideoRecipe,
		"youtube_web_recipe":  cfg.YoutubeWebRecipe,
		"googlevideo_repeats": cfg.GooglevideoRepeats,
		"youtube_repeats":     cfg.YoutubeRepeats,
		"disorder_positions":  cfg.DisorderPositions,
		"blob_quic_fake":      cfg.BlobQuicFake,
		"blob_http_fake":      cfg.BlobHttpFake,
		"blob_discord_fake":   cfg.BlobDiscordFake,
		"blob_game_fake":      cfg.BlobGameFake,
		"freeze_probe":        m.cfg.GetFreezeProbe(),
	}

	out := map[string]interface{}{
		"status":         "ok",
		"available":      engineIsNext(m.cfg),
		"config":         conf,
		"schema":         SmartSchema(),
		"applied":        applied.Applied,
		"applied_reason": appliedReasonCoarse(applied),
		"applied_detail": applied.Detail,
		"score":          nil,
		"tests":          nil,
		"file_hash":      applied.FileHash,
	}

	// Связка SMART ↔ DNS (R11): режим auto/user, применённый набор и
	// рекомендация тюнера (из профиля оператора — через хук приложения).
	m.mu.RLock()
	recFn := m.smartDnsRecommended
	m.mu.RUnlock()
	var recommended []string
	if recFn != nil {
		recommended = recFn()
	}
	if recommended == nil {
		recommended = []string{}
	}
	sd := m.cfg.GetSmartDns()
	appliedDns := sd.Applied
	if appliedDns == nil {
		appliedDns = []string{}
	}
	out["dns"] = map[string]interface{}{
		"mode":        sd.Mode,
		"applied":     appliedDns,
		"recommended": recommended,
	}

	// Последний балл и результаты тестов (freeze/video/доступность) — из
	// сохранённых данных автоподбора/одиночной проверки этой стратегии.
	if op, err := database.GetCurrentOperator(); err == nil && op != nil && op.OperatorKey != "" {
		if raw, err := database.GetOperatorStrategyResults(op.OperatorKey, customStrategyFile); err == nil && raw != "" {
			if info, ok := m.ScoreFromStoredResults(raw, customStrategyFile); ok {
				out["score"] = info.Score
				tests := map[string]interface{}{"avail": info.Availability}
				if info.FreezeChecked {
					tests["freeze"] = !info.FreezeBlocked
				}
				if info.VideoChecked {
					tests["video"] = info.VideoOK
				}
				out["tests"] = tests
			}
		}
	}
	return out
}
