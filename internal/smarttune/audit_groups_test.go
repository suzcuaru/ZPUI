package smarttune

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"zpui/internal/blockcheck"
	"zpui/internal/zapret"
)

// auditTestRules — встроенные правила с чистым кэшем на время теста.
func auditTestRules(t *testing.T) *Rules {
	t.Helper()
	resetRulesCache()
	t.Cleanup(resetRulesCache)
	r, _ := LoadRules(t.TempDir())
	return r
}

// R4: статус группы из доступности HTTP и функциональной пробы.
func TestClassifyGroup(t *testing.T) {
	cases := []struct {
		name        string
		group       string
		targets     int
		ok, blocked int
		probe       *groupProbeResult
		want        string
	}{
		{"http ok, no probe", GroupHTTP, 1, 1, 0, nil, GroupStatusOK},
		{"http blocked, no probe", GroupHTTP, 1, 0, 1, nil, GroupStatusBlocked},
		{"http ok, probe failed", GroupGooglevideo, 1, 1, 0, &groupProbeResult{probe: "video", res: zapret.ProbeResult{Done: true}}, GroupStatusDegraded},
		{"no http, probe ok", GroupQUIC, 0, 0, 0, &groupProbeResult{probe: "quic", res: zapret.ProbeResult{Done: true, OK: true}}, GroupStatusOK},
		{"no http, probe unknown", GroupDiscordUDP, 0, 0, 0, &groupProbeResult{probe: "voice", res: zapret.ProbeResult{}}, GroupStatusUnknown},
		{"http ok, probe unknown", GroupGooglevideo, 1, 1, 0, &groupProbeResult{probe: "video", res: zapret.ProbeResult{}}, GroupStatusUnknown},
		{"http blocked, probe ok", GroupGooglevideo, 1, 0, 1, &groupProbeResult{probe: "video", res: zapret.ProbeResult{Done: true, OK: true}}, GroupStatusDegraded},
		// A3: рабочая discord-tcp не делает discord-udp ok, если голосовая проба упала.
		{"voice failed while discord tcp ok", GroupDiscordUDP, 0, 0, 0, &groupProbeResult{probe: "voice", res: zapret.ProbeResult{Done: true}}, GroupStatusDegraded},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gs := classifyGroup(c.group, c.targets, c.ok, c.blocked, c.probe)
			if gs.Status != c.want {
				t.Fatalf("status = %q, want %q (%+v)", gs.Status, c.want, gs)
			}
			if gs.Group != c.group {
				t.Fatalf("group = %q", gs.Group)
			}
		})
	}
}

func statusOf(a *Audit, group string) GroupStatus {
	for _, gs := range a.GroupStatuses {
		if gs.Group == group {
			return gs
		}
	}
	return GroupStatus{}
}

// R7/A6 + infer-фолбэк: без прямой пробы группа остаётся unknown, но старое
// поведение кандидатов (Groups) сохраняется.
func TestAssembleGroupsInferenceFallback(t *testing.T) {
	rules := auditTestRules(t)
	a := &Audit{Groups: map[string]bool{GroupDiscordTCP: true}}
	rows := []auditRow{{
		group:   GroupDiscordTCP,
		host:    "discord.com",
		res:     blockcheck.BulkResult{OK: false, Blocked: true},
		blocked: true,
	}}
	probes := map[string]groupProbeResult{
		GroupQUIC: {probe: "quic", res: zapret.ProbeResult{Done: true, OK: true}},
	}
	a.assembleGroups(rules, rows, probes)

	if gs := statusOf(a, GroupDiscordUDP); gs.Status != GroupStatusUnknown {
		t.Fatalf("inferred group status = %q, want unknown: %+v", gs.Status, gs)
	}
	if !a.Groups[GroupDiscordUDP] {
		t.Fatal("inference must keep old candidate behavior (Groups flag)")
	}
	if gs := statusOf(a, GroupQUIC); gs.Status != GroupStatusOK || gs.Probe != "quic" {
		t.Fatalf("quic status = %+v", gs)
	}
	if a.WorkingGroups != 1 || a.TotalGroups < 6 {
		t.Fatalf("working=%d total=%d", a.WorkingGroups, a.TotalGroups)
	}
}

// R7: старый rules.json без probes ведёт себя как раньше, встроенный включает пробы.
func TestRulesProbeDefaults(t *testing.T) {
	resetRulesCache()
	t.Cleanup(resetRulesCache)
	old := `{"version":2,"audit_targets":[{"name":"x","url":"https://example.com/"}],"techniques":{}}`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "rules.json"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	r, _ := LoadRules(dir)
	if r.VideoProbeEnabled() || r.VoiceTarget() != "" || r.QUICTarget() != "" {
		t.Fatalf("old rules.json must keep probes off: %+v", r.Probes)
	}
	if r.ProbeTimeoutSec() != 5 {
		t.Fatalf("timeout default = %d", r.ProbeTimeoutSec())
	}

	resetRulesCache()
	emb, _ := LoadRules(t.TempDir())
	if !emb.VideoProbeEnabled() || emb.QUICTarget() == "" {
		t.Fatalf("embedded rules must enable video and quic: %+v", emb.Probes)
	}
}

// Пробы групп выбираются правилами; фейковый Prober не ходит в сеть.
type fakeProber struct {
	calls []string
}

func (f *fakeProber) Video(context.Context, time.Duration) zapret.ProbeResult {
	f.calls = append(f.calls, "video")
	return zapret.ProbeResult{Done: true, OK: true}
}

func (f *fakeProber) Voice(_ context.Context, target string, _ time.Duration) zapret.ProbeResult {
	f.calls = append(f.calls, "voice:"+target)
	return zapret.ProbeResult{Done: true}
}

func (f *fakeProber) QUIC(_ context.Context, target string, _ time.Duration) zapret.ProbeResult {
	f.calls = append(f.calls, "quic:"+target)
	return zapret.ProbeResult{Done: true, OK: true}
}

func (f *fakeProber) Freeze(context.Context, string, int, time.Duration) zapret.ProbeResult {
	return zapret.ProbeResult{}
}

func TestRunGroupProbes(t *testing.T) {
	f := &fakeProber{}
	rules := &Rules{Probes: ProbeRules{Video: true, VoiceTarget: "voice.example:3478", QUICTarget: "quic.example:443", TimeoutSec: 1}}
	got := runGroupProbes(context.Background(), f, rules)
	if len(got) != 3 {
		t.Fatalf("probes = %d, want 3: %+v", len(got), got)
	}
	if got[GroupGooglevideo].probe != "video" || got[GroupDiscordUDP].probe != "voice" || got[GroupQUIC].probe != "quic" {
		t.Fatalf("probe kinds: %+v", got)
	}
	if len(f.calls) != 3 {
		t.Fatalf("calls = %v", f.calls)
	}

	// Без ключей probes ни одна проба не запускается (A6).
	off := runGroupProbes(context.Background(), &fakeProber{}, &Rules{})
	if len(off) != 0 {
		t.Fatalf("disabled probes ran: %+v", off)
	}
}
