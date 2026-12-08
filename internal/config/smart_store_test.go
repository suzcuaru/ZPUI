package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A3 (R5): миграция — секция smart из config.json переезжает в smart.json,
// из config.json удаляется сохранением; значения доезжают.
func TestSmartStoreMigration(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	legacy := map[string]interface{}{
		"googlevideo_recipe":  "off",
		"youtube_web_recipe":  "v3",
		"googlevideo_repeats": 7,
		"youtube_repeats":     5,
		"disorder_positions":  "1,sld+2",
		"blob_quic_fake":      true,
		"blob_http_fake":      true,
		"blob_discord_fake":   false,
		"blob_game_fake":      true,
	}
	raw, _ := json.Marshal(map[string]interface{}{"smart": legacy})
	if err := os.WriteFile(cfgPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := Load(cfgPath, filepath.Join(dir, "zapret"))

	got := cfg.GetSmartConfig()
	if got.GooglevideoRecipe != "off" || got.YoutubeWebRecipe != "v3" || got.GooglevideoRepeats != 7 ||
		got.YoutubeRepeats != 5 || got.DisorderPositions != "1,sld+2" || got.BlobDiscordFake {
		t.Fatalf("migrated config: %+v", got)
	}

	// smart.json создан, секция smart из config.json убрана.
	data, err := os.ReadFile(cfg.smartPath())
	if err != nil {
		t.Fatalf("smart.json missing: %v", err)
	}
	var sf SmartFile
	if json.Unmarshal(data, &sf) != nil || sf.Version != 1 || sf.Config == nil || sf.Config.GooglevideoRecipe != "off" {
		t.Fatalf("smart.json content: %s", data)
	}
	rawCfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(rawCfg, &doc) != nil {
		t.Fatalf("config.json broken: %s", rawCfg)
	}
	if _, ok := doc["smart"]; ok {
		t.Fatal("config.json must no longer carry the smart section")
	}
	if !cfg.SmartFileMigrated() {
		t.Fatal("migration flag not set")
	}

	// Повторный старт: файл уже есть — значения читаются из него, миграции нет.
	cfg2 := Load(cfgPath, filepath.Join(dir, "zapret"))
	if cfg2.SmartFileMigrated() {
		t.Fatal("second start must not migrate again")
	}
	if cfg2.GetSmartConfig().GooglevideoRecipe != "off" {
		t.Fatalf("second start config: %+v", cfg2.GetSmartConfig())
	}
}

// A3 (R6): битый smart.json — дефолт и предупреждение, не авария; запись
// атомарная (без остатков .tmp).
func TestSmartStoreBrokenFile(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	smPath := filepath.Join(dir, SmartFileName)
	if err := os.WriteFile(smPath, []byte("{broken json"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := Load(cfgPath, filepath.Join(dir, "zapret"))
	def := DefaultSmartConfig()
	got := cfg.GetSmartConfig()
	if got.GooglevideoRecipe != def.GooglevideoRecipe || got.YoutubeRepeats != def.YoutubeRepeats {
		t.Fatalf("broken file must give defaults, got %+v", got)
	}
	if w := cfg.SmartFileWarning(); w == "" {
		t.Fatal("broken file must produce a warning")
	}

	// Атомарная запись: после Set нет .tmp, файл валиден.
	alt := def
	alt.YoutubeRepeats = 8
	if err := cfg.SetSmartConfig(alt); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(smPath + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("atomic write must not leave .tmp behind")
	}
	var sf SmartFile
	data, _ := os.ReadFile(smPath)
	if json.Unmarshal(data, &sf) != nil || sf.Config.YoutubeRepeats != 8 {
		t.Fatalf("saved smart.json: %s", data)
	}
}

// A3 (R4): реестр сборок — новые сверху, лимит 50; inventory и tuner_last —
// round-trip хранилища.
func TestSmartStoreBuildsAndCache(t *testing.T) {
	dir := t.TempDir()
	cfg := Load(filepath.Join(dir, "config.json"), filepath.Join(dir, "zapret"))

	base := cfg.GetSmartConfig()
	for i := 0; i < 60; i++ {
		b := SmartBuild{
			ID:        "sm-0000000000" + string(rune('a'+i%26)),
			CreatedAt: time.Now().Add(time.Duration(i) * time.Second).Format(time.RFC3339),
			Reason:    SmartBuildReasonAuto,
			Config:    base,
		}
		if err := cfg.AddSmartBuild(b); err != nil {
			t.Fatal(err)
		}
	}
	builds := cfg.SmartBuilds()
	if len(builds) != 50 {
		t.Fatalf("builds must be capped at 50, got %d", len(builds))
	}
	// Новые сверху: последняя добавленная — первая в списке, самая старая
	// из 60 вытеснена.
	latest := builds[0].CreatedAt
	for _, b := range builds[1:] {
		if b.CreatedAt > latest {
			t.Fatalf("builds must be newest-first: %+v", builds[:3])
		}
	}

	if err := cfg.SetSmartInventory(SmartInventory{ScannedAt: "2026-12-07T16:00:00+03:00", Blobs: []SmartBlobInfo{{Name: "x.bin", Role: "quic"}}}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetSmartTuneLast(SmartTuneLast{At: "2026-12-07T16:07:41+03:00", ScoreAfter: 92.2, Improved: true, Applied: true}); err != nil {
		t.Fatal(err)
	}

	// Кэш переживает перезагрузку (читается из файла).
	cfg2 := Load(filepath.Join(dir, "config.json"), filepath.Join(dir, "zapret"))
	if inv := cfg2.SmartInventoryCached(); inv == nil || len(inv.Blobs) != 1 || inv.Blobs[0].Role != "quic" {
		t.Fatalf("inventory cache: %+v", cfg2.SmartInventoryCached())
	}
	if tl := cfg2.SmartTuneLastResult(); tl == nil || !tl.Improved || tl.ScoreAfter != 92.2 {
		t.Fatalf("tuner_last: %+v", tl)
	}
}
