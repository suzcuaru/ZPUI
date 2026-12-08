package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Хранилище smart.json (спека 2026-12-07, R4–R6): единственный источник
// настроек конструктора SMART + реестр сборок стратегии + кэш снимка
// инвентаря файлов + сводка последнего прогона тюнера. Файл переживает
// обновление/переустановку приложения (pkginst.protectedUserRel); битый
// файл — дефолт и предупреждение (SmartFileWarning), не авария; запись
// атомарная (tmp + rename по образцу config.save).
//
// smart_dns и smart_auto остаются в config.json — это настройки приложения,
// а не память конструктора.

const SmartFileName = "smart.json"

// smartMaxBuilds — реестр сборок стратегии: не старше 50 последних.
const smartMaxBuilds = 50

// Причины записи сборки (реестр builds).
const (
	SmartBuildReasonManual = "manual" // принудительная пересборка пользователем
	SmartBuildReasonTuner  = "tuner"  // замер кандидата/финала тюнером
	SmartBuildReasonAuto   = "auto"   // перегенерация устаревшего файла
)

// SmartBuild — запись о сборке файла стратегии (паспорт + причина + конфиг).
type SmartBuild struct {
	ID        string      `json:"id"`
	CreatedAt string      `json:"created_at"`
	Operator  string      `json:"operator,omitempty"`
	ASN       string      `json:"asn,omitempty"`
	Hash      string      `json:"hash,omitempty"`
	Reason    string      `json:"reason,omitempty"`
	Config    SmartConfig `json:"config"`
}

