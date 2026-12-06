import { useState, useEffect, useCallback, useRef } from 'react';
import { api } from '../../api';
import { useT } from '../../i18n';
import { useToast } from '../../context/ToastContext';
import { subscribeEvent } from '../../events';
import { errorText } from '../../errors';
import { usePolling } from '../../hooks/usePolling';
import { useConfirm } from '../ui/ConfirmDialog';
import { scoreTone, scoreToneCss } from '../../utils/score';
import { SMART_META_KEYS, groupedSmartParams } from '../../utils/smartParams';
import {
  CheckCircle2, AlertTriangle, XCircle, Wand2, Sparkles, Globe,
  Minus, Plus, RotateCcw, ChevronDown,
  MonitorPlay, MessageCircle, SlidersHorizontal, MoreHorizontal,
} from 'lucide-react';
import Switch from '../ui/Switch';
import Select from '../ui/Select';
import Spinner from '../ui/Spinner';
import ProgressBar from '../ui/ProgressBar';
import TuneModal from './TuneModal';

// SmartPanel — «ZPUI SMART»: витрина умной стратегии на вкладке Запрета.
// Композиция: герой-статус (заголовок применённости + балл/тесты + действия),
// ниже — панели-группы параметров (YouTube / Discord и голос / Общие,
// незнакомые ключи — сворачиваемое «Прочее») и узкая DNS-панель.
// Данные — GET /api/zapret/smart (снимок: конфиг кратко, schema whitelist,
// hash/applied, балл/грейд и результаты тестов из БД, dns-рекомендация);
// правки параметров — POST /api/zapret/smart/set (валидация whitelist +
// регенерация файла), установка в службу — POST /api/zapret/smart/apply
// (штатный SetStrategy/InstallService). Кнопка «Авто» открывает TuneModal
// (авто-тюнер: аудит → подбор → автоматическое применение лучшего).
// Служба переустанавливается не мгновенно — после «Применить» статус
// «Переустанавливается…» уходит в зелёный по поллингу.
// Старый бэкенд без маршрута → api() вернёт null/error: панель показывает
// нейтральную заглушку, вкладка не ломается (graceful fallback).

// Служебные поля снимка и группировка «Параметров» — общий контракт
// с TuneModal (дифф «было → стало»): web/src/utils/smartParams.js.

function pctOf(v) {
  if (typeof v === 'number') return v;
  if (v && typeof v === 'object' && typeof v.pct === 'number') return v.pct;
  return null;
}

// Статус применённости — заголовок героя: тон красит глиф-чип и заголовок
// (success/warn/danger/нейтраль), отдельной цветной полосы нет.
function heroStatus(applied, reason) {
  if (applied) {
    return { cls: 'ok', Icon: CheckCircle2, titleKey: 'stApplied', descKey: 'stAppliedDesc', tipKey: 'badgeApplied' };
  }
  if (reason === 'service_mismatch') {
    return { cls: 'bad', Icon: XCircle, titleKey: 'stMismatch', descKey: 'badgeServiceHint', tipKey: 'badgeService', hint: true };
  }
  if (reason === 'file_missing') {
    return { cls: 'warn', Icon: AlertTriangle, titleKey: 'stMissing', descKey: 'stMissingDesc', tipKey: 'badgeMissing' };
  }
  if (reason === 'applying') {
    return { cls: 'neutral', spin: true, titleKey: 'stApplying', descKey: 'stApplyingDesc', tipKey: 'badgeApplying' };
  }
  return { cls: 'warn', Icon: AlertTriangle, titleKey: 'stStale', descKey: 'stStaleDesc', tipKey: 'badgeStale' };
}

function TestChip({ label, value }) {
  const tone = scoreTone(value);
  return (
    <span className={'smrt-test ' + tone} data-tooltip={label}>
      <span className="smrt-test-dot" />
      <span className="smrt-test-label">{label}</span>
      <span className="smrt-test-val">{Math.round(value)}%</span>
    </span>
  );
}

