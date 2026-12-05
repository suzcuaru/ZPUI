package app

// Fallback-источники серверных списков: когда ZPUI-Server недоступен,
// клиент достаёт те же наборы (dns_providers / exclusions / autoselect)
// с публичных зеркал — папка /lists на Яндекс.Диске и raw-файлы GitHub.
// Формат файлов — те же JSON-блоки, что отдаёт sync.pull, применяются той же
// логикой (ApplyPull/RefreshServerLists) с защитой от отката: версия зеркала
// применяется только если она СВЕЖЕ локальной.
//
// Источник зеркал привязан к селектору «источник обновлений»
// (config.updates_source): auto — сервер → яндекс → github; явный режим —
// один источник без фолбэка (решение владельца 12.11.2026).
// Во главе цепочки — локальный seed поставки (файлы рядом с exe,
// app_lists_seed.go): он вне селектора режима и работает при любом
// updates_source; версия-гард у него тот же, что у зеркал.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"zpui/internal/database"
	"zpui/internal/updater"
)

// Раскладка зеркал (обслуживается выгрузкой lists_export на сервере):
//
//	/lists/dns-providers.json  — {version, items:[{id,name,ipv4,ipv6,doh,blocked,reason}]}
//	/lists/exclusions.json     — {version, items:["host", ...]}
//	/lists/autoselect.json     — {version, data:{...}}
const (
	listsYandexDir = "/lists"

	listsGithubRepo = "https://raw.githubusercontent.com/suzcuaru/ZPUI-lists/main/"
	listsFileDNS    = "dns-providers.json"
	listsFileExcl   = "exclusions.json"
	listsFileAuto   = "autoselect.json"

	listsFallbackTimeout = 20 * time.Second
)

var listsHTTPClient = &http.Client{Timeout: listsFallbackTimeout}

// listsChainSources — источники зеркал в порядке обхода для выбранного режима.
func listsChainSources(mode string) []string {
	chain := updater.Chain(mode, "lists")
	out := make([]string, 0, len(chain))
	for _, m := range chain {
		if m == "server" {
			continue // сервер — не зеркало; его обходят sync-контур и RefreshServerLists
		}
		if m == "ghproxy" {
			m = "github" // raw.githubusercontent и так через зеркала GitHubURLs
		}
		out = append(out, m)
	}
	return out
}

// fetchYandexListFile — файл из папки /lists публичного Яндекс.Диска.
func fetchYandexListFile(filename string) ([]byte, error) {
	dl, err := updater.YandexListDownloadURL(filename)
	if err != nil {
		return nil, err
	}
	if dl == "" {
		return nil, fmt.Errorf("yandex: %s not found", filename)
	}
	return httpGetBody(dl)
}

