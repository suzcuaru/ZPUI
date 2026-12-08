package smarttune

import (
	"context"
	"net/url"
	"sort"
	"strings"
	"time"

	"zpui/internal/blockcheck"
	"zpui/internal/config"
	"zpui/internal/ytcheck"
	"zpui/internal/zapret"
)

// Аудит блокировок (фаза 2 конвейера, R4a): BulkCheckCtx по ключевым
// ресурсам с классификацией по группам признаков + функциональные пробы
// (видео googlevideo, голос Discord, QUIC). HTTP-аудит видит TCP/TLS/HTTP-
// блокировки напрямую; UDP-группы проверяются реальными пробами (R1–R3),
// а косвенный вывод infer_groups остаётся только фолбэком со статусом
// unknown. Спорные цели (заблокированы под обходом) проверяются
// двухрежимно (DecideDual): прямой канал против обхода.

const (
	GroupGooglevideo = "googlevideo"
	GroupYoutubeWeb  = "youtube-web"
	GroupDiscordTCP  = "discord-tcp"
	GroupDiscordUDP  = "discord-udp"
	GroupQUIC        = "quic"
	GroupHTTP        = "http"
)

// Статусы группы (R4): ok — доступность и все функциональные пробы ок;
// degraded — отвечает, но проба упала; blocked — недоступна; unknown — нет
// достоверных данных (честный unknown вместо ложного ok).
const (
	GroupStatusOK       = "ok"
	GroupStatusDegraded = "degraded"
	GroupStatusBlocked  = "blocked"
	GroupStatusUnknown  = "unknown"
)

// BlockedHost — ключевой ресурс, аудит которого показал блокировку.
type BlockedHost struct {
	Host    string `json:"host"`
	Group   string `json:"group"`
	Verdict string `json:"verdict"`
}

// GroupStatus — по-групповая картина аудита (аддитивно к Groups): для
// модалки тюнера и ранжирования кандидатов.
type GroupStatus struct {
	Group   string `json:"group"`
	Status  string `json:"status"`
	HTTPOK  bool   `json:"http_ok"`
	Probe   string `json:"probe"`
	ProbeOK bool   `json:"probe_ok"`
	Detail  string `json:"detail,omitempty"`
}

// Audit — итог фазы аудита.
type Audit struct {
	// Hosts — заблокированные цели (после двухрежимного подтверждения).
	Hosts []BlockedHost `json:"blocked"`
	// Groups — группа → есть подтверждённая блокировка (или деградация).
	Groups map[string]bool `json:"groups"`
	// HarmGroups — группа, где под обходом хуже, чем напрямую (движок мешает).
	HarmGroups map[string]bool `json:"harm_groups,omitempty"`
	// GroupStatuses/WorkingGroups/TotalGroups — по-групповые статусы R4.
	GroupStatuses []GroupStatus `json:"group_statuses,omitempty"`
	WorkingGroups int           `json:"working_groups"`
	TotalGroups   int           `json:"total_groups"`
	// DnsPoisoned — DNS-подмена YouTube (ytcheck): показание для DNS-рекомендации.
	DnsPoisoned bool `json:"dns_poisoned"`
	// DualChecked — двухрежимная проверка выполнялась.
	DualChecked bool `json:"dual_checked,omitempty"`
}

type auditRow struct {
	target  AuditTarget
	res     blockcheck.BulkResult
	host    string
	group   string
	blocked bool
	harm    bool
	verdict string
}

// groupProbeResult — функциональная проба группы и её исход.
type groupProbeResult struct {
	probe string
	res   zapret.ProbeResult
}

// groupOfHost — группа цели по суффиксам group_hosts из правил.
func groupOfHost(rules *Rules, host, fallback string) string {
	host = strings.ToLower(host)
	for group, suffixes := range rules.GroupHosts {
		for _, s := range suffixes {
			s = strings.ToLower(s)
			if host == s || strings.HasSuffix(host, "."+s) {
				return group
			}
		}
	}
	return fallback
}

func hostOf(rawURL string) string {
	if u, err := url.Parse(rawURL); err == nil {
		return strings.ToLower(u.Hostname())
	}
	return strings.ToLower(rawURL)
}

