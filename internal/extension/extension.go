// Пакет браузерного расширения ZPUI: установка в Chromium-браузеры
// (Chrome, Edge, Яндекс, Opera, Brave, Vivaldi) через две точки.
//
// Внешняя регистрация (проверено на Chrome 158 и Edge 158): браузер при
// старте читает HKCU\Software\<вендор>\<браузер>\Extensions\<ID> и ставит
// пакет из значения `path`. Работает ТОЛЬКО подписанный CRX3: распакованная
// папка и zip в `path` молча игнорируются. Пакет канонический — один:
// standalone-каталог %LOCALAPPDATA%\ZPUI\extension (EnsureLocalPackage
// держит там свежий CRX; регистрации ссылаются только на него — скачок пути
// между каталогами браузер трактовал как новую установку и сбрасывал
// включённость).
//
// Forced-install (forcelist.go): политика ExtensionInstallForcelist —
// браузер сам скачивает пакет с сервера управления и включает его;
// пользователь выключить не может. Приоритет политики выше внешней записи,
// записи не конфликтуют. External-путь остаётся запасным на случай, когда
// сервер недоступен: плагин появится в выключенном виде, включится политикой
// при первом же успешном старте браузера.
//
// Стабильный ID = хеш публичного ключа из manifest.json ("key"). Приватный
// ключ живёт в ZPUI-Extension\build\key.pem (в дистрибутив не входит):
// им подписывается CRX утилитой ZPUI-Extension\tools\mkcrx.go.
package extension

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows/registry"

	"zpui/internal/components"
	"zpui/internal/executil"
)

// ID — стабильный идентификатор расширения (совпадает с manifest.json key).
const ID = "mlcbhlmemjlonmolmhlkdfhghdhfjhin"

// File — имя пакета в components\extension\.
const File = "zpui-extension.crx"

// Browser — Chromium-браузер: ветка внешних расширений в HKCU, исполняемый
// файл, места поиска и схема внутренних страниц (edge://, browser:// ...).
type Browser struct {
	ID    string
	Name  string
	Key   string
	Exe   string
	Paths []string // относительно корней поиска
	Scope string   // chrome | edge | browser | opera | brave | vivaldi
	// Profiles — каталоги профилей относительно ${LOCALAPPDATA}: внутри
	// Profile* / Default с файлом Preferences, либо сам каталог (Opera).
	Profiles []string
	// Policies — ключ forced-install (ExtensionInstallForcelist) относительно
	// HKCU\Software; "" — политика для браузера не заявлена, работает только
	// внешний путь.
	Policies string
}

