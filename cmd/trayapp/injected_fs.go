package main

import (
	"io/fs"
	"strings"
	"time"
)

// injectedFS — обёртка над embed-ассетами trayapp: index.html отдаётся с
// рантайм-инжектом window.__TRAY_MCP (порт/ключ компонентов). Без этого
// Wails отдаёт статический index.html до Handler, панель остаётся без
// ключа и вечно офлайн (корень офлайна 06.12).
type injectedFS struct {
	inner fs.FS
	index func() []byte // возвращает готовый index.html с инжектом
}

func (f injectedFS) Open(name string) (fs.File, error) {
	name = strings.TrimPrefix(name, "/")
	if name == "index.html" || name == "" {
		data := f.index()
		return newMemFile("index.html", data), nil
	}
	return f.inner.Open(name)
}

type memFile struct {
	name string
	data []byte
	pos  int64
}

func newMemFile(name string, data []byte) *memFile {
	return &memFile{name: name, data: data}
}

func (f *memFile) Stat() (fs.FileInfo, error)  { return memFileInfo{f}, nil }
func (f *memFile) Close() error                { return nil }
func (f *memFile) Read(b []byte) (int, error) {
	if f.pos >= int64(len(f.data)) {
		return 0, nil
	}
	n := copy(b, f.data[f.pos:])
	f.pos += int64(n)
	return n, nil
}

type memFileInfo struct{ f *memFile }

func (i memFileInfo) Name() string      { return i.f.name }
func (i memFileInfo) Size() int64       { return int64(len(i.f.data)) }
func (i memFileInfo) Mode() fs.FileMode { return 0o444 }
func (i memFileInfo) ModTime() time.Time { return time.Time{} }
func (i memFileInfo) IsDir() bool       { return false }
func (i memFileInfo) Sys() any          { return nil }