// auditChecker — чекер с настройками проверок пользователя.
func auditChecker(cfg *config.Config) *blockcheck.Checker {
	bc := cfg.GetBlockCheckConfig()
	timeout := bc.TimeoutSec
	if timeout <= 0 {
		timeout = 8
	}
	return blockcheck.NewChecker(bc.CheckTCP, bc.CheckTLS, bc.CheckHTTP, timeout)
}

// RunAudit — аудит ключевых ресурсов под текущим состоянием движка
// (bypass-проба) + функциональные пробы групп; спорные цели — двухрежимно:
// движок на время прямой пробы останавливается и возвращается. Отмена — ctx.
func RunAudit(ctx context.Context, mgr *zapret.Manager, cfg *config.Config, rules *Rules) *Audit {
	audit := &Audit{Groups: map[string]bool{}, HarmGroups: map[string]bool{}}

	targets := make([]blockcheck.BulkTarget, 0, len(rules.AuditTargets))
	for _, t := range rules.AuditTargets {
		if t.URL == "" {
			continue
		}
		targets = append(targets, blockcheck.BulkTarget{Name: t.Name, URL: t.URL})
	}

	var rows []auditRow
	if len(targets) > 0 {
		checker := auditChecker(cfg)
		rep := checker.BulkCheckCtx(ctx, targets, nil)

		rows = make([]auditRow, 0, len(rules.AuditTargets))
		for _, t := range rules.AuditTargets {
			if t.URL == "" {
				continue
			}
			var br *blockcheck.BulkResult
			for i := range rep.Default {
				if rep.Default[i].Name == t.Name || rep.Default[i].URL == t.URL {
					br = &rep.Default[i]
					break
				}
			}
			if br == nil {
				continue
			}
			host := hostOf(t.URL)
			if br.Host != "" {
				host = strings.ToLower(br.Host)
			}
			rows = append(rows, auditRow{
				target:  t,
				res:     *br,
				host:    host,
				group:   groupOfHost(rules, host, t.Group),
				verdict: br.Verdict,
			})
		}

		// Двухрежимная проверка спорных целей (блок под обходом): прямой
		// канал при остановленном движке против обхода. Блок без
		// подтверждения (DecideDual: GLOBAL_DOWN) не считается блоком
		// группы; «напрямую ок, под обходом нет» — движок мешает группе.
		var disputed []int
		for i := range rows {
			if rows[i].res.Blocked {
				disputed = append(disputed, i)
			}
		}
		if len(disputed) > 0 && ctx.Err() == nil {
			audit.dualResolve(ctx, mgr, cfg, checker, rows, disputed)
		}
		for _, i := range disputed {
			row := &rows[i]
			if row.blocked {
				audit.Hosts = append(audit.Hosts, BlockedHost{Host: row.host, Group: row.group, Verdict: row.verdict})
				audit.Groups[row.group] = true
			}
			if row.harm {
				audit.HarmGroups[row.group] = true
			}
		}
	}

	// Реальные функциональные пробы групп (R1–R3): боевой Prober менеджера
	// или дефолтный; тесты подменяют его фейком.
	prober := zapret.DefaultProber()
	if mgr != nil {
		prober = mgr.Prober()
	}
	probes := runGroupProbes(ctx, prober, rules)
	audit.assembleGroups(rules, rows, probes)

	audit.DnsPoisoned = ytcheck.Check().DNSPoisoned
	return audit
}

// runGroupProbes — включённые правилами пробы групп. Target пустой/проба
// выключена → записи нет (группа останется unknown/косвенной).
func runGroupProbes(ctx context.Context, p zapret.Prober, rules *Rules) map[string]groupProbeResult {
	out := map[string]groupProbeResult{}
	if p == nil || rules == nil {
		return out
	}
	timeout := time.Duration(rules.ProbeTimeoutSec()) * time.Second
	if rules.VideoProbeEnabled() {
		out[GroupGooglevideo] = groupProbeResult{probe: "video", res: p.Video(ctx, timeout)}
	}
	if target := rules.VoiceTarget(); target != "" {
		out[GroupDiscordUDP] = groupProbeResult{probe: "voice", res: p.Voice(ctx, target, timeout)}
	}
	if target := rules.QUICTarget(); target != "" {
		out[GroupQUIC] = groupProbeResult{probe: "quic", res: p.QUIC(ctx, target, timeout)}
	}
	return out
}