var browsers = []Browser{
	{ID: "chrome", Name: "Google Chrome", Key: `Software\Google\Chrome\Extensions`, Exe: "chrome.exe",
		Paths:    []string{`Google\Chrome\Application\chrome.exe`},
		Profiles: []string{`Google\Chrome\User Data`}, Scope: "chrome",
		Policies: `Software\Policies\Google\Chrome\ExtensionInstallForcelist`},
	{ID: "edge", Name: "Microsoft Edge", Key: `Software\Microsoft\Edge\Extensions`, Exe: "msedge.exe",
		Paths:    []string{`Microsoft\Edge\Application\msedge.exe`},
		Profiles: []string{`Microsoft\Edge\User Data`}, Scope: "edge",
		Policies: `Software\Policies\Microsoft\Edge\ExtensionInstallForcelist`},
	{ID: "yandex", Name: "Яндекс Браузер", Key: `Software\Yandex\YandexBrowser\Extensions`, Exe: "browser.exe",
		Paths:    []string{`Yandex\YandexBrowser\Application\browser.exe`},
		Profiles: []string{`Yandex\YandexBrowser\User Data`}, Scope: "browser",
		Policies: `Software\Policies\Yandex\YandexBrowser\ExtensionInstallForcelist`},
	// Opera / Brave / Vivaldi: ветки по устройству Chromium и таблице вендоров
	// Chromium; на живых браузерах не проверялись — если ветка не подхватится,
	// пакет в этом браузере просто не появится (ошибки не будет). Политики:
	// путь у Brave и Vivaldi по ADMX-шаблонам вендоров, у Opera не
	// гарантирован — там остаётся и внешний путь.
	{ID: "opera", Name: "Opera", Key: `Software\Opera Software\Extensions`, Exe: "opera.exe",
		Paths:    []string{`Programs\Opera\launcher.exe`, `Opera\Application\opera.exe`},
		Profiles: []string{`Opera Software\Opera Stable`, `Programs\Opera`}, Scope: "opera",
		Policies: `Software\Policies\Opera\Opera\ExtensionInstallForcelist`},
	{ID: "brave", Name: "Brave", Key: `Software\BraveSoftware\Brave-Browser\Extensions`, Exe: "brave.exe",
		Paths:    []string{`BraveSoftware\Brave-Browser\Application\brave.exe`},
		Profiles: []string{`BraveSoftware\Brave-Browser\User Data`}, Scope: "brave",
		Policies: `Software\Policies\BraveSoftware\Brave\ExtensionInstallForcelist`},
	{ID: "vivaldi", Name: "Vivaldi", Key: `Software\Vivaldi\Extensions`, Exe: "vivaldi.exe",
		Paths:    []string{`Vivaldi\Application\vivaldi.exe`},
		Profiles: []string{`Vivaldi\User Data`}, Scope: "vivaldi",
		Policies: `Software\Policies\Vivaldi\ExtensionInstallForcelist`},
}

// roots — где ищем браузеры. Пользовательские установки и HKCU не требуют
// прав администратора — установка работает из обычного пользователя.
var roots = []string{"${ProgramFiles}", "${ProgramFiles(x86)}", "${LOCALAPPDATA}"}

func byID(id string) (Browser, bool) {
	for _, b := range browsers {
		if b.ID == id {
			return b, true
		}
	}
	return Browser{}, false
}

