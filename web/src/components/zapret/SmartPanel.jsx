import { useState, useEffect, useCallback, useRef } from 'react';
import { api } from '../../api';
import { useT } from '../../i18n';
import { useToast } from '../../context/ToastContext';
import { subscribeEvent } from '../../events';
import { errorText } from '../../errors';
import { usePolling } from '../../hooks/usePolling';
import { useConfirm } from '../ui/ConfirmDialog';
import { scoreTone } from '../../utils/score';
import { SMART_META_KEYS, groupedSmartParams } from '../../utils/smartParams';
import {
  CheckCircle2, AlertTriangle, XCircle, Wand2, Sparkles, Globe,
  Minus, Plus, RotateCcw, ChevronDown, Check,
  MonitorPlay, MessageCircle, SlidersHorizontal, MoreHorizontal,
  ArrowLeftRight, ServerOff, PlugZap, FileCog,
  Box, FileCode2, ScrollText, FileText, ScanSearch,
} from 'lucide-react';
import Switch from '../ui/Switch';
import Select from '../ui/Select';
import Spinner from '../ui/Spinner';
import TuneModal from './TuneModal';

// SmartPanel — «ZPUI SMART»: витрина умной стратегии на вкладке Запрета.
// Композиция (редизайн 2026-12-07): герой читается слева направо —
// циферблат балла (стратегия в работе → дуга и число тоном балла, не в
// работе → нейтральные: балл исторический) → состояние (имя, статус,
// пояснение, статистика) → контекстные действия (главная кнопка зависит от
// applied_reason, красный тон только для реальной поломки). Под ними —
// паспорт стратегии отдельной полосой: идентификатор, дата создания,
// оператор с ASN, итог последней авто-настройки; версия/хеш — в хвосте
// полосы. Ниже — панели-группы параметров (Файлы приёмов / YouTube /
// Discord и голос / Общие, незнакомые ключи — «Прочее»), блок «Файлы
// движка» (счётчики, используемые файлы, раскрываемые списки инвентаря) и
// узкая DNS-панель.
// Данные — GET /api/zapret/smart (снимок: конфиг, schema, applied,
// applied_reason, applied_strategy, passport, files, tuner_last, балл/тесты,
// dns-рекомендация); правки — POST /api/zapret/smart/set (rebuild:true —
// принудительная запись с новым паспортом), установка в службу —
// POST /api/zapret/smart/apply. «Перестроить и применить» — одно действие
// из двух запросов подряд. «Авто-настройка» открывает TuneModal.
// Старый бэкенд без новых полей (passport/files/tuner_last) — герой без
// паспорта, блок файлов скрыт: панель деградирует, не ломается.

// Служебные поля снимка и группировка «Параметров» — общий контракт
// с TuneModal (дифф «было → стало»): web/src/utils/smartParams.js.

function pctOf(v) {
  if (typeof v === 'number') return v;
  if (v && typeof v === 'object' && typeof v.pct === 'number') return v.pct;
  return null;
}

function fmtDT(iso, withYear) {
  const d = new Date(iso);
  if (!iso || Number.isNaN(d.getTime())) return '';
  const p = (n) => String(n).padStart(2, '0');
  const date = withYear
    ? p(d.getDate()) + '.' + p(d.getMonth() + 1) + '.' + d.getFullYear()
    : p(d.getDate()) + '.' + p(d.getMonth() + 1);
  return date + ' ' + p(d.getHours()) + ':' + p(d.getMinutes());
}

