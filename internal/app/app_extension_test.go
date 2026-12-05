package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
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

// TestUninstallExtensionFull — «удалить полностью»: контракт ответа и гейды.
// Реальную систему (реестр/пакет) тест не трогает: ошибки валидации
// возвращаются до purge, переключение флага авто-установки проверяется
// через конфиг.
func TestUninstallExtensionFull(t *testing.T) {
	t.Setenv("ZPUI_TEST_NO_SYSTEM", "1")
	a, _ := newTestApp(t)

	if !a.cfg.GetExtensionAutoInstall() {
		t.Fatal("дефолт авто-установки в тестовом конфиге должен быть включён")
	}

	// Пустой список — отказ до всяких записей.
	if resp := a.UninstallExtensionFull([]interface{}{}); resp["error"] == nil {
		t.Fatalf("пустой список обязан дать ошибку, got %v", resp)
	}

	// Неизвестный браузер — ошибка снятия регистрации, purge не выполняется,
	// флаг авто-установки не трогается.
	resp := a.UninstallExtensionFull([]interface{}{"nexus"})
	if resp["error"] == nil {
		t.Fatalf("неизвестный браузер обязан дать ошибку, got %v", resp)
	}
	if !a.cfg.GetExtensionAutoInstall() {
		t.Fatal("флаг авто-установки не должен меняться при ошибке удаления")
	}

	// Переключение флага (что биндинг делает после успешного удаления).
	a.setExtensionAutoInstall(false)
	if a.cfg.GetExtensionAutoInstall() {
		t.Fatal("setExtensionAutoInstall(false) не выключил флаг")
	}
	a.setExtensionAutoInstall(true)
}

