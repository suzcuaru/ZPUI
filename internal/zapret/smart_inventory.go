package zapret

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"zpui/internal/config"
)

// Инвентаризация файлов движка (спека 2026-12-07, R7–R9): bin/*.bin (роли
// по имени), lua/*.lua (признак «из дистрибутива»), lists/*.txt (kind и
// число строк), *.bat в корне папки движка — кроме собственных артефактов
// ZPUI. Только zapret2 (на zapret1 — пустой инвентарь, available:false).
// Результат кэшируется в smart.json (секция inventory); скан при старте —
// фоном после готовности UI, пересканирование — по кнопке и после
// установки/обновления движка.

// Собственные артефакты ZPUI в инвентарь не попадают.
func smartArtifactExcluded(rel string) bool {
	switch rel {
	case customStrategyFile: // general (ZPUI SMART).bat
		return true
	case "smart-mismatch.log":
		return true
	case "list-exclude-system.txt":
		return true
	}
	return strings.HasPrefix(rel, "ipset-mode-")
}

// classifyListKind — kind списка: ipset / exclude / user / list.
func classifyListKind(name string) string {
	switch {
	case strings.HasPrefix(name, "ipset-"):
		return "ipset"
	case strings.Contains(name, "exclude"):
		return "exclude"
	case strings.Contains(name, "user"):
		return "user"
	default:
		return "list"
	}
}

// countFileLines — число строк файла (построчное чтение, списки бывают
// сотни тысяч строк — целиком в память не читаем).
func countFileLines(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	n := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		n++
	}
	return n
}

func modTimeISO(info os.FileInfo) string {
	if info == nil {
		return ""
	}
	return info.ModTime().Format(time.RFC3339)
}

// ScanInventory — просканировать папку движка и сохранить снимок в smart.json.
// Не zapret2 — пустой инвентарь (available в ответе отдаёт app-слой).
// Отсутствующие папки — пустые списки без ошибки (R7).
func (m *Manager) ScanInventory() config.SmartInventory {
	inv := config.SmartInventory{ScannedAt: time.Now().Format(time.RFC3339)}
	if !engineIsNext(m.cfg) {
		return inv
	}
	root := m.cfg.GetZapretPath()

	// bin/*.bin — роли по имени (R9).
	if entries, err := os.ReadDir(filepath.Join(root, "bin")); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".bin") {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			inv.Blobs = append(inv.Blobs, config.SmartBlobInfo{
				Name:     e.Name(),
				Role:     smartBlobRole(e.Name()),
				Size:     info.Size(),
				Modified: modTimeISO(info),
			})
		}
	}
	sort.Slice(inv.Blobs, func(i, j int) bool { return inv.Blobs[i].Name < inv.Blobs[j].Name })

	// lua/*.lua — признак «из дистрибутива» по builtinLuaFiles.
	if entries, err := os.ReadDir(filepath.Join(root, LuaDirName)); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".lua") {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			inv.Lua = append(inv.Lua, config.SmartLuaInfo{
				Name:     e.Name(),
				Size:     info.Size(),
				Modified: modTimeISO(info),
				Builtin:  builtinLuaFiles[e.Name()],
			})
		}
	}
	sort.Slice(inv.Lua, func(i, j int) bool { return inv.Lua[i].Name < inv.Lua[j].Name })

	// lists/*.txt — kind и число строк.
	if entries, err := os.ReadDir(filepath.Join(root, "lists")); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".txt") || smartArtifactExcluded(e.Name()) {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			inv.Lists = append(inv.Lists, config.SmartListInfo{
				Name:     e.Name(),
				Kind:     classifyListKind(e.Name()),
				Size:     info.Size(),
				Lines:    countFileLines(filepath.Join(root, "lists", e.Name())),
				Modified: modTimeISO(info),
			})
		}
	}
	sort.Slice(inv.Lists, func(i, j int) bool { return inv.Lists[i].Name < inv.Lists[j].Name })

	// *.bat в корне папки движка — стратегии и service.bat.
	if entries, err := os.ReadDir(root); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".bat") || smartArtifactExcluded(e.Name()) {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			inv.Strategies = append(inv.Strategies, config.SmartStrategyInfo{
				Name:     e.Name(),
				Size:     info.Size(),
				Modified: modTimeISO(info),
			})
		}
	}
	sort.Slice(inv.Strategies, func(i, j int) bool { return inv.Strategies[i].Name < inv.Strategies[j].Name })

	_ = m.cfg.SetSmartInventory(inv)
	return inv
}

// SmartInventoryPayload — тело ответа SmartFiles/SmartScan (формат спеки,
// раздел «Инвентарь»). scan=true — пересканировать, иначе кэш smart.json.
func (m *Manager) SmartInventoryPayload(scan bool) map[string]interface{} {
	var inv *config.SmartInventory
	if scan {
		res := m.ScanInventory()
		inv = &res
	} else {
		inv = m.cfg.SmartInventoryCached()
	}
	if inv == nil {
		inv = &config.SmartInventory{}
	}
	blobs := make([]config.SmartBlobInfo, len(inv.Blobs))
	copy(blobs, inv.Blobs)
	lua := make([]config.SmartLuaInfo, len(inv.Lua))
	copy(lua, inv.Lua)
	lists := make([]config.SmartListInfo, len(inv.Lists))
	copy(lists, inv.Lists)
	strategies := make([]config.SmartStrategyInfo, len(inv.Strategies))
	copy(strategies, inv.Strategies)

	return map[string]interface{}{
		"status":      "ok",
		"available":   engineIsNext(m.cfg),
		"scanned_at":  inv.ScannedAt,
		"zapret_path": m.cfg.GetZapretPath(),
		"counts":      inv.Counts(),
		"blobs":       blobs,
		"lua":         lua,
		"lists":        lists,
		"strategies":  strategies,
	}
}
