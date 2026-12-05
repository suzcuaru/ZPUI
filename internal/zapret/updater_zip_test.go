package zapret

import "testing"

func TestSafeZipRel(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"bin/winws.exe", "bin/winws.exe", true},
		{"sub/dir/file.txt", "sub/dir/file.txt", true},
		{"a/./b", "a/b", true},
		{"..\\..\\evil.exe", "", false},
		{"x/../../evil", "", false},
		{"../evil", "", false},
		{"..", "", false},
		{".", "", false},
		{"", "", false},
		{"/abs", "", false},
		{"C:\\x", "", false},
		{"C:/x/y", "", false},
	}
	for _, c := range cases {
		got, ok := safeZipRel(c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("safeZipRel(%q) = (%q, %v), want (%q, %v)", c.in, got, ok, c.want, c.ok)
		}
	}
}
