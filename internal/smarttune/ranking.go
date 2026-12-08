package smarttune

import "zpui/internal/zapret"

// Ранжирование кандидатов тюнера (R5): сначала число ok-групп, затем балл,
// затем рабочая видео-проба против упавшей. Само сравнение — чистая
// zapret.CompareRank; здесь только сбор ключа из замера.

// rankOfAttempt — ключ сравнения по результату замера.
func rankOfAttempt(rules *Rules, att *Attempt) zapret.RankKey {
	k := zapret.RankKey{}
	if att == nil {
		return k
	}
	k.Score = att.Score
	if att.Result != nil {
		k.OKGroups = okGroupCount(rules, att.Result)
		k.VideoChecked = att.Result.VideoChecked
		k.VideoOK = att.Result.VideoOK
	}
	return k
}

// okGroupCount — число групп, работающих по деталям замера: у группы есть
// хотя бы одна ответившая цель, а упавшая видео-проба снимает googlevideo
// даже при живом HTTP.
func okGroupCount(rules *Rules, res *zapret.SingleTestResult) int {
	if res == nil || rules == nil {
		return 0
	}
	type agg struct{ ok, total int }
	byGroup := map[string]*agg{}
	for _, r := range res.Resources {
		g := groupOfHost(rules, hostOf(r.URL), "")
		if g == "" {
			continue
		}
		a := byGroup[g]
		if a == nil {
			a = &agg{}
			byGroup[g] = a
		}
		a.total++
		if r.OK {
			a.ok++
		}
	}
	working := map[string]bool{}
	for g, a := range byGroup {
		if a.ok > 0 {
			working[g] = true
		}
	}
	if res.VideoChecked {
		if res.VideoOK {
			working[GroupGooglevideo] = true
		} else {
			delete(working, GroupGooglevideo)
		}
	}
	return len(working)
}

// candidateBetter — кандидат a лучше b: больше ok-групп или (при равных
// группах) балл выше порога; при равном балле решает CompareRank (видео).
func candidateBetter(a, b *Attempt, rules *Rules, minImprove float64) bool {
	if a == nil || b == nil || a.Result == nil || a.Score < 0 {
		return false
	}
	ka, kb := rankOfAttempt(rules, a), rankOfAttempt(rules, b)
	if ka.OKGroups != kb.OKGroups {
		return ka.OKGroups > kb.OKGroups
	}
	if ka.Score > kb.Score+minImprove {
		return true
	}
	if ka.Score == kb.Score {
		return zapret.CompareRank(ka, kb) > 0
	}
	return false
}
