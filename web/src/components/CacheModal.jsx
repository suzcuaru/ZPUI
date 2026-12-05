import { useState, useEffect, useCallback } from 'react';
import Drawer from './ui/Drawer';
import Switch from './ui/Switch';
import { api, apiCacheGet, apiCachePut } from '../api';
import { useT } from '../i18n';
import { useToast } from '../context/ToastContext';
import { useDebouncedSave } from '../hooks/useDebouncedSave';
import { Check, AlertTriangle, Circle, Eraser } from 'lucide-react';
import Spinner from './ui/Spinner';

const STATUS_CFG = {
  ok:    { icon: Check,         color: 'var(--success)',  bg: 'var(--success-bg)' },
  warn:  { icon: AlertTriangle, color: 'var(--warning)',  bg: 'var(--warning-bg)' },
};

const CACHE_INFO_ROUTE = '/api/cache/info';

// CacheModal — очистка кешей: сеть (резолвер Windows), Discord, WebView2.
// Что очищать — выбирают чекбоксами (выбор переживает переоткрытие через
// localStorage), кнопка «Очистить выбранное» гонит существующий маршрут
// /api/zapret/cache/clear по каждому таргету. Плюс настройка «Авто-очистка
// при запуске» (config.cache_autoclean, тот же ключ, что и ряд в
// «Поведении и запуске» настроек; поле аддитивное: пока бэкенд не знает
// ключ, чтение даёт undefined — тумблер выключен).
const SEL_KEY = 'zpui:cache-clear-sel';

const keyToTarget = (key) => (key === 'discord' ? 'discord' : key === 'webview' ? 'webview' : 'network');

function loadSelection() {
  try {
    const arr = JSON.parse(localStorage.getItem(SEL_KEY) || '[]');
    return new Set(Array.isArray(arr) ? arr : []);
  } catch {
    return new Set();
  }
}

function persistSelection(sel) {
  try { localStorage.setItem(SEL_KEY, JSON.stringify([...sel])); } catch {}
}

export default function CacheModal({ open, onClose }) {
  const showToast = useToast();
  const { t } = useT();
  const [items, setItems] = useState(null);
  const [clearing, setClearing] = useState(false);
  const [lines, setLines] = useState([]);
  const [autoclean, setAutoclean] = useState(false);
  const [sel, setSel] = useState(loadSelection);
  const saveCfg = useDebouncedSave('/api/config', 500);

  const load = useCallback(async (silent) => {
    const r = await api('GET', CACHE_INFO_ROUTE);
    if (r && !r.error && Array.isArray(r.items)) {
      apiCachePut(CACHE_INFO_ROUTE, r);
      setItems(r.items);
      if (!silent) setLines([]);
    }
  }, []);

  useEffect(() => {
    if (!open) return;
    setLines([]);
    // SWR: повторное открытие рисует кэш мгновенно, свежие размеры догоняют.
    const cached = apiCacheGet(CACHE_INFO_ROUTE);
    if (cached && Array.isArray(cached.items)) setItems(cached.items);
    load(false);
    api('GET', '/api/config').then((cfg) => {
      if (cfg && !cfg.error) setAutoclean(cfg.cache_autoclean === true);
    });
    // Выбор восстанавливаем, оставляя только таргеты, которые сейчас есть.
    const saved = loadSelection();
    api('GET', CACHE_INFO_ROUTE).then((r) => {
      const known = new Set(((r && r.items) || []).map((it) => keyToTarget(it.key)));
      const valid = new Set([...saved].filter((t) => known.has(t)));
      setSel(valid);
      persistSelection(valid);
    });
  }, [open, load]);

  const toggleAutoclean = (on) => {
    setAutoclean(on);
    saveCfg({ cache_autoclean: on });
  };

  const toggleSel = (target) => {
    setSel((prev) => {
      const next = new Set(prev);
      if (next.has(target)) next.delete(target);
      else next.add(target);
      persistSelection(next);
      return next;
    });
  };

  const handleClearSelected = async () => {
    if (!items || clearing) return;
    const targets = items.map((it) => keyToTarget(it.key)).filter((t) => sel.has(t));
    if (targets.length === 0) return;
    setClearing(true);
    const allLines = [];
    for (const target of targets) {
      const r = await api('POST', '/api/zapret/cache/clear', { target });
      if (Array.isArray(r?.lines) && r.lines.length > 0) allLines.push(...r.lines);
    }
    setClearing(false);
    if (allLines.length > 0) {
      setLines((prev) => [...allLines, ...prev].slice(0, 10));
      showToast(t('zapret.cacheClearedOk'), 'success');
    } else {
      showToast(t('zapret.cacheNothing'), 'info');
    }
    // Обновляем только панели кеша, без перерисовки всей модалки.
    load(true);
  };

  const hasWarn = !!items && items.some((it) => it.status === 'warn');

  return (
    <Drawer
      open={open}
      onClose={onClose}
      title={t('zapret.cacheModalTitle')}
      icon={<Eraser size={18} strokeWidth={2} />}
      tone={!items ? 'neutral' : hasWarn ? 'warning' : 'success'}
      footer={
        <>
          <button className="btn btn-accent" onClick={handleClearSelected} disabled={!items || clearing || sel.size === 0}>
            {clearing ? <Spinner size={12} /> : <Eraser size={12} strokeWidth={2} />}
            {t('zapret.cacheClearSelected', { n: sel.size })}
          </button>
          <button className="btn btn-sm" onClick={onClose}>{t('common.close')}</button>
        </>
      }
    >
      <div className="cache-modal-body">
        {items === null ? (
          <div className="rp-loading"><Spinner size={16} /></div>
        ) : (
          items.map((it) => {
            const cfg = STATUS_CFG[it.status] || { icon: Circle, color: 'var(--text-tertiary)', bg: 'var(--bg-inset)' };
            const Icon = cfg.icon;
            const target = keyToTarget(it.key);
            return (
              <div key={it.key} className={'diag2-cache-panel ' + (it.status || 'ok') + (sel.has(target) ? ' sel' : '')}>
                <input
                  type="checkbox"
                  checked={sel.has(target)}
                  onChange={() => toggleSel(target)}
                  disabled={clearing}
                  aria-label={it.label}
                />
                <span className="diag2-icon" style={{ background: cfg.bg, color: cfg.color }}>
                  <Icon size={14} strokeWidth={2.8} />
                </span>
                <div className="diag2-item-body">
                  <span className="diag2-item-label">{it.label}</span>
                  {it.detail && <span className="diag2-item-detail">{it.detail}</span>}
                </div>
              </div>
            );
          })
        )}
        {lines.length > 0 && (
          <div className="diag2-cleared-lines" role="log">
            {lines.map((l, i) => (
              <div key={i} className="diag2-cleared-line mono">{l}</div>
            ))}
          </div>
        )}
        <div className="set-row cache-autoclean-row">
          <div className="set-row-info">
            <span className="set-row-title">{t('cache.autoclean')}</span>
            <span className="set-row-desc">{t('cache.autocleanDesc')}</span>
          </div>
          <Switch checked={autoclean} onChange={toggleAutoclean} />
        </div>
      </div>
    </Drawer>
  );
}
