package zapret

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"zpui/internal/executil"
)


// safeZipRel нормализует имя записи архива и отвергает пути, выходящие
// за корень распаковки: .., абсолютные и дисковые.
func safeZipRel(name string) (string, bool) {
	name = filepath.ToSlash(filepath.Clean(name))
	if name == "." || name == ".." || strings.HasPrefix(name, "../") ||
		strings.HasPrefix(name, "/") || filepath.IsAbs(name) ||
		(len(name) >= 2 && name[1] == ':') {
		return "", false
	}
	return name, true
}

func (m *Manager) extractUpdate(zipPath string) error {
	zapretDir := m.cfg.GetZapretPath()

	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	defer r.Close()

	prefix := detectZipRoot(r.File)

	type entry struct {
		f       *zip.File
		relPath string
	}

	var entries []entry
	for _, f := range r.File {
		name := f.Name
		if prefix != "" && len(name) >= len(prefix) && name[:len(prefix)] == prefix {
			name = name[len(prefix):]
		}
		name = strings.TrimLeft(name, "/\\")
		if name == "" {
			continue
		}
		rel, ok := safeZipRel(name)
		if !ok {
			m.log.Warn("updater", "Путь вне папки запрета в архиве, пропущен: "+f.Name)
			continue
		}
		name = rel
		if f.FileInfo().IsDir() {
			os.MkdirAll(filepath.Join(zapretDir, name), 0755)
			continue
		}
		// Пользовательские списки (*-user.txt) из архива не ставятся поверх
		// существующих: в архивах дистрибутива это заглушки (domain.example.abc),
		// реальные данные пользователя главнее. RestoreState вернёт снимок,
		// а этот гард защищает и пути без снимка.
		if strings.HasSuffix(name, "-user.txt") {
			if _, err := os.Stat(filepath.Join(zapretDir, filepath.FromSlash(name))); err == nil {
				continue
			}
		}
		// Заглушечный ipset-all.txt из архива не заменяет реальный список:
		// заглушка (пусто или только служебные адреса) при следующем старте
		// переводила режим ipset в none/any и выключала IP-фильтр (R6/R7).
		if filepath.ToSlash(name) == "lists/ipset-all.txt" {
			dest := filepath.Join(zapretDir, filepath.FromSlash(name))
			if cur, err := os.ReadFile(dest); err == nil && !isPlaceholderListContent(string(cur)) {
				if stub, err := zipEntryIsPlaceholder(f); err == nil && stub {
					m.log.Info("updater", "lists/ipset-all.txt из архива — заглушка, реальный список сохранён")
					continue
				}
			}
		}
		entries = append(entries, entry{f, name})
	}

	hasNext, hasLegacy := false, false
	for _, e := range entries {
		switch filepath.ToSlash(e.relPath) {
		case "bin/" + nextEngineExe:
			hasNext = true
		case "bin/" + legacyEngineExe:
			hasLegacy = true
		}
	}

	// Гейт 32-бит: дистрибутив 2.0+ (winws2-семейство) не содержит
	// WinDivert32.sys — на 32-бит установку отвергаем до записи файлов.
	if ProcessIs32Bit() && hasNext && !hasLegacy {
		m.log.Warn("updater", ErrZapret2Arch32.Error())
		return ErrZapret2Arch32
	}

	failed := make(map[string]*entry)
	for i := range entries {
		e := &entries[i]
		dest := filepath.Join(zapretDir, e.relPath)
		if err := writeZipEntry(e.f, dest); err != nil {
			m.log.Warn("updater", fmt.Sprintf("Файл занят, будет повтор: %s", e.relPath))
			failed[e.relPath] = e
		}
	}

	if len(failed) > 0 && !testNoSystem() {
		m.log.Info("updater", fmt.Sprintf("%d файлов заняты, полная остановка процессов и повтор...", len(failed)))
		killEngine()
		executil.HiddenCmd("sc", "stop", "WinDivert").Run()
		executil.HiddenCmd("sc", "stop", "WinDivert14").Run()
		executil.HiddenCmd("sc", "delete", "WinDivert").Run()
		executil.HiddenCmd("sc", "delete", "WinDivert14").Run()
		for _, exe := range engineTasks() {
			waitForProcessDeath(exe, 8*time.Second)
		}
		killEngine()
		time.Sleep(3 * time.Second)

		for relPath, e := range failed {
			dest := filepath.Join(zapretDir, relPath)
			if err := m.forceWriteEntry(e.f, dest, relPath); err != nil {
				m.log.Error("updater", fmt.Sprintf("Не удалось записать после повтора: %s: %v", relPath, err))
				continue
			}
			delete(failed, relPath)
		}
	}

	if len(failed) > 0 {
		names := make([]string, 0, len(failed))
		for n := range failed {
			names = append(names, n)
		}
		sort.Strings(names)
		return fmt.Errorf("не удалось распаковать (заняты процессом): %s", strings.Join(names, ", "))
	}

	// Архив одного поколения не должен оставлять бинарник другого: иначе
	// engineBinIn продолжит выбирать старый winws2.exe при откате на zapret1.
	if hasLegacy && !hasNext {
		if err := os.Remove(filepath.Join(zapretDir, "bin", nextEngineExe)); err == nil {
			m.log.Info("updater", "Удалён устаревший bin/"+nextEngineExe)
		}
	}

	if ProcessIs32Bit() {
		m.ensureWinDivert32(zapretDir)
	}

	m.log.Info("updater", fmt.Sprintf("Распаковано файлов: %d", len(entries)))
	return nil
}

