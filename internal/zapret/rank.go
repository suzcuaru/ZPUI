package zapret

// Ранжирование кандидатов подбора (R5): сначала число работающих групп
// (ok), затем балл, затем рабочая видео-проба против упавшей. Чистая
// функция — выбор лучшего и тесты не зависят от движка/сети.

// RankKey — ключ сравнения одного кандидата.
type RankKey struct {
	OKGroups     int
	Score        float64
	VideoChecked bool
	VideoOK      bool
}

// CompareRank: >0 — a выше b, <0 — ниже, 0 — равны.
func CompareRank(a, b RankKey) int {
	if a.OKGroups != b.OKGroups {
		return cmpInt(a.OKGroups, b.OKGroups)
	}
	if a.Score != b.Score {
		return cmpFloat(a.Score, b.Score)
	}
	return cmpInt(videoRank(a), videoRank(b))
}

// videoRank: рабочая проба 1, не состоявшаяся 0, упавшая -1. Упавшая не
// может обойти рабочую, несостоявшаяся не штрафуется.
func videoRank(k RankKey) int {
	if !k.VideoChecked {
		return 0
	}
	if k.VideoOK {
		return 1
	}
	return -1
}

func cmpInt(a, b int) int {
	switch {
	case a > b:
		return 1
	case a < b:
		return -1
	}
	return 0
}

func cmpFloat(a, b float64) int {
	switch {
	case a > b:
		return 1
	case a < b:
		return -1
	}
	return 0
}
