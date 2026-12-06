package updater

import (
	"os"
	"path/filepath"
	"regexp"
)

// Стейдж авто-установки приложения (дополнение владельца 05.12 к спеке
// component-build-updates): цикл проверок при включённом тумблере «Авто-
// установка обновлений» скачивает тихий установщик в updates\staged каталога
// данных; применение — при СЛЕДУЮЩЕМ запуске ZPUI: установщик новее текущей
// версии запускается Wait-Process-помощником до инициализации, файлы той же
// или старой версии — мусор от прошлого применения и чистятся.

var stagedSetupNameRe = regexp.MustCompile(`(?i)^ZPUI-(?:Setup|Update)-(\d+(?:\.\d+)*[a-z]?)(?:-win32)?\.exe$`)

// StagedUpdatesDir — каталог стейджа: <dataDir>\updates\staged
// (dataDir — %LOCALAPPDATA%\ZPUI).
func StagedUpdatesDir(dataDir string) string {
	return filepath.Join(dataDir, "updates", "staged")
}

// FindStagedSetup — свежайший стейдж-установщик в каталоге; ("","") — пусто.
func FindStagedSetup(dir string) (path, version string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", ""
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		m := stagedSetupNameRe.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		if version == "" || CompareVersions(m[1], version) > 0 {
			path = filepath.Join(dir, e.Name())
			version = m[1]
		}
	}
	return path, version
}

// StagedSetupAction — что делать со стейджем: "apply" (новее установленной —
// применить при запуске) или "cleanup" (равная/старая — мусор после прошлого
// применения или устаревший пакет).
func StagedSetupAction(stagedVer, installedVer string) string {
	if IsNewer(installedVer, stagedVer) {
		return "apply"
	}
	return "cleanup"
}
