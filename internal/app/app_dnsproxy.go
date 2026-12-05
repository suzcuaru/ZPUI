package app

// Связка локального DNS-резолвера (internal/dnsproxy) с приложением:
// сборка апстримов из включённых источников, включение/остановка прокси,
// статус для вкладки DNS. Режим один — прокси (в системе 127.0.0.1/::1),
// plain применяется менеджером как fallback, когда прокси поднять не удалось.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"zpui/internal/config"
	"zpui/internal/dnsproxy"
)

// dnsUpstreams — набор апстримов прокси из включённых источников конфига.
// Порядок (приоритет до проб): базовые провайдеры, пресет сервиса (легаси),
// пользовательские записи, легаси-таблица серверов. Дубликаты снимает
// dnsproxy.SetUpstreams.
func (a *App) dnsUpstreams(cfg config.XboxDnsConfig) []dnsproxy.Upstream {
	out := make([]dnsproxy.Upstream, 0, 12)
	add := func(id, typ, addr string) {
		addr = strings.TrimSpace(addr)
		if addr == "" {
			return
		}
		out = append(out, dnsproxy.Upstream{ID: id, Addr: addr, Type: typ})
	}
	// Базовые провайдеры: plain-адреса + DoH-шаблон (если есть) — прокси
	// сам выберет быстрый путь, шифрование теперь его работа.
	for _, p := range config.Providers() {
		if !cfg.Providers[p.ID] {
			continue
		}
		for _, ip := range p.IPv4 {
			add(p.ID, dnsproxy.TypePlain, ip)
		}
		if p.DoH != "" {
			add(p.ID, dnsproxy.TypeDoh, p.DoH)
		}
	}
	// Легаси-пресет сервиса (флаг больше не выставляется UI, но остаётся
	// в конфигах старых установок).
	if cfg.XboxEnabled {
		add("xbox", dnsproxy.TypePlain, config.DnsServiceIPv4Primary)
		add("xbox", dnsproxy.TypePlain, config.DnsServiceIPv4Secondary)
	}
	// Пользовательские записи: тип соединения — из записи (DoT/DoH адрес
	// может быть доменом, это теперь рабочие типы).
	for _, c := range cfg.Custom {
		if !c.Enabled {
			continue
		}
		id := "custom:" + c.ID
		switch c.Type {
		case config.DnsServerTypeDoh:
			add(id, dnsproxy.TypeDoh, c.Primary)
		case config.DnsServerTypeDot:
			add(id, dnsproxy.TypeDot, c.Primary)
			add(id, dnsproxy.TypeDot, c.Secondary)
			if c.DoH != "" {
				add(id, dnsproxy.TypeDoh, c.DoH)
			}
		default:
			add(id, dnsproxy.TypePlain, c.Primary)
			add(id, dnsproxy.TypePlain, c.Secondary)
			if c.DoH != "" {
				add(id, dnsproxy.TypeDoh, c.DoH)
			}
		}
	}
	// Легаси-таблица серверов (типы валидированы при сохранении).
	for _, s := range cfg.Servers {
		if s.Enabled {
			add("legacy", s.Type, s.Addr)
		}
	}
	return out
}

// dnsEnableProxy — поднять локальный резолвер и прописать loopback в систему.
// Прокси отвечает за шифрование: pre-flight здесь — собственная проба прокси.
// Сторож каждые 5 минут: DNS уже в системе и прокси жил без перезапуска —
// тихое подтверждение без повторного netsh и «Enabling...». Полное
// применение — при перезапуске прокси после падения (перепрописывает
// loopback, если система его потеряла) или когда наш DNS не применён.
func (a *App) dnsEnableProxy() error {
	if a.dnsProxy == nil {
		return errors.New("dns proxy unavailable")
	}
	wasRunning := a.dnsProxy.Running()
	if !wasRunning {
		if err := a.dnsProxy.Start(); err != nil {
			return err
		}
	}
	if err := a.dnsProxy.Probe(); err != nil {
		return fmt.Errorf("proxy probe: %w", err)
	}
	if wasRunning && a.xboxDns.IsEnabled() && a.xboxDns.IsSetInSystem() {
		return nil
	}
	return a.xboxDns.Enable()
}

// dnsProxyStop — погасить локальный резолвер (после снятия loopback).
func (a *App) dnsProxyStop() {
	if a.dnsProxy != nil && a.dnsProxy.Running() {
		a.dnsProxy.Stop()
	}
}

// GetDnsProxyStatus — статус локального резолвера для вкладки DNS:
// режим (mode multi/single), состояние пула (pool: server/doh/ok/last_ms),
// живость/RTT каждого апстрима (upstreams; active — только в single-режиме),
// счётчики запросов и кэша.
func (a *App) GetDnsProxyStatus() map[string]interface{} {
	if a.dnsProxy == nil {
		return okRespWithData(map[string]interface{}{
			"running":   false,
			"upstreams": []dnsproxy.UpstreamStatus{},
		})
	}
	st := a.dnsProxy.Status()
	if st.Upstreams == nil {
		st.Upstreams = []dnsproxy.UpstreamStatus{}
	}
	if st.Pool == nil {
		st.Pool = []dnsproxy.PoolStatus{}
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return errResp("marshal: " + err.Error())
	}
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return errResp("unmarshal: " + err.Error())
	}
	return okRespWithData(out)
}
