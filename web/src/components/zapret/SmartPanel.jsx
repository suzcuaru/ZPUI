import { useState, useEffect, useCallback, useRef } from 'react';
import { api } from '../../api';
import { useT } from '../../i18n';
import { useToast } from '../../context/ToastContext';
import { subscribeEvent } from '../../events';
import { errorText } from '../../errors';
import { usePolling } from '../../hooks/usePolling';
import { CheckCircle2, AlertTriangle, XCircle, Wand2 } from 'lucide-react';
import Switch from '../ui/Switch';
import Select from '../ui/Select';
import Spinner from '../ui/Spinner';

// SmartPanel — «Наша стратегия»: панель SMART-конструктора на вкладке Запрета.
// Данные — GET /api/zapret/smart (снимок: конфиг кратко, schema whitelist,
// hash/applied, балл и результаты тестов из БД); правки параметров —
// POST /api/zapret/smart/set (валидация whitelist + регенерация файла),
// установка в службу — POST /api/zapret/smart/apply (штатный
// SetStrategy/InstallService). Служба переустанавливается не мгновенно —
// после «Применить» бейдж «переустанавливается…» уходит в зелёный по поллингу.
// Старый бэкенд без маршрута → api() вернёт null/error: панель показывает
// нейтральную заглушку, вкладка не ломается (graceful fallback).

// Служебные поля снимка: в редактор параметров не попадают.
const META_KEYS = new Set(['version', 'hash']);

// Контракт рецептов из internal/zapret/smart_constructor.go (SmartSchema):
// варианты — только протестированные приёмы. Фолбэк на случай старого
// бэкенда, который отдал снимок без schema.
const RECIPE_FALLBACK = {
  googlevideo_recipe: ['v3', 'off'],
  youtube_web_recipe: ['v4', 'v3', 'off'],
};

function pctOf(v) {
  if (typeof v === 'number') return v;
  if (v && typeof v === 'object' && typeof v.pct === 'number') return v.pct;
  return null;
}

function scoreTone(v) {
  return v >= 80 ? 'ok' : v >= 60 ? 'warn' : 'bad';
}

function AppliedBadge({ applied, reason }) {
  const { t } = useT();
  const info = applied
    ? { cls: 'ok', Icon: CheckCircle2, key: 'badgeApplied' }
    : reason === 'service_mismatch'
      ? { cls: 'bad', Icon: XCircle, key: 'badgeService', hint: true }
      : reason === 'file_missing'
        ? { cls: 'warn', Icon: AlertTriangle, key: 'badgeMissing' }
        : reason === 'applying'
          ? { cls: 'neutral', spin: true, key: 'badgeApplying' }
          : { cls: 'warn', Icon: AlertTriangle, key: 'badgeStale' };
  return (
    <span className="smrt-applied">
      <span className={'smrt-badge ' + info.cls} data-tooltip={t('zapret.smart.badgeTip.' + info.key)}>
        {info.spin ? <Spinner size={11} /> : <info.Icon size={12} strokeWidth={2.2} />}
        {t('zapret.smart.' + info.key)}
      </span>
      {info.hint && <span className="smrt-badge-hint">{t('zapret.smart.badgeServiceHint')}</span>}
    </span>
  );
}

