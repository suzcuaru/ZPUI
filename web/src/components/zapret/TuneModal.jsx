import { useState, useEffect, useCallback, useRef } from 'react';
import { api } from '../../api';
import { useT } from '../../i18n';
import { useToast } from '../../context/ToastContext';
import { errorText } from '../../errors';
import { useWailsEvent } from '../../hooks/useWailsEvent';
import { SMART_META_KEYS, SMART_PARAM_GROUPS } from '../../utils/smartParams';
import Modal from '../ui/Modal';
import ProgressBar from '../ui/ProgressBar';
import Spinner from '../ui/Spinner';
import { Sparkles, Ban, AlertTriangle, ArrowRight, CheckCircle2, ListChecks, XCircle, Check, X, Minus } from 'lucide-react';

// TuneModal — авто-тюнер SMART (спека 06.12, R4/R4b). Запуск — POST
// /api/zapret/smart/tune/start, отмена — /cancel; состояние — /status
// {status, running, phase, phase_index, phases_total, progress, log, last_result}.
// Живой ход — события smart_tune:phase / smart_tune:log / smart_tune:done /
// smart_tune:error. Применение лучшего варианта — ПОЛНОСТЬЮ АВТОМАТИЧЕСКОЕ
// (кнопки «Применить» нет). При blocks_remain — кнопка «Запустить Умный
// подбор» (существующий AutoSelectModal, открывается событием zpui:open-autoselect).
// Повторный запуск во время работы запрещён: кнопка disabled + поллинг status.

const LOG_CAP = 300;
const STATUS_POLL_MS = 4000;

// Известные идентификаторы фаз → i18n; неизвестные — показываем title события.
const PHASE_KEYS = {
  analyze: 'zapret.tune.phaseAnalyze',
  audit: 'zapret.tune.phaseAudit',
  generate: 'zapret.tune.phaseGenerate',
  probe: 'zapret.tune.phaseProbe',
  correct: 'zapret.tune.phaseCorrect',
  apply: 'zapret.tune.phaseApply',
};

function phaseLabel(t, ph) {
  if (!ph) return t('zapret.tune.preparing');
  const key = PHASE_KEYS[ph.phase];
  if (key) return t(key);
  if (ph.title) return String(ph.title);
  return t('zapret.tune.running');
}

function asLogLines(arr) {
  if (!Array.isArray(arr)) return [];
  return arr
    .map((l) => (typeof l === 'string' ? l : (l && l.msg) || ''))
    .filter(Boolean)
    .slice(-LOG_CAP);
}

// Ключи диффа «было → стало»: объединение конфигов без служебных полей и
// нескаляров, только изменившиеся, в порядке групп «Параметров» (незнакомые —
// в конце).
function diffKeys(before, after) {
  const b = before && typeof before === 'object' ? before : {};
  const a = after && typeof after === 'object' ? after : {};
  const all = [...new Set([...Object.keys(b), ...Object.keys(a)])].filter(
    (k) => !SMART_META_KEYS.has(k) && typeof b[k] !== 'object' && typeof a[k] !== 'object'
  );
  const changed = all.filter((k) => String(b[k]) !== String(a[k]));
  const known = SMART_PARAM_GROUPS.flatMap((g) => g.keys);
  return changed.sort((x, y) => {
    const ix = known.indexOf(x);
    const iy = known.indexOf(y);
    if (ix === -1 && iy === -1) return 0;
    if (ix === -1) return 1;
    if (iy === -1) return -1;
    return ix - iy;
  });
}

function valText(v) {
  if (v === undefined || v === null || v === '') return '—';
  return String(v);
}

// Группы ресурсов из статуса/итога тюнера (спека 2026-12-08, R6/A4):
// {groups:[{group,status,http_ok,probe,probe_ok,detail}], working_groups,
// total_groups}. Старый бэкенд без групп → null (модалка работает как раньше).
const GROUP_STATUS = ['ok', 'degraded', 'blocked', 'unknown'];

function triState(v) {
  return typeof v === 'boolean' ? v : null;
}

function normGroups(src) {
  if (!src || typeof src !== 'object' || !Array.isArray(src.groups)) return null;
  const groups = src.groups
    .filter((g) => g && typeof g === 'object' && g.group)
    .map((g) => ({
      group: String(g.group),
      status: GROUP_STATUS.includes(g.status) ? g.status : 'unknown',
      httpOk: triState(g.http_ok),
      probe: typeof g.probe === 'string' && g.probe ? g.probe : 'none',
      probeOk: triState(g.probe_ok),
      detail: typeof g.detail === 'string' ? g.detail : '',
    }));
  if (groups.length === 0) return null;
  const total = typeof src.total_groups === 'number' ? src.total_groups : groups.length;
  const working = typeof src.working_groups === 'number'
    ? src.working_groups
    : groups.filter((g) => g.status === 'ok').length;
  return { groups, working, total };
}

