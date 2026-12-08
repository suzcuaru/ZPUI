package zapret

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"

	"zpui/internal/config"
	"zpui/internal/database"
)

// Конструктор SMART-стратегии: конфиг (config.SmartConfig, белый список
// полей) → канонический текст → sha1 → .bat с паспортом (строки
// «REM ZPUI-SMART-…»: HASH/ID/CREATED/OPERATOR/ASN/APP/ENGINE).
// Applied-проверка сверяет три слоя: файл в папке запрета ↔ ожидаемый конфиг
// ↔ ImagePath службы; паспорт всегда читается из файла, не из памяти.

const smartHashMarker = "REM ZPUI-SMART-HASH="
const smartIDMarker = "REM ZPUI-SMART-ID="
const smartCreatedMarker = "REM ZPUI-SMART-CREATED="
const smartOperatorMarker = "REM ZPUI-SMART-OPERATOR="
const smartASNMarker = "REM ZPUI-SMART-ASN="
const smartAppMarker = "REM ZPUI-SMART-APP="
const smartEngineMarker = "REM ZPUI-SMART-ENGINE="

// CustomStrategyFileName — имя файла собственной стратегии в папке запрета
// (для app-слоя: smart_apply выбирает её через штатный SetStrategy).
const CustomStrategyFileName = customStrategyFile

var smartHashLineRe = regexp.MustCompile(`^` + smartHashMarker + `([0-9a-f]{40})`)
var smartIDLineRe = regexp.MustCompile(`^` + smartIDMarker + `(sm-[0-9a-f]{12})$`)

// SmartPassport — паспорт записи файла стратегии (R1–R3). Идентификатор
// выдаётся при каждой записи (повторная запись = новый ID и новое время);
// OPERATOR/ASN присутствуют всегда, неизвестный оператор — явный «unknown».
type SmartPassport struct {
	ID            string `json:"id"`
	CreatedAt     string `json:"created_at"`
	Operator      string `json:"operator"`
	ASN           string `json:"asn"`
	AppVersion    string `json:"app_version"`
	EngineVersion string `json:"engine_version"`
	Hash          string `json:"hash"`
}

// smartCanonical — канонический текст конфига: компактный JSON структуры
// (порядок полей фиксирован декларацией — текст детерминирован).
// FreezeProbe обнуляется: тестовая опция не участвует в код-сериализации
// стратегии, её смена не должна помечать файл устаревшим. Новые файловые
// поля (quic_blob и др.) — omitempty: конфиг без них даёт прежний текст.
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

// newSmartID — «sm-» + 12 hex из crypto/rand; отказ генератора — метка
// времени (тот же формат, уникальность достаточная для реестра сборок).
func newSmartID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("sm-%012x", time.Now().UnixNano()&0xffffffffffff)
	}
	return "sm-" + hex.EncodeToString(b)
}

// sanitizePassportValue — значение строки паспорта: одна строка без CR/LF,
// разумной длины (значения идут в .bat как REM-комментарии).
func sanitizePassportValue(v string) string {
	v = strings.ReplaceAll(v, "\r", " ")
	v = strings.ReplaceAll(v, "\n", " ")
	v = strings.TrimSpace(v)
	if len(v) > 120 {
		v = v[:120]
	}
	return v
}

// buildSmartFileBody — паспортные строки: HASH, ID, CREATED, OPERATOR, ASN,
// APP, ENGINE (после строки версии, до аргументов winws2). Строки паспорта
// не содержат winws2.exe/winws.exe — маркер начала аргументов парсера.
func smartPassportLines(pp SmartPassport) []string {
	return []string{
		smartHashMarker + sanitizePassportValue(pp.Hash),
		smartIDMarker + sanitizePassportValue(pp.ID),
		smartCreatedMarker + sanitizePassportValue(pp.CreatedAt),
		smartOperatorMarker + sanitizePassportValue(pp.Operator),
		smartASNMarker + sanitizePassportValue(pp.ASN),
		smartAppMarker + sanitizePassportValue(pp.AppVersion),
		smartEngineMarker + sanitizePassportValue(pp.EngineVersion),
	}
}

