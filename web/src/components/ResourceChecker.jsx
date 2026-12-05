import { useState, useEffect, useRef } from 'react';
import Modal from './ui/Modal';
import Switch from './ui/Switch';
import { api } from '../api';
import { useT } from '../i18n';
import { useToast } from '../context/ToastContext';
import {
  Check, Search, X, Globe, ShieldCheck, Layers, Plus, Clock, History, HelpCircle,
  XCircle, Lock, FileWarning, Network, RotateCw, Trash2,
} from 'lucide-react';
import Spinner from './ui/Spinner';

// VERDICT_META — шкала одного ресурса: иконка, короткий маркер чипа, цвет.
// Блокировки (danger) → проблемы (warn) → ок (success) → неизвестно (mute).
const VERDICT_META = {
  OK:         { key: 'checker.available',      color: 'var(--success)',       Icon: Check,       short: 'OK' },
  DNS_BLOCK:  { key: 'checker.dnsBlock',       color: 'var(--danger)',        Icon: Globe,       short: 'DNS' },
  TCP_BLOCK:  { key: 'checker.dnsBlock',       color: 'var(--danger)',        Icon: Network,     short: 'TCP' },
  TLS_BLOCK:  { key: 'checker.dpiSni',         color: 'var(--danger)',        Icon: Lock,        short: 'TLS' },
  HTTP_STUB:  { key: 'checker.rknStub',        color: 'var(--danger)',        Icon: FileWarning, short: 'HTTP' },
  TIMEOUT:    { key: 'checker.timeout',        color: 'var(--warning)',       Icon: Clock,       short: 'TIME' },
  DOWN:       { key: 'checker.unreachable',    color: 'var(--danger)',        Icon: XCircle,     short: 'DOWN' },
  UNKNOWN:    { key: 'checker.unknown',        color: 'var(--text-tertiary)', Icon: HelpCircle,  short: '?' },
};

const BLOCK_VERDICTS = new Set(['DNS_BLOCK', 'TCP_BLOCK', 'TLS_BLOCK', 'HTTP_STUB', 'DOWN']);
const ISSUE_VERDICTS = new Set(['TIMEOUT', 'UNKNOWN']);

// sevRank — приоритет сортировки списка ресурсов: блокировки сверху,
// затем проблемы, затем рабочие.
const sevRank = (r) => {
  if (r.blocked || BLOCK_VERDICTS.has(r.verdict)) return 2;
  if (ISSUE_VERDICTS.has(r.verdict)) return 1;
  return 0;
};

// Сводный вердикт прогона для шапки-сводки.
const VERDICT_VIEW = {
  blocked: { key: 'checker.verdictBlocked', color: 'var(--danger)' },
  partial: { key: 'checker.verdictPartial', color: 'var(--warning)' },
  bypass:  { key: 'checker.verdictBypass',  color: 'var(--accent)' },
  clean:   { key: 'checker.verdictClean',   color: 'var(--success)' },
  unknown: { key: 'checker.verdictUnknown', color: 'var(--text-tertiary)' },
};

const STATUS_META = {
  WORKS:             { key: 'checker.statusWorks',            color: 'var(--success)' },
  BLOCKED:           { key: 'checker.statusBlocked',          color: 'var(--danger)' },
  GLOBAL_DOWN:       { key: 'checker.statusGlobalDown',       color: 'var(--warning)' },
  BLOCKED_UNVERIFIED:{ key: 'checker.statusBlockedUnverified',color: 'var(--danger)' },
  WORKS_VIA_BYPASS:  { key: 'checker.statusWorksViaBypass',   color: 'var(--accent)' },
};

// История прогонов: localStorage, последние 20; в записи — вердикт, счётчики
// и список блок-хостов (до 50) для сравнения «до/после добавления в обход».
const HIST_KEY = 'zpui:checker-history';
const HIST_LIMIT = 20;
const HIST_HOSTS_LIMIT = 50;

function loadHistory() {
  try {
    const arr = JSON.parse(localStorage.getItem(HIST_KEY) || '[]');
    return Array.isArray(arr) ? arr.slice(0, HIST_LIMIT) : [];
  } catch {
    return [];
  }
}

