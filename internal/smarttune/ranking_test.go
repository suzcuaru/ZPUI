package smarttune

import (
	"testing"

	"zpui/internal/zapret"
)

// R5: ok-группы считаются по деталям замера; упавшая видео-проба снимает
// googlevideo даже при живом HTTP.
func TestOkGroupCount(t *testing.T) {
	rules := auditTestRules(t)
	res := &zapret.SingleTestResult{
		Resources: []zapret.ResourceResult{
			{URL: "https://redirector.googlevideo.com/x", OK: true},
			{URL: "https://www.youtube.com/", OK: true},
			{URL: "https://discord.com/", OK: false},
		},
		VideoChecked: true,
		VideoOK:      false,
	}
	if got := okGroupCount(rules, res); got != 1 {
		t.Fatalf("ok groups = %d, want 1 (video failed removes googlevideo, discord down)", got)
	}
	res.VideoOK = true
	if got := okGroupCount(rules, res); got != 2 {
		t.Fatalf("ok groups = %d, want 2", got)
	}
	if got := okGroupCount(rules, nil); got != 0 {
		t.Fatalf("nil result = %d", got)
	}
}

// R5/A1: больше ok-групп важнее балла; при равных группах и балле решает
// рабочая видео-проба.
func TestCandidateBetter(t *testing.T) {
	rules := auditTestRules(t)
	withGroups := func(score float64, n int, videoChecked, videoOK bool) *Attempt {
		res := &zapret.SingleTestResult{Score: score, VideoChecked: videoChecked, VideoOK: videoOK}
		if n >= 1 {
			res.Resources = append(res.Resources, zapret.ResourceResult{URL: "https://www.youtube.com/", OK: true})
		}
		if n >= 2 {
			res.Resources = append(res.Resources, zapret.ResourceResult{URL: "https://discord.com/", OK: true})
		}
		return &Attempt{Score: score, Result: res}
	}

	if !candidateBetter(withGroups(50, 2, false, false), withGroups(90, 1, false, false), rules, 1) {
		t.Fatal("more ok groups must win over a higher score")
	}
	if candidateBetter(withGroups(80.5, 1, false, false), withGroups(80, 1, false, false), rules, 1) {
		t.Fatal("score below MinImprove must not win")
	}
	if !candidateBetter(withGroups(80.5, 1, false, false), withGroups(80, 1, false, false), rules, 0) {
		t.Fatal("score above threshold must win")
	}
	if !candidateBetter(withGroups(80, 0, true, true), withGroups(80, 0, true, false), rules, 0) {
		t.Fatal("working video probe must win the tie")
	}
	if candidateBetter(withGroups(80, 0, true, false), withGroups(80, 0, true, true), rules, 0) {
		t.Fatal("failed video probe must not win")
	}
	if candidateBetter(nil, withGroups(80, 1, false, false), rules, 0) {
		t.Fatal("nil candidate is never better")
	}
}