type groupHTTP struct {
	total   int
	ok      int
	blocked int
}

// assembleGroups — по-групповые статусы (R4) из HTTP-строк и проб;
// infer_groups применяется только к группам без прямых данных и даёт
// unknown (не ok и не blocked).
func (a *Audit) assembleGroups(rules *Rules, rows []auditRow, probes map[string]groupProbeResult) {
	avail := map[string]groupHTTP{}
	for _, r := range rows {
		v := avail[r.group]
		v.total++
		if r.res.OK {
			v.ok++
		}
		if r.blocked {
			v.blocked++
		}
		avail[r.group] = v
	}

	groups := orderedGroups(rules)
	seen := map[string]bool{}
	for _, g := range groups {
		seen[g] = true
	}
	var extra []string
	for g := range avail {
		if !seen[g] {
			extra = append(extra, g)
		}
	}
	for g := range probes {
		if !seen[g] {
			extra = append(extra, g)
		}
	}
	sort.Strings(extra)
	for _, g := range extra {
		if !seen[g] {
			groups = append(groups, g)
			seen[g] = true
		}
	}

	statuses := make([]GroupStatus, 0, len(groups))
	index := map[string]int{}
	for _, g := range groups {
		h := avail[g]
		var pr *groupProbeResult
		if p, ok := probes[g]; ok {
			pr = &p
		}
		gs := classifyGroup(g, h.total, h.ok, h.blocked, pr)
		index[g] = len(statuses)
		statuses = append(statuses, gs)
		if gs.Status == GroupStatusBlocked || gs.Status == GroupStatusDegraded {
			a.Groups[g] = true
		}
	}

	direct := func(g string) bool {
		if _, ok := probes[g]; ok {
			return true
		}
		return avail[g].total > 0
	}
	inferKeys := make([]string, 0, len(rules.InferGroups))
	for group := range rules.InferGroups {
		inferKeys = append(inferKeys, group)
	}
	sort.Strings(inferKeys)
	for _, group := range inferKeys {
		from := rules.InferGroups[group]
		if direct(group) {
			continue
		}
		i, ok := index[group]
		if !ok {
			continue
		}
		for _, src := range from {
			if !a.Groups[src] {
				continue
			}
			// Поведение кандидатов прежнее (группа считается проблемной),
			// но статус честно unknown: косвенный вывод не доказательство.
			a.Groups[group] = true
			statuses[i].Status = GroupStatusUnknown
			statuses[i].Detail = "выведено косвенно из " + src + " (нет прямой пробы)"
			break
		}
		if statuses[i].Detail == "" {
			statuses[i].Detail = "нет прямой пробы; infer_groups не подтвердил блок"
		}
	}

	working := 0
	for _, gs := range statuses {
		if gs.Status == GroupStatusOK {
			working++
		}
	}
	a.GroupStatuses = statuses
	a.WorkingGroups = working
	a.TotalGroups = len(statuses)
}