function persistHistory(entries) {
  try { localStorage.setItem(HIST_KEY, JSON.stringify(entries)); } catch {}
}

function LayerBadge({ ok, label, detail, ms, t }) {
  return (
    <div className={'rc-layer' + (ok ? ' ok' : ' fail')}>
      <span className="rc-layer-ico">{ok ? <Check size={10} strokeWidth={3} /> : <X size={10} strokeWidth={3} />}</span>
      <div className="rc-layer-info">
        <span className="rc-layer-name">{label}</span>
        {detail && <span className="rc-layer-detail">{detail}</span>}
      </div>
      {ms > 0 && <span className="rc-layer-ms">{Math.round(ms)}{t('common.ms')}</span>}
    </div>
  );
}

// ResourceRow — строка единого списка ресурсов: выбор (чекбокс для массового
// «Добавить в обход»), хост, статус-чип, задержка и точечные действия для
// блокировок: «В обход» и «В DoH-суффикс» (второе появляется, только если
// биндинг dns_suffix отвечает — маршрута ещё нет у старых сборок).
function ResourceRow({ r, selected, onToggle, suffixOk, addedHosts, dohBusy, onAdd, onAddDoh, t }) {
  const m = VERDICT_META[r.verdict] || VERDICT_META.UNKNOWN;
  const added = addedHosts.has(r.host);
  return (
    <div className={'rc-res-row' + (r.blocked ? ' blocked' : r.ok ? ' ok' : ' other') + (selected.has(r.host) ? ' sel' : '')}>
      <input
        type="checkbox"
        checked={selected.has(r.host)}
        onChange={() => onToggle(r.host)}
        disabled={!r.blocked || added}
        aria-label={r.host}
      />
      <span className="rc-deep-host mono">{r.host}</span>
      <span className="rc-res-chip" style={{ background: m.color + '22', color: m.color }} data-tooltip={r.reason || t(m.key)}>
        <m.Icon size={10} strokeWidth={2.4} />
        {m.short}
      </span>
      {r.latency_ms > 0 && <span className="rc-deep-latency">{Math.round(r.latency_ms)}{t('common.ms')}</span>}
      {r.blocked && (
        <span className="rc-row-acts">
          {suffixOk && (
            <button
              type="button"
              className="rc-icon-btn"
              data-tooltip={t('checker.addToDoh')}
              data-tooltip-pos="bottom"
              aria-label={t('checker.addToDoh') + ' ' + r.host}
              disabled={dohBusy === r.host || added}
              onClick={() => onAddDoh(r.host)}
            >
              {dohBusy === r.host ? <Spinner size={12} /> : <Globe size={12} strokeWidth={2.2} />}
            </button>
          )}
          <button
            type="button"
            className="rc-icon-btn accent"
            data-tooltip={t('checker.addToBypass')}
            data-tooltip-pos="bottom"
            aria-label={t('checker.addToBypass') + ' ' + r.host}
            disabled={added}
            onClick={() => onAdd(r.host)}
          >
            {added ? <Check size={12} strokeWidth={2.6} /> : <Plus size={12} strokeWidth={2.4} />}
          </button>
        </span>
      )}
    </div>
  );
}