// smartPassportFromFile — парсер паспорта из содержимого файла (R3: из
// файла, не из памяти). Строки ID нет (старый формат/чужой файл) — nil.
func smartPassportFromFile(content string) *SmartPassport {
	var pp SmartPassport
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case smartHashLineRe.MatchString(line):
			pp.Hash = strings.TrimPrefix(line, smartHashMarker)
		case strings.HasPrefix(line, smartIDMarker):
			m := smartIDLineRe.FindStringSubmatch(line)
			if m == nil {
				return nil
			}
			pp.ID = m[1]
		case strings.HasPrefix(line, smartCreatedMarker):
			pp.CreatedAt = strings.TrimPrefix(line, smartCreatedMarker)
		case strings.HasPrefix(line, smartOperatorMarker):
			pp.Operator = strings.TrimPrefix(line, smartOperatorMarker)
		case strings.HasPrefix(line, smartASNMarker):
			pp.ASN = strings.TrimPrefix(line, smartASNMarker)
		case strings.HasPrefix(line, smartAppMarker):
			pp.AppVersion = strings.TrimPrefix(line, smartAppMarker)
		case strings.HasPrefix(line, smartEngineMarker):
			pp.EngineVersion = strings.TrimPrefix(line, smartEngineMarker)
		}
	}
	if pp.ID == "" {
		return nil
	}
	return &pp
}

// smartDisorderArgs — позиции multidisorder целиком («1,sld+2,midsld+2»):
// вся строка идёт после «pos=» в аргументе winws, элементы не префиксуются.
func smartDisorderArgs(cfg config.SmartConfig) string {
	return strings.TrimSpace(cfg.DisorderPositions)
}

// smartFiles — выбранные для сборки файлы (после валидации наличия).
// Пустое имя роли = секция пропускается (файлов роли нет на диске).
type smartFiles struct {
	quic, http, discord, game string
	luaExtra                  []string
}

// smartBlobRole — классификация blob по имени (R9; общая с инвентарём).
func smartBlobRole(name string) string {
	switch {
	case strings.HasPrefix(name, "quic_initial_"):
		return "quic"
	case strings.HasPrefix(name, "tls_clienthello_"):
		return "tls"
	case strings.HasPrefix(name, "stun"):
		return "stun"
	default:
		return "udp"
	}
}

// blobExists / roleCandidates — наличие и кандидаты-запасные blob-файлы роли.
func blobExists(binDir, name string) bool {
	if name == "" {
		return false
	}
	st, err := os.Stat(filepath.Join(binDir, name))
	return err == nil && !st.IsDir()
}

