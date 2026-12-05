package isp

import (
	"fmt"
	"sync"
	"time"

	"zpui/internal/database"
	"zpui/internal/power"
)

type OperatorChange struct {
	OldKey  string
	OldName string
	NewKey  string
	NewName string
	Op      *Operator
}

type LogFunc func(category, msg string)

// retryInterval — повтор неудачного детекта (до первого успеха).
const retryInterval = 12 * time.Minute

type Monitor struct {
	log           LogFunc
	checkInterval time.Duration
	onChange      func(OperatorChange)
	stopCh        chan struct{}

	mu         sync.Mutex
	currentKey string
	lastOK     bool      // успех последнего детекта (для ретрай-интервала)
	lastGood   *Operator // кэш последнего успешного определения

	unknownStreak int    // подряд идущие такты без определения (глушит спам логов)
	pendingKey    string // ожидающая подтверждения смена real→real
	pendingStreak int
}

// detectOperator — точка подмены в тестах.
var detectOperator = DetectOperator

func NewMonitor(log LogFunc, checkInterval time.Duration, onChange func(OperatorChange)) *Monitor {
	return &Monitor{
		log:           log,
		checkInterval: checkInterval,
		onChange:      onChange,
		stopCh:        make(chan struct{}),
	}
}

func (m *Monitor) Start() {
	m.detectAndSave()

	for {
		m.mu.Lock()
		wait := m.checkInterval
		if !m.lastOK {
			wait = retryInterval
		}
		m.mu.Unlock()
		// Экономный режим растягивает опрос: каждый тик — внешние запросы.
		interval := power.Stretch(wait)
		select {
		case <-m.stopCh:
			return
		case <-time.After(interval):
			// Экономный режим уровня 3: внешние запросы приостановлены.
			if power.ServicesPaused() {
				continue
			}
			m.detectAndSave()
		}
	}
}

func (m *Monitor) Stop() {
	close(m.stopCh)
}

// detectAndSave — один цикл определения. Возвращает успех: частичные данные
// и сетевые сбои — не успех (ретрай через retryInterval), полная неудача
// без кэша успеха и без текущего реального оператора деградирует в Unknown
// (легаси-механика миграции стратегий на чистой системе).
func (m *Monitor) detectAndSave() bool {
	op, err := detectOperator()
	if err != nil {
		m.log("isp", "detect failed: "+err.Error())
		m.setLastOK(false)
		return false
	}

	// Частичные данные (нет имени оператора) — не пишем в БД и не
	// затираем последнего успеха: ретраим.
	if op.Key == "" && op.Name == "" && op.ISP == "" {
		m.log("isp", fmt.Sprintf("detect incomplete (ip=%s asn=%s) — keeping previous, retry scheduled", op.IP, op.ASN))
		m.setLastOK(false)
		return false
	}

	cur, _ := database.GetCurrentOperator()
	oldKey := ""
	oldName := ""
	if cur != nil {
		oldKey = cur.OperatorKey
		oldName = cur.OperatorName
	}

	if op.Key == "unknown" {
		// Unknown — «не смогли определить», а не оператор: текущего реального
		// не затираем (ни кэшем, ни записью в БД), смену не фиксируем —
		// иначе провайдеры с заблокированным UDP:53 дают churn real↔unknown.
		keepReal := false
		keepName := ""
		m.mu.Lock()
		if m.lastGood != nil && m.lastGood.Key != "unknown" {
			keepReal = true
			keepName = m.lastGood.Name
		}
		m.mu.Unlock()
		if !keepReal && oldKey != "" && oldKey != "unknown" {
			keepReal = true
			keepName = oldName
		}
		if keepReal {
			m.noteUnknown(keepName)
			m.setLastOK(false)
			return false
		}
		// Чистая система (или unknown уже записан): легаси-путь — фиксируем
		// unknown, чтобы первый реальный детект смигрировал его стратегии
		// (MigrateUnknownOperatorStrategies).
		m.noteUnknown("")
	} else {
		m.noteRecovered(op)
	}

	// Одна физическая сеть у разных geo-IP источников зовётся по-разному
	// («PJSC Rostelecom» / «Rostelecom networks» / «Ivtelecom» — у всех один
	// ASN): без привязки к ASN ключ оператора прыгал между вариантами, теряя
	// историю автотестов и серверные рейтинги. Каноничный ключ — самый старый
	// с этим ASN; имя тоже остаётся прежним, чтобы футер не мигал. Свежий
	// вариант имени никуда не теряется — оператор_info хранит историю.
	if op.ASN != "" {
		if canon, aliases, err := database.ResolveOperatorByASN(op.ASN); err == nil && canon != "" {
			if canon != op.Key {
				if info, _ := database.GetOperatorInfo(canon); info != nil && info.Name != "" {
					op.Key = canon
					op.Name = info.Name
				}
			}
			if len(aliases) > 0 {
				if n, err := database.MergeOperatorStrategies(aliases, canon); err == nil && n > 0 {
					m.log("isp", fmt.Sprintf("merged %d autoselect rows from %d alias keys into %s", n, len(aliases), canon))
				}
			}
		}
	}

	now := time.Now()
	err = database.UpsertOperatorInfo(&database.OperatorInfo{
		Key:       op.Key,
		Name:      op.Name,
		ISP:       op.ISP,
		ASN:       op.ASN,
		City:      op.City,
		Org:       op.Org,
		FirstSeen: now,
		LastSeen:  now,
	})
	if err != nil {
		m.log("isp", "upsert operator info failed: "+err.Error())
	}

	// Смена real→real засчитывается после двух подряд одинаковых детектов:
	// пограничные сети дают одноразовые прыжки, и службу/тосты дёргать рано.
	// unknown→real (первый реальный) и первое определение — без ожидания.
	if oldKey != "" && oldKey != "unknown" && oldKey != op.Key {
		confirmed, firstSight := m.confirmChange(op.Key)
		if firstSight {
			m.log("isp", fmt.Sprintf("operator change %s -> %s detected (1/2) — awaiting confirmation", oldName, op.Name))
		}
		if !confirmed {
			m.mu.Lock()
			m.lastGood = op
			m.lastOK = true
			m.mu.Unlock()
			return true
		}
	} else if cancelled := m.cancelPending(op.Key); cancelled {
		m.log("isp", fmt.Sprintf("operator change not confirmed — staying with %s", oldName))
	}

	if n, err := database.MigrateUnknownOperatorStrategies(op.Key); err == nil && n > 0 {
		m.log("isp", fmt.Sprintf("migrated %d autoselect rows from unknown operator", n))
	}

	// Стратегия оператора (ручной выбор или «лучшая» из подбора, см.
	// SetCurrentOperator в zapret/strategy.go) переживает фоновый детект:
	// пустая строка здесь затирала её каждые 60 секунд. Сбрасываем только
	// при реальной смене оператора — новая сеть начинается с чистого листа.
	keepStrategy := ""
	if oldKey != "" && oldKey == op.Key {
		keepStrategy = cur.Strategy
	}
	database.SetCurrentOperator(op.Key, op.Name, keepStrategy)

	if oldKey != "" && oldKey != op.Key {
		m.log("isp", fmt.Sprintf("operator changed: %s -> %s", oldName, op.Name))
		if m.onChange != nil {
			m.onChange(OperatorChange{
				OldKey:  oldKey,
				OldName: oldName,
				NewKey:  op.Key,
				NewName: op.Name,
				Op:      op,
			})
		}
	} else if oldKey == "" {
		m.log("isp", "operator detected: "+op.Name)
		if m.onChange != nil {
			m.onChange(OperatorChange{
				OldKey:  "",
				OldName: "",
				NewKey:  op.Key,
				NewName: op.Name,
				Op:      op,
			})
		}
	}

	m.mu.Lock()
	m.currentKey = op.Key
	m.lastGood = op
	m.lastOK = op.Key != "unknown"
	m.mu.Unlock()
	return op.Key != "unknown"
}

