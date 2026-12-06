package extension

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDeriveStates — производные статусы модалки из четырёх фактов
// (регистрация, политика, профиль, отставание версии в профиле).
func TestDeriveStates(t *testing.T) {
	cases := []struct {
		name                        string
		registered, forced          bool
		state                       string
		outdated                    bool
		enabled, pending, needsConf bool
	}{
		{"nothing", false, false, "", false, false, false, false},
		{"external registered, browser not started", true, false, "", false, false, true, false},
		{"policy only, browser not started", false, true, "", false, true, true, false},
		{"registered+policy, browser not started", true, true, "", false, true, true, false},
		{"enabled in profile", true, false, StateEnabled, false, true, false, false},
		{"disabled in profile, no policy", true, false, StateDisabled, false, false, false, true},
		// BUG-2: политика+регистрация записаны, в профиле осталась старая
		// запись «выключен» (disable_reasons=[256]) — плагин мёртв до
		// перезапуска браузера, pending_restart обязан быть true.
		{"stale disabled profile, registration+policy", true, true, StateDisabled, false, true, true, false},
		{"stale disabled profile, policy only", false, true, StateDisabled, false, true, true, false},
		// Отставание версии в профиле: включённый плагин старой версии при
		// живой регистрации/политике — рестарт доставит новую (включая сценарий
		// «Обновить в браузерах» после обновления пакета 1.0.3→1.0.5).
		{"enabled, outdated, registered", true, false, StateEnabled, true, true, true, false},
		{"enabled, outdated, forced", true, true, StateEnabled, true, true, true, false},
		{"enabled, outdated, no delivery", false, false, StateEnabled, true, true, false, false},
		{"disabled without policy, outdated — подтверждение, не рестарт", true, false, StateDisabled, true, false, false, true},
	}
	for _, c := range cases {
		enabled, pending, needsConf := deriveStates(c.registered, c.forced, c.state, c.outdated)
		if enabled != c.enabled || pending != c.pending || needsConf != c.needsConf {
			t.Errorf("%s: got enabled=%v pending=%v needsConf=%v, want %v/%v/%v",
				c.name, enabled, pending, needsConf, c.enabled, c.pending, c.needsConf)
		}
	}
}

