package zapret

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

)


// StoredArchivePath — путь к сохранённой копии последнего скачанного архива
// запрета (переустановка без сети); пусто, если копии нет.
func (m *Manager) StoredArchivePath() string {
	p := filepath.Join(m.cfg.BackupsDir(), "zapret-last.zip")
	if fi, err := os.Stat(p); err != nil || fi.Size() == 0 {
		return ""
	}
	return p
}

func exeDirPath() string {
	p, err := os.Executable()
	if err != nil || p == "" {
		return ""
	}
	return filepath.Dir(p)
}

// BackupArchivePath — путь к рабочей резервной копии рядом с ZPUI.exe;
// пусто, если копии нет.
func (m *Manager) BackupArchivePath() string {
	dir := exeDirPath()
	if dir == "" {
		return ""
	}
	p := filepath.Join(dir, BackupArchiveName)
	if fi, err := os.Stat(p); err != nil || fi.Size() == 0 {
		return ""
	}
	return p
}

// PromotePendingBackup заменяет рабочую копию свежей после успешного запуска.
func (m *Manager) PromotePendingBackup() error {
	dir := exeDirPath()
	if dir == "" {
		return nil
	}
	pending := filepath.Join(dir, PendingBackupName)
	if fi, err := os.Stat(pending); err != nil || fi.Size() == 0 {
		return nil
	}
	active := filepath.Join(dir, BackupArchiveName)
	_ = os.Remove(active)
	if err := os.Rename(pending, active); err != nil {
		return fmt.Errorf("promote zapret backup: %w", err)
	}
	m.log.Info("updater", "zapret backup promoted: "+active)
	return nil
}

// WriteLiveBackup сохраняет текущее дерево zapret рядом с ZPUI.exe как
// zapret-backup.zip.new. Пользовательские списки не входят: они живут в
// отдельной персистентной копии и не должны откатываться архивом.
func (m *Manager) WriteLiveBackup() error {
	dir := exeDirPath()
	if dir == "" {
		return errors.New("не удалось определить папку ZPUI.exe")
	}
	return WriteBackupArchive(m.cfg.GetZapretPath(), filepath.Join(dir, PendingBackupName))
}

// WriteBackupArchive упаковывает дерево zapret в zip с корнем "zapret/".
func WriteBackupArchive(zapretDir, dst string) error {
	if _, err := os.Stat(zapretDir); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	_ = os.Remove(tmp)
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(out)
	walkErr := filepath.Walk(zapretDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(zapretDir, path)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		switch {
		case strings.HasSuffix(rel, "-user.txt"),
			rel == "lists/list-exclude-system.txt",
			rel == "utils/game_filter.enabled",
			strings.HasSuffix(rel, ".zip"),
			strings.HasSuffix(rel, ".log"):
			return nil
		}
		hdr, herr := zip.FileInfoHeader(info)
		if herr != nil {
			return nil
		}
		hdr.Name = "zapret/" + rel
		hdr.Method = zip.Deflate
		w, werr := zw.CreateHeader(hdr)
		if werr != nil {
			return werr
		}
		f, ferr := os.Open(path)
		if ferr != nil {
			return nil
		}
		_, _ = io.Copy(w, f)
		_ = f.Close()
		return nil
	})
	closeErr := zw.Close()
	fileErr := out.Close()
	if walkErr != nil || closeErr != nil || fileErr != nil {
		_ = os.Remove(tmp)
		if walkErr != nil {
			return walkErr
		}
		if closeErr != nil {
			return closeErr
		}
		return fileErr
	}
	_ = os.Remove(dst)
	return os.Rename(tmp, dst)
}

// persistArchive сохраняет скачанный архив запрета для будущей переустановки.
func (m *Manager) persistArchive(src string) {
	dst := filepath.Join(m.cfg.BackupsDir(), "zapret-last.zip")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return
	}
	in, err := os.Open(src)
	if err != nil {
		return
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		m.log.Warn("updater", "archive persist: "+err.Error())
		return
	}
	m.log.Info("updater", "zapret archive stored for reinstall: "+dst)
}