// Состояние героя (спека 2026-12-07, таблица в «Дизайн-брифе»): тон,
// заголовок, пояснение, главная кнопка. Красный (bad) — только реальная
// поломка (service_mismatch); внимание (warn) — чужая стратегия, нет
// службы, устаревший/отсутствующий файл; нейтраль — нет движка, applying.
function heroState(applied, reason, appliedStrategy) {
  if (applied) {
    return { cls: 'ok', Icon: CheckCircle2, titleKey: 'stApplied', descKey: 'stAppliedDesc', tipKey: 'badgeApplied', primary: 'auto' };
  }
  switch (reason) {
    case 'service_other_strategy':
      return {
        cls: 'warn', Icon: ArrowLeftRight,
        titleKey: 'stOther',
        descKey: appliedStrategy ? 'stOtherDesc' : 'stOtherDescPlain',
        vars: appliedStrategy ? { name: appliedStrategy } : null,
        tipKey: 'badgeOther', primary: 'apply',
      };
    case 'service_missing':
      return { cls: 'warn', Icon: ServerOff, titleKey: 'stNoService', descKey: 'stNoServiceDesc', tipKey: 'badgeNoService', primary: 'apply' };
    case 'file_stale':
      return { cls: 'warn', Icon: AlertTriangle, titleKey: 'stStale', descKey: 'stStaleDesc', tipKey: 'badgeStale', primary: 'rebuildApply' };
    case 'file_missing':
      return { cls: 'warn', Icon: AlertTriangle, titleKey: 'stMissing', descKey: 'stMissingDesc', tipKey: 'badgeMissing', primary: 'buildApply' };
    case 'service_mismatch':
      return { cls: 'bad', Icon: XCircle, titleKey: 'stMismatch', descKey: 'badgeServiceHint', tipKey: 'badgeService', hint: true, primary: 'apply' };
    case 'engine_missing':
      return { cls: 'neutral', Icon: PlugZap, titleKey: 'stEngine', descKey: 'stEngineDesc', tipKey: 'badgeEngine', primary: null };
    case 'applying':
      return { cls: 'neutral', Icon: null, spin: true, titleKey: 'stApplying', descKey: 'stApplyingDesc', tipKey: 'badgeApplying', primary: null };
    default:
      return { cls: 'warn', Icon: AlertTriangle, titleKey: 'stStale', descKey: 'stStaleDesc', tipKey: 'badgeStale', primary: 'rebuildApply' };
  }
}

// Циферблат балла: скруглённый квадрат (родственник квадратного тумблера),
// дуга длиной в балл. Пока стратегия в работе (live) дуга и число — тоном
// балла; вне работы — нейтральные: балл по последним тестам, не текущий.
function ScoreDial({ value, live, tip, idleTip, label }) {
  const v = typeof value === 'number' && Number.isFinite(value) ? Math.max(0, Math.min(100, value)) : null;
  const tone = v == null ? '' : scoreTone(v);
  return (
    <div className={'smrt-dial' + (live ? ' live' : '') + (v == null ? ' empty' : '')} data-tooltip={live ? tip : idleTip}>
      <svg className="smrt-dial-ring" viewBox="0 0 96 96" aria-hidden="true">
        <rect className="smrt-dial-track" x="5" y="5" width="86" height="86" rx="24" pathLength="100" />
        {v != null && (
          <rect
            className={'smrt-dial-fill ' + tone}
            x="5" y="5" width="86" height="86" rx="24" pathLength="100"
            style={{ strokeDasharray: v + ' 100' }}
          />
        )}
      </svg>
      <span className="smrt-dial-body">
        <span className={'smrt-score ' + (v == null ? 'none' : tone)}>{v == null ? '—' : Math.round(v)}</span>
        <span className="smrt-dial-label">{label}</span>
      </span>
    </div>
  );
}

