package zapret

import (
	"reflect"
	"testing"
)

func TestParseStrategyCSV(t *testing.T) {
	known := map[string]string{
		"general.bat":       "general.bat",
		"general (alt).bat": "general (ALT).bat",
		"general2.bat":      "general2.bat",
	}
	got := ParseStrategyCSV("general2, general.bat ,general2, Missing.bat", known, "")
	want := []string{"general2.bat", "general.bat"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	got = ParseStrategyCSV("general2,general.bat", known, "general2.bat")
	if !reflect.DeepEqual(got, []string{"general.bat"}) {
		t.Fatalf("exclude failed: %v", got)
	}

	if got := ParseStrategyCSV("  ", known, ""); len(got) != 0 {
		t.Fatalf("empty csv: %v", got)
	}
	if got := ParseStrategyCSV("Missing.bat", known, ""); len(got) != 0 {
		t.Fatalf("unknown names must be dropped: %v", got)
	}
}