function Metric({ label, value, tone, tip, big }) {
  return (
    <div className="smrt-metric" data-tooltip={tip}>
      <span className="smrt-metric-label">{label}</span>
      <span className="smrt-metric-body">
        <span className={(big ? 'smrt-score ' : 'smrt-avail ') + tone}>{Math.round(value)}</span>
        <ProgressBar className="smrt-mini" value={value} variant={scoreToneCss(value)} size="sm" striped={false} />
      </span>
    </div>
  );
}

// Числовое поле со степперами −/+ по бокам: значение по центру, крупно.
function NumStepper({ value, min, max, disabled, onChange, label }) {
  const num = Number.isFinite(Number(value)) ? Number(value) : 0;
  const dec = () => {
    const v = Math.max(typeof min === 'number' ? min : 0, num - 1);
    if (v !== num) onChange(v);
  };
  const inc = () => {
    const v = typeof max === 'number' ? Math.min(max, num + 1) : num + 1;
    if (v !== num) onChange(v);
  };
  return (
    <span className="smrt-step">
      <button type="button" className="smrt-step-btn" onClick={dec} disabled={disabled} aria-label={label} tabIndex={-1}>
        <Minus size={12} strokeWidth={2.4} />
      </button>
      <input
        type="number"
        className="smrt-num mono"
        value={value}
        min={typeof min === 'number' ? min : 0}
        max={typeof max === 'number' ? max : undefined}
        step={1}
        disabled={disabled}
        aria-label={label}
        onChange={(e) => {
          const n = Number(e.target.value);
          if (Number.isFinite(n)) onChange(n);
        }}
      />
      <button type="button" className="smrt-step-btn" onClick={inc} disabled={disabled} aria-label={label} tabIndex={-1}>
        <Plus size={12} strokeWidth={2.4} />
      </button>
    </span>
  );
}

function ParamRow({ name, value, schema, onChange, disabled }) {
  const { t } = useT();
  const sc = schema ? schema.find((s) => s && s.key === name) : null;
  const kind = sc && sc.type
    ? sc.type
    : typeof value === 'boolean'
      ? 'bool'
      : typeof value === 'number'
        ? 'int'
        : 'raw';
  const labelKey = 'zapret.smart.f.' + name;
  const label = t(labelKey) === labelKey ? name : t(labelKey);
  const tipKey = labelKey + 'Tip';
  const desc = t(tipKey) === tipKey ? undefined : t(tipKey);

  // Человекочитаемая подпись варианта: i18n → labels из schema бэка → сырое
  // значение (незнакомые ключи/значения деградируют, не ломаются).
  const optItems = (opts) => {
    const items = opts.map((v) => {
      const s = String(v);
      const lk = 'zapret.smart.opt.' + name + '.' + s;
      const tk = 'zapret.smart.optTip.' + name + '.' + s;
      const fromSchema = sc && sc.labels && typeof sc.labels[s] === 'string' ? sc.labels[s] : null;
      const tip = t(tk) === tk ? undefined : t(tk);
      return { id: s, label: t(lk) === lk ? (fromSchema || s) : t(lk), tooltip: tip };
    });
    const cur = value == null ? '' : String(value);
    if (!items.some((i) => i.id === cur)) items.unshift({ id: cur, label: cur === '' ? '—' : cur });
    return { items, cur };
  };

  let ctl;
  if (kind === 'bool') {
    ctl = <Switch checked={!!value} disabled={disabled} onChange={(v) => onChange(name, v)} hideState />;
  } else if (kind === 'int') {
    ctl = (
      <NumStepper
        value={value}
        min={sc && typeof sc.min === 'number' ? sc.min : 0}
        max={sc && typeof sc.max === 'number' ? sc.max : undefined}
        disabled={disabled}
        label={label}
        onChange={(v) => onChange(name, v)}
      />
    );
  } else if (kind === 'string') {
    ctl = (
      <input
        type="text"
        className="smrt-txt mono"
        value={value == null ? '' : String(value)}
        spellCheck={false}
        disabled={disabled}
        aria-label={label}
        onChange={(e) => onChange(name, e.target.value)}
      />
    );
  } else if (kind === 'select') {
    // Варианты — строго из schema бэка (поле options); без схемы — сырая
    // строка, никаких клиентских фолбэков списка рецептов.
    const opts = sc && Array.isArray(sc.options) ? sc.options : null;
    if (opts && opts.length) {
      const { items, cur } = optItems(opts);
      ctl = (
        <span className={disabled ? 'smrt-sel-dis' : undefined}>
          <Select
            className="smrt-select"
            items={items}
            value={cur}
            ariaLabel={label}
            onChange={(v) => onChange(name, v)}
          />
        </span>
      );
    } else {
      ctl = <span className="smrt-raw mono">{String(value)}</span>;
    }
  } else {
    ctl = <span className="smrt-raw mono">{String(value)}</span>;
  }

  return (
    <div className="smrt-row">
      <span className="smrt-row-namebox">
        <span className="smrt-row-name">{label}</span>
        {desc && <span className="smrt-row-desc">{desc}</span>}
        {name === 'disorder_positions' && (
          <span className="smrt-row-hint mono">{t('zapret.smart.disorderExample')}</span>
        )}
      </span>
      <span className="smrt-row-ctl">{ctl}</span>
    </div>
  );
}

