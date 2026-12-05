package zapret

import (
	"testing"
	"time"
)

// Кривая скорости относительно измеренной базы: ≥85% базы — максимум,
// ≤20% — ноль, между — линейный спад, быстрее базы — не наказывается.
func TestNormSpeedRatio(t *testing.T) {
	cases := []struct {
		mbps, base, want float64
	}{
		{90, 100, 1},
		{85, 100, 1},
		{150, 100, 1},
		{80, 100, 60.0 / 65.0},
		{50, 100, 30.0 / 65.0},
		{20, 100, 0},
		{10, 100, 0},
	}
	for _, c := range cases {
		if got := normSpeedRatio(c.mbps, c.base); diff(got, c.want) {
			t.Errorf("normSpeedRatio(%v, %v) = %v, want %v", c.mbps, c.base, got, c.want)
		}
	}
	// Нет базы — прежняя абсолютная шкала (50 Мбит/с = максимум).
	if got := normSpeedRatio(50, 0); got != 1 {
		t.Errorf("no base: normSpeedRatio(50, 0) = %v, want 1", got)
	}
}

// Кривая пинга относительно базы: ≤1.15х — максимум, ≥3х — ноль, между — спад.
func TestNormPingRatio(t *testing.T) {
	cases := []struct {
		pingMs, base, want float64
	}{
		{30, 30, 1},
		{34, 30, 1},
		{45, 30, 1.5 / 1.85},
		{60, 30, 1.0 / 1.85},
		{90, 30, 0},
		{120, 30, 0},
	}
	for _, c := range cases {
		if got := normPingRatio(c.pingMs, c.base); diff(got, c.want) {
			t.Errorf("normPingRatio(%v, %v) = %v, want %v", c.pingMs, c.base, got, c.want)
		}
	}
	// Нет базы — прежняя абсолютная шкала (25 мс = максимум).
	if got := normPingRatio(25, 0); got != 1 {
		t.Errorf("no base: normPingRatio(25, 0) = %v, want 1", got)
	}
}

// Балл с измеренной базой (примеры: база 100 Мбит/с и 30 мс).
func TestScoreWeightedWithMeasuredBase(t *testing.T) {
	// Идеал на базе (весь канал, пинг как у прямого) — ровно 100.
	if got := ScoreWeightedWithMeasuredBase(100, 100, 30, 100, 100, 30); diff(got, 100) {
		t.Errorf("ideal on base = %v, want 100", got)
	}
	// Скорость при доступности 80% (вес скорости уехал из доступности:
	// 40+20+15 = 75 → 60): 90 из 100 — весь вес скорости (25) → 85;
	// 50 из 100 → 60 + 11.54; 20 из 100 → 60.
	full := ScoreWeightedWithMeasuredBase(80, -1, 0, 90, 100, 30)
	half := ScoreWeightedWithMeasuredBase(80, -1, 0, 50, 100, 30)
	zero := ScoreWeightedWithMeasuredBase(80, -1, 0, 20, 100, 30)
	if !(full > half && half > zero) {
		t.Errorf("speed ordering broken: %v / %v / %v", full, half, zero)
	}
	if diff(full-zero, 25) {
		t.Errorf("90/100 Mbps speed component = %v, want 25", full-zero)
	}
	if diff(half-zero, 25.0*30.0/65.0) {
		t.Errorf("50/100 Mbps speed component = %v, want ~11.54", half-zero)
	}
	if diff(zero-60, 0) {
		t.Errorf("20/100 Mbps total = %v, want 60 (no speed points)", zero)
	}
	// Быстрее базы — не наказывается: балл тот же, что у скорости ровно в базу.
	faster := ScoreWeightedWithMeasuredBase(80, -1, 0, 150, 100, 30)
	atBase := ScoreWeightedWithMeasuredBase(80, -1, 0, 100, 100, 30)
	if diff(faster, atBase) {
		t.Errorf("faster than base must not be penalized: %v vs %v", faster, atBase)
	}
	// Пинг при доступности 80% без замера скорости (вес доступности
	// 40+20+25 = 85 → 68): 34 мс на базе 30 — весь вес пинга (15) → 83;
	// 60 мс (2х) → 68 + 8.11; 90 мс (3х) → 68.
	pFull := ScoreWeightedWithMeasuredBase(80, -1, 34, 0, 100, 30)
	pHalf := ScoreWeightedWithMeasuredBase(80, -1, 60, 0, 100, 30)
	pZero := ScoreWeightedWithMeasuredBase(80, -1, 90, 0, 100, 30)
	if diff(pFull-pZero, 15) {
		t.Errorf("ping ratio 1.13 component = %v, want 15", pFull-pZero)
	}
	if diff(pHalf-68, 15.0/1.85) {
		t.Errorf("ping 2x base component = %v, want ~8.11", pHalf-68)
	}
	if diff(pZero-68, 0) {
		t.Errorf("ping 3x base must give zero ping component, got %v", pZero-68)
	}
	// Нет замеров — весь вес у доступности: 100% = 100.
	if got := ScoreWeightedWithMeasuredBase(100, -1, 0, 0, 100, 30); diff(got, 100) {
		t.Errorf("no measures = %v, want 100", got)
	}
	// Скорость влияет сильнее пинга: разрыв 20→90 Мбит/с (вес 25) больше
	// разрыва пинга 90→34 мс при той же базе (вес 15).
	speedSpan := full - zero
	pingSpan := pFull - pZero
	if speedSpan <= pingSpan {
		t.Errorf("speed must weigh more than ping: %v vs %v", speedSpan, pingSpan)
	}
}

