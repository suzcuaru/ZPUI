package config

import (
	"reflect"
	"testing"
)

// Валидация whitelist-конфига конструктора: рецепты, диапазоны, позиции.
func TestValidateSmartConfig(t *testing.T) {
	def := DefaultSmartConfig()

	t.Run("default valid", func(t *testing.T) {
		got, err := ValidateSmartConfig(def)
		if err != nil {
			t.Fatalf("default must be valid: %v", err)
		}
		if got.YoutubeWebRecipe != "v4" || got.GooglevideoRecipe != "v3" {
			t.Fatalf("default recipes: %+v", got)
		}
	})

	t.Run("vA normalizes to v4", func(t *testing.T) {
		c := def
		c.YoutubeWebRecipe = "vA"
		got, err := ValidateSmartConfig(c)
		if err != nil {
			t.Fatalf("vA must be accepted: %v", err)
		}
		if got.YoutubeWebRecipe != "v4" {
			t.Fatalf("vA must normalize to v4, got %q", got.YoutubeWebRecipe)
		}
	})

	t.Run("unknown recipe rejected", func(t *testing.T) {
		c := def
		c.GooglevideoRecipe = "v99"
		if _, err := ValidateSmartConfig(c); err == nil {
			t.Fatal("unknown googlevideo_recipe must fail")
		}
		c2 := def
		c2.YoutubeWebRecipe = "magic"
		if _, err := ValidateSmartConfig(c2); err == nil {
			t.Fatal("unknown youtube_web_recipe must fail")
		}
	})

	t.Run("repeats bounds", func(t *testing.T) {
		c := def
		c.GooglevideoRepeats = 0
		if _, err := ValidateSmartConfig(c); err == nil {
			t.Fatal("repeats=0 must fail")
		}
		c.YoutubeRepeats = 31
		if _, err := ValidateSmartConfig(c); err == nil {
			t.Fatal("repeats=31 must fail")
		}
		c.GooglevideoRepeats, c.YoutubeRepeats = 30, 1
		if _, err := ValidateSmartConfig(c); err != nil {
			t.Fatalf("bounds inclusive: %v", err)
		}
	})

	t.Run("disorder positions", func(t *testing.T) {
		for _, ok := range []string{"1,sld+2,midsld+2,endhost-3", "1", "sld", "pos-5", "1,sld"} {
			c := def
			c.DisorderPositions = ok
			if _, err := ValidateSmartConfig(c); err != nil {
				t.Errorf("positions %q must be valid: %v", ok, err)
			}
		}
		for _, bad := range []string{"", "sld2", "1,,2", "host+1", "1;sld"} {
			c := def
			c.DisorderPositions = bad
			if _, err := ValidateSmartConfig(c); err == nil {
				t.Errorf("positions %q must be rejected", bad)
			}
		}
	})
}

// Get/SetSmartConfig: nil → дефолт, сохранение нормализует.
func TestGetSetSmartConfig(t *testing.T) {
	dir := t.TempDir()
	cfg := Load(dir+"/c.json", dir+"/zapret")

	got := cfg.GetSmartConfig()
	if def := DefaultSmartConfig(); !reflect.DeepEqual(got, def) {
		t.Fatalf("nil config must give default, got %+v", got)
	}

	c := DefaultSmartConfig()
	c.YoutubeWebRecipe = "vA"
	if err := cfg.SetSmartConfig(c); err != nil {
		t.Fatalf("set: %v", err)
	}
	got = cfg.GetSmartConfig()
	if got.YoutubeWebRecipe != "v4" {
		t.Fatalf("stored config must be normalized, got %+v", got)
	}

	bad := DefaultSmartConfig()
	bad.GooglevideoRecipe = "bogus"
	if err := cfg.SetSmartConfig(bad); err == nil {
		t.Fatal("invalid config must be rejected on save")
	}
}

