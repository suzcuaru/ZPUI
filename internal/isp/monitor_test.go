package isp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"zpui/internal/database"
)

// TestMain инициализирует общую БД один раз на весь пакет и гарантированно
// закрывает её до удаления каталога — иначе Windows не сможет удалить test.db,
// удерживаемый открытым соединением.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "isp-test-db")
	if err != nil {
		panic(err)
	}
	if err := database.Init(filepath.Join(dir, "test.db")); err != nil {
		os.RemoveAll(dir)
		panic(err)
	}
	code := m.Run()
	database.Close()
	os.RemoveAll(dir)
	os.Exit(code)
}

// initTestDB — БД уже инициализирована в TestMain; хелпер оставлен для
// читаемости в местах, где тест явно отмечает зависимость от БД.
func initTestDB(t *testing.T) {
	t.Helper()
}

func clearOperatorTables(t *testing.T) {
	t.Helper()
	_, err := database.DB().Exec(`DELETE FROM current_operator; DELETE FROM operator_info;`)
	if err != nil {
		t.Fatalf("clear tables: %v", err)
	}
}

func useFailingClient(t *testing.T) {
	t.Helper()
	orig := client
	client = newFailingClient()
	origWhois := whoisFallback
	whoisFallback = func(string) *Operator { return nil }
	t.Cleanup(func() {
		client = orig
		whoisFallback = origWhois
	})
}

// stubDetectSeq подменяет детектор последовательностью операторов: каждый
// вызов detectAndSave расходует один элемент, после исчерпания повторяется
// последний.
func stubDetectSeq(t *testing.T, ops ...*Operator) {
	t.Helper()
	orig := detectOperator
	i := 0
	detectOperator = func() (*Operator, error) {
		if i < len(ops) {
			o := ops[i]
			i++
			return o, nil
		}
		return ops[len(ops)-1], nil
	}
	t.Cleanup(func() { detectOperator = orig })
}

func testOp(key, name string) *Operator {
	return &Operator{Key: key, Name: name, ISP: name}
}

func collectLogs() (LogFunc, *[]string) {
	var logs []string
	return func(cat, msg string) { logs = append(logs, cat+": "+msg) }, &logs
}

func TestNewMonitor_GetCurrentKey(t *testing.T) {
	m := NewMonitor(func(string, string) {}, time.Second, nil)
	if m == nil {
		t.Fatal("nil monitor")
	}
	if m.GetCurrentKey() != "" {
		t.Errorf("fresh monitor key = %q, want empty", m.GetCurrentKey())
	}
	if m.checkInterval != time.Second {
		t.Errorf("checkInterval = %v, want %v", m.checkInterval, time.Second)
	}
}

func TestMonitor_Stop(t *testing.T) {
	m := NewMonitor(func(string, string) {}, time.Second, nil)
	m.Stop()
}

func TestDetectOnce_NoNetwork(t *testing.T) {
	useFailingClient(t)
	op, err := DetectOnce()
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if op.Key != "unknown" {
		t.Errorf("Key = %q, want unknown", op.Key)
	}
}

func TestDetectAndSave_FreshDetected(t *testing.T) {
	initTestDB(t)
	useFailingClient(t)
	clearOperatorTables(t)

	changed := false
	m := NewMonitor(func(cat, msg string) {
		if cat == "isp" && msg != "" {
			t.Logf("log: %s", msg)
		}
	}, time.Minute, func(c OperatorChange) {
		changed = true
		if c.NewKey != "unknown" {
			t.Errorf("NewKey = %q", c.NewKey)
		}
		if c.OldKey != "" {
			t.Errorf("OldKey = %q, want empty on fresh", c.OldKey)
		}
	})

	m.detectAndSave()

	if !changed {
		t.Error("expected onChange to fire on fresh detection")
	}
	if m.GetCurrentKey() != "unknown" {
		t.Errorf("current key = %q, want unknown", m.GetCurrentKey())
	}

	cur, err := database.GetCurrentOperator()
	if err != nil || cur == nil {
		t.Fatalf("current operator not persisted: %v", err)
	}
	if cur.OperatorKey != "unknown" {
		t.Errorf("db current key = %q", cur.OperatorKey)
	}
}

func TestDetectAndSave_NoChange(t *testing.T) {
	initTestDB(t)
	useFailingClient(t)
	clearOperatorTables(t)

	// Первый монитор засевает текущего оператора ("unknown"). Первичное
	// обнаружение легитимно вызывает onChange (см. TestDetectAndSave_FreshDetected),
	// поэтому callback здесь не проверяется.
	m := NewMonitor(func(string, string) {}, time.Minute, nil)
	m.detectAndSave()

	fired := false
	m2 := NewMonitor(func(string, string) {}, time.Minute, func(c OperatorChange) {
		fired = true
	})
	m2.detectAndSave()

	if fired {
		t.Error("onChange should not fire when operator unchanged")
	}
}

