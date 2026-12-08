package components

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"zpui/internal/updater"
)

// Manifest — манифест пакета обновления компонента (R3). SHA-256 обязателен
// (R5); Files — необязательный разрешённый список путей в папке компонента.
type Manifest struct {
	Component    string   `json:"component"`
	Version      string   `json:"version"`
	SHA256       string   `json:"sha256"`
	URL          string   `json:"url,omitempty"`
	Files        []string `json:"files,omitempty"`
	Notes        string   `json:"notes,omitempty"`
	MinCore      string   `json:"minCore,omitempty"`
	MinComponent string   `json:"minComponent,omitempty"`
	Force        bool     `json:"force,omitempty"`
	Size         int64    `json:"size,omitempty"`
}

// Hooks — жизненный цикл установки: гашение процесса компонента перед
// заменой файлов и подъём после (служба — stop→замена→start как в
// pkginst.UpdateExisting, мост — рестарт менеджера); nil — ресурсный
// компонент без процессов (tray: просто файл).
type Hooks struct {
	Stop     func(dir string) error
	Start    func(dir string) error
	Progress func(step string, pct int)
}

// ValidateManifest — предусловия установки (R5): компонент из каталога и не
// ядро (монолитный канал Setup/Update), версия пакета строго новее
// установленной (анти-даунгрейд), совместимость minCore/minComponent.
// Любое нарушение — явная ошибка, состояние не меняется.
func ValidateManifest(mf Manifest, installedVersion, coreVersion string) error {
	c, ok := ByID(mf.Component)
	if !ok {
		return fmt.Errorf("неизвестный компонент %q", mf.Component)
	}
	if c.ID == "core" {
		return errors.New("ядро обновляется по прежней схеме Setup/Update")
	}
	if strings.TrimSpace(mf.Version) == "" {
		return errors.New("в манифесте нет версии пакета")
	}
	if strings.TrimSpace(mf.SHA256) == "" {
		return errors.New("в манифесте нет SHA-256 пакета")
	}
	if installedVersion != "" && updater.CompareVersions(mf.Version, installedVersion) <= 0 {
		return fmt.Errorf("версия пакета %s не новее установленной %s", mf.Version, installedVersion)
	}
	if mf.MinCore != "" {
		if coreVersion == "" {
			return fmt.Errorf("пакет требует ядро >= %s, версия ядра не определена", mf.MinCore)
		}
		if updater.CompareVersions(coreVersion, mf.MinCore) < 0 {
			return fmt.Errorf("пакет требует ядро >= %s, установлено %s", mf.MinCore, coreVersion)
		}
	}
	if mf.MinComponent != "" && installedVersion != "" && updater.CompareVersions(installedVersion, mf.MinComponent) < 0 {
		return fmt.Errorf("пакет ставится поверх компонента >= %s, установлена %s — нужно промежуточное обновление", mf.MinComponent, installedVersion)
	}
	return nil
}

// InstallFromArchive — установка компонента из локального zip-пакета:
// SHA-256 архива → гашение процесса (best-effort) → распаковка во временную
// папку → перенос сохраняемых данных (zapret/lists) → swap папки компонента
// → запись version.txt → подъём процесса. Любая ошибка после swap откатывает
// прежнее состояние (как zapret-backup).
func InstallFromArchive(mf Manifest, root, coreVersion, archivePath string, hooks Hooks) error {
	report := func(step string, pct int) {
		if hooks.Progress != nil {
			hooks.Progress(step, pct)
		}
	}
	if err := ValidateManifest(mf, ReadVersion(root, mf.Component), coreVersion); err != nil {
		return err
	}
	dir := DirPath(root, mf.Component)
	if dir == "" {
		return fmt.Errorf("компонент %q без папки", mf.Component)
	}

	report("Проверка SHA-256...", 10)
	ok, err := updater.VerifyFileChecksum(archivePath, mf.SHA256)
	if err != nil {
		return fmt.Errorf("не удалось вычислить SHA-256 пакета: %w", err)
	}
	if !ok {
		return errors.New("SHA-256 пакета не совпал с манифестом")
	}

	report("Остановка компонента...", 25)
	if hooks.Stop != nil {
		_ = hooks.Stop(dir)
	}

	report("Распаковка пакета...", 45)
	staging, err := extractComponentArchive(archivePath, dir, mf.Component, mf.Files)
	if err != nil {
		restartOld(hooks, dir)
		return err
	}

	report("Перенос пользовательских данных...", 60)
	comp, _ := ByID(mf.Component)
	preserveEntries(dir, staging, comp.Preserve)

	report("Замена файлов компонента...", 75)
	bak := dir + ".bak"
	_ = os.RemoveAll(bak)
	hadOld := false
	if _, err := os.Stat(dir); err == nil {
		if err := os.Rename(dir, bak); err != nil {
			os.RemoveAll(staging)
			restartOld(hooks, dir)
			return fmt.Errorf("не удалось снять резервную копию компонента: %w", err)
		}
		hadOld = true
	}
	if err := os.Rename(staging, dir); err != nil {
		os.RemoveAll(staging)
		rollbackDir(bak, dir, hadOld)
		restartOld(hooks, dir)
		return fmt.Errorf("не удалось заменить папку компонента: %w", err)
	}

	report("Запись версии...", 85)
	if err := WriteVersionAt(dir, mf.Version); err != nil {
		rb := os.RemoveAll(dir)
		rb2 := rollbackDir(bak, dir, hadOld)
		restartOld(hooks, dir)
		return fmt.Errorf("не удалось записать version.txt: %w (откат: %v/%v)", err, rb, rb2)
	}

	report("Запуск компонента...", 90)
	if hooks.Start != nil {
		if err := hooks.Start(dir); err != nil {
			rb := os.RemoveAll(dir)
			rb2 := rollbackDir(bak, dir, hadOld)
			restartOld(hooks, dir)
			return fmt.Errorf("компонент не поднялся после установки: %w (откат: %v/%v)", err, rb, rb2)
		}
	}

	_ = os.RemoveAll(bak)
	report("Готово", 100)
	return nil
}

