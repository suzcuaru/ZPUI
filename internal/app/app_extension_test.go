package app

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows/registry"

	"zpui/internal/extension"
)

// extManifestServer — мок GET /updates/extension: body решает сценарий.
func extManifestServer(t *testing.T, body map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}))
}

// TestEnableForcelist — политика включения записывается только когда сервер
// управления жив и выпуск плагина на нём есть. Пустой список браузеров —
// записей в реестр нет, проверяется только решение.
func TestEnableForcelist(t *testing.T) {
	a, _ := newTestApp(t)

	// Сервер жив, выпуск есть — политика.
	srv := extManifestServer(t, map[string]any{"status": "ok", "version": "1.0.1", "sha256": ""})
	defer srv.Close()
	prev := ServerURL
	ServerURL = srv.URL
	mode, reason := a.enableForcelist([]string{})
	ServerURL = prev
	if mode != "policy" || reason != "" {
		t.Fatalf("release on server: mode=%q reason=%q, want policy/\"\"", mode, reason)
	}

	// Сервер жив, выпуска нет — внешний путь с внятной причиной.
	srv2 := extManifestServer(t, map[string]any{"status": "ok"})
	defer srv2.Close()
	ServerURL = srv2.URL
	mode, reason = a.enableForcelist([]string{})
	ServerURL = prev
	if mode != "external" || reason == "" {
		t.Fatalf("no release: mode=%q reason=%q, want external/<reason>", mode, reason)
	}

	// Сервер недоступен — внешний путь.
	ServerURL = "http://127.0.0.1:1" // connection refused
	mode, reason = a.enableForcelist([]string{})
	ServerURL = prev
	if mode != "external" || reason == "" {
		t.Fatalf("server down: mode=%q reason=%q, want external/<reason>", mode, reason)
	}

	// Сервер не задан — внешний путь.
	ServerURL = ""
	mode, reason = a.enableForcelist([]string{})
	ServerURL = prev
	if mode != "external" || reason == "" {
		t.Fatalf("no server: mode=%q reason=%q, want external/<reason>", mode, reason)
	}
}

// TestUninstallExtensionFull — «удалить полностью»: гейды валидации до
// всяких записей в реальную систему.
func TestUninstallExtensionFull(t *testing.T) {
	t.Setenv("ZPUI_TEST_NO_SYSTEM", "1")
	a, _ := newTestApp(t)

	// Пустой список — отказ до всяких записей.
	if resp := a.UninstallExtensionFull([]interface{}{}); resp["error"] == nil {
		t.Fatalf("пустой список обязан дать ошибку, got %v", resp)
	}

	// Неизвестный браузер — ошибка снятия регистрации, purge не выполняется.
	if resp := a.UninstallExtensionFull([]interface{}{"nexus"}); resp["error"] == nil {
		t.Fatalf("неизвестный браузер обязан дать ошибку, got %v", resp)
	}
}

// testCrx — минимальный CRX3-контейнер с manifest.json (подпись не важна:
// читается только версия из манифеста).
func testCrx(t *testing.T, version string) []byte {
	t.Helper()
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	w, err := zw.Create("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(`{"manifest_version":3,"name":"ZPUI","version":"` + version + `"}`)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	header := []byte{0x12, 0x02, 0x08, 0x01}
	out := []byte("Cr24")
	out = binary.LittleEndian.AppendUint32(out, 3)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(header)))
	out = append(out, header...)
	return append(out, archive.Bytes()...)
}

