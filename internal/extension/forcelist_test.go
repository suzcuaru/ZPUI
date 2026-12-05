package extension

import (
	"testing"

	"golang.org/x/sys/windows/registry"
)

// TestForcelistRegistry — реальная запись политики (guard: ключ уже занят
// чужими значениями — тест пропускается, реальную систему не трогаем).
// Пишется редкий браузер, чужая запись переживает наши установку и снятие.
func TestForcelistRegistry(t *testing.T) {
	b, ok := byID("vivaldi")
	if !ok {
		t.Fatal("vivaldi пропал из списка браузеров")
	}
	if b.Policies == "" {
		t.Fatal("у vivaldi должен быть ключ политики")
	}

	keyExisted := false
	if k, err := registry.OpenKey(registry.CURRENT_USER, b.Policies, registry.QUERY_VALUE); err == nil {
		names, _ := k.ReadValueNames(-1)
		k.Close()
		if len(names) > 0 {
			t.Skip("ключ политики уже содержит значения — не трогаем реальную систему")
		}
		keyExisted = true
	}
	t.Cleanup(func() {
		_ = clearForcelist(b)
		if k, err := registry.OpenKey(registry.CURRENT_USER, b.Policies, registry.SET_VALUE); err == nil {
			_ = k.DeleteValue("777")
			k.Close()
		}
		if !keyExisted {
			_ = registry.DeleteKey(registry.CURRENT_USER, b.Policies)
		}
	})

	url := "http://127.0.0.1:1/updates/extension/update.xml"

	// До установки политики forcelistSet — false.
	if forcelistSet(b) {
		t.Fatal("до записи политики forcelistSet = true")
	}

	// Чужая запись (должна пережить наши установку и снятие).
	if k, _, err := registry.CreateKey(registry.CURRENT_USER, b.Policies, registry.SET_VALUE|registry.QUERY_VALUE); err != nil {
		t.Skipf("registry unavailable: %v", err)
	} else {
		_ = k.SetStringValue("777", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa;http://foreign/update.xml")
		k.Close()
	}

	if fails := SetForcelist(url, []string{"vivaldi"}); len(fails) != 0 {
		t.Fatalf("SetForcelist: %v", fails)
	}
	if !forcelistSet(b) {
		t.Fatal("после SetForcelist forcelistSet = false")
	}
	// Повторная запись с тем же URL не плодит дубли.
	if fails := SetForcelist(url, []string{"vivaldi"}); len(fails) != 0 {
		t.Fatalf("second SetForcelist: %v", fails)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, b.Policies, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	names, _ := k.ReadValueNames(-1)
	ours := 0
	for _, n := range names {
		if v, _, verr := k.GetStringValue(n); verr == nil && isOurForcelistValue(v) {
			ours++
		}
	}
	k.Close()
	if ours != 1 {
		t.Fatalf("наших записей в политике: %d, want 1", ours)
	}
	// Чужая запись на месте.
	k, err = registry.OpenKey(registry.CURRENT_USER, b.Policies, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	fv, _, ferr := k.GetStringValue("777")
	k.Close()
	if ferr != nil || fv != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa;http://foreign/update.xml" {
		t.Fatalf("чужая запись повреждена: %q err=%v", fv, ferr)
	}

	// Uninstall снимает нашу запись и не трогает чужую.
	if fails := Uninstall([]string{"vivaldi"}); len(fails) != 0 {
		t.Fatalf("Uninstall: %v", fails)
	}
	if forcelistSet(b) {
		t.Fatal("после Uninstall forcelistSet = true")
	}
	k, err = registry.OpenKey(registry.CURRENT_USER, b.Policies, registry.QUERY_VALUE)
	if err != nil {
		t.Fatalf("ключ политики пропал вместе с чужой записью: %v", err)
	}
	_, _, ferr = k.GetStringValue("777")
	k.Close()
	if ferr != nil {
		t.Fatalf("чужая запись удалена Uninstall: %v", ferr)
	}
}
