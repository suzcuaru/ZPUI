package updater

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Компонентные цели сборки (спека component-build-updates §2/§7):
// build.bat <component> собирает ТОЛЬКО компонент в
// dist/components/<id>/<ver>/ (+ version.txt + manifest.json); полная сборка
// переиспользует эти артефакты без пересборки. Логика раскладки — здесь, чтобы
// batch и инструмент сборки не расходились, и чтобы цели покрывались дымок-
// тестами без реальной сборки.

// BuildTargetFull — полная сборка (пустой аргумент и full).
const BuildTargetFull = "full"

// buildTargets — цели в порядке вызова build.bat.
var buildTargets = []string{"app", "tray", "tgproxy", "service", "extension"}

// BuildTargets — список компонентных целей (для сообщения об ошибке).
func BuildTargets() []string {
	out := make([]string, len(buildTargets))
	copy(out, buildTargets)
	return out
}

// ResolveBuildTarget — нормализация аргумента build.bat: ""/full → full,
// компонентная цель → её id (регистронезависимо), неизвестный → ошибка со
// списком целей.
func ResolveBuildTarget(arg string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(arg))
	if name == "" || name == "full" || name == "all" {
		return BuildTargetFull, nil
	}
	if name == "publish-components" {
		return "publish-components", nil
	}
	for _, t := range buildTargets {
		if name == t {
			return t, nil
		}
	}
	return "", fmt.Errorf("неизвестная цель сборки %q; доступно: full (по умолчанию), %s, publish-components",
		arg, strings.Join(buildTargets, ", "))
}

// ComponentDistSpec — раскладка компонентной сборки.
type ComponentDistSpec struct {
	ID       string // цель: app|tray|tgproxy|service|extension
	Version  string
	DistDir  string // <repo>/dist/components/<id>/<ver> (у app — components/app)
	Artifact string // основной артефакт цели
}

// componentArtifacts — основной артефакт каждой цели. У app их два
// (ZPUI.exe x64 и ZPUI-x86.exe) — основной ZPUI.exe.
var componentArtifacts = map[string]string{
	"app":       "ZPUI.exe",
	"tray":      "ZPUI-Tray.exe",
	"tgproxy":   "ZPUI-TgProxy.exe",
	"service":   "ZPUI-Service.exe",
	"extension": "zpui-extension.crx",
}

// ResolveComponentDist — пути компонентной сборки. Версия обязательна
// (versions.txt — источник истины; batch передаёт прочитанное значение).
func ResolveComponentDist(repoRoot, id, version string) (ComponentDistSpec, error) {
	art, ok := componentArtifacts[id]
	if !ok {
		return ComponentDistSpec{}, fmt.Errorf("нет артефакта для цели %q; доступно: %s", id, strings.Join(buildTargets, ", "))
	}
	version = strings.TrimSpace(version)
	if version == "" || version == "0.0.0" {
		return ComponentDistSpec{}, fmt.Errorf("цель %s: версия не определена (проверь versions.txt)", id)
	}
	return ComponentDistSpec{
		ID:       id,
		Version:  version,
		DistDir:  filepath.Join(repoRoot, "dist", "components", id, version),
		Artifact: art,
	}, nil
}

// ComponentManifest — содержимое manifest.json компонентной сборки.
type ComponentManifest struct {
	Component string   `json:"component"`
	Version   string   `json:"version"`
	Artifact  string   `json:"artifact"`
	Files     []string `json:"files"`
	BuiltAt   string   `json:"built_at"`
}

// WriteComponentDistMeta — пишет version.txt и manifest.json в DistDir
// (manifest перечисляет фактически лежащие файлы). Каталог создаётся.
func WriteComponentDistMeta(spec ComponentDistSpec) error {
	if err := os.MkdirAll(spec.DistDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(spec.DistDir, "version.txt"), []byte(spec.Version+"\n"), 0o644); err != nil {
		return err
	}
	var files []string
	entries, err := os.ReadDir(spec.DistDir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() && e.Name() != "manifest.json" {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	mf := ComponentManifest{
		Component: spec.ID,
		Version:   spec.Version,
		Artifact:  spec.Artifact,
		Files:     files,
		BuiltAt:   time.Now().UTC().Format(time.RFC3339),
	}
	data, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(spec.DistDir, "manifest.json"), append(data, '\n'), 0o644)
}

// FindBuiltComponentDir — папка ранее собранного артефакта компонента для
// версии ver (полная сборка переиспользует её без пересборки); "" — артефакта
// нет (полная сборка предупреждает и пропускает).
func FindBuiltComponentDir(repoRoot, id, version string) string {
	spec, err := ResolveComponentDist(repoRoot, id, version)
	if err != nil {
		return ""
	}
	if _, err := os.Stat(filepath.Join(spec.DistDir, spec.Artifact)); err != nil {
		return ""
	}
	return spec.DistDir
}