// vivaldiRegKeys — жертственные ключи реестра для тестов явной установки
// (vivaldi на тестовых машинах не установлен; чужие значения — skip).
func vivaldiRegKeys(t *testing.T) (extKey, policyKey string) {
	t.Helper()
	const id = extension.ID
	return `Software\Vivaldi\Extensions\` + id,
		`Software\Policies\Vivaldi\ExtensionInstallForcelist`
}

// TestInstallExtensionExplicit — плагин пишется в браузеры ТОЛЬКО явным
// действием юзера (решение владельца): явная установка ставит и внешнюю
// регистрацию (HKCU), и политику forcelist; «Удалить» снимает обе — и после
// рестарта ZPUI их никто не возвращает (стартовых писателей в коде больше
// нет). Реестр — живой HKCU на редком браузере с обязательной уборкой;
// standalone-каталог и профили — в подменённом LOCALAPPDATA. Запись в
// HKCU\Software\Policies требует повышенных прав на части систем: там
// проверяется регистрация и снятие, политическая часть помечается skip.
func TestInstallExtensionExplicit(t *testing.T) {
	t.Setenv("ZPUI_TEST_NO_SYSTEM", "1")
	t.Setenv("LOCALAPPDATA", t.TempDir())
	a, _ := newTestApp(t)
	a.exeDir = t.TempDir()
	// MCP уже включён: ensureExtLink выйдет рано и не станет поднимать сервер.
	if err := a.cfg.SetMcpEnabled(true); err != nil {
		t.Fatal(err)
	}

	extKey, policyKey := vivaldiRegKeys(t)
	// Гард: ключи уже заняты живыми значениями — не трогаем реальную систему.
	policyOK := true
	if k, err := registry.OpenKey(registry.CURRENT_USER, policyKey, registry.QUERY_VALUE); err == nil {
		names, _ := k.ReadValueNames(-1)
		k.Close()
		if len(names) > 0 {
			t.Skip("ключ политики vivaldi уже содержит значения — не трогаем живую систему")
		}
	} else if !os.IsNotExist(err) {
		// Ключ есть, но не читается (права) — среда ограничена.
		policyOK = false
		t.Logf("ключ политики vivaldi нечитаем, политическая часть скипается: %v", err)
	} else {
		// Проба записи: песочницы и не-elevated среды блокируют
		// HKCU\Software\Policies; созданный под пробу пустой ключ убираем.
		k, opened, cerr := registry.CreateKey(registry.CURRENT_USER, policyKey, registry.SET_VALUE)
		if cerr != nil {
			policyOK = false
			t.Logf("запись политики недоступна в этой среде, политическая часть скипается: %v", cerr)
		} else {
			k.Close()
			if !opened {
				_ = registry.DeleteKey(registry.CURRENT_USER, policyKey)
			}
		}
	}
	if _, err := registry.OpenKey(registry.CURRENT_USER, extKey, registry.QUERY_VALUE); err == nil {
		t.Skip("ключ регистрации vivaldi уже существует — не трогаем живую систему")
	}
	t.Cleanup(func() { _ = extension.Uninstall([]string{"vivaldi"}) })

	// Пакет в «установке приложения».
	pkgDir := filepath.Join(a.exeDir, "components", "extension")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, extension.File), testCrx(t, "1.0.5"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv := extManifestServer(t, map[string]any{"status": "ok", "version": "1.0.5", "sha256": ""})
	defer srv.Close()
	prev := ServerURL
	ServerURL = srv.URL
	t.Cleanup(func() { ServerURL = prev })

	resp := a.InstallExtension([]interface{}{"vivaldi"})
	if resp["status"] != "ok" {
		t.Fatalf("установка не удалась: %v", resp)
	}

	// Внешняя регистрация записана и указывает на канонический standalone-путь.
	k, err := registry.OpenKey(registry.CURRENT_USER, extKey, registry.QUERY_VALUE)
	if err != nil {
		t.Fatalf("ключ регистрации после явной установки: %v", err)
	}
	path, _, _ := k.GetStringValue("path")
	ver, _, _ := k.GetStringValue("version")
	k.Close()
	if ver != "1.0.5" {
		t.Fatalf("version в реестре = %q, want 1.0.5", ver)
	}
	wantPath := filepath.Join(os.Getenv("LOCALAPPDATA"), "ZPUI", "extension", extension.File)
	if path != wantPath {
		t.Fatalf("path = %q, want %q", path, wantPath)
	}

	// Политика записана (сервер-стаб жив, выпуск есть); когда среда не даёт
	// писать HKCU\Software\Policies — только фиксируем пропуск части.
	if !policyOK {
		t.Logf("политическая часть пропущена: запись HKCU\\Software\\Policies недоступна")
	} else {
		k, err = registry.OpenKey(registry.CURRENT_USER, policyKey, registry.QUERY_VALUE)
		if err != nil {
			t.Fatalf("ключ политики после явной установки: %v", err)
		}
		names, _ := k.ReadValueNames(-1)
		k.Close()
		ours := 0
		for _, n := range names {
			if k2, e2 := registry.OpenKey(registry.CURRENT_USER, policyKey, registry.QUERY_VALUE); e2 == nil {
				v, _, verr := k2.GetStringValue(n)
				k2.Close()
				if verr == nil && (v == extension.ID+";"+srv.URL+"/updates/extension/update.xml") {
					ours++
				}
			}
		}
		if ours != 1 {
			t.Fatalf("наших записей политики: %d, want 1 (values=%v)", ours, names)
		}
	}

	// «Удалить» снимает регистрацию и политику.
	if r := a.UninstallExtension([]interface{}{"vivaldi"}); r["status"] != "ok" {
		t.Fatalf("удаление не удалось: %v", r)
	}
	if _, err := registry.OpenKey(registry.CURRENT_USER, extKey, registry.QUERY_VALUE); !os.IsNotExist(err) {
		t.Fatalf("ключ регистрации пережил удаление: %v", err)
	}
	if policyOK {
		if _, err := registry.OpenKey(registry.CURRENT_USER, policyKey, registry.QUERY_VALUE); !os.IsNotExist(err) {
			t.Fatalf("ключ политики пережил удаление: %v", err)
		}
	}

	// Контракт info: поле auto_install удалено из ответа.
	info := a.GetExtensionInfo()
	if _, has := info["auto_install"]; has {
		t.Fatal("поле auto_install должно быть убрано из /api/extension/info")
	}
}