function TestChip({ label, value }) {
  const tone = scoreTone(value);
  return (
    <span className={'smrt-test ' + tone} data-tooltip={label}>
      <span className="smrt-test-label">{label}</span>
      <span className="smrt-test-val">{Math.round(value)}%</span>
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
    ctl = <Switch size="sm" checked={!!value} disabled={disabled} onChange={(v) => onChange(name, v)} hideState />;
  } else if (kind === 'int') {
    ctl = (
      <input
        type="number"
        className="smrt-num mono"
        value={value}
        min={sc && typeof sc.min === 'number' ? sc.min : 0}
        max={sc && typeof sc.max === 'number' ? sc.max : undefined}
        step={1}
        disabled={disabled}
        onChange={(e) => {
          const n = Number(e.target.value);
          if (Number.isFinite(n)) onChange(name, n);
        }}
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
        onChange={(e) => onChange(name, e.target.value)}
      />
    );
  } else if (kind === 'select' || RECIPE_FALLBACK[name]) {
    const opts = sc && Array.isArray(sc.options) && sc.options.length ? sc.options : RECIPE_FALLBACK[name];
    if (opts) {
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
      </span>
      <span className="smrt-row-ctl">{ctl}</span>
    </div>
  );
}

export default function SmartPanel({ status, zRun }) {
  const showToast = useToast();
  const { t } = useT();
  const [data, setData] = useState(null);
  const [loaded, setLoaded] = useState(false);
  const [draft, setDraft] = useState({});
  const [busy, setBusy] = useState('');
  const reloadTimers = useRef([]);

  const load = useCallback(async () => {
    const d = await api('GET', '/api/zapret/smart');
    if (d && !d.error) setData(d);
    setLoaded(true);
  }, []);

  useEffect(() => { load(); }, [load]);

  // Фолбэк на снимок статуса: strategy_applied_check живёт в GetStatus —
  // пока SmartGet ещё не ответила, бейдж не мигает пустотой.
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
  const paramNames = config
    ? Object.keys(config).filter((k) => !META_KEYS.has(k) && typeof config[k] !== 'object')
    : [];
  const dirty = !!config && paramNames.some((k) => k in draft && draft[k] !== config[k]);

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
    // Служба переустанавливается не мгновенно (гейт IsApplying): бейдж
    // «переустанавливается…» → зелёный «применена и совпадает» по поллингу.
    scheduleReload([2500, 7000]);
  };

  if (!loaded) {
    return (
      <div className="smrt-wrap">
        <div className="smrt-card skeleton skeleton-pulse"><div className="skeleton-line" style={{ width: '45%' }} /></div>
        <div className="smrt-card skeleton skeleton-pulse"><div className="skeleton-line" style={{ width: '70%' }} /></div>
      </div>
    );
  }

  // Нет данных (маршрута ещё нет / SMART-конфиг не собран) — заглушка.
  if (!data || data.available === false || !config) {
    return (
      <div className="smrt-wrap stagger">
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

  const version = config.version != null && config.version !== '' ? String(config.version) : '';
  const hash = typeof config.hash === 'string' ? config.hash : '';
  const score = pctOf(data.score);
  const tests = data.tests && typeof data.tests === 'object' ? data.tests : null;
  const testRows = tests
    ? [
        { key: 'freeze', label: t('zapret.smart.testFreeze'), v: pctOf(tests.freeze) },
        { key: 'video', label: t('zapret.smart.testVideo'), v: pctOf(tests.video) },
        { key: 'avail', label: t('zapret.smart.testAvail'), v: pctOf(tests.avail) },
      ].filter((r) => r.v != null)
    : [];
  const hasTests = score != null || testRows.length > 0;

  return (
    <div className="smrt-wrap stagger">
      <div className="smrt-card">
        <span className="smrt-ico"><Wand2 size={15} strokeWidth={2} /></span>
        <div className="smrt-head-info">
          <div className="smrt-head-row">
            <span className="smrt-title">{t('zapret.smart.title')}</span>
            {version && (
              <span className="smrt-ver mono" data-tooltip={t('zapret.smart.versionTip')}>v{version}</span>
            )}
            {hash && (
              <span className="smrt-hash mono" data-tooltip={t('zapret.smart.hashTip')}>{hash.slice(0, 7)}</span>
            )}
          </div>
          <div className="smrt-sub">
            <AppliedBadge applied={data.applied === true} reason={String(data.applied_reason || '')} />
          </div>
        </div>
        <div className="smrt-metrics">
          {score != null && (
            <span className={'smrt-score ' + scoreTone(score)} data-tooltip={t('zapret.smart.scoreTip')}>
              {t('zapret.smart.score')}&nbsp;{Math.round(score)}
            </span>
          )}
          {testRows.map((r) => <TestChip key={r.key} label={r.label} value={r.v} />)}
          {!hasTests && <span className="smrt-metrics-empty">{t('zapret.smart.noTests')}</span>}
        </div>
      </div>

      <div className="section smrt-editor">
        <div className="smrt-editor-head">
          <span className="section-title">{t('zapret.smart.paramsTitle')}</span>
          {dirty && <span className="smrt-dirty">{t('zapret.smart.dirty')}</span>}
        </div>
        <div className="smrt-rows">
          {paramNames.map((name) => (
            <ParamRow
              key={name}
              name={name}
              value={name in draft ? draft[name] : config[name]}
              schema={schema}
              disabled={!!busy}
              onChange={onChangeParam}
            />
          ))}
        </div>
        <div className="smrt-actions">
          {!zRun && <span className="smrt-lock">{t('zapret.smart.needEngine')}</span>}
          <button
            className={'btn btn-sm' + (dirty ? ' btn-accent' : '')}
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
      </div>
    </div>
  );
}
