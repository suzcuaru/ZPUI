package zapret

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"zpui/internal/config"
)

// simpleSmartPassport — детерминированный паспорт для тестов канон-текста.
func simpleSmartPassport() SmartPassport {
	return SmartPassport{
		ID: "sm-000000000000", CreatedAt: "2026-12-07T16:07:41+03:00",
		Operator: "unknown", ASN: "unknown", AppVersion: "test", EngineVersion: "test",
	}
}

// buildSmartFileSimple — тестовый сборщик: дефолтные файлы ролей и
// детерминированный паспорт.
func buildSmartFileSimple(cfg config.SmartConfig) string {
	files := smartFiles{
		quic:    config.SmartDefaultQuicBlob,
		http:    config.SmartDefaultHttpBlob,
		discord: config.SmartDefaultDiscordBlob,
		game:    config.SmartDefaultGameBlob,
	}
	return buildSmartFile(cfg, simpleSmartPassport(), files)
}

// Канон-текст детерминирован, hash стабилен и чувствителен к конфигу.
// freeze_probe в канон не входит (тестовая опция не делает файл «устаревшим»).
func TestSmartHash(t *testing.T) {
	def := config.DefaultSmartConfig()
	h1 := smartHash(def)
	h2 := smartHash(config.DefaultSmartConfig())
	if h1 == "" || len(h1) != 40 || h1 != h2 {
		t.Fatalf("hash must be stable sha1, got %q", h1)
	}
	other := def
	other.GooglevideoRepeats = 7
	if smartHash(other) == h1 {
		t.Fatal("different config must produce different hash")
	}
	fp := true
	other = def
	other.FreezeProbe = &fp
	if smartHash(other) != h1 {
		t.Fatal("freeze_probe must not affect the hash")
	}
	if smartCanonical(def) != smartCanonical(other) {
		t.Fatal("freeze_probe must be excluded from canonical text")
	}
}

// Генерация файла из конфига: маркер хеша, секции по рецептам.
func TestSmartBuildFile(t *testing.T) {
	def := config.DefaultSmartConfig()
	file := buildSmartFileSimple(def)

	h := smartHash(def)
	if !strings.Contains(file, smartHashMarker+h) {
		t.Fatalf("file must carry hash marker %s%s:\n%s", smartHashMarker, h, file)
	}
	if !strings.Contains(file, ":: zpui-smart2:v6") {
		t.Fatalf("file must carry version marker:\n%s", file)
	}
	for _, want := range []string{
		"--blob=zero4:0x00000000",
		"--hostlist-domains=googlevideo.com",
		"--lua-desync=fake:blob=zero4:tcp_ts=-600000:ip_id=zero:repeats=11",
		"--lua-desync=multidisorder:pos=1,sld+2,midsld+2,endhost-3:ip_id=zero",
		"--lua-desync=hostfakesplit:host=www.google.com:tcp_ts=-600000:ip_id=zero:repeats=4",
		"--lua-init=@\"%LUA%zapret-antidpi.lua\"",
		"--new",
	} {
		if !strings.Contains(file, want) {
			t.Errorf("generated file missing %q", want)
		}
	}

	// Другой конфиг → другой файл и другой хеш.
	alt := def
	alt.GooglevideoRecipe = "off"
	alt.YoutubeWebRecipe = "v3"
	alt.GooglevideoRepeats = 5
	alt.BlobGameFake = false
	altFile := buildSmartFileSimple(alt)
	if strings.Contains(altFile, "--blob=zero4:0x00000000") {
		t.Error("googlevideo off must drop zero4 blob")
	}
	if strings.Contains(altFile, "--hostlist-domains=googlevideo.com") {
		t.Error("googlevideo off must drop the googlevideo profile")
	}
	if !strings.Contains(altFile, "--lua-desync=fake:blob=fake_default_tls:tls_mod=rnd,dupsid,sni=www.google.com:tcp_ts=-600000:ip_id=zero:repeats=2") {
		t.Error("youtube v3 recipe must emit the old combo profile")
	}
	if strings.Contains(altFile, "--lua-desync=fake:blob=game_fake") {
		t.Error("blob_game_fake off must drop the game fake desync")
	}
	if smartHashFromFile(altFile) != smartHash(alt) {
		t.Error("file hash marker must match the alt config")
	}
}

