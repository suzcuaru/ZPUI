package zapret

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"zpui/internal/components"
	"zpui/internal/config"
	"zpui/internal/executil"
)

// Имя движка в дистрибутиве Flowseal:
//   - zapret1 (bin/winws.exe, служба «zapret») — бандлы ≤ 1.10.x;
//   - zapret2-core (bin/winws2.exe, служба «winws2») — Flowseal 2.0.0+ /
//     релизы zapret2 (новое ядро, nfqws2-синтаксис стратегий).
//
// Клиент не выбирает движок сам — он водит то, что поставлено в папке запрета.
// Все вызовы идут через эти хелперы вместо хардкода "winws.exe"/"zapret".
const (
	legacyEngineExe = "winws.exe"
	legacyEngineSvc = "zapret"
	nextEngineExe   = "winws2.exe"
	nextEngineSvc   = "winws2"
)

// engineBinIn — имя бинарника движка в каталоге (winws2.exe выигрывает).
func engineBinIn(dir string) string {
	if fi, err := os.Stat(filepath.Join(dir, nextEngineExe)); err == nil && !fi.IsDir() {
		return nextEngineExe
	}
	return legacyEngineExe
}

// engineBinPath — полный путь к бинарнику движка в cfg.BinDir().
func engineBinPath(cfg *config.Config) string {
	return filepath.Join(strings.TrimSuffix(cfg.BinDir(), `\`), engineBinIn(cfg.BinDir()))
}

// engineBinInPath — полный путь к бинарнику движка в произвольном каталоге
// (установщик: sourceDir до копирования).
func engineBinInPath(dir string) string {
	return filepath.Join(strings.TrimSuffix(dir, `\`), engineBinIn(dir))
}

func engineExeName(cfg *config.Config) string { return engineBinIn(cfg.BinDir()) }

// engineBinaryInstalled — есть ли бинарник движка в каталоге bin.
func engineBinaryInstalled(cfg *config.Config, exe string) bool {
	if cfg == nil {
		return false
	}
	fi, err := os.Stat(filepath.Join(cfg.BinDir(), exe))
	return err == nil && !fi.IsDir()
}

// engineSvcName — служба выбранного поколения. Решает бинарник в папке, а не
// остатки прошлой установки: после апгрейда бандла служба старого поколения
// указывает на уже несуществующий exe и не должна перекрывать новый движок.
func engineSvcName(cfg *config.Config) string {
	if cfg == nil {
		return legacyEngineSvc
	}
	if engineBinaryInstalled(cfg, nextEngineExe) {
		return nextEngineSvc
	}
	if engineBinaryInstalled(cfg, legacyEngineExe) {
		return legacyEngineSvc
	}
	if serviceExists(nextEngineSvc) {
		return nextEngineSvc
	}
	return legacyEngineSvc
}

// otherEngineSvc — служба другого поколения (сносится при установке/теардауне).
func otherEngineSvc(cfg *config.Config) string {
	if engineSvcName(cfg) == nextEngineSvc {
		return legacyEngineSvc
	}
	return nextEngineSvc
}

// removeStaleEngineService гасит и удаляет службу другого поколения: после
// смены бандла её binPath мёртв, а SCM-recovery крутит падающий процесс.
func removeStaleEngineService(cfg *config.Config) {
	stale := otherEngineSvc(cfg)
	if serviceExists(stale) {
		stopService(stale)
		deleteService(stale)
	}
}

func engineIsNext(cfg *config.Config) bool { return engineBinIn(cfg.BinDir()) == nextEngineExe }

// EngineIsNext — true, если в папке запрета движок zapret2-core (winws2.exe).
func (m *Manager) EngineIsNext() bool { return engineIsNext(m.cfg) }

// EngineSvcName — имя установленной службы движка (winws2|zapret).
func (m *Manager) EngineSvcName() string { return engineSvcName(m.cfg) }

// EngineExeName — имя бинарника движка (winws2.exe|winws.exe).
func (m *Manager) EngineExeName() string { return engineExeName(m.cfg) }

// engineSvcRegKey — ветка реестра службы текущего движка (ImagePath у winws2
// — полная строка на несколько КБ, читаем Start как и раньше, ключ динамический).
func engineSvcRegKey(cfg *config.Config) string {
	return `System\CurrentControlSet\Services\` + engineSvcName(cfg)
}

// engineTasks — имена процессов движка для tasklist/taskkill (оба, чтобы
// подчищать и осиротевший winws от старого бандла после апгрейда).
func engineTasks() []string { return []string{nextEngineExe, legacyEngineExe} }

// killEngine гасит процессы обоих движков (после апгрейда бандла осиротевший
// winws.exe от старой службы тоже должен умереть).
func killEngine() {
	if testNoSystem() {
		return
	}
	for _, exe := range engineTasks() {
		_, _ = executil.RunWithTimeout(10*time.Second, "taskkill", "/IM", exe, "/F")
	}
}

// StopEngineForExit гасит процессы движка и выгружает драйверы WinDivert.
// Остановку служб движка делает вызывающий код (SCM) до вызова: taskkill
// живого процесса при живой записи службы SCM воспринимает как краш.
// Загруженный драйвер переживает смерть winws и держит файлы установки,
// поэтому полный выход обязан его выгрузить.
func StopEngineForExit() {
	killEngine()
	StopWinDivertDrivers()
}

// engineAlive — жив ли хоть один процесс движка (winws2.exe или winws.exe).
func engineAlive() bool {
	for _, exe := range engineTasks() {
		out, _ := executil.RunWithTimeout(10*time.Second, "tasklist", "/FI", "IMAGENAME eq "+exe, "/NH")
		if strings.Contains(out, exe) {
			return true
		}
	}
	return false
}

// engineDetectVersion — LOCAL_VERSION из service.bat (zapret1/2), иначе файл
// ENGINE_VERSION в корне папки запрета (поставляется в бандлах zapret2).

// winDivertSys — какой .sys считать обязательным. Драйвер в дистрибутиве
// своей разрядности: Flowseal кладёт только WinDivert64.sys, архивы с
// binaries/windows-x86 — WinDivert32.sys. На 32-бит процессе предпочитаем
// WinDivert32.sys, при его отсутствии в установленном каталоге — WinDivert64.sys
// (иначе целая установка браковалась бы из-за «чужого» sys).
func winDivertSys(cfg *config.Config) string {
	if !ProcessIs32Bit() {
		return "bin/WinDivert64.sys"
	}
	if hasBinFile(cfg.BinDir(), "WinDivert32.sys") {
		return "bin/WinDivert32.sys"
	}
	if hasBinFile(cfg.BinDir(), "WinDivert64.sys") {
		return "bin/WinDivert64.sys"
	}
	return "bin/WinDivert32.sys"
}

// hasBinFile — существует ли файл в каталоге bin zapret.
func hasBinFile(binDir, name string) bool {
	fi, err := os.Stat(filepath.Join(binDir, name))
	return err == nil && !fi.IsDir()
}

// engineEssentialFiles — файлы ядра дистрибутива из essentialFiles (verify.go),
// но движок принимается любой из двух (winws.exe zapret1 | winws2.exe zapret2-core).
func engineEssentialFiles(cfg *config.Config) []string {
	base := []string{
		"bin/WinDivert.dll",
		winDivertSys(cfg),
		"service.bat",
		"general.bat",
	}
	return append(base, "bin/"+engineBinIn(cfg.BinDir()))
}

// EssentialFiles — обязательные файлы ядра для текущей машины и движка
// (стартовая проверка целостности приложения использует тот же список).
func EssentialFiles(cfg *config.Config) []string { return engineEssentialFiles(cfg) }

// localVersionFromServiceBat — версия, которую объявляет сам комплект:
// строка LOCAL_VERSION в service.bat папки запрета ("" — нет файла/строки).
func localVersionFromServiceBat(cfg *config.Config) string {
	data, err := os.ReadFile(filepath.Join(cfg.GetZapretPath(), "service.bat"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		upper := strings.ToUpper(t)
		if strings.HasPrefix(upper, "REM ") || strings.HasPrefix(upper, "::") || strings.HasPrefix(t, "#") {
			continue
		}
		if strings.Contains(upper, "LOCAL_VERSION") {
			parts := strings.SplitN(t, "=", 2)
			if len(parts) == 2 {
				v := strings.TrimSpace(parts[1])
				if idx := strings.Index(v, "&"); idx >= 0 {
					v = v[:idx]
				}
				v = strings.Trim(strings.TrimSpace(v), `"`)
				if v != "" {
					return v
				}
			}
		}
	}
	return ""
}

// detectEngineVersion — версия установленного комплекта. Источник истины —
// сам комплект (LOCAL_VERSION service.bat); version.txt (каталог компонентов)
// — фолбэк, затем ENGINE_VERSION, затем "unknown".
func detectEngineVersion(cfg *config.Config) string {
	if v := localVersionFromServiceBat(cfg); v != "" {
		return v
	}
	if v := components.ReadVersionAt(cfg.GetZapretPath()); v != "" {
		return v
	}
	if b, err := os.ReadFile(filepath.Join(cfg.GetZapretPath(), "ENGINE_VERSION")); err == nil {
		if v := strings.TrimSpace(string(b)); v != "" {
			return v
		}
	}
	return "unknown"
}

func engineDetectVersion(cfg *config.Config) string { return detectEngineVersion(cfg) }
