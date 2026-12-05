package app

import (
	"testing"
	"time"

	"zpui/internal/config"
	"zpui/internal/database"
)

// TestBucketSeries — история доступности сворачивается в равномерные бакеты
// (среднее), пустые бакеты — -1; чужие типы записей не попадают.
func TestBucketSeries(t *testing.T) {
	since := time.Now().Add(-24 * time.Hour)
	now := time.Now()
	recs := []database.AvailabilityRecord{
		{Type: "standard", Timestamp: now, Pct: 80},
		{Type: "standard", Timestamp: now, Pct: 60},
		{Type: "user", Timestamp: now, Pct: 100},
	}
	pts := bucketSeries(recs, "standard", since)
	if len(pts) != trayDashBuckets {
		t.Fatalf("len = %d", len(pts))
	}
	last := trayDashBuckets - 1
	if pts[last] != 70 {
		t.Fatalf("avg of last bucket = %v, want 70", pts[last])
	}
	if pts[0] != -1 {
		t.Fatalf("empty bucket = %v, want -1", pts[0])
	}
	if u := bucketSeries(recs, "user", since); u[last] != 100 {
		t.Fatalf("user series last = %v", u[last])
	}
	if e := emptySeries(); len(e) != trayDashBuckets || e[last] != -1 {
		t.Fatalf("emptySeries = %v", e)
	}
}

// TestTrayDnsService — выключенный DNS — статус off; включённый показывает
// имя первого активного провайдера.
func TestTrayDnsService(t *testing.T) {
	if svc := trayDnsService(config.XboxDnsConfig{}); svc.On {
		t.Fatal("disabled dns must be off")
	}
	provs := config.Providers()
	if len(provs) == 0 {
		t.Skip("no built-in dns providers")
	}
	cfg := config.XboxDnsConfig{Enabled: true, Providers: map[string]bool{provs[0].ID: true}}
	svc := trayDnsService(cfg)
	if !svc.On || svc.Detail != provs[0].Name {
		t.Fatalf("svc = %+v, want detail %q", svc, provs[0].Name)
	}
}
