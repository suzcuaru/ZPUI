package config

import "testing"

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
	if got != DefaultSmartConfig() {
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