// ensureSmartFile: свежий файл не перезаписывается, устаревший — да.
func TestEnsureSmartFileUpToDate(t *testing.T) {
	m, cfg, dir := newTestManagerNext(t)
	def := cfg.GetSmartConfig()
	path := filepath.Join(dir, customStrategyFile)
	if _, err := m.ensureSmartFile(path, def); err != nil {
		t.Fatalf("first write: %v", err)
	}
	st1, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	// Актуальный конфиг — файл не трогается.
	if rewritten, err := m.ensureSmartFile(path, def); err != nil || rewritten {
		t.Fatalf("idempotent: rewritten=%v err=%v", rewritten, err)
	}
	st2, _ := os.ReadFile(path)
	if string(st1) != string(st2) {
		t.Fatal("up-to-date file must not be rewritten")
	}

	// Конфиг изменился — файл обновляется под новый хеш (причина auto).
	alt := def
	alt.YoutubeRepeats = 9
	if err := cfg.SetSmartConfig(alt); err != nil {
		t.Fatal(err)
	}
	if rewritten, err := m.ensureSmartFile(path, alt); err != nil || !rewritten {
		t.Fatalf("regen: rewritten=%v err=%v", rewritten, err)
	}
	st3, _ := os.ReadFile(path)
	if string(st1) == string(st3) {
		t.Fatal("changed config must rewrite the file")
	}
	if smartHashFromFile(string(st3)) != smartHash(alt) {
		t.Fatal("rewritten file must carry the new hash")
	}

	// Старый формат (без hash-маркера) — миграция на маркер.
	noHash := buildSmartTemplateNext(alt, smartFiles{})
	if err := os.WriteFile(path, []byte(noHash), 0644); err != nil {
		t.Fatal(err)
	}
	if rewritten, err := m.ensureSmartFile(path, alt); err != nil || !rewritten {
		t.Fatalf("migrate: rewritten=%v err=%v", rewritten, err)
	}
	st4, _ := os.ReadFile(path)
	if smartHashFromFile(string(st4)) != smartHash(alt) {
		t.Fatal("hashless file must be migrated to hash marker")
	}
}

