package app

// DNS-антиподмена: суффикс-лист подменяемых доменов из трёх источников —
// встроенный (config.PoisonSuffixesDefault), серверный (sync.pull, блок
// dns_antipoison_suffixes) и ручные записи пользователя (config). Слияние —
// простое объединение; для UI каждая запись помечается источником.

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"zpui/internal/config"
	"zpui/internal/database"
	"zpui/internal/dnsproxy"
)

const dnsPoisonSuffixesFlag = "dns_poison_suffixes_server"

// Источники суффикс-листа (поле source записи для UI).
const (
	SuffixSourceBuiltin = "builtin"
	SuffixSourceServer  = "server"
	SuffixSourceUser    = "user"
)

// serverSuffixList — содержимое серверного блока (флаг БД, JSON).
type serverSuffixList struct {
	Version int64    `json:"version"`
	Items   []string `json:"items"`
}

// applyDNSPoisonSuffixes — заменить серверную часть суффикс-листа набором
// блока (sync.pull / refresh). Общий путь для обоих каналов, как у
// dns_providers/exclusions. Пустой items не затирает серверную часть
// (битый/неполный блок не должен снимать рабочие записи).
func (a *App) applyDNSPoisonSuffixes(version int64, items []string) {
	clean := make([]string, 0, len(items))
	seen := map[string]bool{}
	for _, s := range items {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		clean = append(clean, s)
	}
	if len(clean) == 0 {
		a.log.Warn("dns", fmt.Sprintf("server suffix list v%d is empty — keeping previous", version))
		return
	}
	blob, err := json.Marshal(serverSuffixList{Version: version, Items: clean})
	if err != nil {
		a.log.Warn("dns", "server suffix list marshal: "+err.Error())
		return
	}
	if err := database.SetFlag(dnsPoisonSuffixesFlag, string(blob)); err != nil {
		a.log.Warn("dns", "server suffix list save: "+err.Error())
		return
	}
	_ = database.SetFlag("dns_poison_suffixes_version", strconv.FormatInt(version, 10))
	a.log.Info("dns", fmt.Sprintf("server suffix list updated (v%d): %d domains", version, len(clean)))
	a.dnsAntipoisonApply()
}

// dnsSuffixEntry — запись суффикс-листа с источником (UI подвкладка «Списки»).
type dnsSuffixEntry struct {
	Domain string `json:"domain"`
	Source string `json:"source"` // builtin | server | user
}

// dnsAntipoisonMergedSuffixes — объединённый список доменов для прокси:
// builtin + server + пользовательские записи, дедуп (первый источник в
// порядке builtin → server → user остаётся владельцем домена).
func (a *App) dnsAntipoisonMergedSuffixes() []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range a.dnsAntipoisonEntries() {
		if seen[e.Domain] {
			continue
		}
		seen[e.Domain] = true
		out = append(out, e.Domain)
	}
	return out
}

// dnsAntipoisonApply — переложить объединённый список в живой прокси.
func (a *App) dnsAntipoisonApply() {
	if a.dnsProxy == nil {
		return
	}
	a.dnsProxy.SetAntipoison(a.cfg.GetDnsAntipoison(), a.cfg.GetDnsAntipoisonSuffixesEnabled(), a.dnsAntipoisonMergedSuffixes())
}

// dnsAntipoisonEntries — слияние источников с пометкой для UI
// (source: builtin|server|user).
func (a *App) dnsAntipoisonEntries() []dnsSuffixEntry {
	seen := map[string]bool{}
	out := make([]dnsSuffixEntry, 0, 8)
	add := func(domain, source string) {
		domain = strings.ToLower(strings.TrimSpace(domain))
		if domain == "" || seen[domain] {
			return
		}
		seen[domain] = true
		out = append(out, dnsSuffixEntry{Domain: domain, Source: source})
	}
	for _, s := range config.PoisonSuffixesDefault {
		add(s, SuffixSourceBuiltin)
	}
	if raw, err := database.GetFlag(dnsPoisonSuffixesFlag); err == nil && raw != "" {
		var sl serverSuffixList
		if json.Unmarshal([]byte(raw), &sl) == nil {
			for _, s := range sl.Items {
				add(s, SuffixSourceServer)
			}
		}
	}
	for _, s := range a.cfg.GetXboxDnsConfig().DnsAntipoisonSuffixes {
		add(s, SuffixSourceUser)
	}
	return out
}