// SmartBlobInfo — blob-файл bin/*.bin (роль по имени файла).
type SmartBlobInfo struct {
	Name     string `json:"name"`
	Role     string `json:"role"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
}

// SmartLuaInfo — lua-скрипт lua/*.lua с признаком «из дистрибутива».
type SmartLuaInfo struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
	Builtin  bool   `json:"builtin"`
}

// SmartListInfo — список lists/*.txt с kind и числом строк.
type SmartListInfo struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Size     int64  `json:"size"`
	Lines    int    `json:"lines"`
	Modified string `json:"modified"`
}

// SmartStrategyInfo — стратегия *.bat в корне папки движка.
type SmartStrategyInfo struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
}

// SmartInventory — снимок инвентаря файлов движка (кэш в smart.json).
type SmartInventory struct {
	ScannedAt  string              `json:"scanned_at,omitempty"`
	Blobs      []SmartBlobInfo     `json:"blobs,omitempty"`
	Lua        []SmartLuaInfo      `json:"lua,omitempty"`
	Lists      []SmartListInfo     `json:"lists,omitempty"`
	Strategies []SmartStrategyInfo `json:"strategies,omitempty"`
}

// Counts — счётчики по типам для снимка/панели.
func (inv *SmartInventory) Counts() map[string]int {
	c := map[string]int{"blob": 0, "lua": 0, "list": 0, "strategy": 0}
	if inv == nil {
		return c
	}
	c["blob"] = len(inv.Blobs)
	c["lua"] = len(inv.Lua)
	c["list"] = len(inv.Lists)
	c["strategy"] = len(inv.Strategies)
	return c
}

// SmartWaveInfo — честный итог одной волны тюнера (реальные замеры).
type SmartWaveInfo struct {
	Wave      int     `json:"wave"`
	Attempts  int     `json:"attempts"`
	BestScore float64 `json:"best_score"`
}

// SmartTuneLast — сводка последнего прогона тюнера (переживает перезапуск).
type SmartTuneLast struct {
	At          string          `json:"at,omitempty"`
	Reason      string          `json:"reason,omitempty"`
	ScoreBefore float64         `json:"score_before"`
	ScoreAfter  float64         `json:"score_after"`
	Improved    bool            `json:"improved"`
	Applied     bool            `json:"applied"`
	Waves       []SmartWaveInfo `json:"waves,omitempty"`
}

// SmartFile — корневая структура smart.json.
type SmartFile struct {
	Version   int             `json:"version"`
	Config    *SmartConfig    `json:"config,omitempty"`
	Builds    []SmartBuild    `json:"builds,omitempty"`
	Inventory *SmartInventory `json:"inventory,omitempty"`
	TunerLast *SmartTuneLast  `json:"tuner_last,omitempty"`
}

func (c *Config) smartPath() string {
	return filepath.Join(filepath.Dir(c.configPath), SmartFileName)
}

// ensureSmartFile — при старте: загрузить smart.json; нет файла — миграция
// секции smart из config.json (R5) или дефолт; битый файл — дефолт и
// предупреждение (R6). Вызывается из Load() до старта горутин.
func (c *Config) ensureSmartFile() {
	c.smartMu.Lock()
	defer c.smartMu.Unlock()
	c.ensureSmartFileLocked()
}

func (c *Config) ensureSmartFileLocked() {
	c.smartLoaded = true

	data, err := os.ReadFile(c.smartPath())
	switch {
	case err == nil:
		var sf SmartFile
		if json.Unmarshal(data, &sf) != nil || sf.Version <= 0 {
			c.smartWarning = "smart.json повреждён — применены настройки конструктора по умолчанию"
			c.smartState = &SmartFile{Version: 1, Config: c.legacySmartOrDefault()}
			return
		}
		c.smartState = &sf
	case os.IsNotExist(err):
		// Миграция: секция smart из config.json → smart.json, секция из
		// config.json удаляется сохранением.
		sf := &SmartFile{Version: 1, Config: c.legacySmartOrDefault()}
		c.smartState = sf
		c.smartMigrated = c.Smart != nil
		if err := c.saveSmartLocked(); err != nil {
			c.smartWarning = "smart.json не создан: " + err.Error()
			return
		}
		if c.smartMigrated {
			c.mu.Lock()
			c.Smart = nil
			c.mu.Unlock()
			_ = c.save()
		}
	default:
		c.smartWarning = "smart.json недоступен (" + err.Error() + ") — применены настройки по умолчанию"
		c.smartState = &SmartFile{Version: 1, Config: c.legacySmartOrDefault()}
	}
}

// legacySmartOrDefault — значение legacy-секции smart из config.json (ещё не
// очищено на момент миграции) либо дефолт.
func (c *Config) legacySmartOrDefault() *SmartConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.Smart != nil {
		v := *c.Smart
		return &v
	}
	d := DefaultSmartConfig()
	return &d
}

// SmartFileWarning — предупреждение последней загрузки smart.json (пусто —
// проблем не было). Приложение пишет его в журнал при старте.
func (c *Config) SmartFileWarning() string {
	c.smartMu.Lock()
	defer c.smartMu.Unlock()
	return c.smartWarning
}

// SmartFileMigrated — на этом запуске секция smart переехала из config.json.
func (c *Config) SmartFileMigrated() bool {
	c.smartMu.Lock()
	defer c.smartMu.Unlock()
	return c.smartMigrated
}

// loadSmartLocked — ленивая загрузка для тестов/прямых конструкций Config.
func (c *Config) loadSmartLocked() {
	if !c.smartLoaded {
		c.ensureSmartFile()
		return
	}
}

// saveSmartLocked — атомарная запись smart.json (tmp + rename с запасным
// путём, как config.save). smartMu должен быть взят.
func (c *Config) saveSmartLocked() error {
	if c.smartState == nil {
		c.smartState = &SmartFile{Version: 1}
	}
	c.smartState.Version = 1
	dir := filepath.Dir(c.smartPath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create dir: %w", err)
	}
	data, err := json.MarshalIndent(c.smartState, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal smart: %w", err)
	}
	tmp := c.smartPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("write smart tmp: %w", err)
	}
	if err := os.Rename(tmp, c.smartPath()); err != nil {
		_ = os.Remove(c.smartPath())
		if err2 := os.Rename(tmp, c.smartPath()); err2 != nil {
			_ = os.Remove(tmp)
			return fmt.Errorf("replace smart: %w", err2)
		}
	}
	return nil
}

// smartConfig — конфиг конструктора из хранилища (nil-секция — дефолт).
func (c *Config) smartConfig() SmartConfig {
	c.smartMu.Lock()
	defer c.smartMu.Unlock()
	c.loadSmartLocked()
	if c.smartState == nil || c.smartState.Config == nil {
		return DefaultSmartConfig()
	}
	return *c.smartState.Config
}

// setSmartConfig — сохранить конфиг конструктора в smart.json (валидация —
// на вызывающем SetSmartConfig).
func (c *Config) setSmartConfig(sc SmartConfig) error {
	c.smartMu.Lock()
	defer c.smartMu.Unlock()
	c.loadSmartLocked()
	if c.smartState == nil {
		c.smartState = &SmartFile{Version: 1}
	}
	c.smartState.Config = &sc
	return c.saveSmartLocked()
}

// AddSmartBuild — добавить сборку в реестр (новые сверху, лимит 50).
func (c *Config) AddSmartBuild(b SmartBuild) error {
	c.smartMu.Lock()
	defer c.smartMu.Unlock()
	c.loadSmartLocked()
	if c.smartState == nil {
		c.smartState = &SmartFile{Version: 1}
	}
	c.smartState.Builds = append([]SmartBuild{b}, c.smartState.Builds...)
	if len(c.smartState.Builds) > smartMaxBuilds {
		c.smartState.Builds = c.smartState.Builds[:smartMaxBuilds]
	}
	return c.saveSmartLocked()
}

// SmartBuilds — реестр сборок (копия).
func (c *Config) SmartBuilds() []SmartBuild {
	c.smartMu.Lock()
	defer c.smartMu.Unlock()
	c.loadSmartLocked()
	if c.smartState == nil || len(c.smartState.Builds) == 0 {
		return []SmartBuild{}
	}
	out := make([]SmartBuild, len(c.smartState.Builds))
	copy(out, c.smartState.Builds)
	return out
}

// SetSmartInventory — сохранить снимок инвентаря.
func (c *Config) SetSmartInventory(inv SmartInventory) error {
	c.smartMu.Lock()
	defer c.smartMu.Unlock()
	c.loadSmartLocked()
	if c.smartState == nil {
		c.smartState = &SmartFile{Version: 1}
	}
	c.smartState.Inventory = &inv
	return c.saveSmartLocked()
}

// SmartInventoryCached — снимок инвентаря из кэша; сканов ещё не было — nil.
func (c *Config) SmartInventoryCached() *SmartInventory {
	c.smartMu.Lock()
	defer c.smartMu.Unlock()
	c.loadSmartLocked()
	if c.smartState == nil {
		return nil
	}
	return c.smartState.Inventory
}

// SetSmartTuneLast — сохранить сводку последнего прогона тюнера.
func (c *Config) SetSmartTuneLast(t SmartTuneLast) error {
	c.smartMu.Lock()
	defer c.smartMu.Unlock()
	c.loadSmartLocked()
	if c.smartState == nil {
		c.smartState = &SmartFile{Version: 1}
	}
	c.smartState.TunerLast = &t
	return c.saveSmartLocked()
}

// SmartTuneLastResult — сводка последнего прогона; тюнер не запускался — nil.
func (c *Config) SmartTuneLastResult() *SmartTuneLast {
	c.smartMu.Lock()
	defer c.smartMu.Unlock()
	c.loadSmartLocked()
	if c.smartState == nil {
		return nil
	}
	return c.smartState.TunerLast
}