func roleCandidates(binDir string, roles []string) []string {
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return nil
	}
	allowed := map[string]bool{}
	for _, r := range roles {
		allowed[r] = true
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".bin") {
			continue
		}
		if allowed[smartBlobRole(e.Name())] {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// resolveRole — файл роли: явный выбор или дистрибутивный дефолт. Отсутствие
// явного файла при ручной сборке (strict) — ошибка с именем файла; иначе —
// запасной файл той же роли по алфавиту, иначе секция пропускается (R12).
func resolveRole(binDir, explicit, def string, roles []string, roleLabel string, strict bool, warn func(string)) (string, error) {
	want := explicit
	if want == "" {
		want = def
	}
	if blobExists(binDir, want) {
		return want, nil
	}
	if explicit != "" && strict {
		return "", fmt.Errorf("%s: выбранный файл отсутствует: %s", roleLabel, explicit)
	}
	for _, cand := range roleCandidates(binDir, roles) {
		if cand != want {
			if warn != nil {
				warn(fmt.Sprintf("SMART %s: файл %s отсутствует — использован запасной %s", roleLabel, want, cand))
			}
			return cand, nil
		}
	}
	if warn != nil {
		warn(fmt.Sprintf("SMART %s: файл %s отсутствует, файлов роли нет — секция пропущена", roleLabel, want))
	}
	return "", nil
}

// resolveSmartFiles — валидация и выбор файлов всех ролей + дополнительных
// lua (R10–R12). strict — ручная сборка (manual/tuner): явная ошибка с
// именем отсутствующего файла, файл стратегии не пишется.
func resolveSmartFiles(cfg config.SmartConfig, binDir, luaDir string, strict bool, warn func(string)) (smartFiles, error) {
	var out smartFiles
	var err error
	if out.quic, err = resolveRole(binDir, cfg.QuicBlob, config.SmartDefaultQuicBlob, []string{"quic"}, "quic_blob", strict, warn); err != nil {
		return out, err
	}
	if out.http, err = resolveRole(binDir, cfg.HttpBlob, config.SmartDefaultHttpBlob, []string{"tls"}, "http_blob", strict, warn); err != nil {
		return out, err
	}
	if out.discord, err = resolveRole(binDir, cfg.DiscordBlob, config.SmartDefaultDiscordBlob, []string{"udp", "stun"}, "discord_blob", strict, warn); err != nil {
		return out, err
	}
	if out.game, err = resolveRole(binDir, cfg.GameBlob, config.SmartDefaultGameBlob, []string{"udp", "stun"}, "game_blob", strict, warn); err != nil {
		return out, err
	}
	for _, l := range cfg.LuaInitExtra {
		if l == config.SmartBuiltinLuaMain || l == config.SmartBuiltinLuaAntiDpi {
			continue // обязательные скрипты шаблон подключает и так
		}
		st, serr := os.Stat(filepath.Join(luaDir, l))
		if serr == nil && !st.IsDir() {
			out.luaExtra = append(out.luaExtra, l)
			continue
		}
		if strict {
			return out, fmt.Errorf("lua_init_extra: выбранный файл отсутствует: %s", l)
		}
		if warn != nil {
			warn(fmt.Sprintf("SMART lua_init_extra: файл %s отсутствует — пропущен", l))
		}
	}
	return out, nil
}

// buildSmartTemplateNext — тело .bat из конфига и выбранных файлов
// (zapret2/winws2, схема v6). Порядок и состав секций — рабочие из живых
// замеров 04.12.2026; меняется только выбор файлов и дополнительные lua.
func buildSmartTemplateNext(cfg config.SmartConfig, files smartFiles) string {
	var b strings.Builder
	b.WriteString(`@echo off
chcp 65001 > nul
:: 65001 - UTF-8
:: zpui-smart2:v6 - ядро zapret2 (winws2): генерация из конфига конструктора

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
	for _, l := range files.luaExtra {
		b.WriteString(`--lua-init=@"%LUA%` + l + `" ^` + "\n")
	}
	if cfg.BlobQuicFake && files.quic != "" {
		b.WriteString(`--blob=quic_fake:@"%BIN%` + files.quic + `" ^` + "\n")
	}
	if cfg.BlobHttpFake && files.http != "" {
		b.WriteString(`--blob=http_fake:@"%BIN%` + files.http + `" ^` + "\n")
	}
	if cfg.BlobDiscordFake && files.discord != "" {
		b.WriteString(`--blob=discord_fake:@"%BIN%` + files.discord + `" ^` + "\n")
	}
	if cfg.BlobGameFake && files.game != "" {
		b.WriteString(`--blob=game_fake:@"%BIN%` + files.game + `" ^` + "\n")
	}

	// UDP 443: QUIC общий (нужен blob quic_fake)
	if cfg.BlobQuicFake && files.quic != "" {
		b.WriteString(`--filter-udp=443 --hostlist="%LISTS%list-general.txt" --hostlist="%LISTS%list-general-user.txt" --hostlist-exclude="%LISTS%list-exclude.txt" --hostlist-exclude="%LISTS%list-exclude-user.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --payload=quic_initial --lua-desync=fake:blob=quic_fake:repeats=6 --new ^` + "\n")
	}
	// Discord Voice
	if cfg.BlobDiscordFake && files.discord != "" {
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
	if cfg.BlobHttpFake && files.http != "" {
		httpTail = ` --payload=http_req --lua-desync=fake:blob=http_fake:tcp_ts=-600000:repeats=2`
	}
	b.WriteString(`--filter-tcp=80,443 --hostlist="%LISTS%list-general.txt" --hostlist="%LISTS%list-general-user.txt" --hostlist-exclude="%LISTS%list-exclude.txt" --hostlist-exclude="%LISTS%list-exclude-user.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --payload=tls_client_hello ` + tlsDesync + httpTail + ` --new ^` + "\n")
	// IP Quic
	if cfg.BlobQuicFake && files.quic != "" {
		b.WriteString(`--filter-udp=443 --ipset="%LISTS%ipset-all.txt" --hostlist-exclude="%LISTS%list-exclude.txt" --hostlist-exclude="%LISTS%list-exclude-user.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --payload=quic_initial --lua-desync=fake:blob=quic_fake:repeats=6 --new ^` + "\n")
	}
	// IP TLS
	b.WriteString(`--filter-tcp=80,443,8443 --ipset="%LISTS%ipset-all.txt" --hostlist-exclude="%LISTS%list-exclude.txt" --hostlist-exclude="%LISTS%list-exclude-user.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --payload=tls_client_hello ` + tlsDesync + httpTail + ` --new ^` + "\n")
	// GameFilter TCP / UDP
	b.WriteString(`--filter-tcp=%GameFilterTCP% --ipset="%LISTS%ipset-all.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --out-range=-n3 --payload=all --lua-desync=multisplit:pos=1,midsld:tcp_seq=-10000:repeats=6:payload=all --new ^` + "\n")
	if cfg.BlobGameFake && files.game != "" {
		b.WriteString(`--filter-udp=%GameFilterUDP% --ipset="%LISTS%ipset-all.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --payload=all --lua-desync=fake:blob=game_fake:repeats=5` + "\n")
	} else {
		b.WriteString(`--filter-udp=%GameFilterUDP% --ipset="%LISTS%ipset-all.txt" --ipset-exclude="%LISTS%ipset-exclude.txt" --ipset-exclude="%LISTS%ipset-exclude-user.txt" --payload=all` + "\n")
	}
	return b.String()
}

// buildSmartFile — полный .bat: тело + паспорт (hash-маркер + ID/CREATED/
// OPERATOR/ASN/APP/ENGINE) после строки версии.
func buildSmartFile(cfg config.SmartConfig, pp SmartPassport, files smartFiles) string {
	body := buildSmartTemplateNext(cfg, files)
	if pp.Hash == "" {
		pp.Hash = smartHash(cfg)
	}
	lines := strings.Split(body, "\n")
	out := make([]string, 0, len(lines)+len(smartPassportLines(pp)))
	for _, line := range lines {
		out = append(out, line)
		if strings.HasPrefix(line, ":: zpui-smart2:") {
			out = append(out, smartPassportLines(pp)...)
		}
	}
	return strings.Join(out, "\n")
}

// buildSmartPassport — паспорт новой записи: новый ID, время, метаданные
// от хука приложения (оператор/ASN/версия ZPUI), версия движка — у менеджера.
func (m *Manager) buildSmartPassport(hash string) SmartPassport {
	pp := SmartPassport{
		ID:        newSmartID(),
		CreatedAt: time.Now().Format(time.RFC3339),
		Hash:      hash,
	}
	m.mu.RLock()
	fn := m.smartPassportMeta
	m.mu.RUnlock()
	if fn != nil {
		pp.Operator, pp.ASN, pp.AppVersion = fn()
	}
	if strings.TrimSpace(pp.Operator) == "" {
		pp.Operator = "unknown"
	}
	pp.ASN = strings.ToUpper(strings.TrimSpace(pp.ASN))
	if pp.ASN == "" {
		pp.ASN = "unknown"
	}
	if v := strings.TrimSpace(m.GetVersion()); v != "" {
		pp.EngineVersion = v
	} else {
		pp.EngineVersion = "unknown"
	}
	return pp
}

// writeSmartStrategy — запись файла стратегии с новым паспортом и добавлением
// сборки в реестр smart.json (R2, R4). reason: manual | tuner | auto.
// manual/tuner — строгая валидация файлов (явная ошибка с именем), auto —
// запасные файлы/пропуск секции с записью в журнал.
func (m *Manager) writeSmartStrategy(reason string) (SmartPassport, error) {
	if reason == "" {
		reason = config.SmartBuildReasonAuto
	}
	if !engineIsNext(m.cfg) {
		return SmartPassport{}, fmt.Errorf("конструктор применим только к движку zapret2")
	}
	cfgc := m.cfg.GetSmartConfig()
	strict := reason != config.SmartBuildReasonAuto
	files, err := resolveSmartFiles(cfgc, m.cfg.BinDir(), m.LuaDir(), strict, func(msg string) {
		m.log.Warn("zapret", msg)
	})
	if err != nil {
		return SmartPassport{}, err
	}
	pp := m.buildSmartPassport(smartHash(cfgc))
	path := filepath.Join(m.cfg.GetZapretPath(), customStrategyFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return SmartPassport{}, err
	}
	if err := os.WriteFile(path, []byte(buildSmartFile(cfgc, pp, files)), 0o644); err != nil {
		return SmartPassport{}, err
	}
	_ = m.cfg.AddSmartBuild(config.SmartBuild{
		ID:        pp.ID,
		CreatedAt: pp.CreatedAt,
		Operator:  pp.Operator,
		ASN:       pp.ASN,
		Hash:      pp.Hash,
		Reason:    reason,
		Config:    cfgc,
	})
	return pp, nil
}

// WriteSmartStrategy — принудительная запись файла стратегии с новым
// паспортом (manual — пользователь, tuner — тюнер).
func (m *Manager) WriteSmartStrategy(reason string) (SmartPassport, error) {
	return m.writeSmartStrategy(reason)
}

// ensureSmartFile — перегенерация файла SMART из конфига, если устарел: по
// маркеру версии ИЛИ хеш файла не равен ожидаемому от конфига ИЛИ hash-маркера
// нет. Свежий файл не трогается (паспорт записи сохраняется). Причина записи:
// one-shot override («tuner») либо «auto». true — файл перезаписан.
func (m *Manager) ensureSmartFile(path string, cfg config.SmartConfig) (bool, error) {
	want := smartHash(cfg)
	if data, err := os.ReadFile(path); err == nil {
		content := string(data)
		ver := customStrategyVersionOf(content, customStrategyMarkerNext)
		if ver >= customStrategyVersionNext && smartHashFromFile(content) == want {
			return false, nil
		}
	}
	reason := m.consumeSmartWriteReason()
	if _, err := m.writeSmartStrategy(reason); err != nil {
		return false, err
	}
	return true, nil
}

// EnsureCustomStrategy — см. strategy_custom.go (zapret1/zapret2 ветвление).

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
	Applied         bool           `json:"applied"`
	Hash            string         `json:"hash"`                   // ожидаемый от текущего конфига
	FileHash        string         `json:"file_hash,omitempty"`    // из файла в папке запрета
	FileVersion     int            `json:"file_version,omitempty"` // маркер zpui-smart2:vN
	Reason          string         `json:"reason,omitempty"`       // SmartReason*
	Detail          string         `json:"detail,omitempty"`       // человекочитаемое уточнение
	Passport        *SmartPassport `json:"passport,omitempty"`     // паспорт из файла (R3)
	AppliedStrategy string         `json:"applied_strategy,omitempty"` // стратегия, на которой стоит служба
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
// applied-тесты подставляют факт «служба есть», ImagePath и её стратегию.
var (
	serviceExistsFn    = serviceExists
	serviceImagePathFn = serviceImagePath
	serviceStrategyFn  = func(m *Manager) string { return m.GetInstalledServiceStrategy() }
)

// fileArgsLine — аргументы движка из файла стратегии одной строкой
// (нормализованные токены, как их получит служба/дочерний процесс).
// Та же логика, что serviceCreate: реальные порты игрового фильтра
// (настройки + пер-стратегийный override) и РЕАЛЬНЫЙ режим ipset — сверка с
// зашитыми значениями давала вечный ложный service_mismatch (07.12: режим
// none в конфиге, «loaded» в проверке → «аргументы разошлись» каждые 2 с).
func (m *Manager) fileArgsLine(strategyFile, strategyPath string) string {
	gfTCP, gfUDP := m.gameFilterPorts(strategyFile)
	args, err := parseStrategyArgs(strategyPath, m.cfg.BinDir(), m.cfg.ListsDir(), gfTCP, gfUDP, m.cfg.GetIpsetMode())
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

// smartMismatchLogEvery — при неизменном расхождении слепок и WARN пишутся
// не чаще: applied-проверку зовёт каждый опрос UI, шторм каждые 2 с
// заполнял журнал сотнями одинаковых строк.
const smartMismatchLogEvery = time.Minute

// mismatchGate — дедуп слепка: писать при изменении сигнатуры расхождения,
// при том же — не чаще раза в smartMismatchLogEvery.
type mismatchGate struct {
	sig     string
	lastLog time.Time
}

func (g *mismatchGate) allow(sig string, now time.Time) bool {
	if sig != g.sig || now.Sub(g.lastLog) >= smartMismatchLogEvery {
		g.sig, g.lastLog = sig, now
		return true
	}
	return false
}

func (g *mismatchGate) reset() {
	g.sig, g.lastLog = "", time.Time{}
}

// writeSmartMismatchLog — слепок расхождения ImagePath/файла стратегии
// (диагностика цикла «Нужна переустановка», 06.12). Best-effort.
func (m *Manager) writeSmartMismatchLog(imagePath, svcArgs, fileArgs string) {
	m.mu.Lock()
	write := m.smartMismatchGate.allow(svcArgs+"\n"+fileArgs, time.Now())
	m.mu.Unlock()
	if !write {
		return
	}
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
// режим: сверка config↔файл + текущая стратегия. Паспорт — всегда из файла.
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
	res.Passport = smartPassportFromFile(content)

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
		svcStrategy := serviceStrategyFn(m)
		if svcStrategy != "" {
			res.AppliedStrategy = strings.TrimSuffix(svcStrategy, ".bat") + ".bat"
		}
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
		// Совпало: то же расхождение в следующий раз снова считается новым.
		m.mu.Lock()
		m.smartMismatchGate.reset()
		m.mu.Unlock()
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
	AppliedReasonNone          = ""                        // применено
	AppliedReasonFileStale     = "file_stale"              // файл устарел (версия/конфиг)
	AppliedReasonFileMissing   = "file_missing"            // файла нет
	AppliedReasonServiceDiffer = "service_mismatch"        // реальное расхождение аргументов
	AppliedReasonServiceOther  = "service_other_strategy"  // служба на другой стратегии
	AppliedReasonServiceMiss   = "service_missing"         // служба не установлена
	AppliedReasonEngineMissing = "engine_missing"          // движок zapret1
)

// Причина applied «переустановка идёт прямо сейчас» (краткоживущий статус).
const AppliedReasonApplying = "applying"

// appliedReasonCoarse — детальная причина → словарь фронта (R18): восемь
// значений, service_mismatch — только реальное расхождение аргументов.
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
	case SmartReasonOtherStrat:
		return AppliedReasonServiceOther
	case SmartReasonArgsMismatch:
		return AppliedReasonServiceDiffer
	case SmartReasonNoService:
		return AppliedReasonServiceMiss
	case SmartReasonNoEngine:
		return AppliedReasonEngineMissing
	default:
		return AppliedReasonServiceDiffer
	}
}

// AppliedReasonCoarse — экспорт словаря причин для app-слоя.
func AppliedReasonCoarse(a SmartApplied) string { return appliedReasonCoarse(a) }

// smartSchemaFileFields — файловые поля схемы v6 (R10): ключ, человекочитаемая
// подпись, дефолт дистрибутива, роли инвентаря.
type smartSchemaFileField struct {
	key   string
	label string
	def   string
	roles []string
}

var smartSchemaFileFields = []smartSchemaFileField{
	{"quic_blob", "QUIC-фейк — файл blob'а", config.SmartDefaultQuicBlob, []string{"quic"}},
	{"http_blob", "HTTP/TLS-фейк — файл blob'а", config.SmartDefaultHttpBlob, []string{"tls"}},
	{"discord_blob", "Discord UDP-фейк — файл blob'а", config.SmartDefaultDiscordBlob, []string{"udp", "stun"}},
	{"game_blob", "Игровой UDP-фейк — файл blob'а", config.SmartDefaultGameBlob, []string{"udp", "stun"}},
}

// SmartSchemaBase — фиксированные whitelist-поля конструктора (machine-ключи
// значений + человеческие labels). Файловые поля добавляет менеджер
// (SmartSchema) из кэша инвентаря.
func SmartSchemaBase() []map[string]interface{} {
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
				"v4":  "v4 (ALT9) — hostfakesplit, рабочий",
				"v3":  "v3 — fake + hostfakesplit (на Ростелекоме замораживал TLS)",
				"off": "выключить отдельный профиль",
			},
		},
		{"key": "googlevideo_repeats", "type": "int", "min": 1, "max": 30, "label": "Повторы googlevideo-фейка"},
		{"key": "youtube_repeats", "type": "int", "min": 1, "max": 30, "label": "Повторы youtube-web hostfakesplit"},
		{"key": "disorder_positions", "type": "string", "label": "Позиции multidisorder (напр. 1,sld+2,midsld+2,endhost-3)"},
		{"key": "blob_quic_fake", "type": "bool", "label": "QUIC-фейк включён"},
		{"key": "blob_http_fake", "type": "bool", "label": "HTTP-фейк включён"},
		{"key": "blob_discord_fake", "type": "bool", "label": "Discord-фейк включён"},
		{"key": "blob_game_fake", "type": "bool", "label": "Игровой UDP-фейк включён"},
		{"key": "freeze_probe", "type": "bool", "label": "Freeze-проба «замирание на 16–20 КБ» в проверках"},
	}
}