// fetchGithubListFile — raw-файл репозитория списков; ghproxy-режим идёт
// через зеркала updater.GitHubURLs (те же, что для релизов).
func fetchGithubListFile(mode, filename string) ([]byte, error) {
	raw := listsGithubRepo + filename
	var lastErr error
	for _, u := range updater.GitHubURLs(mode, raw) {
		b, err := httpGetBody(u)
		if err == nil {
			return b, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return httpGetBody(raw)
}

// httpGetBody — GET с потолком размера (списки небольшие, но защита лишней
// не бывает).
func httpGetBody(u string) ([]byte, error) {
	if _, err := url.Parse(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := listsHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

// fetchListFile — файл по цепочке источников: сначала seed поставки
// (рядом с exe, при любом режиме updates_source), затем зеркала выбранного
// режима.
func (a *App) fetchListFile(filename string) ([]byte, string, error) {
	if b, src, err := fetchSeedListFile(filename); err == nil {
		return b, src, nil
	}
	mode := a.cfg.GetUpdatesSource()
	for _, src := range listsChainSources(mode) {
		var (
			b   []byte
			err error
		)
		switch src {
		case "yandex":
			b, err = fetchYandexListFile(filename)
		case "github":
			b, err = fetchGithubListFile(mode, filename)
		default:
			continue
		}
		if err == nil {
			return b, src, nil
		}
		a.log.Warn("serverlists", fmt.Sprintf("fallback %s: %s: %v", src, filename, err))
	}
	return nil, "", fmt.Errorf("no fallback source available for %s", filename)
}

// refreshListsFromFallback — скачать все три зеркала и применить наборы,
// свежее локальных версий. Возвращает источник, с которого хоть что-то
// удалось ("" — всё недоступно).
func (a *App) refreshListsFromFallback() string {
	used := ""
	now := time.Now().Format(time.RFC3339)

	// DNS-провайдеры.
	if raw, src, err := a.fetchListFile(listsFileDNS); err == nil {
		var blk struct {
			Version   int64              `json:"version"`
			Unchanged bool               `json:"unchanged"`
			Items     []dnsProviderEntry `json:"items"`
		}
		if json.Unmarshal(raw, &blk) == nil && blk.Version > 0 &&
			!blk.Unchanged && blk.Version > dnsSystemLocalVersion() {
			a.applyDNSProviderEntries(blk.Version, blk.Items)
			used = src
		}
	}

	// Системные исключения.
	if raw, src, err := a.fetchListFile(listsFileExcl); err == nil {
		var blk struct {
			Version   int64    `json:"version"`
			Unchanged bool     `json:"unchanged"`
			Items     []string `json:"items"`
		}
		if json.Unmarshal(raw, &blk) == nil && blk.Version > 0 &&
			!blk.Unchanged && blk.Version > exclusionsLocalVersion() {
			if err := a.writeSystemExclusions(blk.Items); err == nil {
				_ = database.SetFlag("exclusions_version", fmt.Sprintf("%d", blk.Version))
				a.log.Info("exclusions", fmt.Sprintf("system exclusion list replaced from %s mirror (v%d): %d domains", src, blk.Version, len(blk.Items)))
				used = src
			} else {
				a.log.Warn("exclusions", "fallback write: "+err.Error())
			}
		}
	}

	// Алгоритм подбора (тот же блок, что в sync.pull).
	if raw, src, err := a.fetchListFile(listsFileAuto); err == nil {
		var blk struct {
			Version   int64           `json:"version"`
			Unchanged bool            `json:"unchanged"`
			Data      json.RawMessage `json:"data"`
		}
		if json.Unmarshal(raw, &blk) == nil && blk.Version > 0 &&
			!blk.Unchanged && blk.Version > autoselectLocalVersion() {
			a.applyAutoselectBlock(blk.Version, blk.Unchanged, blk.Data)
			used = src
		}
	}

	if used != "" {
		_ = database.SetFlag("serverlists_fallback_at", now)
		_ = database.SetFlag("serverlists_fallback_source", used)
		a.log.Info("serverlists", "fallback source used: "+used)
		a.emitSafe("lists:fallback_used", map[string]interface{}{"source": used})
	}
	return used
}

// startListsFallbackLoop — фоновая сверка зеркал: раз в 30 минут, ТОЛЬКО если
// сервер недоступен (лёгкий sync.pull). При живом сервере зеркала не нужны —
// каналы синхронизации и так свежее.
func (a *App) startListsFallbackLoop() {
	// Стартовая сверка — через минуту после запуска (сервер мог быть недоступен
	// на старте, стартовый sync ещё не прошёл).
	select {
	case <-a.stopCh:
		return
	case <-time.After(time.Minute):
	}
	a.listsFallbackTick()
	t := time.NewTicker(30 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-a.stopCh:
			return
		case <-t.C:
			a.listsFallbackTick()
		}
	}
}

// listsFallbackTick — один проход: сервер жив — выходим тихо; мёртв — зеркала.
func (a *App) listsFallbackTick() {
	if ServerURL == "" || !a.cfg.GetSyncChannelEnabled() {
		return
	}
	_, e := a.syncCallMap("sync.pull", a.cfg.GetServerConfig().AccountToken, map[string]any{
		"have": map[string]int64{
			"exclusions":    exclusionsLocalVersion(),
			"dns_providers": dnsSystemLocalVersion(),
			"autoselect":    autoselectLocalVersion(),
		},
	})
	if e == nil {
		return // сервер жив — каналы синка свежее зеркал
	}
	a.refreshListsFromFallback()
}