function DnsPanel({ dns, busy, onReset }) {
  const { t } = useT();
  if (!dns || typeof dns !== 'object') return null;
  const isAuto = dns.mode !== 'user';
  return (
    <section className="smrt-dns" aria-label={t('zapret.smart.dnsTitle')}>
      <span className="smrt-dns-ico"><Globe size={14} strokeWidth={2} /></span>
      <span className="smrt-dns-namebox">
        <span className="smrt-dns-name">{t('zapret.smart.dnsTitle')}</span>
        <span className="smrt-dns-desc">
          {isAuto ? t('zapret.smart.dnsAutoDesc') : t('zapret.smart.dnsUserDesc')}
        </span>
      </span>
      <span className="smrt-dns-side">
        <span className={'smrt-dns-chip' + (isAuto ? ' auto' : '')} data-tooltip={t('zapret.smart.dnsTip')}>
          {isAuto ? t('zapret.smart.dnsAuto') : t('zapret.smart.dnsUser')}
        </span>
        {!isAuto && (
          <button
            className="btn btn-sm"
            onClick={onReset}
            disabled={!!busy}
            data-tooltip={t('zapret.smart.dnsResetTip')}
            data-tooltip-pos="top"
          >
            {busy === 'dns' ? <Spinner size={10} /> : <RotateCcw size={12} strokeWidth={2.2} />}
            {t('zapret.smart.dnsReset')}
          </button>
        )}
      </span>
    </section>
  );
}

// Иконки панелей-групп (14px, lucide): один источник с SMART_PARAM_GROUPS.
const GROUP_ICONS = {
  youtube: <MonitorPlay size={14} strokeWidth={2} />,
  discord: <MessageCircle size={14} strokeWidth={2} />,
  general: <SlidersHorizontal size={14} strokeWidth={2} />,
  other: <MoreHorizontal size={14} strokeWidth={2} />,
};