// SmartSchema — схема конструктора для автопанели фронта: фиксированные поля
// + файловые поля (type:"file"/"filelist") с options из кэша инвентаря
// (R10–R11). Инвентаря ещё нет — options пустые, панель покажет «файлов нет».
func (m *Manager) SmartSchema() []map[string]interface{} {
	out := make([]map[string]interface{}, 0, 15)

	inv := m.cfg.SmartInventoryCached()
	allowed := func(roles []string) func(config.SmartBlobInfo) bool {
		set := map[string]bool{}
		for _, r := range roles {
			set[r] = true
		}
		return func(b config.SmartBlobInfo) bool { return set[b.Role] }
	}
	for _, f := range smartSchemaFileFields {
		opts := []map[string]interface{}{}
		if inv != nil {
			for _, b := range inv.Blobs {
				if allowed(f.roles)(b) {
					opts = append(opts, map[string]interface{}{"value": b.Name, "label": b.Name, "default": b.Name == f.def})
				}
			}
		}
		out = append(out, map[string]interface{}{
			"key": f.key, "type": "file", "role": f.roles[0],
			"label": f.label, "default": f.def, "options": opts,
		})
	}
	luaOpts := []map[string]interface{}{}
	if inv != nil {
		for _, l := range inv.Lua {
			if l.Name == config.SmartBuiltinLuaMain || l.Name == config.SmartBuiltinLuaAntiDpi {
				continue // подключаются шаблоном всегда (R11)
			}
			luaOpts = append(luaOpts, map[string]interface{}{"value": l.Name, "label": l.Name, "default": false})
		}
	}
	out = append(out, map[string]interface{}{
		"key": "lua_init_extra", "type": "filelist", "role": "lua",
		"label": "Дополнительные lua-скрипты (--lua-init)", "default": []string{}, "options": luaOpts,
	})
	return append(out, SmartSchemaBase()...)
}