const STATUS_ICON = {
  ok: CheckCircle2,
  degraded: AlertTriangle,
  blocked: XCircle,
  unknown: Minus,
};

export default function TuneModal({ open, onClose, onApplied }) {
  const showToast = useToast();
  const { t } = useT();
  const [run, setRun] = useState('idle'); // idle | running | done | error
  const [phase, setPhase] = useState(null); // {phase, index, total, title}
  const [progress, setProgress] = useState(null);
  const [log, setLog] = useState([]);
  const [result, setResult] = useState(null); // smart_tune:done payload
  const [groupsInfo, setGroupsInfo] = useState(null); // {groups, working, total} | null
  const [err, setErr] = useState('');
  const [busyStart, setBusyStart] = useState(false);
  const logBoxRef = useRef(null);
  const cancelledRef = useRef(false);
  const onAppliedRef = useRef(onApplied);
  onAppliedRef.current = onApplied;

  const applyStatus = useCallback((s) => {
    if (!s || s.error) return;
    const gi = normGroups(s) || (s.last_result ? normGroups(s.last_result) : null);
    if (gi) setGroupsInfo(gi);
    if (s.running) {
      cancelledRef.current = false;
      setRun('running');
      setPhase({ phase: s.phase, index: s.phase_index, total: s.phases_total, title: s.title || '' });
      setProgress(typeof s.progress === 'number' ? s.progress : null);
      return;
    }
    if (s.last_result && typeof s.last_result === 'object') {
      setRun('done');
      setResult(s.last_result);
      setLog(asLogLines(s.log));
    } else {
      setRun('idle');
    }
  }, []);

  // Открытие: подтягиваем состояние тюнера (в т.ч. «запущен до открытия»).
  useEffect(() => {
    if (!open) return undefined;
    let alive = true;
    api('GET', '/api/zapret/smart/tune/status').then((s) => {
      if (!alive) return;
      if (s && !s.error && s.running) setLog(asLogLines(s.log));
      applyStatus(s);
    }).catch(() => {});
    return () => { alive = false; };
  }, [open, applyStatus]);

  // Поллинг статуса, пока идёт работа: догоняет завершение без событий
  // (модалку могли закрыть/открыть) и держит кнопку «Запустить» задраенной.
  useEffect(() => {
    if (!open || run !== 'running') return undefined;
    const id = setInterval(() => {
      api('GET', '/api/zapret/smart/tune/status').then((s) => {
        if (!s || s.error) return;
        const gi = normGroups(s) || (s.last_result ? normGroups(s.last_result) : null);
        if (gi) setGroupsInfo(gi);
        if (!s.running) {
          if (s.last_result && typeof s.last_result === 'object') {
            setRun('done');
            setResult(s.last_result);
          } else {
            setRun('idle');
          }
          cancelledRef.current = false;
          if (onAppliedRef.current) onAppliedRef.current();
        }
      }).catch(() => {});
    }, STATUS_POLL_MS);
    return () => clearInterval(id);
  }, [open, run]);

  // Живой ход прогона.
  useWailsEvent('smart_tune:phase', (d) => {
    if (!d) return;
    cancelledRef.current = false;
    setRun((r) => (r === 'running' ? r : 'running'));
    setPhase({ phase: d.phase, index: d.phase_index, total: d.phases_total, title: d.title || '' });
    if (typeof d.progress === 'number') setProgress(d.progress);
  });
  useWailsEvent('smart_tune:log', (d) => {
    const msg = typeof d === 'string' ? d : (d && d.msg) || '';
    if (!msg) return;
    setLog((prev) => (prev.length >= LOG_CAP ? [...prev.slice(-(LOG_CAP - 1)), msg] : [...prev, msg]));
  });
  useWailsEvent('smart_tune:done', (d) => {
    cancelledRef.current = false;
    setRun('done');
    setResult(d && typeof d === 'object' ? d : {});
    const gi = normGroups(d);
    if (gi) setGroupsInfo(gi);
    setProgress(100);
    if (onAppliedRef.current) onAppliedRef.current();
  });
  useWailsEvent('smart_tune:error', (d) => {
    // После «Отмена» ошибка завершения — штатный выход в idle, не «провал».
    if (cancelledRef.current) {
      cancelledRef.current = false;
      setRun(result ? 'done' : 'idle');
      return;
    }
    setRun('error');
    setErr(typeof d === 'string' ? d : (d && d.message) || '');
    if (onAppliedRef.current) onAppliedRef.current();
  });

  // Лог прилипает к низу.
  useEffect(() => {
    const el = logBoxRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [log, open]);

  const start = async () => {
    if (busyStart) return;
    setBusyStart(true);
    setErr('');
    const r = await api('POST', '/api/zapret/smart/tune/start');
    setBusyStart(false);
    if (r && r.error) {
      showToast(errorText(t, r.error), 'error');
      return;
    }
    cancelledRef.current = false;
    setResult(null);
    setLog([]);
    setProgress(null);
    setPhase(null);
    setGroupsInfo(null);
    setRun('running');
  };

  const cancel = async () => {
    cancelledRef.current = true;
    await api('POST', '/api/zapret/smart/tune/cancel');
    // Финальное состояние доведёт поллинг (running→idle) или событие error/done.
  };

  const openSelection = useCallback(() => {
    window.dispatchEvent(new CustomEvent('zpui:open-autoselect'));
    if (onClose) onClose();
  }, [onClose]);

  const running = run === 'running';
  const diff = result ? diffKeys(result.config_before, result.config_after) : [];

  const groupsBlock = () => {
    if (!groupsInfo || groupsInfo.groups.length === 0) return null;
    return (
      <div className="tune-sec tune-groups">
        <div className="tune-sec-h tune-groups-h">
          <span>{t('zapret.tune.groupsTitle')}</span>
          <span className="tune-groups-count">
            {t('zapret.tune.groupsWorking', { n: groupsInfo.working, m: groupsInfo.total })}
          </span>
        </div>
        <div className="tune-grp" role="table" aria-label={t('zapret.tune.groupsTitle')}>
          <div className="tune-grp-row head" role="row">
            <span role="columnheader">{t('zapret.tune.colGroup')}</span>
            <span role="columnheader" className="tune-grp-head-c">{t('zapret.tune.colHttp')}</span>
            <span role="columnheader">{t('zapret.tune.colProbe')}</span>
            <span role="columnheader">{t('zapret.tune.colResult')}</span>
          </div>
          {groupsInfo.groups.map((g, i) => {
            const nk = 'zapret.tune.group.' + g.group;
            const gname = t(nk) === nk ? g.group : t(nk);
            const pk = 'zapret.tune.probe.' + g.probe;
            const pname = t(pk) === pk ? g.probe : t(pk);
            const StatusIcon = STATUS_ICON[g.status] || Minus;
            const httpCls = g.httpOk === true ? 'ok' : g.httpOk === false ? 'bad' : 'none';
            const probeCls = g.probe === 'none' ? 'none' : g.probeOk === true ? 'ok' : g.probeOk === false ? 'bad' : 'none';
            return (
              <div className="tune-grp-row" role="row" key={(g.group || '') + i} data-tooltip={g.detail || undefined}>
                <span className="tune-grp-name" role="cell">{gname}</span>
                <span
                  className={'tune-grp-cell tune-grp-http ' + httpCls}
                  role="cell"
                  data-tooltip={g.httpOk === true ? t('zapret.tune.httpOk') : g.httpOk === false ? t('zapret.tune.httpFail') : t('zapret.tune.unknown')}
                >
                  {httpCls === 'ok' ? <Check size={12} strokeWidth={2.6} /> : httpCls === 'bad' ? <X size={12} strokeWidth={2.6} /> : <Minus size={12} strokeWidth={2.4} />}
                </span>
                <span className={'tune-grp-cell tune-grp-probe ' + probeCls} role="cell">
                  {g.probe === 'none'
                    ? <Minus size={11} strokeWidth={2.4} />
                    : g.probeOk === true ? <Check size={11} strokeWidth={2.6} /> : g.probeOk === false ? <X size={11} strokeWidth={2.6} /> : <Minus size={11} strokeWidth={2.4} />}
                  <span className="tune-grp-probe-label">{pname}</span>
                </span>
                <span className={'tune-grp-status ' + g.status} role="cell">
                  <StatusIcon size={10} strokeWidth={2.4} />
                  {t('zapret.tune.gstatus.' + g.status)}
                </span>
              </div>
            );
          })}
        </div>
      </div>
    );
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={t('zapret.tune.title')}
      icon={<Sparkles size={16} strokeWidth={2} />}
      tone="accent"
      size="wide"
      footer={(
        <>
          {running && (
            <button className="btn btn-ghost btn-sm" onClick={cancel}>
              <Ban size={12} strokeWidth={2.2} />
              {t('zapret.tune.cancel')}
            </button>
          )}
          <button className="btn btn-accent btn-sm" onClick={start} disabled={running || busyStart}>
            {busyStart ? <Spinner size={10} /> : <Sparkles size={12} strokeWidth={2.2} />}
            {t('zapret.tune.start')}
          </button>
        </>
      )}
    >
      <div className="tune-body">
        {run === 'idle' && !result && (
          <p className="tune-intro">{t('zapret.tune.intro')}</p>
        )}

        {(running || (run !== 'running' && phase)) && (
          <div className="tune-phase">
            <div className="tune-phase-title">
              {running && <Spinner size={12} />}
              {phaseLabel(t, phase)}
              {phase && typeof phase.index === 'number' && typeof phase.total === 'number' && phase.total > 0 && (
                <span className="tune-phase-num mono">{phase.index + 1}/{phase.total}</span>
              )}
            </div>
            <ProgressBar
              value={running ? progress : 100}
              variant={running ? 'accent' : 'success'}
              showPercent
              label={running && phase && phase.title && phaseLabel(t, phase) !== phase.title ? phase.title : undefined}
              size="sm"
            />
          </div>
        )}

        {running && groupsBlock()}

        {(running || log.length > 0) && (
          <div className="tune-logbox">
            <div className="tune-sec-h">{t('zapret.tune.logTitle')}</div>
            <div className="tune-log mono" ref={logBoxRef}>
              {log.length === 0 ? (
                <span className="tune-log-empty">{t('zapret.tune.logEmpty')}</span>
              ) : log.map((line, i) => (
                <span className="tune-log-line" key={i}>{line}</span>
              ))}
            </div>
          </div>
        )}

        {run === 'error' && (
          <div className="tune-error" role="alert">
            <AlertTriangle size={14} strokeWidth={2.2} />
            <div>
              <strong>{t('zapret.tune.errorTitle')}</strong>
              <p>{err || t('zapret.tune.errorHint')}</p>
            </div>
          </div>
        )}

        {run === 'done' && result && (
          <>
            <div className={'tune-result' + (result.applied ? ' ok' : '')}>
              {result.applied
                ? <><CheckCircle2 size={14} strokeWidth={2.2} /><span>{t('zapret.tune.doneApplied')}</span></>
                : <><ListChecks size={14} strokeWidth={2.2} /><span>{t('zapret.tune.doneChecked')}</span></>}
            </div>

            {groupsBlock()}

            {diff.length > 0 && (
              <div className="tune-sec">
                <div className="tune-sec-h">{t('zapret.tune.diffTitle')}</div>
                <div className="tune-diff">
                  {diff.map((k) => {
                    const lk = 'zapret.smart.f.' + k;
                    const label = t(lk) === lk ? k : t(lk);
                    const b = result.config_before && typeof result.config_before === 'object' ? result.config_before[k] : undefined;
                    const a = result.config_after && typeof result.config_after === 'object' ? result.config_after[k] : undefined;
                    return (
                      <div className="tune-diff-row" key={k}>
                        <span className="tune-diff-name">{label}</span>
                        <span className="tune-diff-vals mono">
                          <span className="tune-diff-old">{valText(b)}</span>
                          <ArrowRight size={11} strokeWidth={2.2} />
                          <span className="tune-diff-new">{valText(a)}</span>
                        </span>
                      </div>
                    );
                  })}
                </div>
              </div>
            )}
            {diff.length === 0 && (
              <p className="tune-nochange">{t('zapret.tune.noChanges')}</p>
            )}

            {Array.isArray(result.blocked) && result.blocked.length > 0 && (
              <div className="tune-sec">
                <div className="tune-sec-h">{t('zapret.tune.blockedTitle')}</div>
                <div className="tune-blocked">
                  {result.blocked.map((b, i) => (
                    <div className="tune-blocked-row" key={i}>
                      <span className="tune-blocked-host mono">{(b && b.host) || '—'}</span>
                      {b && b.group && <span className="tune-blocked-group">{String(b.group)}</span>}
                    </div>
                  ))}
                </div>
              </div>
            )}

            {Array.isArray(result.strategies_top) && result.strategies_top.length > 0 && (
              <div className="tune-sec">
                <div className="tune-sec-h">{t('zapret.tune.topTitle')}</div>
                <div className="tune-top">
                  {result.strategies_top.map((s, i) => (
                    <div className="tune-top-row" key={i}>
                      <span className="tune-top-name">{String(s && s.name ? s.name : '').replace(/\.bat$/i, '')}</span>
                      {s && s.grade && <span className={'asm2-grade g-' + s.grade}>{s.grade}</span>}
                      {s && typeof s.score === 'number' && <span className="tune-top-score mono">{Math.round(s.score)}</span>}
                    </div>
                  ))}
                </div>
              </div>
            )}

            {result.blocks_remain === true && (
              <div className="tune-remain">
                <p>{t('zapret.tune.blocksRemain')}</p>
                <button className="btn btn-accent btn-sm" onClick={openSelection}>
                  <Sparkles size={12} strokeWidth={2.2} />
                  {t('zapret.tune.runSelection')}
                </button>
              </div>
            )}
          </>
        )}
      </div>
    </Modal>
  );
}