// ResourceChecker — «Проверить адрес»: одиночная проверка (слои TCP/TLS/HTTP
// с обеих сторон: напрямую и через движок) и глубокий разбор страницы
// (подресурсы + поддомены, бэкенд deepcheck). Сводка сверху — вердикт
// прогона и счётчики; список ресурсов с чипами отсортирован по severity;
// у блокировок — «В обход»/«В DoH» прямо из строки. Прогоны хранятся
// локально (последние 20), «Сравнить» гоняет цель заново и показывает
// diff блок-хостов с выбранной точкой; после «Добавить в обход» —
// приглашение «Перепроверить».
export default function ResourceChecker({ onClose, initialUrl }) {
  const showToast = useToast();
  const { t } = useT();
  const [url, setUrl] = useState(initialUrl || '');
  const [deep, setDeep] = useState(false);
  const [loading, setLoading] = useState(false);
  const [report, setReport] = useState(null);
  const [deepReport, setDeepReport] = useState(null);
  const [selected, setSelected] = useState(new Set());
  const [adding, setAdding] = useState(false);
  const [addedHosts, setAddedHosts] = useState(() => new Set());
  const [dohBusy, setDohBusy] = useState(null);
  const [suffixOk, setSuffixOk] = useState(null);
  const [recheckOffer, setRecheckOffer] = useState(false);
  const [history, setHistory] = useState(loadHistory);
  const [histOpen, setHistOpen] = useState(false);
  const [diffWith, setDiffWith] = useState(null);
  const [diffResult, setDiffResult] = useState(null);
  const lastRunRef = useRef(null);

  // DoH-суффикс: биндинг мог ещё не доехать до сборки. Зонд — сам add-маршрут
  // с пустым доменом: маршрут есть → бэкенд вернёт errResp («домен не задан»),
  // маршрута нет → api() вернёт null. Побочек нет: пустой домен не добавится.
  useEffect(() => {
    api('POST', '/api/dns/suffix/add', { domain: '' }).then((r) => {
      setSuffixOk(!!r);
    });
  }, []);

  // diffBlockedHosts — сравнение блок-хостов выбранной записи истории
  // с новым прогоном: что исправлено, что появилось.
  const diffBlockedHosts = (prevEntry, nowEntry) => {
    const prev = new Set(prevEntry.blockedHosts || []);
    const now = new Set(nowEntry?.blockedHosts || []);
    return {
      ts: prevEntry.ts,
      fixed: [...prev].filter((h) => !now.has(h)),
      newBlocked: [...now].filter((h) => !prev.has(h)),
    };
  };

  const verdictOfQuick = (rep) => {
    if (!rep) return 'unknown';
    if (rep.Status === 'WORKS_VIA_BYPASS') return 'bypass';
    if (rep.Blocked || rep.Status === 'BLOCKED' || rep.Status === 'BLOCKED_UNVERIFIED') return 'blocked';
    if (rep.Status === 'WORKS') return 'clean';
    return 'unknown';
  };

  // makeEntry — запись истории из результата прогона (оба режима).
  const makeEntry = (urlStr, rep, blockedHosts, isDeep) => ({
    ts: Date.now(),
    url: urlStr,
    host: isDeep ? (rep.host || urlStr) : (rep.Host || urlStr),
    deep: isDeep,
    verdict: isDeep
      ? (blockedHosts.length > 0
          ? 'blocked'
          : BLOCK_VERDICTS.has(rep.main_verdict) ? 'blocked' : (!rep.fetched ? 'unknown' : 'clean'))
      : verdictOfQuick(rep),
    counts: isDeep
      ? { blocked: blockedHosts.length, ok: rep.ok_count || 0, total: rep.total || 0 }
      : { blocked: blockedHosts.length, ok: rep.Blocked ? 0 : (!rep.Direct?.Skipped ? 1 : 0), total: 1 },
    blockedHosts: blockedHosts.slice(0, HIST_HOSTS_LIMIT),
  });

  const pushHistory = (entry) => {
    lastRunRef.current = entry;
    setHistory((prev) => {
      const next = [entry, ...prev.filter((e) => !(e.host === entry.host && e.deep === entry.deep))].slice(0, HIST_LIMIT);
      persistHistory(next);
      return next;
    });
  };

  const resetForRun = () => {
    setReport(null);
    setDeepReport(null);
    setSelected(new Set());
    setAddedHosts(new Set());
    setRecheckOffer(false);
    setDiffResult(null);
  };

  const applyResult = (targetUrl, d, targetDeep, diffBase) => {
    let entry;
    if (targetDeep) {
      setDeepReport(d.report);
      const extBlocked = (d.report.sub_resources || []).filter(r => r.blocked).map(r => r.host);
      const subBlocked = ((d.report.subdomains?.sub_resources) || []).filter(r => r.blocked).map(r => r.host);
      const blockedHosts = [...new Set([...extBlocked, ...subBlocked])];
      setSelected(new Set(blockedHosts));
      entry = makeEntry(targetUrl, d.report, blockedHosts, true);
    } else {
      setReport(d.report);
      entry = makeEntry(targetUrl, d.report, d.report.Blocked ? [d.report.Host] : [], false);
    }
    pushHistory(entry);
    if (diffBase) {
      setDiffResult(diffBlockedHosts(diffBase, entry));
      setDiffWith(null);
    }
  };

  const runCheck = async (targetUrl, targetDeep, diffBase) => {
    if (!targetUrl) return;
    setLoading(true);
    resetForRun();
    const endpoint = targetDeep ? '/api/resource-check-deep' : '/api/resource-check';
    const d = await api('POST', endpoint, { url: targetUrl });
    setLoading(false);
    if (!d) {
      showToast(t('checker.backendError'), 'error');
      return;
    }
    if (d?.error) {
      showToast(d.error, 'error');
      return;
    }
    if (!d?.report) {
      showToast(t('toast.requestFailed'), 'error');
      return;
    }
    applyResult(targetUrl, d, targetDeep, diffBase);
  };

  const handleCheck = () => runCheck(url.trim(), deep);

  const runRecheck = () => {
    const run = lastRunRef.current;
    if (!run) return;
    setRecheckOffer(false);
    runCheck(run.url, run.deep);
  };

  const startCompare = (entry) => {
    setDiffWith(entry);
    setHistOpen(false);
    runCheck(entry.url, entry.deep, entry);
  };

  const handleAddToList = async () => {
    if (!report?.Host) return;
    setAdding(true);
    const d = await api('POST', '/api/resource-add', { host: report.Host });
    setAdding(false);
    if (d?.status === 'ok') {
      showToast(t('checker.addedToList', { host: report.Host }), 'success');
      setReport(prev => ({ ...prev, InUserList: true }));
      setRecheckOffer(true);
    } else if (d?.status === 'already_exists') {
      showToast(t('checker.alreadyInList'), 'info');
    } else {
      showToast(d?.error || t('common.error'), 'error');
    }
  };

  const toggleSelect = (host) => {
    setSelected(prev => {
      const next = new Set(prev);
      if (next.has(host)) next.delete(host);
      else next.add(host);
      return next;
    });
  };

  const handleAddSelected = async () => {
    const hosts = [...selected];
    if (!hosts.length) return;
    setAdding(true);
    const d = await api('POST', '/api/resource-add-batch', { hosts });
    setAdding(false);
    if (d?.status === 'ok') {
      const added = d.added || 0;
      if (added > 0) {
        showToast(t('checker.addedBatch', { count: added }), 'success');
        setAddedHosts((prev) => new Set([...prev, ...hosts]));
        setSelected(new Set());
        setRecheckOffer(true);
      } else {
        showToast(t('checker.alreadyInList'), 'info');
      }
    } else {
      showToast(d?.error || t('common.error'), 'error');
    }
  };

  const handleAddHost = async (host) => {
    const d = await api('POST', '/api/resource-add', { host });
    if (d?.status === 'ok') {
      setAddedHosts((prev) => new Set([...prev, host]));
      showToast(t('checker.addedToList', { host }), 'success');
      setRecheckOffer(true);
    } else if (d?.status === 'already_exists') {
      setAddedHosts((prev) => new Set([...prev, host]));
      showToast(t('checker.alreadyInList'), 'info');
    } else {
      showToast(d?.error || t('common.error'), 'error');
    }
  };

  // В DoH-суффикс (биндинг MCP go-агента AddDnsPoisonSuffix): builtin/server
  // домены бэкенд отклоняет с errResp — показываем его текст как есть.
  const handleAddDoh = async (host) => {
    setDohBusy(host);
    const d = await api('POST', '/api/dns/suffix/add', { domain: host });
    setDohBusy(null);
    if (!d) {
      setSuffixOk(false);
      showToast(t('checker.dohUnavailable'), 'info');
      return;
    }
    if (d.error) {
      showToast(d.error, 'error');
      return;
    }
    if (d.added === false) {
      showToast(d.reason || t('checker.alreadyInList'), 'info');
      return;
    }
    showToast(t('checker.dohAdded', { host }), 'success');
  };

  const clearHistory = () => {
    setHistory([]);
    persistHistory([]);
  };

  const handleKeyDown = (e) => {
    if (e.key === 'Enter') handleCheck();
  };

  const meta = report ? (VERDICT_META[report.Direct?.Verdict] || VERDICT_META.UNKNOWN) : null;
  const vLabel = meta ? t(meta.key) : '';
  const confMap = { HIGH: t('checker.confHigh'), MEDIUM: t('checker.confMedium'), LOW: t('checker.confLow') };

  const bypass = report?.Bypass || null;
  const bypassMeta = bypass && !bypass.Skipped ? (VERDICT_META[bypass.Verdict] || VERDICT_META.UNKNOWN) : null;
  const statusMeta = report?.Status ? STATUS_META[report.Status] : null;

  const mainMeta = deepReport ? (VERDICT_META[deepReport.main_verdict] || VERDICT_META.UNKNOWN) : null;

  // Единый список ресурсов глубокого прогона: подресурсы страницы +
  // проверенные поддомены, без дублей, по убыванию severity.
  const deepRows = (() => {
    if (!deepReport) return [];
    const seen = new Set();
    const rows = [];
    for (const r of [...(deepReport.sub_resources || []), ...((deepReport.subdomains?.sub_resources) || [])]) {
      if (!r.host || seen.has(r.host)) continue;
      seen.add(r.host);
      rows.push(r);
    }
    return rows.sort((a, b) => sevRank(b) - sevRank(a) || (b.latency_ms || 0) - (a.latency_ms || 0));
  })();

  const quickVerdict = verdictOfQuick(report);
  const deepVerdict = (() => {
    if (!deepReport) return 'unknown';
    if (deepRows.some((r) => r.blocked)) return 'blocked';
    if (BLOCK_VERDICTS.has(deepReport.main_verdict)) return 'blocked';
    if (!deepReport.fetched) return 'unknown';
    return 'clean';
  })();
  const sumView = VERDICT_VIEW[deepReport ? deepVerdict : quickVerdict] || VERDICT_VIEW.unknown;
  const sumBlocked = deepReport ? deepRows.filter((r) => r.blocked).length : (report?.Blocked ? 1 : 0);
  const sumIssues = deepReport ? deepRows.filter((r) => !r.blocked && !r.ok).length : 0;
  const sumOk = deepReport ? deepRows.filter((r) => r.ok).length : (report && !report.Blocked && !report.Direct?.Skipped ? 1 : 0);

  return (
    <Modal open onClose={onClose} title={t('checker.title')} wide icon={<Search size={18} strokeWidth={2} />} tone="accent">
      <div className="rc-container">
        <div className="rc-input-row">
          <input
            type="text"
            className="form-input"
            placeholder={t('checker.placeholder')}
            value={url}
            onChange={e => setUrl(e.target.value)}
            onKeyDown={handleKeyDown}
            autoFocus
          />
          <button className="btn btn-accent" onClick={handleCheck} disabled={loading || !url.trim()}>
            {loading ? t('common.checking') : t('common.check')}
          </button>
          <button
            type="button"
            className={'btn btn-sm' + (histOpen ? ' active' : '')}
            data-tooltip={t('checker.history')}
            aria-label={t('checker.history')}
            disabled={loading}
            onClick={() => setHistOpen(o => !o)}
          >
            <History size={12} strokeWidth={2.2} />
          </button>
        </div>

        <div className="rc-options">
          <Switch
            checked={deep}
            onChange={() => {
              setDeep(v => !v);
              setReport(null);
              setDeepReport(null);
              setSelected(new Set());
              setAddedHosts(new Set());
              setRecheckOffer(false);
              setDiffResult(null);
            }}
            label={t('checker.deepToggle')}
            disabled={loading}
          />
          {deep && <span className="rc-options-hint">{t('checker.deepHint')}</span>}
        </div>

        {!loading && !report && !deepReport && (
          <div className="rc-empty">
            <Search size={22} strokeWidth={1.6} />
            <span className="rc-empty-title">{t('checker.emptyTitle')}</span>
            <span className="rc-empty-hint">{t('checker.emptyHint')}</span>
          </div>
        )}

        {loading && (
          <div className="rc-loading">
            <Spinner size={48} />
            <span className="loading-sub">{deep ? t('checker.deepProgress') : t('checker.checkingLayers')}</span>
          </div>
        )}

        {!loading && (report || deepReport) && (
          <div className="rc-summary">
            <span className="rc-verdict-badge" style={{ background: sumView.color + '22', color: sumView.color }}>
              {t(sumView.key)}
            </span>
            <span className={'rc-sum-chip' + (sumBlocked > 0 ? ' danger' : ' mute')}>{t('checker.sumBlocked', { n: sumBlocked })}</span>
            <span className={'rc-sum-chip' + (sumIssues > 0 ? ' warn' : ' mute')}>{t('checker.sumIssues', { n: sumIssues })}</span>
            <span className={'rc-sum-chip' + (sumOk > 0 ? ' ok' : ' mute')}>{t('checker.sumOk', { n: sumOk })}</span>
          </div>
        )}

        {recheckOffer && (
          <div className="rc-recheck">
            <span className="rc-recheck-text">{t('checker.recheckTitle')}</span>
            <button className="btn btn-accent btn-sm" onClick={runRecheck}>
              <RotateCw size={12} strokeWidth={2.2} />
              {t('checker.recheckBtn')}
            </button>
            <button className="btn btn-sm btn-ghost" aria-label={t('common.close')} onClick={() => setRecheckOffer(false)}>
              <X size={12} strokeWidth={2.2} />
            </button>
          </div>
        )}

        {diffResult && (
          <div className="rc-diff">
            <div className="rc-diff-title">{t('checker.diffTitle', { time: new Date(diffResult.ts).toLocaleString() })}</div>
            {diffResult.fixed.length === 0 && diffResult.newBlocked.length === 0 ? (
              <span className="rc-diff-same">{t('checker.diffSame')}</span>
            ) : (
              <>
                {diffResult.fixed.length > 0 && (
                  <span className="rc-diff-badge ok">{t('checker.diffFixed', { n: diffResult.fixed.length })}</span>
                )}
                {diffResult.newBlocked.length > 0 && (
                  <span className="rc-diff-badge danger">{t('checker.diffNew', { n: diffResult.newBlocked.length })}</span>
                )}
                <div className="rc-diff-hosts mono">
                  {[...diffResult.fixed, ...diffResult.newBlocked].join(', ')}
                </div>
              </>
            )}
          </div>
        )}

        {!deep && report && !loading && (
          <div className="rc-results">
            <div className="rc-section">
              <div className="rc-section-title"><Globe size={12} strokeWidth={2.2} />{t('checker.provider')}</div>
              <div className="rc-provider-grid">
                <div className="rc-provider-item">
                  <span className="rc-provider-label">IP</span>
                  <span className="rc-provider-val mono">{report.Provider?.IP || '—'}</span>
                </div>
                <div className="rc-provider-item">
                  <span className="rc-provider-label">{t('checker.provider')}</span>
                  <span className="rc-provider-val">{report.Provider?.ISP || '—'}</span>
                </div>
                <div className="rc-provider-item">
                  <span className="rc-provider-label">ASN</span>
                  <span className="rc-provider-val mono">{report.Provider?.ASN || '—'}</span>
                </div>
                <div className="rc-provider-item">
                  <span className="rc-provider-label">{t('checker.city')}</span>
                  <span className="rc-provider-val">{report.Provider?.City || '—'}, {report.Provider?.Country || '—'}</span>
                </div>
              </div>
            </div>

            <div className="rc-section">
              <div className="rc-section-title"><ShieldCheck size={12} strokeWidth={2.2} />{t('checker.checkResult')}</div>
              <div className="rc-verdict-row">
                <div className="rc-verdict-card direct">
                  <span className="rc-verdict-label">{t('checker.direct')}</span>
                  {report.Direct?.Skipped ? (
                    <span className="rc-verdict-badge" style={{ background: 'var(--bg-hover)', color: 'var(--text-tertiary)' }} data-tooltip={report.Direct.Skipped}>
                      {t('checker.modeSkipped')}
                    </span>
                  ) : (
                    <span className="rc-verdict-badge" style={{ background: meta.color + '22', color: meta.color }}>
                      <meta.Icon size={11} strokeWidth={2.4} /> {vLabel}
                    </span>
                  )}
                  <span className="rc-verdict-conf">{t('checker.confidence', { level: confMap[report.Direct?.Confidence] || '—' })}</span>
                </div>
                <div className="rc-verdict-card bypass">
                  <span className="rc-verdict-label">{t('checker.bypass')}</span>
                  {bypass?.Skipped ? (
                    <span className="rc-verdict-badge" style={{ background: 'var(--bg-hover)', color: 'var(--text-tertiary)' }} data-tooltip={bypass.Skipped}>
                      {t('checker.modeSkipped')}
                    </span>
                  ) : bypassMeta ? (
                    <span className="rc-verdict-badge" style={{ background: bypassMeta.color + '22', color: bypassMeta.color }}>
                      <bypassMeta.Icon size={11} strokeWidth={2.4} /> {t(bypassMeta.key)}
                    </span>
                  ) : null}
                </div>
              </div>
              {statusMeta && (
                <div className="rc-dual-status" style={{ color: statusMeta.color }}>
                  <span className="rc-dual-status-dot" style={{ background: statusMeta.color }} />
                  {t(statusMeta.key)}
                </div>
              )}
              {report.StatusNotes && report.StatusNotes.length > 0 && (
                <ul className="rc-notes rc-status-notes">
                  {report.StatusNotes.map((n, i) => <li key={i}>{n}</li>)}
                </ul>
              )}
            </div>

            {!report.Direct?.Skipped && (
              <div className="rc-section">
                <div className="rc-section-title"><Layers size={12} strokeWidth={2.2} />{t('checker.layerDetails')}</div>
                <div className="rc-layers">
                <LayerBadge
                  ok={report.Direct?.TCP?.Ok}
                  label="TCP"
                  detail={
                    report.Direct?.TCP?.Ok
                      ? t('checker.tcpOk')
                      : report.Direct?.TCP?.Error
                        ? t('checker.tcpError', { error: report.Direct.TCP.Error })
                        : t('checker.notResolving')
                  }
                  ms={report.Direct?.TCP?.TimeMs || 0}
                  t={t}
                />
                <LayerBadge
                  ok={report.Direct?.TLS?.Ok}
                  label="TLS"
                  detail={
                    report.Direct?.TLS?.Ok
                      ? t('checker.cert', { cn: report.Direct?.TLS?.Cert || '' })
                      : report.Direct?.TLS?.Error
                        ? t('checker.tcpError', { error: report.Direct.TLS.Error })
                        : t('checker.notResolving')
                  }
                  ms={report.Direct?.TLS?.TimeMs || 0}
                  t={t}
                />
                <LayerBadge
                  ok={report.Direct?.HTTP?.Ok}
                  label="HTTP"
                  detail={
                    report.Direct?.HTTP?.StubPage
                      ? t('checker.rknDetected')
                      : report.Direct?.HTTP?.Status
                        ? t('checker.httpStatus', { status: report.Direct.HTTP.Status })
                        : report.Direct?.HTTP?.Error || t('checker.noResponse')
                  }
                  ms={report.Direct?.HTTP?.TimeMs || 0}
                  t={t}
                />
                </div>
              </div>
            )}

            {report.Direct?.Notes && report.Direct.Notes.length > 0 && (
              <div className="rc-section">
                <div className="rc-section-title">{t('checker.notes')}</div>
                <ul className="rc-notes">
                  {report.Direct.Notes.map((n, i) => <li key={i}>{n}</li>)}
                </ul>
              </div>
            )}

            {report.Blocked && !report.InUserList && (
              <div className="rc-add-card">
                <div className="rc-add-info">
                  <span className="rc-add-title">{t('checker.blocked')}</span>
                  <span className="rc-add-desc">{t('checker.notInLists', { host: report.Host })}</span>
                </div>
                <button className="btn btn-accent" onClick={handleAddToList} disabled={adding}>
                  {adding ? '...' : t('checker.addToList')}
                </button>
              </div>
            )}
            {report.InUserList && (
              <div className="rc-add-card" style={{ background: 'var(--success-bg)' }}>
                <span style={{ color: 'var(--success)', fontSize: 12, fontWeight: 600, display:'inline-flex', alignItems:'center', gap:4 }}>
                  <Check size={13} strokeWidth={3} /> {t('checker.inUserList', { host: report.Host })}
                </span>
              </div>
            )}
          </div>
        )}

        {deep && deepReport && !loading && (
          <div className="rc-results">
            <div className="rc-section">
              <div className="rc-section-title"><ShieldCheck size={12} strokeWidth={2.2} />{t('checker.checkResult')}</div>
              <div className="rc-deep-main">
                <span className="rc-deep-host mono">{deepReport.host}</span>
                {mainMeta && (
                  <span className="rc-verdict-badge" style={{ background: mainMeta.color + '22', color: mainMeta.color }}>
                    <mainMeta.Icon size={11} strokeWidth={2.4} /> {t(mainMeta.key)}
                  </span>
                )}
              </div>
            </div>

            {!deepReport.fetched && (
              <div className="rc-section rc-deep-error-section">
                <span className="rc-deep-error">{deepReport.fetch_error || t('checker.deepFetchFail')}</span>
              </div>
            )}

            {deepRows.length > 0 && (
              <div className="rc-section">
                <div className="rc-section-title"><Layers size={12} strokeWidth={2.2} />{t('checker.resourcesTitle')}</div>
                {deepReport.subdomains && (
                  <div className="rc-deep-summary">
                    <span className="rc-deep-sum-item">{t('checker.deepSubStats', { candidates: deepReport.subdomains.candidates, existing: deepReport.subdomains.existing })}</span>
                  </div>
                )}
                <div className="rc-res-list">
                  {deepRows.map((r) => (
                    <ResourceRow
                      key={r.host}
                      r={r}
                      selected={selected}
                      onToggle={toggleSelect}
                      suffixOk={suffixOk}
                      addedHosts={addedHosts}
                      dohBusy={dohBusy}
                      onAdd={handleAddHost}
                      onAddDoh={handleAddDoh}
                      t={t}
                    />
                  ))}
                </div>
              </div>
            )}

            {deepReport.fetched && deepRows.length === 0 && (
              <div className="rc-deep-summary">
                <span className="rc-deep-sum-item">{t('checker.deepFound', { total: deepReport.total })}</span>
              </div>
            )}

            {deepRows.length > 0 && (
              <div className="rc-deep-actions">
                <span className="rc-deep-sel">{t('checker.deepSelected', { count: selected.size })}</span>
                <button className="btn btn-accent btn-sm" onClick={handleAddSelected} disabled={adding || selected.size === 0}>
                  {adding ? '...' : t('checker.addSelected')}
                </button>
              </div>
            )}
          </div>
        )}

        {histOpen && (
          <div className="rc-section rc-history">
            <div className="rc-section-title">
              <History size={12} strokeWidth={2.2} />
              {t('checker.history')}
              {history.length > 0 && (
                <button className="btn btn-sm btn-ghost rc-hist-clear" onClick={clearHistory}>
                  <Trash2 size={11} strokeWidth={2} />
                  {t('checker.historyClear')}
                </button>
              )}
            </div>
            {history.length === 0 ? (
              <div className="rc-hist-empty">{t('checker.historyEmpty')}</div>
            ) : (
              <div className="rc-hist-list">
                {history.map((e) => {
                  const v = VERDICT_VIEW[e.verdict] || VERDICT_VIEW.unknown;
                  return (
                    <div key={e.ts + e.host} className="rc-hist-row">
                      <span className="rc-hist-dot" style={{ background: v.color }} />
                      <span className="rc-deep-host mono">{e.host}</span>
                      <span className="rc-hist-meta">
                        {new Date(e.ts).toLocaleString()}
                        {e.deep ? ` · ${t('checker.deepToggle')}` : ''}
                      </span>
                      <span className="rc-row-acts">
                        <button className="btn btn-sm" onClick={() => startCompare(e)} disabled={loading}>
                          {t('checker.histCompare')}
                        </button>
                      </span>
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        )}
      </div>
    </Modal>
  );
}