// Статистика героя: мини-полоса + подпись + значение — доступность и тесты
// в одном ритме. cls добавляет класс элемента старой разметки (smrt-test,
// smrt-avail), tone — окраска полосы и значения.
function Stat({ label, value, tip, cls }) {
  const tone = scoreTone(value);
  const pct = Math.max(0, Math.min(100, value));
  return (
    <span className={'smrt-stat ' + tone + (cls && cls !== 'smrt-avail' ? ' ' + cls : '')} data-tooltip={tip || label}>
      <span className="smrt-stat-bar" aria-hidden="true">
        <span className={'smrt-stat-fill ' + tone} style={{ width: pct + '%' }} />
      </span>
      <span className="smrt-stat-label">{label}</span>
      <span className={'smrt-stat-val ' + (cls === 'smrt-avail' ? 'smrt-avail ' + tone : '')}>{Math.round(value)}%</span>
    </span>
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

// Файловые роли → секция инвентаря, в которой проверяется наличие файла.
const FILE_ROLES = [
  { key: 'quic_blob', inv: 'blobs' },
  { key: 'http_blob', inv: 'blobs' },
  { key: 'discord_blob', inv: 'blobs' },
  { key: 'game_blob', inv: 'blobs' },
];

function ParamRow({ name, value, schema, onChange, disabled }) {
  const { t } = useT();
  const sc = schema ? schema.find((s) => s && s.key === name) : null;
  let kind;
  if (name === 'lua_init_extra') kind = 'lua';
  else if (sc && sc.type) kind = sc.type;
  else if (typeof value === 'boolean') kind = 'bool';
  else if (typeof value === 'number') kind = 'int';
  else kind = 'raw';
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
  } else if (kind === 'file') {
    // Выбор файла роли строго из schema бэка: '' = дистрибутивный дефолт
    // (первый пункт «По умолчанию — {имя}»). Пустой options — «файлов нет».
    const opts = sc && Array.isArray(sc.options) ? sc.options : null;
    if (opts && opts.length) {
      const cur = value == null ? '' : String(value);
      const defName = sc && typeof sc.default === 'string' ? sc.default : '';
      const items = [{
        id: '',
        label: defName ? t('zapret.smart.fileDefault', { name: defName }) : t('zapret.smart.fileDefaultAny'),
      }];
      opts.forEach((o) => {
        const val = o && typeof o === 'object' ? String(o.value != null ? o.value : '') : String(o);
        if (!val) return;
        const lbl = o && typeof o === 'object' && o.label ? String(o.label) : val;
        if (!items.some((i) => i.id === val)) items.push({ id: val, label: lbl });
      });
      if (cur && !items.some((i) => i.id === cur)) items.push({ id: cur, label: cur });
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
      ctl = <span className="smrt-nofiles">{t('zapret.smart.noFiles')}</span>;
    }
  } else if (kind === 'lua' || kind === 'files') {
    // Доп. lua (--lua-init): множественный выбор из schema — компактные
    // чипы-переключатели. Без options — деградация к сырому списку.
    const opts = sc && Array.isArray(sc.options) ? sc.options : null;
    const cur = Array.isArray(value) ? value.map((x) => String(x)) : [];
    if (opts && opts.length) {
      ctl = (
        <span className="smrt-lua" role="group" aria-label={label}>
          {opts.map((o) => {
            const val = o && typeof o === 'object' ? String(o.value != null ? o.value : '') : String(o);
            const lbl = o && typeof o === 'object' && o.label ? String(o.label) : val;
            if (!val) return null;
            const on = cur.includes(val);
            return (
              <button
                key={val}
                type="button"
                className={'smrt-lua-chip mono' + (on ? ' on' : '')}
                aria-pressed={on}
                disabled={disabled}
                data-tooltip={lbl}
                onClick={() => onChange(name, on ? cur.filter((x) => x !== val) : [...cur, val])}
              >
                {on && <Check size={10} strokeWidth={2.6} />}
                {lbl.replace(/\.lua$/i, '')}
              </button>
            );
          })}
        </span>
      );
    } else {
      ctl = <span className="smrt-raw mono">{cur.length ? cur.join(', ') : '—'}</span>;
    }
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

// Инвентарь файлов движка: секции → массивы снимка /api/zapret/smart/files.
const INV_SECTIONS = [
  { id: 'blobs', cnt: 'blob', labelKey: 'invBlobs', Icon: Box },
  { id: 'lua', cnt: 'lua', labelKey: 'invLua', Icon: FileCode2 },
  { id: 'lists', cnt: 'list', labelKey: 'invLists', Icon: ScrollText },
  { id: 'strategies', cnt: 'strategy', labelKey: 'invStrategies', Icon: FileText },
];

function fmtSize(n) {
  const v = Number(n);
  if (!Number.isFinite(v) || v < 0) return null;
  if (v >= 1024 * 1024) return { v: (v / (1024 * 1024)).toFixed(1), key: 'unitMb' };
  if (v >= 1024) return { v: String(Math.round(v / 1024)), key: 'unitKb' };
  return { v: String(v), key: 'unitKb' };
}

function InvRow({ f, id }) {
  const { t } = useT();
  const size = f && typeof f.size === 'number' ? fmtSize(f.size) : null;
  return (
    <div className="smrt-inv-row">
      <span className="smrt-inv-fname mono">{(f && f.name) || '—'}</span>
      <span className="smrt-inv-meta">
        {id === 'lua' && f && f.builtin && <span className="smrt-inv-badge">{t('zapret.smart.invBuiltin')}</span>}
        {id === 'lists' && f && typeof f.lines === 'number' && (
          <span className="mono">{t('zapret.smart.invLines', { n: f.lines.toLocaleString('ru-RU') })}</span>
        )}
        {size && <span className="mono">{size.v} {t('zapret.smart.' + size.key)}</span>}
        {f && f.modified && <span className="mono">{fmtDT(f.modified, true)}</span>}
      </span>
    </div>
  );
}

// Блок «Файлы движка»: счётчики из снимка (data.files.counts), строка
// «В стратегии используются» (выбранные и дефолтные файлы конфига, с
// пометкой отсутствующих на диске по инвентарю), кнопка «Пересканировать»
// и раскрываемые списки инвентаря (полные данные — GET /files при первом
// раскрытии; после пересканирования снимок панели перечитывается).
function FilesBlock({ counts, valueOf, schema, disabled, onRescanned }) {
  const { t } = useT();
  const showToast = useToast();
  const [inv, setInv] = useState(null);
  const [invErr, setInvErr] = useState(false);
  const [scanning, setScanning] = useState(false);
  const triedRef = useRef(false);

  const ensureInv = async () => {
    if (triedRef.current) return;
    triedRef.current = true;
    const d = await api('GET', '/api/zapret/smart/files');
    if (d && !d.error) {
      setInv(d);
      setInvErr(false);
    } else {
      setInvErr(true);
    }
  };

  const rescan = async () => {
    if (scanning) return;
    setScanning(true);
    const d = await api('POST', '/api/zapret/smart/scan');
    setScanning(false);
    if (d && !d.error) {
      setInv(d);
      setInvErr(false);
      triedRef.current = true;
      if (onRescanned) onRescanned();
    } else {
      showToast(errorText(t, (d && d.error) || 'client_exception'), 'error');
    }
  };

  const fileKnown = (name, section) => {
    if (!inv || !Array.isArray(inv[section])) return true;
    return inv[section].some((f) => f && f.name === name);
  };

  // «В стратегии используются»: выбранные и дефолтные файлы четырёх ролей
  // плюс доп. lua — с учётом несохранённых правок (valueOf).
  const used = [];
  FILE_ROLES.forEach(({ key, inv: section }) => {
    const raw = valueOf(key);
    const name = typeof raw === 'string' && raw ? raw : (schema ? (schema.find((s) => s && s.key === key) || {}).default : '');
    if (typeof name === 'string' && name && !used.some((u) => u.name === name)) {
      used.push({ name, section, missing: !fileKnown(name, section) });
    }
  });
  (Array.isArray(valueOf('lua_init_extra')) ? valueOf('lua_init_extra') : []).forEach((n) => {
    const name = String(n);
    if (name && !used.some((u) => u.name === name)) {
      used.push({ name, section: 'lua', missing: !fileKnown(name, 'lua') });
    }
  });

  const cntLine = [];
  if (counts && typeof counts === 'object') {
    if (typeof counts.blob === 'number') cntLine.push(t('zapret.smart.cntBlob', { n: counts.blob }));
    if (typeof counts.lua === 'number') cntLine.push(t('zapret.smart.cntLua', { n: counts.lua }));
    if (typeof counts.list === 'number') {
      const key = counts.list === 1 ? 'cntList1' : counts.list < 5 ? 'cntList2' : 'cntList5';
      cntLine.push(t('zapret.smart.' + key, { n: counts.list }));
    }
    if (typeof counts.strategy === 'number') {
      const key = counts.strategy === 1 ? 'cntStrat1' : counts.strategy < 5 ? 'cntStrat2' : 'cntStrat5';
      cntLine.push(t('zapret.smart.' + key, { n: counts.strategy }));
    }
  }

  return (
    <section className="smrt-files" aria-label={t('zapret.smart.filesTitle')}>
      <header className="smrt-files-h">
        <span className="smrt-group-ico"><FileCog size={14} strokeWidth={2} /></span>
        <span className="smrt-files-name">{t('zapret.smart.filesTitle')}</span>
        {cntLine.length > 0 && (
          <span className="smrt-group-sum" data-tooltip={t('zapret.smart.filesTitleTip')}>{cntLine.join(' · ')}</span>
        )}
        <button
          className="btn btn-sm smrt-files-scan"
          onClick={rescan}
          disabled={!!disabled || scanning}
          data-tooltip={t('zapret.smart.rescanTip')}
          data-tooltip-pos="top"
        >
          {scanning ? <Spinner size={10} /> : <ScanSearch size={12} strokeWidth={2.2} />}
          {t('zapret.smart.rescan')}
        </button>
      </header>

      {used.length > 0 && (
        <div className="smrt-files-used">
          <span className="smrt-files-used-label">{t('zapret.smart.filesUsed')}:</span>
          <span className="smrt-files-used-list">
            {used.map((u) => (
              <span
                key={u.name}
                className={'smrt-file-chip mono' + (u.missing ? ' missing' : '')}
                data-tooltip={u.missing ? t('zapret.smart.fileMissingDisk') : undefined}
              >
                {u.name}
              </span>
            ))}
          </span>
        </div>
      )}

      <div className="smrt-inv-list">
        {INV_SECTIONS.map(({ id, cnt, labelKey, Icon }) => {
          const items = inv && Array.isArray(inv[id]) ? inv[id] : [];
          const n = items.length || (counts && typeof counts[cnt] === 'number' ? counts[cnt] : 0);
          return (
            <details
              className="smrt-inv"
              key={id}
              onToggle={(e) => { if (e.target.open) ensureInv(); }}
            >
              <summary className="smrt-inv-h">
                <ChevronDown size={12} strokeWidth={2.4} className="smrt-group-chev" />
                <span className="smrt-inv-ico"><Icon size={13} strokeWidth={2} /></span>
                <span className="smrt-inv-name">{t('zapret.smart.' + labelKey)}</span>
                <span className="smrt-inv-count mono">{n}</span>
              </summary>
              {items.length === 0 ? (
                <div className="smrt-inv-empty">
                  {invErr
                    ? t('zapret.smart.filesLoadFail')
                    : (inv ? t('zapret.smart.invEmpty') : t('zapret.smart.filesNone'))}
                </div>
              ) : items.map((f, i) => (
                <InvRow key={(f && f.name) || i} f={f} id={id} />
              ))}
            </details>
          );
        })}
      </div>
    </section>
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
  files: <FileCog size={14} strokeWidth={2} />,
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

  // Несохранённые правки: скаляры — прямым сравнением, списки (lua_init_extra)
  // — сравнением значений (JSON), служебные поля (version/hash) не считаются.
  const valueChanged = (k) => {
    if (!(k in draft)) return false;
    const a = config[k];
    const b = draft[k];
    if (Array.isArray(a) || Array.isArray(b)) return JSON.stringify(a) !== JSON.stringify(b);
    return a !== b;
  };
  const dirty = !!config && Object.keys(config).some(
    (k) => !SMART_META_KEYS.has(k) && (typeof config[k] !== 'object' || Array.isArray(config[k])) && valueChanged(k)
  );

  const onChangeParam = useCallback((name, value) => {
    setDraft((prev) => ({ ...prev, [name]: value }));
  }, []);

  const afterWrite = () => {
    setDraft({});
    load();
    // Служба переустанавливается не мгновенно (гейт IsApplying): статус
    // «Переустанавливается…» → зелёный «Работает» по поллингу.
    scheduleReload([2500, 7000]);
  };

  const rebuild = async () => {
    if (busy || !config) return;
    setBusy('set');
    const payload = { ...config, ...draft };
    // rebuild:true — принудительная запись файла с новым паспортом (R2).
    const r = await api('POST', '/api/zapret/smart/set', { config: payload, rebuild: true });
    setBusy('');
    if (r && r.error) {
      showToast(errorText(t, r.error), 'error');
      return;
    }
    showToast(t('zapret.smart.rebuilt'), 'success');
    setDraft({});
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
    afterWrite();
  };

  // «Перестроить и применить» / «Собрать и применить» — одно действие из
  // двух запросов подряд: запись файла (с новым паспортом) → установка в
  // службу. Файл не применяется, если запись не удалась.
  const rebuildApply = async () => {
    if (busy || !config) return;
    setBusy('rebuildApply');
    const payload = { ...config, ...draft };
    const r1 = await api('POST', '/api/zapret/smart/set', { config: payload, rebuild: true });
    if (r1 && r1.error) {
      setBusy('');
      showToast(errorText(t, r1.error), 'error');
      return;
    }
    const r2 = await api('POST', '/api/zapret/smart/apply', {});
    setBusy('');
    if (r2 && r2.error) {
      showToast(errorText(t, r2.error), 'error');
      load();
      return;
    }
    showToast(t('zapret.smart.rebuiltApplied'), 'success');
    afterWrite();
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
        <div className="smrt-hero skeleton skeleton-pulse">
          <div className="smrt-hero-main">
            <span className="smrt-dial-sk" />
            <div className="smrt-sk-lines">
              <div className="skeleton-line" style={{ width: '22%' }} />
              <div className="skeleton-line" style={{ width: '48%' }} />
              <div className="skeleton-line" style={{ width: '64%' }} />
            </div>
          </div>
        </div>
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

  const reason = data.applied === true ? '' : String(data.applied_reason || '');
  const appliedStrategy = typeof data.applied_strategy === 'string' ? data.applied_strategy.replace(/\.bat$/i, '') : '';
  const passport = data.passport && typeof data.passport === 'object' ? data.passport : null;
  const tunerLast = data.tuner_last && typeof data.tuner_last === 'object' ? data.tuner_last : null;
  const st = heroState(data.applied === true, reason, appliedStrategy);

  // Паспорт: оператор и ASN — раздельные значения ячейки (ASN моно-чипом).
  // Оператор не определён — явная подпись (R3), голый «unknown» не показываем.
  const pOp = passport && passport.operator && passport.operator !== 'unknown' ? String(passport.operator) : '';
  const pAsn = passport && passport.asn ? String(passport.asn) : '';
  const opText = pOp || t('zapret.smart.passportUnknown');

  // Бэк кладёт готовый маркер («v6») — рендерим как есть, без префикса.
  const version = config.version != null && config.version !== '' ? String(config.version) : '';
  const hash = typeof config.hash === 'string' ? config.hash : '';
  const fileHash = typeof data.file_hash === 'string' ? data.file_hash : '';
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

  // Резюме группы: сколько приёмов сейчас активны (bool on / рецепт не off /
  // число > 0 / строка непуста / файл выбран) — с учётом правок черновика.
  const valueOf = (name) => (name in draft ? draft[name] : config[name]);
  const groupSummary = (g) => {
    if (g.id === 'files') {
      let n = 0;
      g.names.forEach((name) => {
        const v = valueOf(name);
        if (typeof v === 'string' && v !== '') n += 1;
        if (Array.isArray(v) && v.length > 0) n += v.length;
      });
      if (n === 0) return t('zapret.smart.filesDef');
      const key = n === 1 ? 'filesRepl1' : n < 5 ? 'filesRepl2' : 'filesRepl5';
      return t('zapret.smart.' + key, { n });
    }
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

  const autoBtn = (main) => (
    <button
      className={(main ? 'btn btn-accent smrt-auto smrt-main' : 'btn smrt-sec') + (tuneRunning ? ' smrt-tune-on' : '')}
      onClick={() => setTuneOpen(true)}
      data-tooltip={tuneRunning ? t('zapret.smart.tuneOnTip') : t('zapret.smart.autoTip')}
      data-tooltip-pos="top"
    >
      {tuneRunning ? <Spinner size={12} /> : <Sparkles size={main ? 14 : 13} strokeWidth={2.2} />}
      {tuneRunning ? t('zapret.smart.tuneOn') : t('zapret.smart.autoFull')}
    </button>
  );

  const applyBtn = (main) => (
    <button
      className={'btn btn-accent' + (main ? ' smrt-main' : ' smrt-sec')}
      onClick={apply}
      disabled={!!busy || !zRun}
      data-tooltip={zRun ? t('zapret.smart.applyTip') : t('zapret.smart.needEngine')}
      data-tooltip-pos="top"
    >
      {busy === 'apply' ? <Spinner size={main ? 12 : 11} /> : <CheckCircle2 size={main ? 14 : 13} strokeWidth={2.2} />}
      {t('zapret.smart.apply')}
    </button>
  );

  const rebuildApplyBtn = () => (
    <button
      className="btn btn-accent smrt-main"
      onClick={rebuildApply}
      disabled={!!busy || !zRun}
      data-tooltip={zRun ? t('zapret.smart.rebuildApplyTip') : t('zapret.smart.needEngine')}
      data-tooltip-pos="top"
    >
      {busy === 'rebuildApply' ? <Spinner size={12} /> : <Wand2 size={14} strokeWidth={2.2} />}
      {t(st.primary === 'buildApply' ? 'zapret.smart.actBuildApply' : 'zapret.smart.actRebuildApply')}
    </button>
  );

  const rebuildBtn = () => (
    <button
      className="btn smrt-sec"
      onClick={rebuild}
      disabled={!!busy}
      data-tooltip={t('zapret.smart.rebuildTip')}
      data-tooltip-pos="top"
    >
      {busy === 'set' ? <Spinner size={11} /> : <Wand2 size={13} strokeWidth={2.2} />}
      {t('zapret.smart.rebuild')}
    </button>
  );

  // Отдельная «Перестроить» — по таблице состояний: применено с правками
  // или расхождение аргументов (R24).
  const showRebuild = st.primary != null && ((reason === '' && dirty) || reason === 'service_mismatch');

  // Паспортная полоса: идентификатор · дата создания · оператор с ASN ·
  // итог последней авто-настройки; версия/хеш/грейд — в хвосте. Файла нет —
  // ячейка «появится после сборки». Полосы нет, когда показывать нечего.
  const hasBand = !!passport || !!tunerLast || !!version || !!fileHash || !!hash || !!grade;
  const band = hasBand ? (
    <div className="smrt-passband">
      <dl className="smrt-passport">
        {passport ? (
          <>
            <div className="smrt-pass-cell" data-tooltip={t('zapret.smart.passportTip')}>
              <dt className="smrt-pass-k">{t('zapret.smart.passId')}</dt>
              <dd className="smrt-pass-v mono smrt-passport-id">{passport.id}</dd>
            </div>
            <div className="smrt-pass-cell">
              <dt className="smrt-pass-k">{t('zapret.smart.passCreated')}</dt>
              <dd className="smrt-pass-v">{fmtDT(passport.created_at, true)}</dd>
            </div>
            <div className="smrt-pass-cell">
              <dt className="smrt-pass-k">{t('zapret.smart.passOperator')}</dt>
              <dd className="smrt-pass-v">
                <span className="smrt-pass-op">{opText}</span>
                {pAsn && <span className="smrt-pass-asn mono">{pAsn}</span>}
              </dd>
            </div>
          </>
        ) : (
          <div className="smrt-pass-cell">
            <dt className="smrt-pass-k">{t('zapret.smart.passportTitle')}</dt>
            <dd className="smrt-pass-v smrt-pass-muted">{t('zapret.smart.passNone')}</dd>
          </div>
        )}
        {tunerLast && (
          <div className="smrt-pass-cell smrt-tuner" data-tooltip={t('zapret.smart.tunerTip')}>
            <dt className="smrt-pass-k">{t('zapret.smart.passTuner')}</dt>
            <dd className="smrt-pass-v">
              {fmtDT(tunerLast.at, false)}
              {typeof tunerLast.score_before === 'number' && typeof tunerLast.score_after === 'number' && (
                <span className="smrt-tuner-vals mono">
                  {Math.round(tunerLast.score_before)} → <span className={tunerLast.improved ? 'up' : ''}>{Math.round(tunerLast.score_after)}</span>
                </span>
              )}
            </dd>
          </div>
        )}
      </dl>
      {(version || fileHash || hash || grade) && (
        <span className="smrt-hero-chips">
          {version && (
            <span className="smrt-ver mono" data-tooltip={t('zapret.smart.versionTip')}>{version}</span>
          )}
          {(fileHash || hash) && (
            <span
              className="smrt-hash mono"
              data-tooltip={t('zapret.smart.hashTip') + (fileHash && fileHash !== hash ? ' · ' + t('zapret.smart.fileHashTip') : '')}
            >
              {(fileHash || hash).slice(0, 7)}
            </span>
          )}
          {grade && (
            <span className={'smrt-grade asm2-grade g-' + grade} data-tooltip={t('zapret.smart.gradeTip')}>
              {grade}
            </span>
          )}
        </span>
      )}
    </div>
  ) : null;

  return (
    <div className="smrt-wrap">
      {/* A. Герой: циферблат → состояние → действия; ниже — паспорт */}
      <section className={'smrt-hero tone-' + st.cls} style={{ '--ci': 0 }} aria-label={t('zapret.smart.title')}>
        <div className="smrt-hero-main">
          <ScoreDial
            value={score}
            live={reason === ''}
            tip={t('zapret.smart.scoreTip')}
            idleTip={t('zapret.smart.dialIdleTip')}
            label={t('zapret.smart.score')}
          />
          <div className="smrt-hero-info">
            <span className="smrt-overline">{t('zapret.smart.title')}</span>
            <span className={'smrt-badge ' + st.cls} data-tooltip={t('zapret.smart.badgeTip.' + st.tipKey)}>
              {st.spin ? <Spinner size={14} /> : <st.Icon size={15} strokeWidth={2.2} />}
              {t('zapret.smart.' + st.titleKey)}
            </span>
            <span className="smrt-hero-desc">
              {st.vars ? t('zapret.smart.' + st.descKey, st.vars) : t('zapret.smart.' + st.descKey)}
            </span>
            {hasTests ? (
              <div className="smrt-stats">
                {avail != null && (
                  <Stat cls="smrt-avail" label={t('zapret.smart.testAvail')} value={avail} />
                )}
                {chipRows.map((r) => (
                  <Stat key={r.key} cls="smrt-test" label={r.label} value={r.v} />
                ))}
              </div>
            ) : (
              <span className="smrt-metrics-empty">{t('zapret.smart.noTests')}</span>
            )}
          </div>
          {st.primary != null && (
            <div className="smrt-actions">
              <div className="smrt-actions-btns">
                {st.primary === 'auto' && autoBtn(true)}
                {st.primary === 'apply' && (<>{applyBtn(true)}{autoBtn(false)}</>)}
                {(st.primary === 'rebuildApply' || st.primary === 'buildApply') && (<>{rebuildApplyBtn()}{autoBtn(false)}</>)}
                {showRebuild && rebuildBtn()}
              </div>
              {(dirty || !zRun) && (
                <div className="smrt-actions-note">
                  {dirty && <span className="smrt-dirty">{t('zapret.smart.dirty')}</span>}
                  {!zRun && <span className="smrt-lock">{t('zapret.smart.needEngine')}</span>}
                </div>
              )}
            </div>
          )}
        </div>
        {band}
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

      {/* C. Файлы движка: счётчики + используемые файлы + списки инвентаря */}
      {data.files && (
        <div style={{ '--ci': groups.length + 1 }}>
          <FilesBlock
            counts={data.files.counts}
            valueOf={valueOf}
            schema={schema}
            disabled={!!busy}
            onRescanned={load}
          />
        </div>
      )}

      {/* D. DNS-рекомендация: узкая панель после групп */}
      <div style={{ '--ci': groups.length + 2 }}>
        <DnsPanel dns={data.dns} busy={busy} onReset={dnsReset} />
      </div>

      <TuneModal open={tuneOpen} onClose={() => setTuneOpen(false)} onApplied={load} />
    </div>
  );
}