// scoreFor: со свежей измеренной базой — кривая отношения, без/просроченной —
// прежняя формула ScoreWeightedWithBase (сохранённого базового замера в тестах
// нет — БД не открывается).
func TestScoreForPicksBase(t *testing.T) {
	m, _, _ := newTestManager(t)
	pct, keyPct := 80.0, -1.0
	// Без базы и без замеров: вес отсутствующих компонент у доступности
	// (0.8 × 100) → 80.
	fallback := m.scoreFor(pct, keyPct, 0, 0)
	if diff(fallback, 80) {
		t.Fatalf("no base: scoreFor = %v, want 80", fallback)
	}
	m.mu.Lock()
	m.baseMeasuredSpeed, m.baseMeasuredPing, m.baseMeasuredAt = 100, 30, time.Now()
	m.mu.Unlock()
	// Свежая база, замеров нет — те же 80 (отсутствие данных нейтрально).
	if got := m.scoreFor(pct, keyPct, 0, 0); diff(got, 80) {
		t.Fatalf("fresh base, no measures: scoreFor = %v, want 80", got)
	}
	// Свежая база: 90 Мбит/с из 100 (вес доступности 75 → 60) даёт +25 → 85.
	if got := m.scoreFor(pct, keyPct, 0, 90); diff(got, 85) {
		t.Fatalf("fresh base, 90/100 Mbps: scoreFor = %v, want 85", got)
	}
	// 40 Мбит/с из 100 — 30.8% веса скорости → 60 + 7.69 = 67.69.
	fresh40 := m.scoreFor(pct, keyPct, 0, 40)
	if diff(fresh40, 60+25.0*0.2/0.65) {
		t.Fatalf("fresh base, 40/100 Mbps: scoreFor = %v, want ~67.69", fresh40)
	}
	// Просроченная база (и сохранённой нет) — прежняя абсолютная шкала:
	// 40 Мбит/с из 50 → 60 + 19.9 = 79.9, выше, чем на кривой отношения.
	m.mu.Lock()
	m.baseMeasuredAt = time.Now().Add(-31 * time.Minute)
	m.mu.Unlock()
	expired40 := m.scoreFor(pct, keyPct, 0, 40)
	if diff(expired40, 60+25.0*39.0/49.0) {
		t.Fatalf("expired base: scoreFor = %v, want ~79.9 (old behavior)", expired40)
	}
	if !(expired40 > fresh40) {
		t.Fatalf("expired base must fall back to absolute scale: %v vs %v", expired40, fresh40)
	}
}

func diff(a, b float64) bool {
	return a < b-0.001 || a > b+0.001
}
