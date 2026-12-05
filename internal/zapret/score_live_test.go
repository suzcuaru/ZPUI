package zapret

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"zpui/internal/database"
)

// Глобальная БД тест-бинарника living вне t.TempDir: синглтон database.Init
// держит файл открытым, и очистка TempDir на Windows падает на занятом файле.
var liveDBOnce bool

func initLiveScoreDB(t *testing.T) {
	t.Helper()
	if liveDBOnce {
		return
	}
	dir, err := os.MkdirTemp("", "zpui-live-score-tests")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	if err := database.Init(filepath.Join(dir, "live-score.db")); err != nil {
		t.Fatalf("db init: %v", err)
	}
	liveDBOnce = true
}

func liveScoreOp(t *testing.T, name string) string {
	t.Helper()
	op := fmt.Sprintf("op-live-%s-%d", name, time.Now().UnixNano())
	if err := database.SetCurrentOperator(op, "Test ISP", ""); err != nil {
		t.Fatalf("set operator: %v", err)
	}
	return op
}

func liveScoreRaw(t *testing.T, op, strategy string) ([]testResultData, string) {
	t.Helper()
	raw, err := database.GetOperatorStrategyResults(op, strategy)
	if err != nil {
		t.Fatalf("get results: %v", err)
	}
	var rs []testResultData
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &rs); err != nil {
			t.Fatalf("stored json broken: %v", err)
		}
	}
	return rs, raw
}

// UpdateLiveScore: append при отсутствии live-записи (наследует Yandex*/Base*),
// update-in-place при повторных вызовах (JSON не растёт), троттлинг без
// изменений, no-op без реальной записи, ScoreFromStoredResults видит свежую
// доступность при сохранённых speed/ping.
func TestUpdateLiveScore(t *testing.T) {
	initLiveScoreDB(t)
	m := &Manager{log: testLog}
	op := liveScoreOp(t, "main")
	strategy := "general (ALT13).bat"

	// Нет ни строки, ни реальной записи — no-op без ошибки, JSON не создаётся.
	if err := m.UpdateLiveScore(strategy, 30, 34, 15, 17); err != nil {
		t.Fatalf("no-op on empty: %v", err)
	}
	if raw, _ := database.GetOperatorStrategyResults(op, strategy); raw != "" {
		t.Fatalf("empty row must stay empty, got %q", raw)
	}

	// Реальный прогон: запись с замерами Яндекса и базой канала.
	run := testResultData{
		Strategy: strategy, Ok: 30, Total: 34, KeyOk: 16, KeyTotal: 17,
		YandexPingMs: 42, YandexSpeedMbps: 88.5,
		BaseSpeedMbps: 200, BasePingMs: 30,
	}
	runJSON, _ := json.Marshal([]testResultData{run})
	if err := database.SaveOperatorStrategy(op, strategy, string(runJSON)); err != nil {
		t.Fatalf("save run: %v", err)
	}

	// Первый live-вызов — append: новая запись со Status=live и новыми счётчиками.
	if err := m.UpdateLiveScore(strategy, 28, 34, 14, 17); err != nil {
		t.Fatalf("append: %v", err)
	}
	rs, raw := liveScoreRaw(t, op, strategy)
	if len(rs) != 2 {
		t.Fatalf("after append want 2 records, got %d", len(rs))
	}
	live := rs[1]
	if rs[0].Status != "" || rs[0].Ok != 30 {
		t.Fatalf("real record must stay intact: %+v", rs[0])
	}
	if live.Status != liveScoreStatus || live.Ok != 28 || live.Total != 34 || live.KeyOk != 14 || live.KeyTotal != 17 {
		t.Fatalf("live record wrong: %+v", live)
	}
	if live.YandexPingMs != 42 || live.YandexSpeedMbps != 88.5 || live.BaseSpeedMbps != 200 || live.BasePingMs != 30 {
		t.Fatalf("live record must inherit yandex/base: %+v", live)
	}

	// Читатель балла: свежая доступность, сохранённые скорость/пинг.
	info, ok := m.ScoreFromStoredResults(raw, strategy)
	if !ok {
		t.Fatal("ScoreFromStoredResults must read live record")
	}
	wantPct := 28.0 / 34.0 * 100
	if info.Availability < wantPct-0.01 || info.Availability > wantPct+0.01 {
		t.Fatalf("availability = %v, want %v", info.Availability, wantPct)
	}
	if info.SpeedMbps != 88.5 || info.PingMs != 42 {
		t.Fatalf("speed/ping must stay inherited: %+v", info)
	}

	// Повторный вызов с новыми значениями — in place: записей по-прежнему две,
	// живая обновилась, реальная не тронута.
	if err := m.UpdateLiveScore(strategy, 20, 34, 10, 17); err != nil {
		t.Fatalf("update in place: %v", err)
	}
	rs, _ = liveScoreRaw(t, op, strategy)
	if len(rs) != 2 {
		t.Fatalf("repeated calls must not grow json: %d records", len(rs))
	}
	if rs[1].Ok != 20 || rs[1].KeyOk != 10 || rs[0].Ok != 30 {
		t.Fatalf("in-place update wrong: %+v", rs)
	}

	// Троттлинг: те же значения — JSON не меняется вовсе.
	_, before := liveScoreRaw(t, op, strategy)
	if err := m.UpdateLiveScore(strategy, 20, 34, 10, 17); err != nil {
		t.Fatalf("throttled call: %v", err)
	}
	_, after := liveScoreRaw(t, op, strategy)
	if before != after {
		t.Fatal("unchanged values must not rewrite json")
	}

	// Ключевых в такте нет (keyTotal=0) — Key* live-записи сохраняются.
	if err := m.UpdateLiveScore(strategy, 25, 34, 0, 0); err != nil {
		t.Fatalf("no key data: %v", err)
	}
	rs, _ = liveScoreRaw(t, op, strategy)
	if rs[1].KeyOk != 10 || rs[1].KeyTotal != 17 {
		t.Fatalf("key data must be kept when tick has none: %+v", rs[1])
	}
}