// Связка SMART ↔ DNS (R11): дефолт auto, ручное изменение → user (не
// перезаписывается), возврат в auto с сохранённым набором.
func TestSmartDnsState(t *testing.T) {
	dir := t.TempDir()
	cfg := Load(dir+"/c.json", dir+"/zapret")

	sd := cfg.GetSmartDns()
	if sd.Mode != SmartDnsModeAuto || len(sd.Applied) != 0 {
		t.Fatalf("nil state must give auto, got %+v", sd)
	}

	// Режим auto с применённым набором (как пишет тюнер).
	if err := cfg.SetSmartDns(SmartDnsState{Mode: SmartDnsModeAuto, Applied: []string{"comss", "adguard"}}); err != nil {
		t.Fatalf("set auto: %v", err)
	}
	sd = cfg.GetSmartDns()
	if sd.Mode != SmartDnsModeAuto || len(sd.Applied) != 2 {
		t.Fatalf("auto state: %+v", sd)
	}

	// Ручное изменение DNS пользователем — режим user, набор не перезаписывается.
	if err := cfg.SetSmartDnsUser(); err != nil {
		t.Fatalf("mark user: %v", err)
	}
	if cfg.GetSmartDns().Mode != SmartDnsModeUser {
		t.Fatal("user mode expected after manual change")
	}

	// Перезагрузка конфига: режим user переживает сохранение.
	cfg2 := Load(dir+"/c.json", dir+"/zapret")
	if got := cfg2.GetSmartDns(); got.Mode != SmartDnsModeUser {
		t.Fatalf("user mode must persist, got %+v", got)
	}

	// Возврат в auto (SmartDnsReset) и защита от мусорного режима
	// (приводится к auto, набор сохраняется).
	if err := cfg2.SetSmartDns(SmartDnsState{Mode: "bogus", Applied: []string{"cloudflare"}}); err != nil {
		t.Fatalf("bogus mode coerces to auto, error: %v", err)
	}
	got := cfg2.GetSmartDns()
	if got.Mode != SmartDnsModeAuto || len(got.Applied) != 1 || got.Applied[0] != "cloudflare" {
		t.Fatalf("final state: %+v", got)
	}
}

// smart_auto (foldin 07.12): дефолты = auto.json выведенного exe-компонента,
// нормализация порогов на чтении и записи.
func TestSmartAutoDefaultsAndNormalize(t *testing.T) {
	dir := t.TempDir()
	cfg := Load(dir+"/c.json", dir+"/zapret")

	a := cfg.GetSmartAuto()
	if a.CheckIntervalMin != 15 || a.RetuneIntervalHours != 48 || a.RetuneIfBelow != 70 {
		t.Fatalf("defaults mismatch: %+v", a)
	}
	if len(a.QuietHours) != 2 || a.QuietHours[0] != 1 || a.QuietHours[1] != 7 {
		t.Fatalf("quiet hours default: %v", a.QuietHours)
	}

	if err := cfg.SetSmartAuto(SmartAutoConfig{CheckIntervalMin: 0, RetuneIntervalHours: -3, RetuneIfBelow: 150, QuietHours: []int{9}}); err != nil {
		t.Fatalf("set: %v", err)
	}
	got := cfg.GetSmartAuto()
	if got.CheckIntervalMin != 15 || got.RetuneIntervalHours != 48 || got.RetuneIfBelow != 70 {
		t.Fatalf("normalization on save: %+v", got)
	}
	if len(got.QuietHours) != 2 || got.QuietHours[0] != 1 || got.QuietHours[1] != 7 {
		t.Fatalf("quiet hours normalization: %v", got.QuietHours)
	}

	if err := cfg.SetSmartAuto(SmartAutoConfig{CheckIntervalMin: 30, RetuneIntervalHours: 12, RetuneIfBelow: 55, QuietHours: []int{23, 6}}); err != nil {
		t.Fatalf("set custom: %v", err)
	}
	got = cfg.GetSmartAuto()
	if got.CheckIntervalMin != 30 || got.RetuneIntervalHours != 12 || got.RetuneIfBelow != 55 {
		t.Fatalf("custom values must pass: %+v", got)
	}
	if got.QuietHours[0] != 23 || got.QuietHours[1] != 6 {
		t.Fatalf("overnight window must pass: %v", got.QuietHours)
	}
}