// dnsProxyModeOf — режим селектора в тип dnsproxy (единая точка маппинга).
func dnsProxyModeOf(mode string) string {
	switch mode {
	case config.DnsAntipoisonOff:
		return dnsproxy.AntipoisonOff
	case config.DnsAntipoisonSuffixDoh:
		return dnsproxy.AntipoisonSuffixDoh
	case config.DnsAntipoisonWarmGrace:
		return dnsproxy.AntipoisonWarmGrace
	default:
		return dnsproxy.AntipoisonNXWait
	}
}

// validPoisonSuffix — формат записи суффикс-листа: обычный домен
// (subdomain-match, покрывает и сам домен, и все его сабдомены).
// Схемы/пути/маски не допускаются — в отличие от списка обхода (^host).
var poisonSuffixRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

func validPoisonSuffix(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return s != "" && len(s) <= 253 && poisonSuffixRe.MatchString(s)
}

// suffixSourceOf — источник домена в объединённом списке ("" — нет).
func (a *App) suffixSourceOf(domain string) string {
	domain = strings.ToLower(strings.TrimSpace(domain))
	for _, e := range a.dnsAntipoisonEntries() {
		if e.Domain == domain {
			return e.Source
		}
	}
	return ""
}

// addUserPoisonSuffix — добавить домен в user-часть суффикс-листа (config).
// builtin/server части не трогаются: домен, уже покрытый ими, в user-часть
// не пишется (в слиянии он всё равно остался бы за старым источником).
// После записи список перекладывается в живой прокси.
func (a *App) addUserPoisonSuffix(domain string) map[string]interface{} {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if !validPoisonSuffix(domain) {
		return errResp("некорректный домен (нужен домен вида example.com, без схемы/пути/масок): " + domain)
	}
	switch src := a.suffixSourceOf(domain); src {
	case SuffixSourceBuiltin, SuffixSourceServer:
		return okRespWithData(map[string]interface{}{
			"added":  false,
			"domain": domain,
			"source": src,
			"reason": "already covered by " + src + " list — user entry not needed",
		})
	}
	user := append([]string(nil), a.cfg.GetXboxDnsConfig().DnsAntipoisonSuffixes...)
	for _, s := range user {
		if strings.ToLower(strings.TrimSpace(s)) == domain {
			return okRespWithData(map[string]interface{}{
				"added":  false,
				"domain": domain,
				"source": SuffixSourceUser,
				"reason": "already in user list",
			})
		}
	}
	if err := a.cfg.SetDnsAntipoisonSuffixes(append(user, domain)); err != nil {
		return errResp("save: " + err.Error())
	}
	a.dnsAntipoisonApply()
	a.log.Info("dns", "poison suffix added (user): "+domain)
	return okRespWithData(map[string]interface{}{"added": true, "domain": domain, "source": SuffixSourceUser})
}

// removeUserPoisonSuffix — убрать домен из user-части суффикс-листа.
// Записи builtin/server удалить нельзя: если домена в user-части нет,
// возвращаем ошибку с указанием реального источника.
func (a *App) removeUserPoisonSuffix(domain string) map[string]interface{} {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" {
		return errResp("укажи домен")
	}
	user := append([]string(nil), a.cfg.GetXboxDnsConfig().DnsAntipoisonSuffixes...)
	kept := make([]string, 0, len(user))
	removed := false
	for _, s := range user {
		if strings.ToLower(strings.TrimSpace(s)) == domain {
			removed = true
			continue
		}
		kept = append(kept, s)
	}
	if !removed {
		if src := a.suffixSourceOf(domain); src != "" && src != SuffixSourceUser {
			return errResp("домен " + domain + " — запись источника «" + src + "», в пользовательской части его нет; builtin/server записи не удаляются")
		}
		return errResp("домена нет в пользовательской части суффикс-листа: " + domain)
	}
	if err := a.cfg.SetDnsAntipoisonSuffixes(kept); err != nil {
		return errResp("save: " + err.Error())
	}
	a.dnsAntipoisonApply()
	a.log.Info("dns", "poison suffix removed (user): "+domain)
	return okRespWithData(map[string]interface{}{"removed": true, "domain": domain, "count": len(kept)})
}

// AddDnsPoisonSuffix — биндинг веб-модалки проверки ресурсов (добавить домен
// в user-часть суффикс-листа): тонкая обёртка над addUserPoisonSuffix,
// контракт ответов тот же, что у MCP dns_suffix_add (added/domain/source).
func (a *App) AddDnsPoisonSuffix(domain string) map[string]interface{} {
	return a.addUserPoisonSuffix(domain)
}