// Append при отсутствии ключевых в такте: Key* наследуются от реальной записи.
func TestUpdateLiveScoreInheritKeysOnAppend(t *testing.T) {
	initLiveScoreDB(t)
	m := &Manager{log: testLog}
	op := liveScoreOp(t, "keys")
	strategy := "ALT14.bat"
	run := testResultData{Strategy: strategy, Ok: 30, Total: 34, KeyOk: 16, KeyTotal: 17, YandexPingMs: 50}
	runJSON, _ := json.Marshal([]testResultData{run})
	if err := database.SaveOperatorStrategy(op, strategy, string(runJSON)); err != nil {
		t.Fatalf("save run: %v", err)
	}
	if err := m.UpdateLiveScore(strategy, 34, 34, 0, 0); err != nil {
		t.Fatalf("update: %v", err)
	}
	rs, _ := liveScoreRaw(t, op, strategy)
	if len(rs) != 2 {
		t.Fatalf("want 2 records, got %d", len(rs))
	}
	if rs[1].KeyOk != 16 || rs[1].KeyTotal != 17 {
		t.Fatalf("live record must inherit keys on append: %+v", rs[1])
	}

	// Чужая стратегия в том же JSON не трогается и её live не перехватывается.
	other := testResultData{Strategy: "other.bat", Ok: 10, Total: 20, Status: liveScoreStatus}
	all := append(rs, other)
	allJSON, _ := json.Marshal(all)
	if err := database.SetOperatorStrategyAutoTestResults(op, strategy, string(allJSON)); err != nil {
		t.Fatalf("seed other: %v", err)
	}
	if err := m.UpdateLiveScore(strategy, 33, 34, 17, 17); err != nil {
		t.Fatalf("update with foreign live: %v", err)
	}
	rs, _ = liveScoreRaw(t, op, strategy)
	if len(rs) != 3 {
		t.Fatalf("foreign live record must not be reused: %d records", len(rs))
	}
	if rs[1].Ok != 33 || rs[2].Ok != 10 || rs[2].Strategy != "other.bat" {
		t.Fatalf("strategy match broken: %+v", rs)
	}
}