// appPath — значение по умолчанию в App Paths (HKCU, затем HKLM).
func appPath(exe string) string {
	const sub = `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\`
	for _, hive := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		k, err := registry.OpenKey(hive, sub+exe, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		v, _, err := k.GetStringValue("")
		k.Close()
		if err != nil {
			continue
		}
		v = os.ExpandEnv(v)
		if st, serr := os.Stat(v); serr == nil && !st.IsDir() {
			return v
		}
	}
	return ""
}

// findExe — путь к браузеру: по подкаталогам в корнях, затем App Paths.
func (b Browser) findExe() string {
	for _, root := range roots {
		r := os.ExpandEnv(root)
		if r == "" {
			continue
		}
		for _, rel := range b.Paths {
			p := filepath.Join(r, filepath.FromSlash(rel))
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	return appPath(b.Exe)
}

// isRunning — запущен ли браузер: чтобы перечитать реестр, его надо перезапустить.
func (b Browser) isRunning() bool {
	out, err := executil.RunWithTimeout(5*time.Second, "tasklist", "/FI", "IMAGENAME eq "+b.Exe, "/NH", "/FO", "CSV")
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(out), strings.ToLower(`"`+b.Exe+`"`))
}

func regKey(b Browser) string {
	return b.Key + `\` + ID
}

// regVersion — версия пакета, записанная в реестре для браузера ("" = не установлено).
func regVersion(b Browser) string {
	k, err := registry.OpenKey(registry.CURRENT_USER, regKey(b), registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, err := k.GetStringValue("version")
	if err != nil {
		return ""
	}
	return v
}

// PkgPath — components\extension\zpui-extension.crx; "" — пакета нет.
func PkgPath(exeDir string) string {
	path := filepath.Join(exeDir, "components", "extension", File)
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	return path
}

// LocalDir — канонический каталог standalone-пакета установщика
// ZPUI-Extension-Setup: %LOCALAPPDATA%\ZPUI\extension.
func LocalDir() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "ZPUI", "extension")
}

// LocalPath — путь к standalone-пакету; "" — пакета нет.
func LocalPath() string {
	path := filepath.Join(LocalDir(), File)
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	return path
}

// LocalVersion — версия standalone-пакета ("" — пакета нет).
func LocalVersion() string {
	p := LocalPath()
	if p == "" {
		return ""
	}
	v, _ := ReadVersion(p)
	return v
}

// RemoveLocalPackage — удалить standalone-каталог с пакетом
// (%LOCALAPPDATA%\ZPUI\extension): часть семантики «удалить полностью»
// в модалке (обычное Uninstall снимает только регистрацию и политику).
// nil, когда каталога уже нет. Пакет в установке приложения
// (components\extension) не трогается — он часть дистрибутива.
func RemoveLocalPackage() error {
	return removeLocalPackageIn(LocalDir())
}

func removeLocalPackageIn(dir string) error {
	if _, err := os.Stat(dir); err != nil {
		return nil
	}
	return os.RemoveAll(dir)
}

// ReadVersion — версия из manifest.json внутри CRX-пакета.
func ReadVersion(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return ReadVersionBytes(data)
}

// Version — версия пакета в установке приложения ("" — пакета нет).
func Version(exeDir string) string {
	p := PkgPath(exeDir)
	if p == "" {
		return ""
	}
	v, _ := ReadVersion(p)
	return v
}

// Status — состояние одного браузера для модалки. Selected — авто-выбор
// в диалоге: браузеры, где расширение уже стоит, выбраны сами.
type Status struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Found            bool   `json:"found"`   // браузер найден на диске
	Running          bool   `json:"running"` // запущен — нужен перезапуск
	HasExtension     bool   `json:"has_extension"`
	InstalledVersion string `json:"installed_version"`
	// ProfileVersion — версия, реально распакованная в профиле браузера
	// (то, что браузер запускает сейчас). InstalledVersion из реестра может
	// обгонять её: браузер подтянет новую версию только после рестарта.
	ProfileVersion string `json:"profile_version"`
	// OutdatedInProfile — в профиле распакована более старая версия, чем
	// записана в реестре / лежит в пакете: «в браузере стоит старая версия».
	OutdatedInProfile bool `json:"outdated_in_profile"`
	// State — состояние в самом браузере (по профилю): enabled | disabled |
	// "" — браузер ещё не подхватил регистрацию.
	State string `json:"state"`
	// Forced — точка forced-install (политика) записана: браузер поставит и
	// включит плагин сам, после перезапуска.
	Forced   bool `json:"forced"`
	Selected bool `json:"selected"`
	// Enabled — достоверное «включён»: профиль показывает плагин включённым,
	// либо записана политика (браузер принудительно держит его включённым).
	Enabled bool `json:"enabled"`
	// PendingRestart — регистрация/политика записаны, но профиль плагина ещё
	// не показывает: браузер не перечитывал реестр — нужен его перезапуск.
	PendingRestart bool `json:"pending_restart"`
	// NeedsConfirmation — пакет стоит как внешний CRX и в профиле выключен,
	// политики нет: Chromium в этом режиме включает плагин только по явному
	// подтверждению пользователя (принудительного включения без политики нет).
	NeedsConfirmation bool `json:"needs_confirmation"`
	// PendingRemove — регистрация и политика уже сняты (удаление выполнено),
	// но ЗАПУЩЕННЫЙ браузер держит плагин в профиле до своего рестарта:
	// профиль всё ещё показывает «включён». Без этого поля модалка после
	// удаления показывала «Включён», блокировала «Установить» и предлагала
	// «обновить» устаревшую версию из профиля (владелец 06.12).
	PendingRemove bool `json:"pending_remove"`
}

// Состояние плагина в самом браузере (из профиля, а не из реестра):
// расширение есть в профиле, даже когда пользователь его выключил.
const (
	StateEnabled  = "enabled"  // включён хотя бы в одном профиле
	StateDisabled = "disabled" // есть в профиле, везде выключен
)

var (
	// newer — строго ли версия a новее b (updater.CompareVersions);
	// аплинк через SetVersionCmp, чтобы не тянуть updater в пакет.
	newer     = func(a, b string) bool { return false }
	newerOnce sync.Once
)

// SetVersionCmp — функция сравнения версий (см. newer).
func SetVersionCmp(fn func(a, b string) int) {
	newerOnce.Do(func() { newer = func(a, b string) bool { return fn(a, b) > 0 } })
}

// Пакет плагина, с которым работает приложение: берём более новый из
// установки (components\extension) и standalone-каталога установщика
// ZPUI-Extension-Setup (%LOCALAPPDATA%\ZPUI\extension). Без сравнения
// (updater не подключён) предпочтение у пакета приложения.
func Local(exeDir string) (path, ver, source string) {
	appPath, appVer := PkgPath(exeDir), ""
	if appPath != "" {
		appVer, _ = ReadVersion(appPath)
	}
	locPath, locVer := LocalPath(), ""
	if locPath != "" {
		locVer, _ = ReadVersion(locPath)
	}
	if locVer != "" && (appVer == "" || newer(locVer, appVer)) {
		return locPath, locVer, "local"
	}
	if appPath != "" && appVer != "" {
		return appPath, appVer, "app"
	}
	return "", "", ""
}

// EnsureLocalPackage — канонический standalone-пакет в
// %LOCALAPPDATA%\ZPUI\extension: если пакета приложения (components\extension)
// нет или он новее — копирует его в standalone-каталог. Единый путь установки:
// все внешние регистрации ссылаются только сюда, браузер не считает обновление
// новой установкой по другому пути (сброс включённости).
func EnsureLocalPackage(exeDir string) (path, ver string, err error) {
	return ensureLocalPackage(exeDir, LocalDir())
}

func ensureLocalPackage(exeDir, dir string) (string, string, error) {
	appPkg := PkgPath(exeDir)
	appVer := ""
	if appPkg != "" {
		appVer, _ = ReadVersion(appPkg)
	}
	locPath := filepath.Join(dir, File)
	locVer := ""
	if _, statErr := os.Stat(locPath); statErr == nil {
		locVer, _ = ReadVersion(locPath)
	}
	if locVer != "" && (appVer == "" || !newer(appVer, locVer)) {
		return locPath, locVer, nil
	}
	if appPkg == "" {
		if locVer != "" {
			return locPath, locVer, nil
		}
		return "", "", errors.New("пакет расширения не найден")
	}
	data, err := os.ReadFile(appPkg)
	if err != nil {
		return "", "", err
	}
	if err := WritePackageTo(dir, data); err != nil {
		return "", "", err
	}
	return locPath, appVer, nil
}

// UpdateURL — адрес Chromium update-манифеста для точки forced-install
// (ExtensionInstallForcelist); "" — сервер управления не задан.
func UpdateURL(server string) string {
	server = strings.TrimRight(strings.TrimSpace(server), "/")
	if server == "" {
		return ""
	}
	return server + "/updates/extension/update.xml"
}

var stateCache = struct {
	mu sync.Mutex
	m  map[string]stateCacheItem
}{m: map[string]stateCacheItem{}}

type stateCacheItem struct {
	mod  time.Time
	size int64
	res  profileState
}

// profileState — сводка по одному файлу Preferences: есть ли в нём запись
// о плагине, включён ли он и какая версия распакована (manifest.version).
type profileState struct {
	present int
	enabled bool
	version string
}

// readProfileState читает extensions.settings.<ID> из Preferences браузера.
// Файлы велики (мегабайты) и модалка их опрашивает — результат кэшируется
// по mtime+size и перечитывается только при изменении файла.
func readProfileState(path string) profileState {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return profileState{}
	}
	stateCache.mu.Lock()
	if c, ok := stateCache.m[path]; ok && c.mod.Equal(st.ModTime()) && c.size == st.Size() {
		stateCache.mu.Unlock()
		return c.res
	}
	stateCache.mu.Unlock()

	res := profileState{}
	data, err := os.ReadFile(path)
	if err == nil {
		var prefs struct {
			Extensions struct {
				Settings map[string]struct {
					State          *int  `json:"state"`
					DisableReasons []int `json:"disable_reasons"`
					Manifest       struct {
						Version string `json:"version"`
					} `json:"manifest"`
				} `json:"settings"`
			} `json:"extensions"`
		}
		if json.Unmarshal(data, &prefs) == nil {
			if e, ok := prefs.Extensions.Settings[ID]; ok {
				res.present++
				res.version = e.Manifest.Version
				// Современные Chromium ключ state вообще не пишут: включённость
				// выражается только через disable_reasons (пусто/нет ключа =
				// включён; [1] выключен пользователем, [256]/[8192] — внешний
				// CRX без подтверждения). state==1 — только старые профили.
				if (e.State == nil || *e.State == 1) && len(e.DisableReasons) == 0 {
					res.enabled = true
				}
			}
		}
	}

	stateCache.mu.Lock()
	stateCache.m[path] = stateCacheItem{mod: st.ModTime(), size: st.Size(), res: res}
	stateCache.mu.Unlock()
	return res
}

// verGreater — строго ли версия a новее b; "" считается отсутствием версии.
// Самодостаточное численное сравнение по сегментам: не зависит от инжекта
// updater.CompareVersions (SetVersionCmp) и работает в тестах как есть.
func verGreater(a, b string) bool {
	if a == "" || a == b {
		return false
	}
	if b == "" {
		return true
	}
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		x, y := 0, 0
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// profileSummary — состояние плагина по всем профилям браузера: StateEnabled /
// StateDisabled / "" и наибольшая из распакованных в профилях версий.
type profileSummary struct {
	state   string
	version string
}

// browserState — состояние плагина в профилях браузера: StateEnabled /
// StateDisabled, либо "" (ни в одном профиле плагина нет).
func (b Browser) browserState() string {
	return b.profileSummaryIn(os.Getenv("LOCALAPPDATA")).state
}

// profileSummary — состояние и версия плагина по реальным профилям браузера.
func (b Browser) profileSummary() profileSummary {
	return b.profileSummaryIn(os.Getenv("LOCALAPPDATA"))
}

// browserStateIn — browserState относительно заданного корня профилей
// (вместо %LOCALAPPDATA% — для тестов на временных каталогах).
func (b Browser) browserStateIn(base string) string {
	return b.profileSummaryIn(base).state
}

// profileSummaryIn — состояние и версия плагина по профилям относительно
// заданного корня. Запись о расширении Chromium на Windows хранит в
// «Secure Preferences» (защищённые настройки), «Preferences» — запасной
// источник; смотрим оба. Версию берём из manifest записи — это то, что
// браузер реально распаковал (реестр может обгонять профиль до рестарта);
// если manifest.version нет — фолбэк на распакованные каталоги
// Extensions\<ID>\<версия>_0.
func (b Browser) profileSummaryIn(base string) profileSummary {
	if base == "" {
		return profileSummary{}
	}
	present, enabled := 0, false
	sum := profileSummary{}
	for _, rel := range b.Profiles {
		root := filepath.Join(base, filepath.FromSlash(rel))
		if st, err := os.Stat(root); err != nil || !st.IsDir() {
			continue
		}
		// Сам каталог — профиль (Opera), либо подкаталоги Default / Profile*.
		dirs := []string{root}
		if entries, err := os.ReadDir(root); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					dirs = append(dirs, filepath.Join(root, e.Name()))
				}
			}
		}
		for _, d := range dirs {
			prefsVer, prefsPresent := "", false
			for _, name := range []string{"Preferences", "Secure Preferences"} {
				ps := readProfileState(filepath.Join(d, name))
				if ps.present == 0 {
					continue
				}
				prefsPresent = true
				present += ps.present
				enabled = enabled || ps.enabled
				if verGreater(ps.version, prefsVer) {
					prefsVer = ps.version
				}
			}
			if !prefsPresent {
				continue
			}
			// Запись в Preferences может не нести manifest.version, а каталог
			// распакованной версии в профиле есть — верен он тоже. Версия
			// учитывается только при записи о плагине (забытый каталог без
			// записи версию «не установленного» плагина не даёт).
			if dver := dirVersion(filepath.Join(d, "Extensions", ID)); verGreater(dver, prefsVer) {
				prefsVer = dver
			}
			if verGreater(prefsVer, sum.version) {
				sum.version = prefsVer
			}
		}
	}
	switch {
	case enabled:
		sum.state = StateEnabled
	case present > 0:
		sum.state = StateDisabled
	}
	return sum
}

// dirVersion — наибольшая версия из каталогов вида <версия>_0 в
// Extensions\<ID>\ (то, что Chromium распаковал в профиль); "" — каталога нет.
func dirVersion(extDir string) string {
	entries, err := os.ReadDir(extDir)
	if err != nil {
		return ""
	}
	best := ""
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		v := e.Name()
		if i := strings.LastIndexByte(v, '_'); i > 0 {
			if _, serr := strconv.Atoi(v[i+1:]); serr != nil {
				continue
			}
			v = v[:i]
		} else {
			continue
		}
		if verGreater(v, best) {
			best = v
		}
	}
	return best
}

// regPathExists — существует ли пакет, на который ссылается запись реестра.
func regPathExists(b Browser) bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, regKey(b), registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	p, _, err := k.GetStringValue("path")
	if err != nil || p == "" {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

// deriveStates — вычисление производных статусов из четырёх фактов:
// стоит ли внешняя регистрация, записана ли политика, что показывает
// профиль браузера (StateEnabled/StateDisabled/"") и отстаёт ли версия
// в профиле от записанной в реестр/пакет (outdated).
//   - enabled: профиль включён либо политика записана (браузер принудительно
//     включит и не даст выключить);
//   - pending_restart: регистрация/политика есть, но профиль ещё не
//     показывает включённый плагин (записи нет или осталась старая
//     «выключен») — браузер не перечитывал реестр, нужен перезапуск;
//     либо профиль включён, но распакована старая версия, а рестарт
//     доставит новую (реестр новее профиля, либо политика обновит с сервера);
//   - needs_confirmation: в профиле выключен и политики нет — внешний CRX
//     ждёт подтверждения пользователя (принудительного включения без
//     политики Chromium не имеет).
func deriveStates(registered, forced bool, state string, outdated bool) (enabled, pending, needsConfirmation bool) {
	enabled = state == StateEnabled || forced
	// Перезапуск нужен, когда браузер ещё не перечитывал реестр (записи в
	// профиле нет) либо включение придёт политикой при его старте. Выключенный
	// без политики плагин перезапуск не включает — там нужно подтверждение
	// пользователя, не pending_restart (UI показывает его вместо «Включить»).
	switch {
	case state == "":
		pending = registered || forced
	case state == StateEnabled:
		pending = outdated && (registered || forced)
	default:
		pending = forced
	}
	needsConfirmation = state == StateDisabled && !forced
	return enabled, pending, needsConfirmation
}

// derivePendingRemove — «удалено, ждёт рестарта браузера»: ни регистрации,
// ни политики, но профиль запущенного браузера всё ещё показывает включённый
// CRX (Chromium переписывает Preferences только при старте). Зеркало
// pending_restart для сценария удаления.
func derivePendingRemove(registered, forced bool, state string) bool {
	return !registered && !forced && state == StateEnabled
}

// List — браузеры на этой машине и состояние расширения в каждом.
// has_extension = расширение стоит в браузере: регистрация в реестре или
// запись в профиле (выключенное тоже считается установленным).
// state — состояние в профиле: enabled | disabled | "" (браузер ещё не
// подхватил регистрацию — нужен его перезапуск). installed_version — что
// реально запускает браузер: версия из профиля, а без записи в профиле —
// из реестра (зарегистрирована, но ещё не подхвачена).
func List(exeDir string) []Status {
	_, pkgVer, _ := Local(exeDir)
	out := make([]Status, 0, len(browsers))
	for _, b := range browsers {
		exe := b.findExe()
		ver, state := "", ""
		registered := false
		sum := profileSummary{}
		if exe != "" {
			// Регистрация есть, а пакета, на который она ссылается, уже нет —
			// браузер снимет расширение при старте, считаем не установленным.
			if v := regVersion(b); v != "" && regPathExists(b) {
				ver = v
				registered = true
			}
			sum = b.profileSummary()
			state = sum.state
		}
		forced := b.Policies != "" && forcelistSet(b)
		// «В браузере стоит старая версия»: профиль распаковал более раннюю,
		// чем записано в реестре / лежит в пакете. pending_restart из этого
		// загорается, только если рестарт реально доставит новое: реестр
		// новее профиля, либо политика обновит пакет с сервера.
		outdated := sum.version != "" && (verGreater(ver, sum.version) || verGreater(pkgVer, sum.version))
		pendingOutdated := sum.version != "" && (verGreater(ver, sum.version) ||
			(forced && verGreater(pkgVer, sum.version)))
		enabled, pending, needsConf := deriveStates(registered, forced, state, pendingOutdated)
		// Удаление выполнено (ни регистрации, ни политики), но запущенный
		// браузер ещё держит включённый CRX в профиле — применится при его
		// рестарте. Зеркало pending_restart, только для удаления.
		pendingRemove := derivePendingRemove(registered, forced, state)
		has := ver != "" || state != ""
		// installed_version — что реально запускает браузер: версия из профиля
		// (запись есть), а без записи — из реестра (зарегистрирована, но ещё
		// не подхвачена браузером).
		installed := ver
		if state != "" && sum.version != "" {
			installed = sum.version
		}
		out = append(out, Status{
			ID:                b.ID,
			Name:              b.Name,
			Found:             exe != "",
			Running:           exe != "" && b.isRunning(),
			HasExtension:      has,
			InstalledVersion:  installed,
			ProfileVersion:    sum.version,
			OutdatedInProfile: outdated,
			State:             state,
			Forced:            forced,
			Selected:          has,
			Enabled:           enabled,
			PendingRestart:    pending,
			NeedsConfirmation: needsConf,
			PendingRemove:     pendingRemove,
		})
	}
	return out
}

// Install — регистрирует пакет приложения (components\extension\) в выбранных
// браузерах. Тонкая обёртка над InstallPath.
func Install(exeDir string, ids []string) map[string]string {
	path, ver, _ := Local(exeDir)
	return InstallPath(path, ver, ids)
}

// InstallPath — записывает в реестр выбранных браузеров явный путь к пакету
// и его версию (пакет приложения или standalone). Браузер подхватывает пакет
// при следующем старте. Ошибки — по браузерам.
func InstallPath(pkg, ver string, ids []string) map[string]string {
	fails := map[string]string{}
	for _, id := range ids {
		b, ok := byID(id)
		if !ok {
			fails[id] = "неизвестный браузер"
			continue
		}
		if pkg == "" {
			fails[id] = "пакет расширения не найден"
			continue
		}
		if err := write(b, pkg, ver); err != nil {
			fails[id] = err.Error()
		}
	}
	return fails
}

func write(b Browser, pkg, ver string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, regKey(b), registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetStringValue("path", pkg); err != nil {
		return err
	}
	return k.SetStringValue("version", ver)
}

// Uninstall — снимает регистрацию расширения в выбранных браузерах:
// внешнюю запись реестра и точку forced-install (браузер уберёт его при
// следующем старте). «Удалить полностью» (плюс standalone-пакет) —
// app-биндинг UninstallExtensionFull поверх этого вызова. Записи при старте
// ZPUI никто не восстанавливает: установка — только явное действие юзера
// (решение владельца).
func Uninstall(ids []string) map[string]string {
	fails := map[string]string{}
	for _, id := range ids {
		b, ok := byID(id)
		if !ok {
			fails[id] = "неизвестный браузер"
			continue
		}
		if err := registry.DeleteKey(registry.CURRENT_USER, regKey(b)); err != nil && !errors.Is(err, registry.ErrNotExist) {
			fails[id] = err.Error()
		}
		if err := clearForcelist(b); err != nil {
			fails[id] = err.Error()
		}
	}
	return fails
}

// RegistrationPath — путь пакета в текущей внешней регистрации браузера
// ("" — регистрации нет). Для контроля каноничности пути при старте.
func RegistrationPath(id string) string {
	b, ok := byID(id)
	if !ok {
		return ""
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, regKey(b), registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	p, _, err := k.GetStringValue("path")
	if err != nil {
		return ""
	}
	return p
}

// OpenExtensionsPage — открывает в браузере страницу расширений на карточке
// ZPUI: там пользователь включает расширение (один раз после установки).
func OpenExtensionsPage(id string) error {
	b, ok := byID(id)
	if !ok {
		return fmt.Errorf("неизвестный браузер: %s", id)
	}
	exe := b.findExe()
	if exe == "" {
		return fmt.Errorf("%s не найден", b.Name)
	}
	return executil.DetachedCmd(exe, fmt.Sprintf("%s://extensions/?id=%s", b.Scope, ID)).Start()
}

// WritePackage — атомарная замена пакета приложения при обновлении с сервера.
func WritePackage(exeDir string, data []byte) error {
	return WritePackageTo(filepath.Join(exeDir, "components", "extension"), data)
}

// WritePackageTo — атомарная замена пакета в произвольном каталоге
// (standalone-установщик пишет его в %LOCALAPPDATA%\ZPUI\extension).
func WritePackageTo(dir string, data []byte) error {
	v, err := ReadVersionBytes(data)
	if err != nil || v == "" {
		return errors.New("скачанный файл — не CRX-пакет расширения")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(dir, File+".part")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, File)); err != nil {
		os.Remove(tmp)
		return err
	}
	_ = components.WriteVersionAt(dir, v)
	return nil
}

// WriteLocalPackage — атомарная запись standalone-пакета.
func WriteLocalPackage(data []byte) error {
	return WritePackageTo(LocalDir(), data)
}

// ReadVersionBytes — версия из manifest.json внутри CRX-пакета в памяти.
func ReadVersionBytes(data []byte) (string, error) {
	if len(data) < 12 || string(data[:4]) != "Cr24" {
		return "", errors.New("не CRX-пакет")
	}
	off := 12 + int(binary.LittleEndian.Uint32(data[8:12]))
	if off >= len(data) {
		return "", errors.New("битый CRX-заголовок")
	}
	zr, err := zip.NewReader(bytes.NewReader(data[off:]), int64(len(data)-off))
	if err != nil {
		return "", err
	}
	for _, f := range zr.File {
		if f.Name != "manifest.json" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		defer rc.Close()
		var m struct {
			Version string `json:"version"`
		}
		if err := json.NewDecoder(rc).Decode(&m); err != nil {
			return "", err
		}
		return m.Version, nil
	}
	return "", errors.New("в пакете нет manifest.json")
}