// TestDerivePendingRemove — «удалено, ждёт рестарта»: ни регистрации, ни
// политики, но профиль запущенного браузера ещё показывает включённый CRX
// (владелец 06.12: после «Удалить полностью» модалка показывала зелёный
// «Включён», блокировала «Установить» и предлагала обновить старую версию).
func TestDerivePendingRemove(t *testing.T) {
	cases := []struct {
		name               string
		registered, forced bool
		state              string
		want               bool
	}{
		{"registered removed, browser still holds enabled CRX", false, false, StateEnabled, true},
		{"nothing at all", false, false, "", false},
		{"disabled CRX without policy — confirmation, not remove", false, false, StateDisabled, false},
		{"still registered", true, false, StateEnabled, false},
		{"still forced", false, true, StateEnabled, false},
		{"registered+forced, browser not started", true, true, "", false},
	}
	for _, c := range cases {
		if got := derivePendingRemove(c.registered, c.forced, c.state); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// запись extensions.settings.<ID> в файле настроек Chromium (entry — тело
// записи без фигурных скобок).
func prefsFile(t *testing.T, dir, name, entry string) {
	t.Helper()
	body := `{"extensions":{"settings":{"` + ID + `":{` + entry + `}}}}`
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestBrowserStateInSecurePreferences — Chromium на Windows хранит запись о
// расширении в «Secure Preferences»: включённый плагин обязан опознаваться
// и по нему, без «Preferences».
func TestBrowserStateInSecurePreferences(t *testing.T) {
	b, ok := byID("chrome")
	if !ok {
		t.Fatal("chrome пропал из списка браузеров")
	}

	// Только Secure Preferences, включён — раньше возвращалось "" (модалка
	// не показывала «включён»).
	base := t.TempDir()
	profile := filepath.Join(base, "Google", "Chrome", "User Data", "Default")
	if err := os.MkdirAll(profile, 0o755); err != nil {
		t.Fatal(err)
	}
	prefsFile(t, profile, "Secure Preferences", `"state":1,"disable_reasons":[]`)
	if got := b.browserStateIn(base); got != StateEnabled {
		t.Fatalf("secure preferences enabled: got %q, want %q", got, StateEnabled)
	}

	// Только Preferences, выключен (state 0 + причина) — disabled.
	base2 := t.TempDir()
	profile2 := filepath.Join(base2, "Google", "Chrome", "User Data", "Default")
	if err := os.MkdirAll(profile2, 0o755); err != nil {
		t.Fatal(err)
	}
	prefsFile(t, profile2, "Preferences", `"state":0,"disable_reasons":[1]`)
	if got := b.browserStateIn(base2); got != StateDisabled {
		t.Fatalf("preferences disabled: got %q, want %q", got, StateDisabled)
	}

	// Живой профиль современного Chromium (Chrome 158 / Edge 142 / Яндекс
	// 25.8): ключа state нет вообще, включённость — только пустой
	// disable_reasons. Раньше это трактовалось как «не включён».
	base3 := t.TempDir()
	profile3 := filepath.Join(base3, "Google", "Chrome", "User Data", "Default")
	if err := os.MkdirAll(profile3, 0o755); err != nil {
		t.Fatal(err)
	}
	prefsFile(t, profile3, "Secure Preferences", `"disable_reasons":[]`)
	if got := b.browserStateIn(base3); got != StateEnabled {
		t.Fatalf("modern profile without state key: got %q, want %q", got, StateEnabled)
	}

	// Профилей нет — "".
	if got := b.browserStateIn(t.TempDir()); got != "" {
		t.Fatalf("empty base: got %q, want \"\"", got)
	}
	// Пустой корень — "" без паники.
	if got := b.browserStateIn(""); got != "" {
		t.Fatalf("empty root: got %q", got)
	}
}

// TestReadProfileStateForms — матрица форм записи extensions.settings.<ID>:
// старая синтетическая (state:1) и живые формы современных Chromium, где
// ключ state не пишется вовсе, а включённость выражается только через
// disable_reasons ([1] выключен пользователем, [256] DISABLE_NOT_VERIFIED,
// [8192] внешний без подтверждения).
func TestReadProfileStateForms(t *testing.T) {
	cases := []struct {
		name  string
		entry string
		want  bool
	}{
		// Легаси-форма (старые Chromium), регресс-совместимость.
		{"legacy enabled: state 1, no reasons", `"state":1,"disable_reasons":[]`, true},
		{"legacy enabled: state 1 only", `"state":1`, true},
		{"legacy disabled: state 0 + reason", `"state":0,"disable_reasons":[1]`, false},
		{"legacy disabled: state 0, no reasons", `"state":0,"disable_reasons":[]`, false},
		// Живые формы современных Chromium.
		{"modern enabled: no keys at all", ``, true},
		{"modern enabled: empty disable_reasons", `"disable_reasons":[]`, true},
		{"disabled by user: reasons [1]", `"disable_reasons":[1]`, false},
		{"external not verified: reasons [256]", `"disable_reasons":[256]`, false},
		{"external unconfirmed: reasons [8192]", `"disable_reasons":[8192]`, false},
		{"several reasons", `"disable_reasons":[1,256]`, false},
	}
	for _, c := range cases {
		// t.TempDir уникален на вызов — кэш readProfileState по пути не
		// пересекается между кейсами; имя кейса в путь не годится (двоеточия
		// недопустимы в именах Windows).
		dir := filepath.Join(t.TempDir(), "profile")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		prefsFile(t, dir, "Preferences", c.entry)
		ps := readProfileState(filepath.Join(dir, "Preferences"))
		if ps.present != 1 || ps.enabled != c.want {
			t.Errorf("%s: got present=%d enabled=%v, want present=1 enabled=%v",
				c.name, ps.present, ps.enabled, c.want)
		}
	}
}

// TestPendingRestartOnStaleDisabledProfile — живой кейс BUG-2: браузер
// выключен, регистрация и политика записаны, но в профиле осталась старая
// запись disable_reasons=[256]. Плагин мёртв до перезапуска браузера:
// pending_restart обязан быть true, иначе модалка не покажет кнопку
// перезапуска и будет считать плагин рабочим.
func TestPendingRestartOnStaleDisabledProfile(t *testing.T) {
	b, ok := byID("chrome")
	if !ok {
		t.Fatal("chrome пропал из списка браузеров")
	}
	base := t.TempDir()
	profile := filepath.Join(base, "Google", "Chrome", "User Data", "Default")
	if err := os.MkdirAll(profile, 0o755); err != nil {
		t.Fatal(err)
	}
	prefsFile(t, profile, "Secure Preferences", `"disable_reasons":[256]`)

	state := b.browserStateIn(base)
	if state != StateDisabled {
		t.Fatalf("profile state: got %q, want %q", state, StateDisabled)
	}
	enabled, pending, needsConf := deriveStates(true, true, state, false)
	if !enabled || !pending || needsConf {
		t.Fatalf("registered+forced+stale disabled: got enabled=%v pending=%v needsConf=%v, want true/true/false",
			enabled, pending, needsConf)
	}
}

// TestPidsOfAndWaitExitGuards — снимок процессов и ожидание выхода на
// безобидных случаях: свой процесс находится, чужие не трогаются, ожидание
// несуществующего имени завершается сразу.
func TestPidsOfAndWaitExitGuards(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("no executable: %v", err)
	}
	self := filepath.Base(exe)
	pids := pidsOf(self)
	if !pids[uint32(os.Getpid())] {
		t.Fatalf("pidsOf(%q) не нашёл собственный процесс %d", self, os.Getpid())
	}

	missing := "zpui-definitely-not-running-test.exe"
	if got := pidsOf(missing); len(got) != 0 {
		t.Fatalf("pidsOf несуществующего процесса: %v", got)
	}
	if !waitExit(missing, 0) {
		t.Fatal("waitExit несуществующего имени обязан вернуть true сразу")
	}
	if !waitExit(missing, -1) {
		t.Fatal("waitExit с неположительным таймаутом обязан вернуть true сразу")
	}
}
