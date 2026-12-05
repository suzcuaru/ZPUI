package zsvc

// DNS-надзор службы: пока приложение закрыто, наш системный DNS не должен
// пропадать. Цикл (раз в минуту) читает config.json установки: включённый DNS
// обязан стоять прямым набором (наш loopback без локального прокси мёртв — он
// заменяется plain-адресами, а если их нет — DHCP); при выключенном флаге
// оставшийся loopback снимается с сохранённым/DHCP. Конфиг служба только
// ЧИТАЕТ: все решения (включение/выключение, авто-отключение мёртвых
// источников) остаются за приложением, чтобы не было двух писателей
// config.json.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"zpui/internal/config"
	"zpui/internal/xboxdns"
)

const (
	// Первый проход вскоре после старта службы: при загрузке система может
	// стоять с мёртвым loopback от прошлой сессии (краш приложения без
	// Shutdown). Дальше — раз в минуту: чтение реестра дешёвое, netsh/dnsapi
	// дёргаются только когда набор действительно пропал.
	dnsSupervisorFirstDelay = 10 * time.Second
	dnsSupervisorInterval   = time.Minute
)

// dnsAction — что делать надзору с системным DNS при мёртвом приложении.
type dnsAction int

const (
	dnsActionNone    dnsAction = iota // набор в порядке / наш DNS не стоит
	dnsActionPlain                    // вернуть прямой набор: loopback без прокси мёртв
	dnsActionRestore                  // флаг выключен, а loopback остался — снять его
)

// dnsDecide — решение прохода (чистая функция): включённый DNS стоит прямым
// набором и не держит loopback; выключенный — не оставляет loopback в системе.
func dnsDecide(enabled, applied, loopback bool) dnsAction {
	if !enabled {
		if loopback {
			return dnsActionRestore
		}
		return dnsActionNone
	}
	if applied && !loopback {
		return dnsActionNone
	}
	return dnsActionPlain
}

// dnsLogAdapter — журнал менеджера DNS в служебный лог службы.
type dnsLogAdapter struct{ l *SvcLog }

func (a dnsLogAdapter) Info(category, msg string) { a.l.Info("dns: " + msg) }
func (a dnsLogAdapter) Warn(category, msg string) { a.l.Info("dns warn: " + msg) }

// dnsSupervisor — цикл надзора за применённым DNS.
func (s *Service) dnsSupervisor(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(dnsSupervisorFirstDelay):
	}
	t := time.NewTicker(dnsSupervisorInterval)
	defer t.Stop()
	for {
		s.dnsCheckOnce()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// dnsCheckOnce — один проход надзора: сверить факт с конфигом и починить.
func (s *Service) dnsCheckOnce() {
	cfg := LoadConfig()
	if cfg.AppPath == "" {
		return
	}
	// Приложение живо — надзор приложения сам чинит набор (и владеет
	// config.json); служба не дублирует работу. Определяем по имени образа,
	// а не по hello: после рестарта службы hello ещё нет, а DNS приложения
	// уже стоит в системе — снимать его нельзя.
	if appProcessAlive(0) {
		return
	}
	dir := filepath.Dir(cfg.AppPath)
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return
	}
	var ac struct {
		XboxDns config.XboxDnsConfig `json:"xbox_dns"`
	}
	if json.Unmarshal(data, &ac) != nil {
		return
	}
	primary := xboxdns.PrimaryAdapterName()
	if primary == "" {
		return
	}
	m := xboxdns.NewManager(dnsLogAdapter{s.log})
	if ac.XboxDns.Enabled {
		m.Configure(ac.XboxDns.PlainIPs())
	}
	applied := m.IsSetInSystem()
	switch dnsDecide(ac.XboxDns.Enabled, applied, xboxdns.HasLoopbackDNS(primary)) {
	case dnsActionNone:
		return
	case dnsActionRestore:
		s.log.Info("dns: loopback остался при выключенном DNS (приложение не запущено) — снимаем")
		m.SetPrevious(ac.XboxDns.Previous)
		if err := m.Disable(); err != nil {
			s.log.Error("dns disable: " + err.Error())
		}
		return
	}
	s.log.Info("dns: адреса пропали с адаптера (приложение не запущено) — восстанавливаем")
	// RepairPlain: plain-адреса напрямую; наш loopback (краш приложения без
	// Shutdown) заменяется рабочим набором, наш v6-loopback снимается;
	// plain-адресов нет (все источники шифрованные) — сброс в DHCP.
	if err := m.RepairPlain(); err != nil {
		s.log.Error("dns repair: " + err.Error())
		return
	}
	s.log.Info("dns: адреса восстановлены службой")
}
