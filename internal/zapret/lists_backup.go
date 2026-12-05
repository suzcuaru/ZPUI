package zapret

// Персистентная копия пользовательских списков запрета: пишется при каждом
// CaptureState (все пути установки/обновления начинают с него) и хранится
// вне папки zapret. Установщик, обновлятор или переустановка могут списки
// снести — приложение вернёт их при следующем полном запуске.
// Главное правило: реальные данные пользователя всегда главнее копии и
// снимка. Копия заполняет только отсутствующие файлы и заглушки дистрибутива;
// правленый позже копии список не перезаписывается — вместо этого обновляется
// сама копия. Пустой список — сознательная очистка пользователем, а не повод
// для восстановления.

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (m *Manager) listsBackupDir() string {
	return filepath.Join(m.cfg.BackupsDir(), "zapret-lists")
}

// listPlaceholderLines — строки-заглушки дистрибутивных списков: такими
// файлы *-user.txt приходят в архивах запрета и такими их создаёт
// EnsureUserLists до первых правок пользователя.
var listPlaceholderLines = map[string]bool{
	"domain.example.abc": true,
	"203.0.113.113/32":   true,
}

// isPlaceholderListContent — в списке нет ни одного пользовательского
// домена: только заглушки/комментарии/пустые строки (или файла нет).
func isPlaceholderListContent(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		line = strings.ToLower(strings.TrimSpace(line))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !listPlaceholderLines[line] {
			return false
		}
	}
	return true
}

// listIsStub — содержимое живого списка, которое безопасно заменить копией
// или снимком: заглушка дистрибутива. Пустой файл заглушкой не считается —
// это сознательная очистка списка пользователем.
func listIsStub(content string) bool {
	if strings.TrimSpace(content) == "" {
		return false
	}
	return isPlaceholderListContent(content)
}

// backupHasRealData — персистентная копия списка содержит реальные данные.
func (m *Manager) backupHasRealData(name string) bool {
	data, err := os.ReadFile(filepath.Join(m.listsBackupDir(), name))
	return err == nil && !isPlaceholderListContent(string(data))
}

// PersistListsBackup сохраняет пользовательские списки из слепка на диск.
// Заглушечное содержимое никогда не затирает копию с реальными данными:
// иначе один неудачный прогон установки оставлял бы «спасательный» бекап
// из одних заглушек и восстановление больше не находило пользовательские
// списки. Пустое содержимое копию затирает: это сознательная очистка
// списка пользователем, копия должна её отразить.
func (m *Manager) PersistListsBackup(snap *BackupSnapshot) {
	if snap == nil {
		return
	}
	dir := m.listsBackupDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		m.log.Warn("zapret", "lists backup dir: "+err.Error())
		return
	}
	for name, content := range snap.UserLists {
		if listIsStub(content) && m.backupHasRealData(name) {
			m.log.Info("zapret", "lists backup "+name+": keeping previous copy (current is placeholder-only)")
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			m.log.Warn("zapret", "lists backup "+name+": "+err.Error())
		}
	}
	gf := filepath.Join(dir, "game_filter.enabled")
	if snap.GameFilter != "" {
		_ = os.WriteFile(gf, []byte(snap.GameFilter+"\n"), 0o644)
	} else {
		// фильтр выключен (файл удалён) — копия не должна его воскрешать
		_ = os.Remove(gf)
	}
}

// RefreshListsBackup — снять текущее состояние и освежить им копию.
func (m *Manager) RefreshListsBackup() {
	m.PersistListsBackup(m.CaptureState())
}

// RestoreListsFromBackup возвращает пользовательские списки из копии, только
// если в живом zapret файла нет или там заглушка дистрибутива (списки снесены
// установкой/переустановкой). Живой файл с данными пользователя или пустой
// (сознательная очистка) никогда не заменяется копией — он мог быть правлен
// позже неё, а свежесть копии догонит RefreshListsBackup. game_filter.enabled
// в стартовом восстановлении не участвует: отсутствие файла — легитимное
// выключенное состояние. Возвращает имена восстановленных файлов (пусто —
// восстанавливать нечего).
func (m *Manager) RestoreListsFromBackup() []string {
	dir := m.listsBackupDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	listsDir := m.cfg.ListsDir()
	var restored []string
	for _, e := range entries {
		if e.IsDir() || e.Name() == "game_filter.enabled" {
			continue
		}
		name := e.Name()
		data, rerr := os.ReadFile(filepath.Join(dir, name))
		if rerr != nil || len(data) == 0 {
			continue
		}
		dst := filepath.Join(listsDir, name)
		if cur, cerr := os.ReadFile(dst); cerr == nil {
			if !listIsStub(string(cur)) {
				continue
			}
			if !m.backupHasRealData(name) {
				continue
			}
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			continue
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			m.log.Warn("zapret", "lists restore "+name+": "+err.Error())
			continue
		}
		restored = append(restored, name)
	}
	if len(restored) > 0 {
		m.log.Info("zapret", "Пользовательские списки восстановлены из копии: "+strings.Join(restored, ", "))
	}
	return restored
}

// persistLiveLists освежает персистентную копию текущими живыми списками.
// В отличие от CaptureState не опрашивает службу и реестр — безопасна
// в любой момент установки/восстановления.
func (m *Manager) persistLiveLists() {
	snap := &BackupSnapshot{Timestamp: time.Now(), UserLists: make(map[string]string)}
	listsDir := m.cfg.ListsDir()
	if entries, err := os.ReadDir(listsDir); err == nil {
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, "-user.txt") {
				continue
			}
			if data, err := os.ReadFile(filepath.Join(listsDir, name)); err == nil {
				snap.UserLists[name] = string(data)
			}
		}
	}
	if data, err := os.ReadFile(filepath.Join(m.cfg.GetZapretPath(), "utils", "game_filter.enabled")); err == nil {
		snap.GameFilter = strings.TrimSpace(string(data))
	}
	m.PersistListsBackup(snap)
}
