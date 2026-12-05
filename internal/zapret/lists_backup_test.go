package zapret

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func TestPersistListsBackup(t *testing.T) {
	m, _, _ := newTestManager(t)

	m.PersistListsBackup(&BackupSnapshot{UserLists: map[string]string{
		"list-general-user.txt": "youtube.com\n",
	}})
	if got := readTestFile(t, filepath.Join(m.listsBackupDir(), "list-general-user.txt")); got != "youtube.com\n" {
		t.Fatalf("copy not saved: %q", got)
	}

	// Заглушка не затирает копию с реальными данными.
	m.PersistListsBackup(&BackupSnapshot{UserLists: map[string]string{
		"list-general-user.txt": "domain.example.abc\n",
	}})
	if got := readTestFile(t, filepath.Join(m.listsBackupDir(), "list-general-user.txt")); got != "youtube.com\n" {
		t.Fatalf("placeholder clobbered copy: %q", got)
	}

	// Пустой список затирает копию — сознательная очистка пользователем.
	m.PersistListsBackup(&BackupSnapshot{UserLists: map[string]string{
		"list-general-user.txt": "",
	}})
	if got := readTestFile(t, filepath.Join(m.listsBackupDir(), "list-general-user.txt")); got != "" {
		t.Fatalf("cleared list not persisted: %q", got)
	}

	// game_filter: включён — копия есть; выключен — копия удаляется.
	m.PersistListsBackup(&BackupSnapshot{GameFilter: "all"})
	if _, err := os.Stat(filepath.Join(m.listsBackupDir(), "game_filter.enabled")); err != nil {
		t.Fatalf("game_filter copy missing: %v", err)
	}
	m.PersistListsBackup(&BackupSnapshot{GameFilter: ""})
	if _, err := os.Stat(filepath.Join(m.listsBackupDir(), "game_filter.enabled")); !os.IsNotExist(err) {
		t.Fatalf("disabled game_filter resurrected in copy: %v", err)
	}
}

func TestRestoreListsFromBackup(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	listsDir := cfg.ListsDir()

	// Файла нет — восстанавливается из копии.
	m.PersistListsBackup(&BackupSnapshot{UserLists: map[string]string{
		"list-general-user.txt": "youtube.com\n",
	}})
	restored := m.RestoreListsFromBackup()
	if len(restored) != 1 || restored[0] != "list-general-user.txt" {
		t.Fatalf("missing file not restored: %v", restored)
	}
	if got := readTestFile(t, filepath.Join(listsDir, "list-general-user.txt")); got != "youtube.com\n" {
		t.Fatalf("restored content: %q", got)
	}

	// Живой список с данными пользователя не перезаписывается копией.
	writeTestFile(t, filepath.Join(listsDir, "list-general-user.txt"), "mysite.ru\n")
	restored = m.RestoreListsFromBackup()
	if len(restored) != 0 {
		t.Fatalf("user data overwritten: %v", restored)
	}
	if got := readTestFile(t, filepath.Join(listsDir, "list-general-user.txt")); got != "mysite.ru\n" {
		t.Fatalf("live user data lost: %q", got)
	}

	// Заглушка в живом файле заменяется копией.
	writeTestFile(t, filepath.Join(listsDir, "list-general-user.txt"), "domain.example.abc\n")
	restored = m.RestoreListsFromBackup()
	if len(restored) != 1 {
		t.Fatalf("stub not healed: %v", restored)
	}
	if got := readTestFile(t, filepath.Join(listsDir, "list-general-user.txt")); got != "youtube.com\n" {
		t.Fatalf("stub healed with wrong content: %q", got)
	}

	// Пустой живой список (сознательная очистка) не воскрешается копией.
	writeTestFile(t, filepath.Join(listsDir, "list-general-user.txt"), "")
	restored = m.RestoreListsFromBackup()
	if len(restored) != 0 {
		t.Fatalf("cleared list resurrected: %v", restored)
	}
	if got := readTestFile(t, filepath.Join(listsDir, "list-general-user.txt")); got != "" {
		t.Fatalf("cleared list overwritten: %q", got)
	}

	// game_filter.enabled стартовым восстановлением не трогается.
	writeTestFile(t, filepath.Join(m.listsBackupDir(), "game_filter.enabled"), "all\n")
	restored = m.RestoreListsFromBackup()
	if len(restored) != 0 {
		t.Fatalf("game_filter restored: %v", restored)
	}
	if _, err := os.Stat(filepath.Join(cfg.GetZapretPath(), "utils", "game_filter.enabled")); !os.IsNotExist(err) {
		t.Fatalf("game_filter file created: %v", err)
	}
}