// Unknown — «не смогли определить», а не оператор: реального текущего он не
// затирает, событие смены не зождит, лог — один на входе в серию и один на
// выходе. Регрессия на churn real↔unknown при заблокированном UDP:53.
func TestDetectAndSave_UnknownKeepsRealOperator(t *testing.T) {
	initTestDB(t)
	clearOperatorTables(t)

	if err := database.SetCurrentOperator("prev-isp", "PreviousISP", ""); err != nil {
		t.Fatalf("seed current: %v", err)
	}

	log, logs := collectLogs()
	fired := false
	m := NewMonitor(log, time.Minute, func(c OperatorChange) { fired = true })

	stubDetectSeq(t, testOp("unknown", "Неизвестно"))
	m.detectAndSave()

	if fired {
		t.Error("unknown must not fire onChange over a real operator")
	}
	cur, err := database.GetCurrentOperator()
	if err != nil || cur == nil || cur.OperatorKey != "prev-isp" {
		t.Fatalf("real operator must stay in DB, got %+v (err %v)", cur, err)
	}
	if n := len(*logs); n != 1 {
		t.Fatalf("entering unknown: want 1 log line, got %d (%v)", n, *logs)
	}

	// Повторный неудачный такт — молча.
	stubDetectSeq(t, testOp("unknown", "Неизвестно"))
	m.detectAndSave()
	if n := len(*logs); n != 1 {
		t.Fatalf("staying in unknown must be silent, got %d logs (%v)", n, *logs)
	}

	// Возврат реального оператора — без смены, один лог восстановления.
	stubDetectSeq(t, testOp("prev-isp", "PreviousISP"))
	m.detectAndSave()
	if fired {
		t.Error("return to the same real operator is not a change")
	}
	cur, _ = database.GetCurrentOperator()
	if cur == nil || cur.OperatorKey != "prev-isp" {
		t.Fatalf("operator after recovery = %+v, want prev-isp", cur)
	}
	if n := len(*logs); n != 2 {
		t.Fatalf("recovery: want 1 more log line, got %d total (%v)", n, *logs)
	}
	if !contains("recovered", *logs) {
		t.Errorf("missing recovery log in %v", *logs)
	}
}

func contains(sub string, logs []string) bool {
	for _, l := range logs {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

// Смена real→real засчитывается после двух подряд одинаковых детектов;
// одноразовый прыжок и откат к текущему смену не подтверждают.
func TestDetectAndSave_ChangeNeedsTwoSightings(t *testing.T) {
	initTestDB(t)
	clearOperatorTables(t)

	if err := database.SetCurrentOperator("alpha", "Alpha", ""); err != nil {
		t.Fatalf("seed current: %v", err)
	}

	var changes []OperatorChange
	m := NewMonitor(func(string, string) {}, time.Minute, func(c OperatorChange) {
		changes = append(changes, c)
	})

	// 1-й визит beta — только фиксация.
	stubDetectSeq(t, testOp("beta", "Beta"))
	m.detectAndSave()
	if len(changes) != 0 {
		t.Fatalf("first sighting must not fire, got %v", changes)
	}
	if cur, _ := database.GetCurrentOperator(); cur.OperatorKey != "alpha" {
		t.Fatalf("first sighting must keep DB operator, got %s", cur.OperatorKey)
	}

	// 2-й подряд beta — подтверждение.
	stubDetectSeq(t, testOp("beta", "Beta"))
	m.detectAndSave()
	if len(changes) != 1 {
		t.Fatalf("second sighting must confirm, got %d changes", len(changes))
	}
	if c := changes[0]; c.OldKey != "alpha" || c.NewKey != "beta" {
		t.Fatalf("change = %v, want alpha->beta", c)
	}
	if cur, _ := database.GetCurrentOperator(); cur.OperatorKey != "beta" {
		t.Fatalf("confirmed operator = %s, want beta", cur.OperatorKey)
	}

	// Одноразовый прыжок на gamma не подтверждён.
	stubDetectSeq(t, testOp("gamma", "Gamma"))
	m.detectAndSave()
	if len(changes) != 1 {
		t.Fatalf("single sighting of gamma must not fire, got %d", len(changes))
	}

	// Откат к текущему оператору — смена отменяется.
	stubDetectSeq(t, testOp("beta", "Beta"))
	m.detectAndSave()
	if len(changes) != 1 {
		t.Fatalf("regression to current operator must not fire, got %d", len(changes))
	}
	if cur, _ := database.GetCurrentOperator(); cur.OperatorKey != "beta" {
		t.Fatalf("operator after regression = %s, want beta", cur.OperatorKey)
	}

	// gamma дважды подряд — подтверждённая смена beta->gamma.
	stubDetectSeq(t, testOp("gamma", "Gamma"), testOp("gamma", "Gamma"))
	m.detectAndSave()
	m.detectAndSave()
	if len(changes) != 2 {
		t.Fatalf("two consecutive gamma sightings must confirm, got %d", len(changes))
	}
	if c := changes[1]; c.OldKey != "beta" || c.NewKey != "gamma" {
		t.Fatalf("change = %v, want beta->gamma", c)
	}
	if cur, _ := database.GetCurrentOperator(); cur.OperatorKey != "gamma" {
		t.Fatalf("confirmed operator = %s, want gamma", cur.OperatorKey)
	}
}

func TestStart_Stop(t *testing.T) {
	initTestDB(t)
	useFailingClient(t)

	m := NewMonitor(func(string, string) {}, time.Hour, func(OperatorChange) {})

	done := make(chan struct{})
	go func() {
		defer close(done)
		m.Start()
	}()

	time.Sleep(150 * time.Millisecond)
	m.Stop()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Start did not return after Stop within 2s")
	}
}
