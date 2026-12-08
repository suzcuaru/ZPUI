package smarttune

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"zpui/internal/config"
	"zpui/internal/database"
	"zpui/internal/logger"
	"zpui/internal/zapret"
)

var testLog *logger.Logger

func resetRulesCache() {
	rulesMu.Lock()
	rulesCache, rulesSrc = nil, ""
	rulesMu.Unlock()
}

// TestMain — одна БД на пакет: database.Close в cleanup теста делает
// повторный Init невозможным (singleton остаётся «ready» с закрытым db).
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "smarttune-tests")
	if err != nil {
		panic(err)
	}
	if err := database.Init(filepath.Join(dir, "smarttune.db")); err != nil {
		panic(err)
	}
	testLog, err = logger.New(filepath.Join(dir, "logs"), filepath.Join(dir, "logdb"))
	if err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// Источник правил (A12/T8): встроенный дефолт sane, rules.json рядом с
// exe перекрывает пороги, битый файл — откат на встроенный (компонентной
// папки smarttune больше нет — SmartTune часть приложения).
func TestRulesSources(t *testing.T) {
	resetRulesCache()
	t.Cleanup(resetRulesCache)

	empty := t.TempDir()
	r, src := LoadRules(empty)
	if src != "embedded" {
		t.Fatalf("no rules.json next to exe: source = %s, want embedded", src)
	}
	if r.Version <= 0 || len(r.AuditTargets) == 0 || len(r.Techniques) == 0 || len(r.DnsPresets) == 0 {
		t.Fatalf("embedded default incomplete: targets=%d techniques=%d presets=%d", len(r.AuditTargets), len(r.Techniques), len(r.DnsPresets))
	}
	if r.Tuning.MaxWaves != 3 || r.Tuning.CandidatesPerWave != 3 || r.Tuning.RepeatsMax != 30 {
		t.Fatalf("embedded tuning defaults: %+v", r.Tuning)
	}
	for _, g := range []string{GroupGooglevideo, GroupYoutubeWeb, GroupDiscordTCP, GroupDiscordUDP, GroupQUIC, GroupHTTP} {
		if _, ok := r.Techniques[g]; !ok {
			t.Errorf("technique %s missing from embedded rules", g)
		}
	}

	// rules.json рядом с exe перекрывает встроенный.
	exe := t.TempDir()
	dir := exe
	comp := strings.Replace(string(embeddedRules), `"max_waves": 3`, `"max_waves": 2`, 1)
	if comp == string(embeddedRules) {
		t.Fatal("rules.json replace did not fire")
	}
	if err := os.WriteFile(filepath.Join(dir, "rules.json"), []byte(comp), 0o644); err != nil {
		t.Fatal(err)
	}
	resetRulesCache()
	r2, src2 := LoadRules(exe)
	if src2 != filepath.Join(dir, "rules.json") {
		t.Fatalf("override source = %s", src2)
	}
	if r2.Tuning.MaxWaves != 2 {
		t.Fatalf("rules.json override not applied: %+v", r2.Tuning)
	}

	// Битый файл — откат на встроенный.
	if err := os.WriteFile(filepath.Join(dir, "rules.json"), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	resetRulesCache()
	r3, src3 := LoadRules(exe)
	if src3 != "embedded" || r3.Tuning.MaxWaves != 3 {
		t.Fatalf("broken rules.json must fall back to embedded: src=%s waves=%d", src3, r3.Tuning.MaxWaves)
	}
}

// Slug оператора: транслит+дефисы, детерминирован, пустой — unknown.
func TestOperatorSlug(t *testing.T) {
	cases := map[string]string{
		"PJSC Rostelecom": "pjsc-rostelecom",
		"Дом.ру":          "dom-ru",
		"МТС":             "mts",
		"":                "unknown",
		"   ":             "unknown",
	}
	for in, want := range cases {
		if got := OperatorSlug(in); got != want {
			t.Errorf("slug(%q) = %q, want %q", in, got, want)
		}
	}
	if OperatorSlug("Один Два-Три!") != OperatorSlug("Один Два-Три!") {
		t.Fatal("slug must be deterministic")
	}
}

// Per-ASN канон (уточнение владельца 06.12): одна сеть под разными
// geo-IP именами — один профиль и один ключ сэмплов.
func TestCanonOperatorPerASN(t *testing.T) {
	base := time.Now().Add(-time.Hour)
	if err := database.UpsertOperatorInfo(&database.OperatorInfo{Key: "isp-a", Name: "ISP A", ASN: "AS12345", FirstSeen: base, LastSeen: base}); err != nil {
		t.Fatal(err)
	}
	if err := database.UpsertOperatorInfo(&database.OperatorInfo{Key: "isp-b-alias", Name: "ISP B alias", ASN: "AS12345", FirstSeen: base.Add(time.Minute), LastSeen: base.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}

	canon, asn := CanonOperator("isp-b-alias")
	if canon != "isp-a" || asn != "AS12345" {
		t.Fatalf("canon = %q asn = %q, want isp-a/AS12345", canon, asn)
	}
	canon, _ = CanonOperator("isp-a")
	if canon != "isp-a" {
		t.Fatalf("canonical key must stay: %q", canon)
	}
	// Оператор без ASN — ключ как есть; пустой — unknown.
	if k, a := CanonOperator("no-asn"); k != "no-asn" || a != "" {
		t.Fatalf("no-asn: %q/%q", k, a)
	}
	if k, _ := CanonOperator(""); k != "unknown" {
		t.Fatalf("empty key: %q", k)
	}
}

// Профиль — per-ASN: сохранение под алиасом читается под каноном.
func TestProfilePerASN(t *testing.T) {
	dir := t.TempDir()
	base := time.Now().Add(-time.Hour)
	if err := database.UpsertOperatorInfo(&database.OperatorInfo{Key: "isp-a", Name: "ISP A", ASN: "AS999", FirstSeen: base, LastSeen: base}); err != nil {
		t.Fatal(err)
	}
	if err := database.UpsertOperatorInfo(&database.OperatorInfo{Key: "isp-b-alias", Name: "ISP B", ASN: "AS999", FirstSeen: base.Add(time.Minute), LastSeen: base.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}

	best := config.DefaultSmartConfig()
	p := &Profile{Best: &best, BestScore: 87.5, DnsRecommendation: []string{"comss"}, Waves: []WaveSummary{{Wave: 1, Attempts: 2, BestScore: 87.5, Outcome: "improved"}}}
	if err := ProfileSave(dir, "isp-b-alias", p); err != nil {
		t.Fatalf("save: %v", err)
	}
	if p.Operator != "isp-a" || p.ASN != "AS999" {
		t.Fatalf("profile canon fields: operator=%q asn=%q", p.Operator, p.ASN)
	}

	loaded := ProfileLoad(dir, "isp-a")
	if loaded == nil {
		t.Fatal("profile saved under alias must load under canonical key")
	}
	if loaded.BestScore != 87.5 || len(loaded.DnsRecommendation) != 1 || loaded.Waves[0].Wave != 1 {
		t.Fatalf("loaded profile: %+v", loaded)
	}
	if ProfileLoad(dir, "other-operator") != nil {
		t.Fatal("profile of another operator must not leak")
	}
	if got := RecommendedDns(dir, "isp-a"); len(got) != 1 || got[0] != "comss" {
		t.Fatalf("RecommendedDns: %v", got)
	}

	// Путь профиля стабилен для алиаса и канона.
	if ProfilePath(dir, "isp-a") != ProfilePath(dir, "isp-b-alias") {
		t.Fatal("alias and canonical key must map to one profile path")
	}
}

// Кандидаты: волна 1 — приёмы блоков включить, лишнее убрать; повторы +.
func TestGenWave1(t *testing.T) {
	resetRulesCache()
	rules, _ := LoadRules(t.TempDir())

	start := config.DefaultSmartConfig()
	start.GooglevideoRecipe = "off"
	start.BlobHttpFake = false
	start.BlobDiscordFake = true

	audit := &Audit{Groups: map[string]bool{GroupGooglevideo: true, GroupHTTP: true}}

	cands := GenWave1(rules, start, audit)
	if len(cands) == 0 {
		t.Fatal("wave 1 must produce candidates")
	}
	var comboOn, comboLean *candidate
	for i := range cands {
		c := cands[i].cfg
		// combo-on: блоки (googlevideo/http) включены, нетронутое — как в старте.
		if c.GooglevideoRecipe == "v3" && c.BlobHttpFake && c.BlobDiscordFake && c.YoutubeWebRecipe == "v4" {
			comboOn = &cands[i]
		}
		// combo-lean: нет блоков youtube-web/discord — приёмы сняты.
		if !c.BlobDiscordFake && c.GooglevideoRecipe == "off" && c.YoutubeWebRecipe == "off" && !c.BlobHttpFake {
			comboLean = &cands[i]
		}
	}
	if comboOn == nil {
		t.Fatalf("no combo-on candidate (blocks on): %+v", cands)
	}
	if comboLean == nil {
		t.Fatalf("no combo-lean candidate (no blocks — techniques off): %+v", cands)
	}
	seen := map[string]bool{}
	for _, c := range cands {
		k := candidateKey(c.cfg)
		if seen[k] {
			t.Fatal("duplicate candidate")
		}
		seen[k] = true
	}
	// Кандидат, ничего не меняющий, не генерируется.
	if seen[candidateKey(start)] {
		t.Fatal("start config must not be a wave-1 candidate")
	}
}

// Само-коррекция: видео → рецепт/повторы, freeze → повторы −, вред → приём снять.
func TestGenCorrection(t *testing.T) {
	resetRulesCache()
	rules, _ := LoadRules(t.TempDir())

	best := config.DefaultSmartConfig() // youtube v4, googlevideo v3, blobs on
	audit := &Audit{
		Groups:     map[string]bool{GroupGooglevideo: true},
		HarmGroups: map[string]bool{GroupDiscordTCP: true},
	}
	last := &Attempt{
		Config: best,
		Result: &zapret.SingleTestResult{VideoChecked: true, VideoOK: false, FreezeChecked: true, FreezeBlocked: true},
	}

	cands := GenCorrection(rules, best, audit, last, nil)
	labels := map[string]bool{}
	for _, c := range cands {
		labels[c.label] = true
	}
	if !labels["видео: рецепт youtube-web → v3"] {
		t.Fatalf("video correction missing: %v", labels)
	}
	if !labels["freeze: повторы googlevideo −"] {
		t.Fatalf("freeze correction missing: %v", labels)
	}
	if !labels["обход мешает discord-tcp — приём снять"] {
		t.Fatalf("harm correction missing: %v", labels)
	}
	// Все кандидаты валидны.
	for _, c := range cands {
		if _, err := config.ValidateSmartConfig(c.cfg); err != nil {
			t.Errorf("candidate %q invalid: %v", c.label, err)
		}
	}
}

// Хеш конфига: стабилен, чувствителен к мутациям, игнорирует freeze_probe.
func TestSmartConfigKey(t *testing.T) {
	def := config.DefaultSmartConfig()
	k1 := smartConfigKey(def)
	if k1 != smartConfigKey(config.DefaultSmartConfig()) || len(k1) != 40 {
		t.Fatal("key must be stable sha1")
	}
	alt := def
	alt.YoutubeRepeats = 7
	if smartConfigKey(alt) == k1 {
		t.Fatal("mutation must change the key")
	}
	fp := true
	alt = def
	alt.FreezeProbe = &fp
	if smartConfigKey(alt) != k1 {
		t.Fatal("freeze_probe must not affect the key")
	}
}

// DNS-рекомендация: подмена есть → первый доступный пресет; подмены нет → nil.
func TestRecommendDns(t *testing.T) {
	resetRulesCache()
	rules, _ := LoadRules(t.TempDir())
	cfg := config.Load(filepath.Join(t.TempDir(), "c.json"), filepath.Join(t.TempDir(), "zapret"))

	blockedAudit := &Audit{DnsPoisoned: true}
	got := recommendDns(rules, blockedAudit, cfg)
	if len(got) < 1 {
		t.Fatal("poisoned DNS must produce a recommendation")
	}
	// Пресеты по порядку: все id из первого доступного пресета.
	first := rules.DnsPresets[0]
	if len(got) != len(first) {
		t.Fatalf("recommendation %v, want first full preset %v", got, first)
	}
	if got := recommendDns(rules, &Audit{DnsPoisoned: false}, cfg); got != nil {
		t.Fatalf("no poisoning must give nil, got %v", got)
	}
}

// Статус по контракту фронта (SmartTuneStatus): все ключи на месте.
func TestTunerStatusShape(t *testing.T) {
	tu := New(Options{})
	st := tu.Status()
	for _, k := range []string{"status", "running", "phase", "phase_index", "phases_total", "progress", "log"} {
		if _, ok := st[k]; !ok {
			t.Errorf("status missing key %q", k)
		}
	}
	if st["running"] != false || st["phases_total"] != phasesTotal {
		t.Fatalf("idle status: %+v", st)
	}
}

// Сэмплы обучения пишутся и читаются по per-ASN ключу (R4c/A8).
func TestSamplePersistence(t *testing.T) {
	before, err := database.SmartTuneSamplesCount()
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if err := database.SaveSmartTuneSample(&database.SmartTuneSample{
		Operator: "sample-op", ASN: "AS777", ConfigHash: "abc", Config: "{}", Audit: "{}",
		ScoreBefore: 10, ScoreAfter: 12, Tests: "{}", Wave: 1, Outcome: "tested",
	}); err != nil {
		t.Fatalf("save: %v", err)
	}
	after, err := database.SmartTuneSamplesCount()
	if err != nil || after != before+1 {
		t.Fatalf("count before=%d after=%d err=%v", before, after, err)
	}
	if n, err := database.SmartTuneSamplesByOperator("sample-op"); err != nil || n < 1 {
		t.Fatalf("by operator: n=%d err=%v", n, err)
	}
}
