package app

// Локальный seed-источник серверных списков (R4/R5 «Конвейера веток»):
// build.bat кладёт рядом с exe dns-providers.json и autoselect.json —
// те же JSON-блоки, что отдаёт sync.pull и зеркала ({version, items/data}).
// Seed — данные поставки, а не зеркало: стоит во главе фолбэк-цепочки и
// читается при любом режиме updates_source. Версия-гард тот же, что у
// зеркал (блок применяется только если свежее локальной — в
// refreshListsFromFallback); нет файла / битый JSON — источник молча
// пропускается, цепочка идёт дальше.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// seedDirOverride — точка подмены папки seed в тестах (по умолчанию — папка exe).
var seedDirOverride string

// seedDir — папка установки (рядом с exe); не определилась — "" (seed выключен).
func seedDir() string {
	if seedDirOverride != "" {
		return seedDirOverride
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}

// readSeedFile — seed-файл из папки установки (nil = нет/нечитаем).
func readSeedFile(name string) []byte {
	dir := seedDir()
	if dir == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return nil
	}
	return b
}

// fetchSeedListFile — seed как источник фолбэк-цепочки (сигнатура как у
// fetchListFile). Файл отдаётся только если это JSON с положительной
// версией — иначе (нет файла, битый JSON, пустой блок) источник пропускается
// и цепочка доходит до зеркал в том же проходе.
func fetchSeedListFile(name string) ([]byte, string, error) {
	b := readSeedFile(name)
	if len(b) == 0 {
		return nil, "", os.ErrNotExist
	}
	var blk struct {
		Version int64 `json:"version"`
	}
	if json.Unmarshal(b, &blk) != nil || blk.Version <= 0 {
		return nil, "", fmt.Errorf("seed: bad block %s", name)
	}
	return b, "seed", nil
}