// classifyGroup — статус одной группы по доступности HTTP и функциональной
// пробе (R4): ok только при доступности и успешной пробе; degraded когда
// отвечает, но проба упала; blocked когда недоступна; иначе unknown.
func classifyGroup(group string, targets, okCount, blockedCount int, probe *groupProbeResult) GroupStatus {
	gs := GroupStatus{Group: group, Probe: "none"}
	hasHTTP := targets > 0
	gs.HTTPOK = hasHTTP && okCount > 0
	httpBlocked := hasHTTP && okCount == 0 && blockedCount > 0

	if probe != nil {
		gs.Probe = probe.probe
		gs.ProbeOK = probe.res.OK
	}

	switch {
	case httpBlocked:
		if probe != nil && probe.res.Done && probe.res.OK {
			gs.Status = GroupStatusDegraded
			gs.Detail = "HTTP недоступен, функциональная проба ок"
		} else {
			gs.Status = GroupStatusBlocked
			gs.Detail = "HTTP недоступен"
		}
	case probe != nil:
		switch {
		case !probe.res.Done:
			gs.Status = GroupStatusUnknown
			gs.Detail = "проба без достоверного ответа"
			if probe.res.Err != "" {
				gs.Detail += ": " + probe.res.Err
			}
		case !probe.res.OK:
			gs.Status = GroupStatusDegraded
			gs.Detail = "функциональная проба упала"
			if probe.res.Err != "" {
				gs.Detail += ": " + probe.res.Err
			}
		case gs.HTTPOK || !hasHTTP:
			gs.Status = GroupStatusOK
			gs.Detail = "функциональная проба ок"
		default:
			gs.Status = GroupStatusUnknown
			gs.Detail = "проба ок, HTTP без подтверждения"
		}
	case gs.HTTPOK:
		gs.Status = GroupStatusOK
	case hasHTTP:
		gs.Status = GroupStatusUnknown
		gs.Detail = "HTTP без ответа и без подтверждённой блокировки"
	default:
		gs.Status = GroupStatusUnknown
		gs.Detail = "нет данных"
	}
	return gs
}

// IssueGroups — группы, которым нужен приём обхода: подтверждённый блок,
// деградация пробы или старый Groups-флаг (косвенный вывод).
func (a *Audit) IssueGroups() map[string]bool {
	out := map[string]bool{}
	if a == nil {
		return out
	}
	for g, on := range a.Groups {
		if on {
			out[g] = true
		}
	}
	for _, gs := range a.GroupStatuses {
		if gs.Status == GroupStatusBlocked || gs.Status == GroupStatusDegraded {
			out[gs.Group] = true
		}
	}
	return out
}

// UncertainGroups — группы без достоверных данных: их приёмы не снимаются.
func (a *Audit) UncertainGroups() map[string]bool {
	out := map[string]bool{}
	if a == nil {
		return out
	}
	for _, gs := range a.GroupStatuses {
		if gs.Status == GroupStatusUnknown {
			out[gs.Group] = true
		}
	}
	return out
}

// dualResolve — прямые пробы спорных целей при остановленном движке с
// гарантированным возвратом исходного состояния. Ошибка остановки/возврата
// не фейлит аудит: цели остаются с bypass-вердиктом (консервативно блок).
func (a *Audit) dualResolve(ctx context.Context, mgr *zapret.Manager, cfg *config.Config, checker *blockcheck.Checker, rows []auditRow, disputed []int) {
	// Движок не работает — прямая проба и так прямая, останавливать нечего.
	if mgr == nil || mgr.GetStatus() != zapret.StatusRunning {
		for _, i := range disputed {
			r := checker.Check(rows[i].target.URL)
			m := blockcheck.ModeFromCheck(r)
			d := blockcheck.DecideDual(m, blockcheck.SkippedMode("движок не работает"))
			rows[i].blocked = d.Blocked
			rows[i].verdict = d.Status
		}
		return
	}

	strategy := mgr.GetCurrentStrategy()
	if err := mgr.Stop(); err != nil {
		return
	}
	// Возврат движка при любом исходе — прямой канал живёт секунды.
	stopped := true
	defer func() {
		if stopped && strategy != "" {
			_ = mgr.SetStrategy(strategy)
		}
	}()

	// Сети нужно успокоиться после выгрузки WinDivert.
	select {
	case <-time.After(3 * time.Second):
	case <-ctx.Done():
		return
	}

	for _, i := range disputed {
		if ctx.Err() != nil {
			return
		}
		direct := blockcheck.ModeFromCheck(checker.Check(rows[i].target.URL))
		bypass := blockcheck.ModeResult{OK: rows[i].res.OK, Verdict: rows[i].res.Verdict}
		d := blockcheck.DecideDual(direct, bypass)
		rows[i].blocked = d.Blocked
		rows[i].verdict = d.Status
		// «Напрямую отвечает, через обход нет» — обход мешает группе.
		if d.Status == blockcheck.DualWorks && direct.OK && !bypass.OK {
			rows[i].harm = true
		}
	}
}