// RemoveDnsPoisonSuffix — биндинг веб-модалки (убрать домен из user-части):
// обёртка над removeUserPoisonSuffix, контракт как у MCP dns_suffix_remove
// (removed/domain/count; builtin/server — errResp с источником).
func (a *App) RemoveDnsPoisonSuffix(domain string) map[string]interface{} {
	return a.removeUserPoisonSuffix(domain)
}

// ---------- массивные алиасы для браузерного плагина ----------
// Контракт плагина (зеркало add_user_hosts/remove_user_hosts):
// get_doh_suffixes → {suffixes:[...]}; add/remove_doh_suffixes → вход
// {suffixes:[...]} (допустим hosts), ответ несёт список под ключами
// suffixes И hosts (плагин читает любой). Механика — та же user-часть,
// валидация и гарды, что у одиночных dns_suffix_add/remove.

// mcpSuffixListArg — список доменов из аргумента инструмента (suffixes или hosts).
func mcpSuffixListArg(args map[string]interface{}) ([]interface{}, bool) {
	if v, ok := args["suffixes"].([]interface{}); ok && len(v) > 0 {
		return v, true
	}
	if v, ok := args["hosts"].([]interface{}); ok && len(v) > 0 {
		return v, true
	}
	return nil, false
}

// mcpGetDohSuffixes — merged-список всех источников для плагина.
func (a *App) mcpGetDohSuffixes() map[string]interface{} {
	merged := a.dnsAntipoisonMergedSuffixes()
	return okRespWithData(map[string]interface{}{
		"suffixes": merged,
		"hosts":    merged,
		"count":    len(merged),
	})
}

// mcpAddDohSuffixes — добавить массив в user-часть: любой невалидный домен —
// ошибка (как add_user_hosts); уже покрытые builtin/server и дубли — skipped.
func (a *App) mcpAddDohSuffixes(items []interface{}) (interface{}, error) {
	seen := map[string]bool{}
	added, skipped := 0, 0
	user := append([]string(nil), a.cfg.GetXboxDnsConfig().DnsAntipoisonSuffixes...)
	for _, it := range items {
		s, isStr := it.(string)
		if !isStr || !validPoisonSuffix(s) {
			return nil, fmt.Errorf("некорректный домен: %v", it)
		}
		d := strings.ToLower(strings.TrimSpace(s))
		if seen[d] {
			skipped++
			continue
		}
		seen[d] = true
		switch a.suffixSourceOf(d) {
		case SuffixSourceBuiltin, SuffixSourceServer, SuffixSourceUser:
			skipped++ // покрыт другим источником или уже в user-части
		default:
			user = append(user, d)
			added++
		}
	}
	if added > 0 {
		if err := a.cfg.SetDnsAntipoisonSuffixes(user); err != nil {
			return errResp("save: " + err.Error()), nil
		}
		a.dnsAntipoisonApply()
		a.log.Info("dns", fmt.Sprintf("poison suffixes added via plugin: %d (skipped %d)", added, skipped))
	}
	return okRespWithData(map[string]interface{}{
		"added":    added,
		"skipped":  skipped,
		"suffixes": user,
		"hosts":    user,
		"count":    len(user),
	}), nil
}

// mcpRemoveDohSuffixes — убрать массив из user-части: builtin/server и
// отсутствующие — skipped (гард одиночного remove); невалидные игнорируются
// (как в remove_user_hosts), все невалидные — ошибка.
func (a *App) mcpRemoveDohSuffixes(items []interface{}) (interface{}, error) {
	req := map[string]bool{}
	for _, it := range items {
		if s, isStr := it.(string); isStr && validPoisonSuffix(s) {
			req[strings.ToLower(strings.TrimSpace(s))] = true
		}
	}
	if len(req) == 0 {
		return nil, fmt.Errorf("нет корректных доменов")
	}
	user := append([]string(nil), a.cfg.GetXboxDnsConfig().DnsAntipoisonSuffixes...)
	kept := make([]string, 0, len(user))
	removed := 0
	for _, s := range user {
		if req[s] {
			removed++
			continue
		}
		kept = append(kept, s)
	}
	skipped := len(req) - removed
	if removed > 0 {
		if err := a.cfg.SetDnsAntipoisonSuffixes(kept); err != nil {
			return errResp("save: " + err.Error()), nil
		}
		a.dnsAntipoisonApply()
		a.log.Info("dns", fmt.Sprintf("poison suffixes removed via plugin: %d (skipped %d)", removed, skipped))
	}
	return okRespWithData(map[string]interface{}{
		"removed":  removed,
		"skipped":  skipped,
		"suffixes": kept,
		"hosts":    kept,
		"count":    len(kept),
	}), nil
}