export default function SmartPanel({ status, zRun }) {
  const showToast = useToast();
  const { t } = useT();
  const confirm = useConfirm();
  const [data, setData] = useState(null);
  const [loaded, setLoaded] = useState(false);
  const [draft, setDraft] = useState({});
  const [busy, setBusy] = useState('');
  const [tune, setTune] = useState(null);
  const [tuneOpen, setTuneOpen] = useState(false);
  const reloadTimers = useRef([]);

  const load = useCallback(async () => {
    const d = await api('GET', '/api/zapret/smart');
    if (d && !d.error) setData(d);
    const ts = await api('GET', '/api/zapret/smart/tune/status');
    if (ts && !ts.error) setTune(ts);
    setLoaded(true);
  }, []);

  useEffect(() => { load(); }, [load]);

  // Фолбэк на снимок статуса: strategy_applied_check живёт в GetStatus —
  // пока SmartGet ещё не ответила, герой не мигает пустотой.
  useEffect(() => {
    const snap = status?.zapret?.smart;
    if (snap && !data) setData(snap);
  }, [status, data]);

  // Живые данные: смена стратегии/подбор перестраивают файл — снимок сразу.
  useEffect(() => {
    const offs = [
      subscribeEvent('zapret:strategies-changed', load),
      subscribeEvent('strategy:changed', load),
      subscribeEvent('autoselect:done', load),
    ];
    return () => offs.forEach((off) => off());
  }, [load]);

  // Размонтирование: гасим отложенные перечитывания после «Применить».
  useEffect(() => () => reloadTimers.current.forEach((id) => clearTimeout(id)), []);

  usePolling(load, 10000);

  const scheduleReload = useCallback((delays) => {
    delays.forEach((d) => reloadTimers.current.push(setTimeout(load, d)));
  }, [load]);

  const config = data?.config || null;
  const schema = Array.isArray(data?.schema) ? data.schema : null;
  const dirty = !!config && Object.keys(config).some(
    (k) => !SMART_META_KEYS.has(k) && typeof config[k] !== 'object' && k in draft && draft[k] !== config[k]
  );

  const onChangeParam = useCallback((name, value) => {
    setDraft((prev) => ({ ...prev, [name]: value }));
  }, []);

  const rebuild = async () => {
    if (busy || !config) return;
    setBusy('set');
    const payload = { ...config, ...draft };
    const r = await api('POST', '/api/zapret/smart/set', { config: payload });
    setBusy('');
    if (r && r.error) {
      showToast(errorText(t, r.error), 'error');
      return;
    }
    setDraft({});
    showToast(t('zapret.smart.rebuilt'), 'success');
    load();
  };

  const apply = async () => {
    if (busy || !config) return;
    setBusy('apply');
    const r = await api('POST', '/api/zapret/smart/apply', {});
    setBusy('');
    if (r && r.error) {
      showToast(errorText(t, r.error), 'error');
      load();
      return;
    }
    showToast(t('zapret.smart.applied'), 'success');
    load();
    // Служба переустанавливается не мгновенно (гейт IsApplying): статус
    // «Переустанавливается…» → зелёный «Применена и работает» по поллингу.
    scheduleReload([2500, 7000]);
  };

  const dnsReset = async () => {
    if (busy) return;
    const ok = await confirm({
      title: t('zapret.smart.dnsReset'),
      message: t('zapret.smart.dnsResetConfirm'),
      variant: 'info',
      confirmText: t('zapret.smart.dnsReset'),
    });
    if (!ok) return;
    setBusy('dns');
    const r = await api('POST', '/api/zapret/smart/dns-reset');
    setBusy('');
    if (r && r.error) {
      showToast(errorText(t, r.error), 'error');
      return;
    }
    showToast(t('zapret.smart.dnsResetDone'), 'success');
    load();
  };

  if (!loaded) {
    return (
      <div className="smrt-wrap">
        <div className="smrt-hero skeleton skeleton-pulse"><div className="skeleton-line" style={{ width: '45%' }} /></div>
        <div className="smrt-group skeleton skeleton-pulse"><div className="skeleton-line" style={{ width: '70%' }} /></div>
      </div>
    );
  }

  // Нет данных (маршрута ещё нет / SMART-конфиг не собран) — заглушка.
  if (!data || data.available === false || !config) {
    return (
      <div className="smrt-wrap">
        <div className="smrt-stub">
          <Wand2 size={16} strokeWidth={2} />
          <div className="smrt-stub-text">
            <strong>{t('zapret.smart.noData')}</strong>
            <p>{t('zapret.smart.noDataHint')}</p>
          </div>
        </div>
      </div>
    );
  }

  // Бэк кладёт готовый маркер («v5») — рендерим как есть, без префикса.
  const version = config.version != null && config.version !== '' ? String(config.version) : '';
  const hash = typeof config.hash === 'string' ? config.hash : '';
  const grade = typeof data.grade === 'string' ? data.grade : '';
  const score = pctOf(data.score);
  const tests = data.tests && typeof data.tests === 'object' ? data.tests : null;
  const avail = pctOf(tests?.avail);
  const testRows = tests
    ? [
        { key: 'freeze', label: t('zapret.smart.testFreeze'), v: pctOf(tests.freeze) },
        { key: 'video', label: t('zapret.smart.testVideo'), v: pctOf(tests.video) },
        { key: 'avail', label: t('zapret.smart.testAvail'), v: pctOf(tests.avail) },
      ].filter((r) => r.v != null)
    : [];
  const chipRows = testRows.filter((r) => r.key !== 'avail');
  const hasTests = score != null || testRows.length > 0;
  const groups = groupedSmartParams(config);
  const tuneRunning = tune?.running === true;
  const st = heroStatus(data.applied === true, String(data.applied_reason || ''));

  // Резюме группы: сколько приёмов сейчас активны (bool on / рецепт не off /
  // число > 0 / строка непуста) — с учётом несохранённых правок черновика.
  const valueOf = (name) => (name in draft ? draft[name] : config[name]);
  const groupSummary = (g) => {
    let n = 0;
    g.names.forEach((name) => {
      const v = valueOf(name);
      if (v === true || (typeof v === 'number' && v > 0) || (typeof v === 'string' && v !== '' && v !== 'off')) n += 1;
    });
    if (n === 0) return t('zapret.smart.grpOff');
    const key = n === 1 ? 'grpActive1' : n < 5 ? 'grpActive2' : 'grpActive5';
    return t('zapret.smart.' + key, { n });
  };

  const renderGroupBody = (g) => (
    <div className="smrt-rows">
      {g.names.map((name) => (
        <ParamRow
          key={name}
          name={name}
          value={valueOf(name)}
          schema={schema}
          disabled={!!busy}
          onChange={onChangeParam}
        />
      ))}
    </div>
  );

  return (
    <div className="smrt-wrap">
      {/* A. Герой-статус: первое место для глаза */}
      <section className={'smrt-hero tone-' + st.cls} style={{ '--ci': 0 }} aria-label={t('zapret.smart.title')}>
        <div className="smrt-hero-top">
          <div className="smrt-hero-id">
            <span className={'smrt-hero-glyph' + (st.spin ? ' spin' : '')}>
              {st.spin ? <Spinner size={20} /> : <Wand2 size={20} strokeWidth={2} />}
            </span>
            <div className="smrt-hero-info">
              <span className={'smrt-badge ' + st.cls} data-tooltip={t('zapret.smart.badgeTip.' + st.tipKey)}>
                {st.spin ? <Spinner size={12} /> : <st.Icon size={14} strokeWidth={2.2} />}
                {t('zapret.smart.' + st.titleKey)}
              </span>
              <span className={'smrt-hero-desc' + (st.hint ? ' smrt-badge-hint' : '')}>
                {t('zapret.smart.' + st.descKey)}
              </span>
              <span className="smrt-hero-chips">
                {version && (
                  <span className="smrt-ver mono" data-tooltip={t('zapret.smart.versionTip')}>{version}</span>
                )}
                {hash && (
                  <span className="smrt-hash mono" data-tooltip={t('zapret.smart.hashTip')}>{hash.slice(0, 7)}</span>
                )}
                {grade && (
                  <span className={'smrt-grade asm2-grade g-' + grade} data-tooltip={t('zapret.smart.gradeTip')}>
                    {grade}
                  </span>
                )}
              </span>
            </div>
          </div>
          <div className="smrt-hero-metrics">
            <div className="smrt-metric-row">
              {score != null && (
                <Metric
                  big
                  label={t('zapret.smart.score')}
                  value={score}
                  tone={scoreTone(score)}
                  tip={t('zapret.smart.scoreTip')}
                />
              )}
              {avail != null && (
                <Metric label={t('zapret.smart.testAvail')} value={avail} tone={scoreTone(avail)} />
              )}
              {!hasTests && <span className="smrt-metrics-empty">{t('zapret.smart.noTests')}</span>}
            </div>
            {chipRows.length > 0 && (
              <div className="smrt-tests">
                {chipRows.map((r) => <TestChip key={r.key} label={r.label} value={r.v} />)}
              </div>
            )}
          </div>
        </div>
        <div className="smrt-actions">
          {dirty && <span className="smrt-dirty">{t('zapret.smart.dirty')}</span>}
          {!zRun && <span className="smrt-lock">{t('zapret.smart.needEngine')}</span>}
          <button
            className={'btn btn-accent smrt-auto' + (tuneRunning ? ' smrt-tune-on' : '')}
            onClick={() => setTuneOpen(true)}
            data-tooltip={tuneRunning ? t('zapret.smart.tuneOnTip') : t('zapret.smart.autoTip')}
            data-tooltip-pos="top"
          >
            {tuneRunning ? <Spinner size={12} tone="white" /> : <Sparkles size={14} strokeWidth={2.2} />}
            {tuneRunning ? t('zapret.smart.tuneOn') : t('zapret.smart.autoFull')}
          </button>
          <button
            className="btn btn-sm"
            onClick={rebuild}
            disabled={!!busy}
            data-tooltip={t('zapret.smart.rebuildTip')}
            data-tooltip-pos="top"
          >
            {busy === 'set' ? <Spinner size={10} /> : <Wand2 size={12} strokeWidth={2.2} />}
            {t('zapret.smart.rebuild')}
          </button>
          <button
            className="btn btn-accent btn-sm"
            onClick={apply}
            disabled={!!busy || !zRun}
            data-tooltip={zRun ? t('zapret.smart.applyTip') : t('zapret.smart.needEngine')}
            data-tooltip-pos="top"
          >
            {busy === 'apply' ? <Spinner size={10} /> : <CheckCircle2 size={12} strokeWidth={2.2} />}
            {t('zapret.smart.apply')}
          </button>
        </div>
      </section>

      {/* B. Параметры: панели-группы, каскадом за героем */}
      {groups.map((g, i) => {
        const headInner = (
          <>
            <ChevronDown size={12} strokeWidth={2.4} className="smrt-group-chev" />
            <span className="smrt-group-ico">{GROUP_ICONS[g.id] || GROUP_ICONS.other}</span>
            <span className="smrt-group-name">{t('zapret.smart.group.' + g.id)}</span>
            <span className="smrt-group-sum">{groupSummary(g)}</span>
          </>
        );
        if (g.id === 'other') {
          return (
            <details className="smrt-group smrt-group-other" key={g.id} style={{ '--ci': i + 1 }} aria-label={t('zapret.smart.group.other')}>
              <summary className="smrt-group-h">{headInner}</summary>
              {renderGroupBody(g)}
            </details>
          );
        }
        return (
          <section className="smrt-group" key={g.id} style={{ '--ci': i + 1 }} aria-label={t('zapret.smart.group.' + g.id)}>
            <header className="smrt-group-h">{headInner}</header>
            {renderGroupBody(g)}
          </section>
        );
      })}

      {/* C. DNS-рекомендация: узкая панель после групп */}
      <div style={{ '--ci': groups.length + 1 }}>
        <DnsPanel dns={data.dns} busy={busy} onReset={dnsReset} />
      </div>

      <TuneModal open={tuneOpen} onClose={() => setTuneOpen(false)} onApplied={load} />
    </div>
  );
}