// noteUnknown — вход/пребывание в unknown: лог один раз на серию неудач,
// последующие такты молчат (спам «detect failed» каждые 12 минут не нужен).
func (m *Monitor) noteUnknown(keepName string) {
	m.mu.Lock()
	first := m.unknownStreak == 0
	m.unknownStreak++
	m.mu.Unlock()
	if !first {
		return
	}
	if keepName != "" {
		m.log("isp", "detect failed (all providers) — keeping operator \""+keepName+"\", retry scheduled")
		return
	}
	m.log("isp", "detect failed: no data from providers")
}

// noteRecovered — выход из серии unknown: один Info-лог.
func (m *Monitor) noteRecovered(op *Operator) {
	m.mu.Lock()
	had := m.unknownStreak
	m.unknownStreak = 0
	m.mu.Unlock()
	if had > 0 {
		m.log("isp", fmt.Sprintf("operator detection recovered after %d failed attempts: %s", had, op.Name))
	}
}

// confirmChange — streak смены real→real: два подряд одинаковых NewKey.
// Первый визит только фиксируется, второй подтверждает.
func (m *Monitor) confirmChange(newKey string) (confirmed, firstSight bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pendingKey != newKey {
		m.pendingKey = newKey
		m.pendingStreak = 1
		return false, true
	}
	m.pendingStreak++
	if m.pendingStreak < 2 {
		return false, false
	}
	m.pendingKey, m.pendingStreak = "", 0
	return true, false
}

// cancelPending — сброс ожидающей смены (детект вернул прежнего оператора
// или текущего без смены). Возвращает true, если была незавершённая смена.
func (m *Monitor) cancelPending(sameKey string) bool {
	m.mu.Lock()
	had := m.pendingKey != "" && m.pendingKey != sameKey
	m.pendingKey, m.pendingStreak = "", 0
	m.mu.Unlock()
	return had
}

func (m *Monitor) setLastOK(ok bool) {
	m.mu.Lock()
	m.lastOK = ok
	m.mu.Unlock()
}

func (m *Monitor) GetCurrentKey() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.currentKey
}

func DetectOnce() (*Operator, error) {
	return DetectOperator()
}
