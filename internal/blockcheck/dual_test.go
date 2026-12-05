package blockcheck

import "testing"

func TestDecideDual(t *testing.T) {
	ok := func() ModeResult { return ModeResult{OK: true, Verdict: VerdictOK} }
	fail := func(v string) ModeResult { return ModeResult{OK: false, Verdict: v} }
	nxdomain := func() ModeResult {
		return ModeResult{OK: false, Verdict: VerdictDNSBlock, Check: CheckResult{Verdict: VerdictDNSBlock, DNSNotFound: true}}
	}

	cases := []struct {
		name       string
		direct     ModeResult
		bypass     ModeResult
		wantStatus string
		wantBlocked bool
	}{
		{"both ok -> works", ok(), ok(), DualWorks, false},
		{"direct fail bypass ok -> blocked", fail(VerdictTLSBlock), ok(), DualBlocked, true},
		{"both fail -> global down", fail(VerdictTimeout), fail(VerdictTimeout), DualGlobalDown, false},
		{"direct ok bypass fail -> works with note", ok(), fail(VerdictTimeout), DualWorks, false},
		{"bypass skipped direct ok -> works", ok(), SkippedMode("движок не запущен"), DualWorks, false},
		{"bypass skipped direct fail -> blocked unverified", fail(VerdictTLSBlock), SkippedMode("движок не запущен"), DualBlockedUnverified, true},
		{"direct skipped bypass ok -> works via bypass", SkippedMode("цель покрыта списком"), ok(), DualWorksViaBypass, false},
		{"direct skipped bypass fail -> global down", SkippedMode("цель покрыта списком"), fail(VerdictTimeout), DualGlobalDown, false},
		{"nxdomain both fail -> global down, not blocked", nxdomain(), fail(VerdictDNSBlock), DualGlobalDown, false},
		{"nxdomain bypass skipped -> global down, not blocked", nxdomain(), SkippedMode("домен не существует"), DualGlobalDown, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := DecideDual(c.direct, c.bypass)
			if got.Status != c.wantStatus {
				t.Fatalf("status = %q, want %q", got.Status, c.wantStatus)
			}
			if got.Blocked != c.wantBlocked {
				t.Fatalf("blocked = %v, want %v", got.Blocked, c.wantBlocked)
			}
		})
	}
}

func TestModeFromCheck(t *testing.T) {
	r := CheckResult{Verdict: VerdictOK, Notes: []string{"ресурс доступен"}}
	m := ModeFromCheck(r)
	if !m.OK || m.Verdict != VerdictOK || m.Check.Host != r.Host {
		t.Fatalf("unexpected mode: %+v", m)
	}

	s := SkippedMode("причина")
	if s.OK || s.Verdict != "SKIPPED" || s.Skipped == "" {
		t.Fatalf("unexpected skipped mode: %+v", s)
	}
}

func TestHostOfURL(t *testing.T) {
	cases := map[string]string{
		"https://openbot.run/path": "openbot.run",
		"openbot.run":              "openbot.run",
		"^openbot.run":             "openbot.run",
		"":                         "",
		"not a url":                "",
	}
	for in, want := range cases {
		if got := HostOfURL(in); got != want {
			t.Errorf("HostOfURL(%q) = %q, want %q", in, got, want)
		}
	}
}