// restartOld — best-effort подъём компонента после отката/неудачи: гасили
// живой процесс — обязаны вернуть работоспособное состояние (A5).
func restartOld(hooks Hooks, dir string) {
	if hooks.Start != nil {
		_ = hooks.Start(dir)
	}
}

// rollbackDir возвращает резервную копию на место папки компонента.
func rollbackDir(bak, dir string, hadOld bool) error {
	if !hadOld {
		return nil
	}
	return os.Rename(bak, dir)
}

// extractComponentArchive распаковывает zip компонента во временную папку
// рядом с папкой компонента (тот же том — rename-swap). Раскладка архива:
// файлы в корне, либо обёртка <id>/ или components/<id>/. version.txt из
// пакета игнорируется — версию пишет установщик (R13). Files, если задан, —
// разрешённый список записей относительно папки компонента.
func extractComponentArchive(archivePath, componentDir, componentID string, allow []string) (string, error) {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", fmt.Errorf("битый пакет: %w", err)
	}
	defer r.Close()

	base := filepath.Dir(componentDir)
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", err
	}
	staging, err := os.MkdirTemp(base, ".comp-install-")
	if err != nil {
		return "", err
	}

	names := make([]string, len(r.File))
	for i, f := range r.File {
		names[i] = filepath.ToSlash(filepath.Clean(f.Name))
	}
	prefix := archiveWrapper(names, componentID)

	allowed := map[string]bool{}
	for _, a := range allow {
		allowed[strings.ToLower(filepath.ToSlash(filepath.Clean(a)))] = true
	}

	files := 0
	for i, f := range r.File {
		name := strings.TrimPrefix(names[i], prefix)
		if name == "" {
			continue
		}
		rel, ok := safeZipRel(name)
		if !ok {
			os.RemoveAll(staging)
			return "", fmt.Errorf("путь вне корня пакета: %s", f.Name)
		}
		rel = filepath.ToSlash(rel)
		if rel == VersionFile {
			continue
		}
		if len(allowed) > 0 && !allowed[strings.ToLower(rel)] {
			continue
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(filepath.Join(staging, filepath.FromSlash(rel)), 0o755); err != nil {
				os.RemoveAll(staging)
				return "", err
			}
			continue
		}
		if err := writeZipEntry(f, filepath.Join(staging, filepath.FromSlash(rel))); err != nil {
			os.RemoveAll(staging)
			return "", fmt.Errorf("файл %s: %w", rel, err)
		}
		files++
	}
	if files == 0 {
		os.RemoveAll(staging)
		return "", errors.New("пакет не содержит файлов компонента")
	}
	return staging, nil
}

// archiveWrapper — общий корень архива, если весь пакет обёрнут в папку
// компонента (<id>/ или components/<id>/); иначе "".
func archiveWrapper(names []string, componentID string) string {
	prefix := ""
	for depth := 0; depth < 2; depth++ {
		common := commonTopDir(names, prefix)
		if common == "" {
			break
		}
		if strings.EqualFold(common, componentID) || strings.EqualFold(common, "components") {
			prefix += common + "/"
			continue
		}
		break
	}
	return prefix
}

// commonTopDir — первый сегмент пути, общий для всех записей после prefix;
// "" — файлы в корне или корни разные.
func commonTopDir(names []string, prefix string) string {
	var top string
	for _, name := range names {
		rest := strings.TrimPrefix(name, prefix)
		if rest == "" {
			continue
		}
		seg, _, found := strings.Cut(rest, "/")
		if !found {
			return ""
		}
		if top == "" {
			top = seg
		} else if top != seg {
			return ""
		}
	}
	return top
}

// preserveEntries переносит сохраняемые данные (Component.Preserve —
// пользовательские файлы/папки) из прежней папки компонента в staging.
func preserveEntries(oldDir, staging string, entries []string) {
	for _, e := range entries {
		rel := filepath.FromSlash(strings.Trim(e, "/\\"))
		if rel == "" || rel == "." {
			continue
		}
		src := filepath.Join(oldDir, rel)
		dst := filepath.Join(staging, rel)
		if st, err := os.Stat(src); err != nil {
			continue
		} else if st.IsDir() {
			copyTree(src, dst)
		} else {
			copyFilePreserve(src, dst)
		}
	}
}

func copyTree(src, dst string) {
	_ = filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(src, path)
		if rerr != nil {
			return nil
		}
		copyFilePreserve(path, filepath.Join(dst, rel))
		return nil
	})
}

func copyFilePreserve(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o644)
}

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

// detectZipRoot находит общий корневой каталог в zip-архиве («dir/»);
// если файлы лежат в корне или корней несколько — "".
func detectZipRoot(files []*zip.File) string {
	var prefix string
	for _, f := range files {
		idx := strings.IndexAny(f.Name, "/\\")
		if idx < 0 {
			return ""
		}
		dir := f.Name[:idx+1]
		if prefix == "" {
			prefix = dir
		} else if prefix != dir {
			return ""
		}
	}
	return prefix
}

func writeZipEntry(f *zip.File, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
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
