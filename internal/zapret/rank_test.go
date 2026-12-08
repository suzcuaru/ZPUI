package zapret

import "testing"

// A1: больше ok-групп важнее балла; при равенстве групп и балла рабочая
// видео-проба выше упавшей, а упавшая не обходит несостоявшуюся.
func TestCompareRank(t *testing.T) {
	cases := []struct {
		name string
		a, b RankKey
		want int
	}{
		{
			"more groups wins even with lower score",
			RankKey{OKGroups: 2, Score: 50},
			RankKey{OKGroups: 1, Score: 90},
			1,
		},
		{
			"score breaks group tie",
			RankKey{OKGroups: 1, Score: 80},
			RankKey{OKGroups: 1, Score: 70},
			1,
		},
		{
			"working video beats failed video",
			RankKey{OKGroups: 1, Score: 80, VideoChecked: true, VideoOK: true},
			RankKey{OKGroups: 1, Score: 80, VideoChecked: true},
			1,
		},
		{
			"failed video does not beat unchecked",
			RankKey{OKGroups: 1, Score: 80, VideoChecked: true},
			RankKey{OKGroups: 1, Score: 80},
			-1,
		},
		{
			"unchecked video is neutral",
			RankKey{OKGroups: 1, Score: 80},
			RankKey{OKGroups: 1, Score: 80},
			0,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := CompareRank(c.a, c.b); got != c.want {
				t.Fatalf("CompareRank = %d, want %d", got, c.want)
			}
			if got := CompareRank(c.b, c.a); got != -c.want {
				t.Fatalf("CompareRank reversed = %d, want %d (antisymmetry)", got, -c.want)
			}
		})
	}
}