// Applied-проверка: свежий файл при выбранной стратегии — applied;
// удалён/устарел/конфиг менялся — причины no_file / file_stale_version /
// file_stale; zapret1 — engine_missing. Службы в тестах нет — дочерний режим.
func TestSmartAppliedCheck(t *testing.T) {
	m, cfg, dir := newTestManagerNext(t)
	smartPath := filepath.Join(dir, customStrategyFile)

	// Минимальное ядро дистрибутива (verify в StartWithStrategy не нужен,
	// но applied читает файл — соберём всё).
	def := cfg.GetSmartConfig()
	if err := os.MkdirAll(filepath.Dir(smartPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(smartPath, []byte(buildSmartFileSimple(def)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetCurrentStrategy(customStrategyFile); err != nil {
		t.Fatal(err)
	}

	res := m.SmartAppliedCheck()
	if !res.Applied || res.Reason != SmartReasonOK {
		t.Fatalf("fresh file + current strategy must be applied, got %+v", res)
	}
	if res.Hash == "" || res.FileHash != res.Hash {
		t.Fatalf("hashes must match, got %+v", res)
	}

	// Файл удалён.
	if err := os.Remove(smartPath); err != nil {
		t.Fatal(err)
	}
	res = m.SmartAppliedCheck()
	if res.Applied || res.Reason != SmartReasonNoFile {
		t.Fatalf("missing file: %+v", res)
	}

	// Устаревшая версия.
	if err := os.WriteFile(smartPath, []byte(strings.Replace(buildSmartFileSimple(def), ":: zpui-smart2:v6", ":: zpui-smart2:v2", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	res = m.SmartAppliedCheck()
	if res.Reason != SmartReasonStaleVersion {
		t.Fatalf("old version: %+v", res)
	}

	// Конфиг менялся после генерации (hash не совпал).
	alt := def
	alt.GooglevideoRepeats = 3
	if err := os.WriteFile(smartPath, []byte(buildSmartFileSimple(def)), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = cfg.SetSmartConfig(alt)
	res = m.SmartAppliedCheck()
	if res.Applied || res.Reason != SmartReasonStale {
		t.Fatalf("config changed: %+v", res)
	}
	// Канон фронта: file_stale.
	if appliedReasonCoarse(res) != AppliedReasonFileStale {
		t.Fatalf("coarse reason = %q, want file_stale", appliedReasonCoarse(res))
	}

	// zapret1-движок — конструктор недоступен.
	m1, _, _ := newTestManager(t)
	res = m1.SmartAppliedCheck()
	if res.Applied || res.Reason != SmartReasonNoEngine {
		t.Fatalf("zapret1: %+v", res)
	}
}

// Карта причин фронта (R18): восемь значений различаются.
func TestAppliedReasonCoarse(t *testing.T) {
	cases := []struct {
		reason string
		want   string
	}{
		{SmartReasonNoFile, AppliedReasonFileMissing},
		{SmartReasonStale, AppliedReasonFileStale},
		{SmartReasonStaleVersion, AppliedReasonFileStale},
		{SmartReasonOtherStrat, AppliedReasonServiceOther},
		{SmartReasonArgsMismatch, AppliedReasonServiceDiffer},
		{SmartReasonNoService, AppliedReasonServiceMiss},
		{SmartReasonNoEngine, AppliedReasonEngineMissing},
		{SmartReasonApplying, AppliedReasonApplying},
	}
	seen := map[string]bool{}
	for _, c := range cases {
		got := appliedReasonCoarse(SmartApplied{Reason: c.reason})
		if got != c.want {
			t.Errorf("coarse(%q) = %q, want %q", c.reason, got, c.want)
		}
		seen[got] = true
	}
	// R18: восемь причин = семь не-applied + пустая (применено).
	if len(seen) != 7 {
		t.Errorf("coarse must distinguish 7 non-applied reasons, got %d: %v", len(seen), seen)
	}
	if appliedReasonCoarse(SmartApplied{Applied: true}) != AppliedReasonNone {
		t.Error("applied=true must give empty reason")
	}
	seen[AppliedReasonNone] = true
	if len(seen) != 8 {
		t.Errorf("total distinct reasons must be 8, got %d", len(seen))
	}
}

// Снапшот по контракту фронта: статус/available/config+version/hash/schema/
// applied_reason/applied_strategy/passport/files/tuner_last/score/tests.
func TestSmartSnapshot(t *testing.T) {
	initLiveScoreDB(t)
	m, cfg, dir := newTestManagerNext(t)
	smartPath := filepath.Join(dir, customStrategyFile)
	if err := os.MkdirAll(filepath.Dir(smartPath), 0o755); err != nil {
		t.Fatal(err)
	}
	def := cfg.GetSmartConfig()
	if err := os.WriteFile(smartPath, []byte(buildSmartFileSimple(def)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetCurrentStrategy(customStrategyFile); err != nil {
		t.Fatal(err)
	}

	snap := m.SmartSnapshot()
	if snap["status"] != "ok" || snap["available"] != true {
		t.Fatalf("status/available: %+v", snap)
	}
	conf, ok := snap["config"].(map[string]interface{})
	if !ok || conf["version"] != "v6" || conf["hash"] == "" || conf["youtube_web_recipe"] != "v4" {
		t.Fatalf("config block: %+v", conf)
	}
	schema, ok := snap["schema"].([]map[string]interface{})
	if !ok || len(schema) == 0 {
		t.Fatalf("schema: %+v", snap["schema"])
	}
	if snap["applied"] != true || snap["applied_reason"] != AppliedReasonNone {
		t.Fatalf("applied: %+v", snap)
	}
	for _, key := range []string{"score", "tests", "passport", "files", "tuner_last", "applied_strategy"} {
		if _, ok := snap[key]; !ok {
			t.Errorf("snapshot key %q must always be present (nil/пусто = данных нет)", key)
		}
	}
	// Паспорт — из файла: buildSmartFileSimple кладёт детерминированный.
	pp, ok := snap["passport"].(map[string]interface{})
	if !ok || pp["id"] != "sm-000000000000" {
		t.Fatalf("passport from file: %+v", snap["passport"])
	}
}

// Переустановка службы: applied-проверка отдаёт applying (coarse — applying),
// а не ложный service_mismatch на старом ImagePath.
func TestSmartAppliedCheckApplying(t *testing.T) {
	m, cfg, dir := newTestManagerNext(t)
	smartPath := filepath.Join(dir, customStrategyFile)
	def := cfg.GetSmartConfig()
	if err := os.WriteFile(smartPath, []byte(buildSmartFileSimple(def)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetCurrentStrategy(customStrategyFile); err != nil {
		t.Fatal(err)
	}
	m.applying.Store(true)
	defer m.applying.Store(false)

	res := m.SmartAppliedCheck()
	if res.Applied {
		t.Fatalf("during reinstall applied must be false, got %+v", res)
	}
	if res.Reason != SmartReasonApplying {
		t.Fatalf("reason = %q, want applying", res.Reason)
	}
	if appliedReasonCoarse(res) != AppliedReasonApplying {
		t.Fatalf("coarse = %q, want applying", appliedReasonCoarse(res))
	}
	if !m.IsApplying() {
		t.Fatal("IsApplying must reflect the flag")
	}
}

// Schema: machine-ключи + человеческие labels для select и label для полей;
// файловые поля схемы v6 (type file/filelist) присутствуют.
func TestSmartSchemaLabels(t *testing.T) {
	m, _, _ := newTestManagerNext(t)
	schema := m.SmartSchema()
	byKey := map[string]map[string]interface{}{}
	for _, item := range schema {
		key, _ := item["key"].(string)
		byKey[key] = item
	}
	yt, ok := byKey["youtube_web_recipe"]
	if !ok || yt["type"] != "select" {
		t.Fatalf("youtube_web_recipe select missing: %+v", yt)
	}
	opts, _ := yt["options"].([]string)
	if len(opts) == 0 || opts[0] != "v4" {
		t.Fatalf("options: %+v", opts)
	}
	labels, ok := yt["labels"].(map[string]string)
	if !ok || labels["v4"] == "" || labels["v3"] == "" {
		t.Fatalf("select labels missing: %+v", yt)
	}
	for _, key := range []string{"blob_quic_fake", "freeze_probe", "googlevideo_repeats"} {
		item, ok := byKey[key]
		if !ok || item["label"] == "" {
			t.Errorf("field %q must carry a human label", key)
		}
	}
	for _, key := range []string{"quic_blob", "http_blob", "discord_blob", "game_blob"} {
		item, ok := byKey[key]
		if !ok || item["type"] != "file" || item["role"] == "" || item["default"] == "" {
			t.Errorf("file field %q must carry type/role/default", key)
		}
		if _, ok := item["options"].([]map[string]interface{}); !ok {
			t.Errorf("file field %q must carry options list", key)
		}
	}
	lua, ok := byKey["lua_init_extra"]
	if !ok || lua["type"] != "filelist" {
		t.Errorf("lua_init_extra filelist missing: %+v", lua)
	}
}

// fakeSvcImage — ImagePath службы, как его собирает serviceCreate: путь
// движка в кавычках + аргументы файла с указанными портами игрового фильтра.
func fakeSvcImage(t *testing.T, m *Manager, gfTCP, gfUDP string) string {
	t.Helper()
	path := filepath.Join(m.cfg.GetZapretPath(), customStrategyFile)
	args, err := parseStrategyArgs(path, m.cfg.BinDir(), m.cfg.ListsDir(), gfTCP, gfUDP, m.cfg.GetIpsetMode())
	if err != nil {
		t.Fatalf("parse strategy: %v", err)
	}
	return fmt.Sprintf(`"%s" %s`, engineBinInPath(m.cfg.BinDir()), args)
}

// fakeService подменяет applied-проверке факт «служба есть» и её ImagePath:
// ZPUI_TEST_NO_SYSTEM запрещает SCM/реестр, реальную службу машины не трогаем.
func fakeService(t *testing.T, image string) {
	t.Helper()
	oldExists, oldImage := serviceExistsFn, serviceImagePathFn
	serviceExistsFn = func(string) bool { return true }
	serviceImagePathFn = func(string) (string, error) { return image, nil }
	t.Cleanup(func() { serviceExistsFn, serviceImagePathFn = oldExists, oldImage })
}

// A2 (R6): applied-сверка службы и файла идёт по РЕАЛЬНЫМ активным портам
// игрового фильтра (настройки + пер-стратегийный override), как их ставит
// serviceCreate. Дефолт 1024-65535 и override — applied=true; расхождение
// аргументов (служба ещё на 12/12) — service_mismatch.
func TestSmartAppliedCheckServiceRealPorts(t *testing.T) {
	m, cfg, dir := newTestManagerNext(t)
	smartPath := filepath.Join(dir, customStrategyFile)
	def := cfg.GetSmartConfig()
	if err := os.WriteFile(smartPath, []byte(buildSmartFileSimple(def)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetCurrentStrategy(customStrategyFile); err != nil {
		t.Fatal(err)
	}

	// Служба с дефолтными портами настроек — ложного service_mismatch нет.
	fakeService(t, fakeSvcImage(t, m, "1024-65535", "1024-65535"))
	res := m.SmartAppliedCheck()
	if !res.Applied || res.Reason != SmartReasonOK {
		t.Fatalf("default ports 1024-65535 must be applied, got %+v", res)
	}

	// Пер-стратегийный override (игровой подбор): порты ImagePath и файла
	// совпадают — applied.
	m.SetGameFilterPortsOverride(customStrategyFile, "49152-65535", "40000-40010")
	fakeService(t, fakeSvcImage(t, m, "49152-65535", "40000-40010"))
	if res = m.SmartAppliedCheck(); !res.Applied || res.Reason != SmartReasonOK {
		t.Fatalf("override ports must be applied, got %+v", res)
	}

	// Реальное расхождение: служба стоит на старом наборе (12/12 — фильтр
	// выключен), файл ждёт портов из настроек — честный service_mismatch.
	fakeService(t, fakeSvcImage(t, m, "12", "12"))
	if res = m.SmartAppliedCheck(); res.Applied || res.Reason != SmartReasonArgsMismatch {
		t.Fatalf("real args mismatch must be %s, got %+v", SmartReasonArgsMismatch, res)
	}
	if appliedReasonCoarse(res) != AppliedReasonServiceDiffer {
		t.Fatalf("coarse reason = %q, want %q", appliedReasonCoarse(res), AppliedReasonServiceDiffer)
	}
}

// Regression 07.12: applied-сверка рендерит файл в ТОМ же режиме ipset, что и
// serviceCreate. Проверка была зашита на «loaded»: при режиме none/any служба
// стояла на актуальных аргументах, а проверка вечно давала
// service_args_mismatch — «ImagePath/файл аргументы разошлись» каждые 2 с.
func TestSmartAppliedCheckIpsetMode(t *testing.T) {
	m, cfg, dir := newTestManagerNext(t)
	smartPath := filepath.Join(dir, customStrategyFile)
	def := cfg.GetSmartConfig()
	if err := os.WriteFile(smartPath, []byte(buildSmartFileSimple(def)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetCurrentStrategy(customStrategyFile); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{IpsetModeNone, IpsetModeAny} {
		if err := cfg.SetIpsetMode(mode); err != nil {
			t.Fatalf("set mode %s: %v", mode, err)
		}
		fakeService(t, fakeSvcImage(t, m, "1024-65535", "1024-65535"))
		if res := m.SmartAppliedCheck(); !res.Applied || res.Reason != SmartReasonOK {
			t.Fatalf("ipset mode %s: служба на фактических аргументах, got %+v", mode, res)
		}
	}

	// Служба осталась на другом режиме — честное расхождение.
	fakeService(t, strings.ReplaceAll(fakeSvcImage(t, m, "1024-65535", "1024-65535"), IpsetAnyStubFile, "ipset-all.txt"))
	if res := m.SmartAppliedCheck(); res.Applied || res.Reason != SmartReasonArgsMismatch {
		t.Fatalf("другой режим ipset у службы: %+v", res)
	}
}

// Дедуп слепка: то же расхождение пишется один раз, повторно — не раньше
// минуты; изменившееся — сразу; после совпадения — снова как новое.
func TestMismatchGate(t *testing.T) {
	var g mismatchGate
	t0 := time.Now()
	if !g.allow("a", t0) {
		t.Fatal("первое расхождение должно писаться")
	}
	if g.allow("a", t0.Add(time.Second)) || g.allow("a", t0.Add(smartMismatchLogEvery-time.Second)) {
		t.Fatal("то же расхождение внутри минуты не пишется")
	}
	if !g.allow("a", t0.Add(smartMismatchLogEvery)) {
		t.Fatal("повтор раз в минуту должен писаться")
	}
	if !g.allow("b", t0.Add(smartMismatchLogEvery+time.Second)) {
		t.Fatal("изменившееся расхождение пишется сразу")
	}
	g.reset()
	if !g.allow("b", t0.Add(smartMismatchLogEvery+2*time.Second)) {
		t.Fatal("после совпадения то же расхождение — снова новое")
	}
}
