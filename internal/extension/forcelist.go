package extension

// Точка forced-install (спека 2026-12-03-plugin-reliability, R1/R2):
// ExtensionInstallForcelist в HKCU\Software\Policies\<вендор>\<браузер>.
// Значение записи — "<ID>;<update_url>", update_url — Chromium update-манифест
// (GUpdate XML) на сервере управления. Браузер сам скачивает пакет, ставит его
// ВКЛЮЧЁННЫМ и не даёт пользователю выключить — ручное включение и сброс
// включённости при обновлениях исчезают. Приоритет политики выше внешней
// записи реестра, поэтому обе точки не конфликтуют: внешний путь остаётся
// запасным на случай недоступности сервера.
//
// Проверено по ADMX-шаблонам вендоров: Chrome (Policies\Google\Chrome),
// Edge (Policies\Microsoft\Edge), Яндекс (Policies\Yandex\YandexBrowser);
// Brave/Vivaldi — по их шаблонам, Opera — не гарантирована (там остаётся
// внешний путь). Чужие записи ключа не трогаем: пишем в свободный слот,
// удаляем только значения со своим ID.

import (
	"strconv"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// forcelistValue — значение записи политики для расширения.
func forcelistValue(updateURL string) string {
	return ID + ";" + updateURL
}

// SetForcelist — записать точку forced-install в выбранных браузерах.
// Повторная запись (например, со сменой адреса сервера) обновляет слот.
func SetForcelist(updateURL string, ids []string) map[string]string {
	fails := map[string]string{}
	val := forcelistValue(updateURL)
	for _, id := range ids {
		b, ok := byID(id)
		if !ok {
			fails[id] = "неизвестный браузер"
			continue
		}
		if err := setForcelist(b, val); err != nil {
			fails[id] = err.Error()
		}
	}
	return fails
}

func setForcelist(b Browser, val string) error {
	if b.Policies == "" {
		// Политика для браузера не заявлена — работает внешний путь.
		return nil
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, b.Policies, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	// Наши устаревшие записи (сменой URL или каталога) убрать, чужие не трогать.
	if names, nerr := k.ReadValueNames(-1); nerr == nil {
		for _, n := range names {
			if v, _, verr := k.GetStringValue(n); verr == nil && v != val && isOurForcelistValue(v) {
				if derr := k.DeleteValue(n); derr != nil {
					return derr
				}
			}
		}
	}
	if names, nerr := k.ReadValueNames(-1); nerr == nil {
		for _, n := range names {
			if v, _, verr := k.GetStringValue(n); verr == nil && v == val {
				return nil
			}
		}
	}
	// Свободный слот: "1", "2", ... — чужие значения не перезаписываем.
	for i := 1; i < 1000; i++ {
		name := strconv.Itoa(i)
		if _, _, err := k.GetStringValue(name); err == nil {
			continue
		}
		return k.SetStringValue(name, val)
	}
	return nil
}

// clearForcelist — убрать нашу запись политики браузера (чужие значения
// остаются). Ключ без значений удалить.
func clearForcelist(b Browser) error {
	if b.Policies == "" {
		return nil
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, b.Policies, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return nil // ключа нет — убирать нечего
	}
	names, nerr := k.ReadValueNames(-1)
	if nerr != nil {
		k.Close()
		return nerr
	}
	removed := 0
	for _, n := range names {
		if v, _, verr := k.GetStringValue(n); verr == nil && isOurForcelistValue(v) {
			if derr := k.DeleteValue(n); derr == nil {
				removed++
			}
		}
	}
	k.Close()
	if len(names)-removed > 0 {
		return nil // в ключе остались чужие значения
	}
	err = registry.DeleteKey(registry.CURRENT_USER, b.Policies)
	if err != nil && !isRegNotExist(err) {
		return err
	}
	return nil
}

// ClearForcelist — снять нашу точку forced-install в выбранных браузерах
// (чужие записи не трогаются). Мёртвая политика (сервер недоступен/выпуска
// нет) заставляет браузер при каждом старте пытаться скачать плагин по
// update.xml и снимает его, приглушая внешнюю регистрацию: политика
// записывается только явным действием юзера (Установить/Обновить из модалки,
// при живом сервере с выпуском) и проверяется на живость в тот же момент.
func ClearForcelist(ids []string) map[string]string {
	fails := map[string]string{}
	for _, id := range ids {
		b, ok := byID(id)
		if !ok {
			fails[id] = "неизвестный браузер"
			continue
		}
		if err := clearForcelist(b); err != nil {
			fails[id] = err.Error()
		}
	}
	return fails
}

// forcelistSet — записана ли уже наша точка forced-install.
func forcelistSet(b Browser) bool {
	if b.Policies == "" {
		return false
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, b.Policies, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	names, err := k.ReadValueNames(-1)
	if err != nil {
		return false
	}
	for _, n := range names {
		if v, _, verr := k.GetStringValue(n); verr == nil && isOurForcelistValue(v) {
			return true
		}
	}
	return false
}

func isOurForcelistValue(v string) bool {
	return strings.HasPrefix(v, ID+";")
}

func isRegNotExist(err error) bool {
	return err == registry.ErrNotExist
}