// zipEntryIsPlaceholder — содержимое записи архива пустое или состоит только
// из служебных строк-заглушек (список без реальных данных).
func zipEntryIsPlaceholder(f *zip.File) (bool, error) {
	rc, err := f.Open()
	if err != nil {
		return false, err
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		return false, err
	}
	return isPlaceholderListContent(string(data)), nil
}

func writeZipEntry(f *zip.File, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.Mode())
	if err != nil {
		return err
	}
	defer out.Close()
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	_, err = io.Copy(out, rc)
	return err
}

// forceWriteEntry пробует rename-трюк: занятый файл переименовывается
// в .zpui-old, новый пишется на его место. На Windows работающий .exe
// можно переименовать (но не удалить), поэтому трюк помогает для winws.exe.
func (m *Manager) forceWriteEntry(f *zip.File, dest, relPath string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}

	if err := writeZipEntry(f, dest); err == nil {
		return nil
	}

	oldPath := dest + ".zpui-old"
	os.Remove(oldPath)
	if err := os.Rename(dest, oldPath); err != nil {
		return fmt.Errorf("невозможно ни записать, ни переименовать %s: %w", relPath, err)
	}

	m.log.Info("updater", fmt.Sprintf("Переименован занятый файл: %s", relPath))
	if err := writeZipEntry(f, dest); err != nil {
		return fmt.Errorf("запись после rename не удалась %s: %w", relPath, err)
	}
	os.Remove(oldPath)
	return nil
}

// detectZipRoot находит общий корневой каталог в zip-архиве.
// Например, для ["dir/a", "dir/b"] вернёт "dir/".
// Если файлы лежат в корне, вернёт "".
func detectZipRoot(files []*zip.File) string {
	var prefix string
	for _, f := range files {
		name := f.Name
		idx := strings.IndexAny(name, "/\\")
		if idx < 0 {
			return "" // файл в корне — без префикса
		}
		dir := name[:idx+1]
		if prefix == "" {
			prefix = dir
		} else if prefix != dir {
			return "" // разные корневые каталоги — без префикса
		}
	}
	return prefix
}

func verifyZip(path string) error {
	r, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	r.Close()
	return nil
}