// SmartSnapshot — снапшот конструктора для UI (App.SmartGet), MCP smart_get
// и блока status.zapret.smart. Контракт 07.12.2026:
//
//	{status, available, config:{version,hash,...whitelist+files}, schema,
//	 applied, applied_reason, applied_strategy, passport, files, tuner_last,
//	 score, tests, dns}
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
		"quic_blob":           cfg.QuicBlob,
		"http_blob":           cfg.HttpBlob,
		"discord_blob":        cfg.DiscordBlob,
		"game_blob":           cfg.GameBlob,
		"lua_init_extra":      cfg.LuaInitExtra,
		"freeze_probe":        m.cfg.GetFreezeProbe(),
	}
	if conf["lua_init_extra"] == nil {
		conf["lua_init_extra"] = []string{}
	}

	out := map[string]interface{}{
		"status":            "ok",
		"available":         engineIsNext(m.cfg),
		"config":            conf,
		"schema":            m.SmartSchema(),
		"applied":           applied.Applied,
		"applied_reason":    appliedReasonCoarse(applied),
		"applied_detail":    applied.Detail,
		"applied_strategy":  applied.AppliedStrategy,
		"score":             nil,
		"tests":             nil,
		"file_hash":         applied.FileHash,
		"passport":          nil,
	}
	if applied.Passport != nil {
		out["passport"] = map[string]interface{}{
			"id":            applied.Passport.ID,
			"created_at":    applied.Passport.CreatedAt,
			"operator":      applied.Passport.Operator,
			"asn":           applied.Passport.ASN,
			"app_version":   applied.Passport.AppVersion,
			"engine_version": applied.Passport.EngineVersion,
			"hash":          applied.Passport.Hash,
		}
	}

	// Файлы движка: краткая сводка из кэша инвентаря (R8; без сканирования).
	if inv := m.cfg.SmartInventoryCached(); inv != nil {
		out["files"] = map[string]interface{}{
			"scanned_at": inv.ScannedAt,
			"counts":     inv.Counts(),
		}
	} else {
		out["files"] = map[string]interface{}{
			"scanned_at": "",
			"counts":     (&config.SmartInventory{}).Counts(),
		}
	}

	// Сводка последнего прогона тюнера (null — не запускался).
	if tl := m.cfg.SmartTuneLastResult(); tl != nil {
		out["tuner_last"] = tl
	} else {
		out["tuner_last"] = nil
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
