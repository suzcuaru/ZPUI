package zapret

import (
	"os"
	"path/filepath"
)

// Режимы ipset-фильтра хранятся в config.json (ipset_mode). Реальный список
// ipset-all.txt не изменяется никакими действиями — только обновлением.
// Спец-режимы реализуются подменой файла в аргументах winws на заглушки:
//   none — одна служебная запись, совпадений нет, секция не работает;
//   any  — всё IPv4-пространство, совпадает любой адрес.
const (
	IpsetModeLoaded = "loaded"
	IpsetModeNone   = "none"
	IpsetModeAny    = "any"

	IpsetNoneStubFile    = "ipset-mode-none.txt"
	IpsetAnyStubFile     = "ipset-mode-any.txt"
	IpsetNoneStubContent = "203.0.113.113/32\n"
	IpsetAnyStubContent  = "0.0.0.0/1\n128.0.0.0/1\n"
)

// EnsureIpsetModeFiles создаёт файлы-заглушки спец-режимов, если их нет:
// winws читает их на старте вместо ipset-all.txt.
func (m *Manager) EnsureIpsetModeFiles() {
	listsDir := m.cfg.ListsDir()
	if err := os.MkdirAll(listsDir, 0755); err != nil {
		return
	}
	stubs := map[string]string{
		IpsetNoneStubFile: IpsetNoneStubContent,
		IpsetAnyStubFile:  IpsetAnyStubContent,
	}
	for name, content := range stubs {
		p := filepath.Join(listsDir, name)
		if _, err := os.Stat(p); os.IsNotExist(err) {
			_ = os.WriteFile(p, []byte(content), 0644)
		}
	}
}

// Маршруты применения смены режима (ipset, игровой фильтр) к движку.
const (
	modeRouteNone    = "none"
	modeRouteChild   = "child"
	modeRouteService = "service"
)

// applyModeRoute — куда применять смену режима: аргументы winws (файл ipset,
// макросы %GameFilter%) запечены на старте, поэтому запущенный движок надо
// перезапустить или переустановить службу; выключенный движок не трогается —
// режим применится при следующем старте.
func applyModeRoute(serviceInstalled, wasRunning bool) string {
	if !serviceInstalled {
		if !wasRunning {
			return modeRouteNone
		}
		return modeRouteChild
	}
	return modeRouteService
}

// ApplyIpsetMode применяет к движку смену режима ipset. Аргументы winws
// (включая файл ipset) запечены в binPath службы, поэтому установленную
// службу нужно пересоздать; в child-режиме достаточно рестарта. Выключенный
// движок не запускается — режим применится при следующем старте.
func (m *Manager) ApplyIpsetMode() error {
	wasRunning := m.GetStatus() == StatusRunning
	return m.applyModeToEngine(applyModeRoute(serviceExists(engineSvcName(m.cfg)), wasRunning), wasRunning)
}

// applyModeToEngine — общий хвост ApplyIpsetMode/ApplyGameFilter: рестарт
// дочернего процесса либо переустановка службы с текущей стратегией.
// wasRunning — состояние движка до переустановки: выключенный движок после
// обновления аргументов службы останавливается обратно.
func (m *Manager) applyModeToEngine(route string, wasRunning bool) error {
	switch route {
	case modeRouteNone:
		return nil
	case modeRouteChild:
		return m.Restart()
	}
	strat := m.cfg.GetCurrentStrategy()
	if strat == "" {
		strat = m.DefaultStrategyName()
	}
	// Служба и child-winws не должны жить одновременно (старые версии
	// оставляли ровно такую смесь): гасим все winws до пересоздания службы.
	killEngine()
	if err := m.serviceChangeStrategy(strat); err != nil {
		return err
	}
	if !wasRunning {
		stopService(engineSvcName(m.cfg))
	}
	return nil
}
