package zapret

import (
	"context"
	"testing"
	"time"
)

// Строгая верификация в тестовом окружении (службы zapret нет — ветка
// fallback'а на config): config совпадает — подтверждение, не совпадает —
// отказ. На машине с установленной службой ветка недетерминирована — пропуск.
func TestVerifyStrategyAppliedStrict(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	if m.isServiceRunning() {
		t.Skip("real zapret service present — strict config branch not testable")
	}
	const want = "general (T1).bat"
	if err := cfg.SetCurrentStrategy(want); err != nil {
		t.Fatal(err)
	}
	if !m.verifyStrategyAppliedStrict(want) {
		t.Fatal("config matches — strict must confirm")
	}
	if err := cfg.SetCurrentStrategy("general (T2).bat"); err != nil {
		t.Fatal(err)
	}
	if m.verifyStrategyAppliedStrict(want) {
		t.Fatal("config differs — strict must reject")
	}
}

// waitStrategyAppliedStrict уважает бюджет ctx: замена «никогда не
// подтверждается» — false по исчерпании, без зависания.
func TestWaitStrategyAppliedStrictBudget(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	if m.isServiceRunning() {
		t.Skip("real zapret service present — strict config branch not testable")
	}
	if err := cfg.SetCurrentStrategy("general (T2).bat"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	start := time.Now()
	if m.waitStrategyAppliedStrict("general (T1).bat", ctx) {
		t.Fatal("never-matching strategy must fail after budget")
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Fatalf("wait must respect ctx budget, took %v", d)
	}
}

// Совпадение подтверждается сразу, без лишнего ожидания.
func TestWaitStrategyAppliedStrictImmediate(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	if m.isServiceRunning() {
		t.Skip("real zapret service present — strict config branch not testable")
	}
	const want = "general (T1).bat"
	if err := cfg.SetCurrentStrategy(want); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if !m.waitStrategyAppliedStrict(want, ctx) {
		t.Fatal("matching strategy must be confirmed immediately")
	}
}
