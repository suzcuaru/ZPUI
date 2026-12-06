package zapret

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// setZapretVersion — версия движка на диске (version.txt — источник
// GetVersion: он периодически перечитывает файл, поле менеджера не годится).
func setZapretVersion(t *testing.T, zapretDir, version string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(zapretDir, "version.txt"), []byte(version+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
}

// Гейт lua-списков (A5): движок zapret2 и версия ≥ 2.0.0; на zapret1 и
// старых версиях — недоступно. Свежий менеджер на каждый кейс: GetVersion
// кэширует перепроверку диска на 15 секунд.
func TestLuaAvailable(t *testing.T) {
	m, _, dir := newTestManagerNext(t)
	setZapretVersion(t, dir, "2.0.0")
	if !m.LuaAvailable() {
		t.Fatal("zapret2 2.0.0 must pass the lua gate")
	}

	m2, _, dir2 := newTestManagerNext(t)
	setZapretVersion(t, dir2, "1.10.4")
	if m2.LuaAvailable() {
		t.Fatal("zapret2 1.10.4 must fail the lua gate")
	}

	m3, _, dir3 := newTestManager(t)
	setZapretVersion(t, dir3, "2.0.0")
	if m3.LuaAvailable() {
		t.Fatal("zapret1 must fail the lua gate even with 2.x version")
	}
}

// Список каталога: дистрибутивные помечены builtin, пользовательские — нет.
func TestLuaList(t *testing.T) {
	m, cfg, dir := newTestManagerNext(t)
	setZapretVersion(t, dir, "2.0.0")
	seedLua(t, cfg.GetZapretPath())
	if err := os.WriteFile(filepath.Join(cfg.GetZapretPath(), "lua", "my-list.lua"), []byte("-- user"), 0644); err != nil {
		t.Fatal(err)
	}

	available, files := m.LuaList()
	if !available || len(files) != 6 {
		t.Fatalf("available=%v files=%d, want true/6", available, len(files))
	}
	byName := map[string]LuaFileInfo{}
	for _, f := range files {
		byName[f.Name] = f
	}
	if !byName["blobs.lua"].Builtin || !byName["zapret-lib.lua"].Builtin || !byName["wssize-retry.lua"].Builtin {
		t.Fatal("distro lua files must be marked builtin")
	}
	if byName["my-list.lua"].Builtin {
		t.Fatal("user file must not be builtin")
	}
	if byName["my-list.lua"].Size != int64(len("-- user")) {
		t.Fatalf("size = %d", byName["my-list.lua"].Size)
	}

	// GetStatus-блок: files_count совпадает.
	info := m.LuaInfo()
	if info["available"] != true || info["files_count"] != 6 {
		t.Fatalf("LuaInfo: %+v", info)
	}
}

// LuaAdd: валидация имени/размера, защита дистрибутива и перезаписи.
func TestLuaAdd(t *testing.T) {
	m, cfg, dir := newTestManagerNext(t)
	setZapretVersion(t, dir, "2.0.0")
	seedLua(t, cfg.GetZapretPath())

	if err := m.LuaAdd("my-list.lua", "-- hello"); err != nil {
		t.Fatalf("valid add: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.GetZapretPath(), "lua", "my-list.lua")); err != nil {
		t.Fatal("file not written")
	}

	// Перезапись существующего пользовательского файла запрещена.
	if err := m.LuaAdd("my-list.lua", "-- other"); err == nil {
		t.Fatal("overwrite of existing user file must be rejected")
	}
	// Дистрибутив защищён.
	if err := m.LuaAdd("blobs.lua", "-- evil"); err == nil {
		t.Fatal("overwrite of builtin must be rejected")
	}
	// Пути и мусор в имени.
	for _, bad := range []string{"..\\evil.lua", "sub/dir.lua", "note.txt", ".lua", "/abs.lua", "a!b.lua"} {
		if err := m.LuaAdd(bad, "x"); err == nil {
			t.Errorf("bad name %q must be rejected", bad)
		}
	}
	// Лимит 256 КБ.
	big := strings.Repeat("x", LuaMaxFileSize+1)
	if err := m.LuaAdd("big.lua", big); err == nil {
		t.Fatal("oversized file must be rejected")
	}
}

// LuaRemove: только пользовательские; дистрибутив защищён.
func TestLuaRemove(t *testing.T) {
	m, cfg, dir := newTestManagerNext(t)
	setZapretVersion(t, dir, "2.0.0")
	seedLua(t, cfg.GetZapretPath())
	if err := m.LuaAdd("my-list.lua", "-- hello"); err != nil {
		t.Fatal(err)
	}

	if err := m.LuaRemove("blobs.lua"); err == nil {
		t.Fatal("builtin removal must be rejected")
	}
	if err := m.LuaRemove("my-list.lua"); err != nil {
		t.Fatalf("user removal: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.GetZapretPath(), "lua", "my-list.lua")); !os.IsNotExist(err) {
		t.Fatal("user file was not removed")
	}
	if err := m.LuaRemove("my-list.lua"); err == nil {
		t.Fatal("removing missing file must be rejected")
	}
	if err := m.LuaRemove("..\\evil.lua"); err == nil {
		t.Fatal("path traversal name must be rejected")
	}
}