func TestRestoreStateLiveWins(t *testing.T) {
	m, cfg, zapretDir := newTestManager(t)
	listsDir := cfg.ListsDir()

	writeTestFile(t, filepath.Join(listsDir, "list-general-user.txt"), "user-site.ru\n")
	writeTestFile(t, filepath.Join(zapretDir, "utils", "game_filter.enabled"), "tcp")

	snap := &BackupSnapshot{
		WasService: false,
		GameFilter: "all",
		UserLists: map[string]string{
			"list-general-user.txt": "old-snapshot.ru\n",
			"list-exclude-user.txt": "domain.example.abc",
		},
	}
	if err := m.RestoreState(snap); err != nil {
		t.Fatal(err)
	}

	// Живой список с данными сохранён, снимок не перезаписал его.
	if got := readTestFile(t, filepath.Join(listsDir, "list-general-user.txt")); got != "user-site.ru\n" {
		t.Fatalf("live list clobbered by snapshot: %q", got)
	}
	// Отсутствующий список из снимка записан.
	if got := readTestFile(t, filepath.Join(listsDir, "list-exclude-user.txt")); got != "domain.example.abc" {
		t.Fatalf("snapshot list not written: %q", got)
	}
	// Живой game_filter главнее снимка.
	if got := readTestFile(t, filepath.Join(zapretDir, "utils", "game_filter.enabled")); got != "tcp" {
		t.Fatalf("live game_filter clobbered: %q", got)
	}
}

func TestRestoreStateStubSnapshotFallsBackToCopy(t *testing.T) {
	m, cfg, zapretDir := newTestManager(t)
	listsDir := cfg.ListsDir()

	// Персистентная копия с реальными данными; снимок — заглушка (снят
	// после сноса папки zapret, как при FullReinstall).
	m.PersistListsBackup(&BackupSnapshot{UserLists: map[string]string{
		"list-general-user.txt": "backup-site.ru\n",
	}})
	snap := &BackupSnapshot{
		WasService: false,
		UserLists: map[string]string{
			"list-general-user.txt": "domain.example.abc",
		},
	}
	if err := m.RestoreState(snap); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, filepath.Join(listsDir, "list-general-user.txt")); got != "backup-site.ru\n" {
		t.Fatalf("stub snapshot not healed from copy: %q", got)
	}

	// Итоговое состояние утекло в копию: следующий запуск не откатит.
	if got := readTestFile(t, filepath.Join(m.listsBackupDir(), "list-general-user.txt")); got != "backup-site.ru\n" {
		t.Fatalf("copy not refreshed: %q", got)
	}
	_ = zapretDir
}

func TestEnsureUserListsHealsStubFromCopy(t *testing.T) {
	m, cfg, _ := newTestManager(t)
	listsDir := cfg.ListsDir()

	// Заглушка + копия с данными → лечится из копии.
	m.PersistListsBackup(&BackupSnapshot{UserLists: map[string]string{
		"list-general-user.txt": "healed-site.ru\n",
	}})
	writeTestFile(t, filepath.Join(listsDir, "list-general-user.txt"), "domain.example.abc")
	if err := m.EnsureUserLists(); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, filepath.Join(listsDir, "list-general-user.txt")); got != "healed-site.ru\n" {
		t.Fatalf("stub not healed: %q", got)
	}

	// Пустой список не трогается.
	writeTestFile(t, filepath.Join(listsDir, "list-exclude-user.txt"), "")
	if err := m.EnsureUserLists(); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, filepath.Join(listsDir, "list-exclude-user.txt")); got != "" {
		t.Fatalf("cleared list overwritten: %q", got)
	}

	// Живые данные не трогаются.
	writeTestFile(t, filepath.Join(listsDir, "ipset-exclude-user.txt"), "1.2.3.4\n")
	if err := m.EnsureUserLists(); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, filepath.Join(listsDir, "ipset-exclude-user.txt")); got != "1.2.3.4\n" {
		t.Fatalf("live data overwritten: %q", got)
	}

	// Отсутствующий файл создаётся со значением по умолчанию.
	if err := os.Remove(filepath.Join(listsDir, "ipset-exclude-user.txt")); err != nil {
		t.Fatal(err)
	}
	if err := m.EnsureUserLists(); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, filepath.Join(listsDir, "ipset-exclude-user.txt")); got != "203.0.113.113/32\n" {
		t.Fatalf("missing list not recreated: %q", got)
	}
}
