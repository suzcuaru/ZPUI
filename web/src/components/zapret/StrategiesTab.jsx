import { useState, useEffect, useMemo, useRef, useCallback, useLayoutEffect } from 'react';
import { createPortal } from 'react-dom';
import { api, apiCall } from '../../api';
import { useT } from '../../i18n';
import { useToast } from '../../context/ToastContext';
import { subscribeEvent } from '../../events';
import { RefreshCw, Gamepad2, Ellipsis } from 'lucide-react';
import { usePolling } from '../../hooks/usePolling';
import { usePageVisible } from '../../hooks/usePageVisible';
import useDelayedUnmount from '../../hooks/useDelayedUnmount';
import SingleStrategyTestModal from '../SingleStrategyTestModal';
import Switch from '../ui/Switch';
import Spinner from '../ui/Spinner';
import { cmpStrategiesNatural } from '../../utils/sortStrategies';
import { scoreTone, scoreToneCss } from '../../utils/score';

const TIER_ORDER = { S: 0, A: 1, B: 2, C: 3, D: 4 };

// Единый красивый тултип карточки стратегии (тир и геймпад): тёмная панель
// в стиле системной подсказки, но с крупным чипом, цветной полосой балла
// и строками метрик. Позиционирование — над карточкой, у краёв — с клампом.
function StratTip({ children, build }) {
  const [pos, setPos] = useState(null);
  const hostRef = useRef(null);
  const show = () => {
    const r = hostRef.current?.getBoundingClientRect();
    if (!r || r.width === 0) return;
    const W = 248;
    const x = Math.max(8, Math.min(r.left + r.width / 2 - W / 2, window.innerWidth - W - 8));
    setPos(r.top > 210 ? { left: x, top: r.top - 8, transform: 'translateY(-100%)' } : { left: x, top: r.bottom + 8 });
  };
  const hide = () => setPos(null);
  return (
    <span className="stip-host" ref={hostRef} onMouseEnter={show} onMouseLeave={hide}>
      {children}
      {pos && createPortal(
        <div className="stip" style={pos} role="tooltip">{build()}</div>,
        document.body,
      )}
    </span>
  );
}

function TierTip({ s }) {
  const { t } = useT();
  const score = Math.round(s.score || 0);
  const tone = scoreToneCss(score);
  return (
    <>
      <div className="stip-head">
        <span className={'asm2-grade g-' + s.grade}>{s.grade}</span>
        <span className="stip-title">{t('zapret.tierTipTitle', { grade: s.grade, score })}</span>
      </div>
      <div className={'stip-bar b-' + tone}><span style={{ width: Math.max(3, Math.min(100, score)) + '%' }} /></div>
      <div className="stip-rows">
        {typeof s.availability === 'number' && (
          <div className="stip-row"><span>{t('zapret.tipAvail')}</span><b>{Math.round(s.availability)}%</b></div>
        )}
        {typeof s.key_resources === 'number' && s.key_resources >= 0 && (
          <div className="stip-row"><span>{t('zapret.tipKey')}</span><b>★ {Math.round(s.key_resources)}%</b></div>
        )}
        {((s.speed_mbps || 0) > 0 || (s.ping_ms || 0) > 0) && (
          <div className="stip-row"><span>{t('zapret.tipSpeed')}</span><b>{(s.speed_mbps || 0).toFixed(1)} {t('monitor.mbps')} · {Math.round(s.ping_ms || 0)}{t('common.ms')}</b></div>
        )}
        {s.weakest && <div className="stip-row"><span>{t('zapret.tipWeakest')}</span><b>{t('zapret.weakestShort.' + s.weakest)}</b></div>}
      </div>
    </>
  );
}

function GameTip({ s }) {
  const { t } = useT();
  const score = Math.round(s.game_score || 0);
  const tone = scoreToneCss(score);
  return (
    <>
      <div className="stip-head">
        <span className={'stip-grade c-' + tone}><Gamepad2 size={14} strokeWidth={2.2} /></span>
        <span className="stip-title">{t('zapret.tipGameTitle')}</span>
        <span className={'stip-score c-' + tone}>{score}</span>
      </div>
      <div className={'stip-bar b-' + tone}><span style={{ width: Math.max(3, Math.min(100, score)) + '%' }} /></div>
      {(s.game_ping_ms > 0 || (s.game_total || 0) > 0) && (
        <div className="stip-rows">
          {s.game_ping_ms > 0 && (
            <div className="stip-row"><span>{t('zapret.tipGamePing')}</span><b>{s.game_ping_ms}{t('common.ms')}</b></div>
          )}
          {(s.game_total || 0) > 0 && (
            <div className="stip-row"><span>{t('zapret.tipGamePlatforms')}</span><b>{s.game_ok}/{s.game_total}</b></div>
          )}
          {(s.game_gf_tcp || s.game_gf_udp) && (
            <div className="stip-row"><span>{t('zapret.tipGamePorts')}</span><b>{s.game_gf_tcp && s.game_gf_udp && s.game_gf_tcp === s.game_gf_udp ? s.game_gf_tcp : `TCP ${s.game_gf_tcp || '—'} · UDP ${s.game_gf_udp || '—'}`}</b></div>
          )}
        </div>
      )}
      <div className={'stip-hint c-' + tone}>
        {scoreTone(score) === 'ok' ? t('zapret.tipGameGood') : scoreTone(score) === 'warn' ? t('zapret.tipGameMid') : t('zapret.tipGameBad')}
      </div>
    </>
  );
}

const HIDE_MODE_KEY = 'zpui-strat-hide-mode';
const HIDE_TIERS_KEY = 'zpui-strat-tier-toggles';
const TOGGLE_KEYS = ['a', 'b', 'c', 'd', 'untested'];
// Фильтр стратегий — тумблеры показа по тирам. Тир S виден всегда (тумблера
// нет), тумблеры — для A, B, C, D и непроверенных. По умолчанию показаны
// S (всегда), A и B.
const TIER_TOGGLES_DEFAULT = { a: true, b: true, c: false, d: false, untested: false };
// Миграция прежнего режима-порога в набор тумблеров.
const HIDE_MODE_TO_TOGGLES = {
  s: { a: false, b: false, c: false, d: false, untested: false },
  a: { a: true, b: false, c: false, d: false, untested: false },
  b: { a: true, b: true, c: false, d: false, untested: false },
  c: { a: true, b: true, c: true, d: true, untested: false },
  tested: { a: true, b: true, c: true, d: true, untested: false },
  all: { a: true, b: true, c: true, d: true, untested: true },
};

// Валидный набор тумблеров: объект, где есть хотя бы один boolean-ключ из пяти.
function validToggles(raw) {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  return TOGGLE_KEYS.some((k) => typeof raw[k] === 'boolean') ? raw : null;
}

// Разовая миграция из localStorage WebView2 (привязан к профилю и стирается
// переустановкой): сперва набор тумблеров, затем легаси-режим-порог.
function readLegacyToggles() {
  try {
    const saved = localStorage.getItem(HIDE_TIERS_KEY);
    if (saved) {
      const parsed = JSON.parse(saved);
      if (validToggles(parsed)) return parsed;
    }
    const mode = localStorage.getItem(HIDE_MODE_KEY);
    if (mode && HIDE_MODE_TO_TOGGLES[mode]) return HIDE_MODE_TO_TOGGLES[mode];
  } catch {}
  return null;
}

export default function StrategiesTab({ status, zRun }) {
  const showToast = useToast();
  const { t } = useT();
  // Keep-mounted вкладки: портал-«хром» (чип скрытых стратегий, контекстное
  // меню) не должен висеть над другой активной вкладкой.
  const pageVisible = usePageVisible();
  const [strategies, setStrategies] = useState([]);
  const [stratLoaded, setStratLoaded] = useState(false);
  const [changing, setChanging] = useState(null);
  const [testResults, setTestResults] = useState({});
  // Источник истины — config.json (strat_tier_toggles): выбор переживает
  // переустановку. До первого чтения конфига — дефолт; см. эффект ниже.
  const [tierToggles, setTierToggles] = useState(TIER_TOGGLES_DEFAULT);
  const [hideMenu, setShowHideMenu] = useState(false);
  const [hideMenuRender, hideMenuClosing] = useDelayedUnmount(hideMenu, 200);
  const hideMenuRef = useRef(null);
  const [ctxMenu, setCtxMenu] = useState(null); // {x, y, filename}
  const [singleTestFile, setSingleTestFile] = useState(null); // ПКМ-проверка: модалка
  const [singleTestGame, setSingleTestGame] = useState(false); // ПКМ: игровой режим
  const testingTimerRef = useRef(null);

  // Первое чтение набора тумблеров: config.json → если поля ещё нет,
  // разовая миграция из localStorage (там выбор и применяется, и сразу
  // переносится в конфиг; дальше localStorage только читается легаси-путём).
  // Чтение с ретраем: если GET упал (бэкенд ещё поднимается/сбой), миграция
  // раньше не повторялась до рестарта приложения — до 3 попыток с паузой ~2с,
  // alive гасит попытки после размонтирования.
  useEffect(() => {
    let alive = true;
    let timer = null;
    const attempt = (n) => {
      api('GET', '/api/config').then((cfg) => {
        if (!alive) return;
        if (!cfg || cfg.error) {
          if (n < 3) timer = setTimeout(() => attempt(n + 1), 2000);
          return;
        }
        const saved = validToggles(cfg.strat_tier_toggles);
        if (saved) {
          setTierToggles({ ...TIER_TOGGLES_DEFAULT, ...saved });
          return;
        }
        const legacy = readLegacyToggles();
        if (legacy) {
          const merged = { ...TIER_TOGGLES_DEFAULT, ...legacy };
          setTierToggles(merged);
          api('POST', '/api/config', { strat_tier_toggles: merged }).catch(() => {});
        }
      }).catch(() => {
        if (!alive || n >= 3) return;
        timer = setTimeout(() => attempt(n + 1), 2000);
      });
    };
    attempt(1);
    return () => { alive = false; if (timer) clearTimeout(timer); };
  }, []);

  const loadStrategies = useCallback(async () => {
    const d = await api('GET', '/api/zapret/strategies');
    if (d) setStrategies(d.strategies || []);
    setStratLoaded(true);
  }, []);

  const loadTestResults = useCallback(async () => {
    const d = await api('GET', '/api/zapret/auto-test-results');
    if (d?.results) {
      const map = {};
      for (const r of d.results) {
        if (r.strategy) {
          // pct приходит из БД (availability_pct); fallback — ok/total.
          const pct = r.pct ?? (r.total > 0 ? Math.round((r.ok / r.total) * 100) : 0);
          map[r.strategy] = { ...r, pct };
        }
      }
      setTestResults(map);
    }
  }, []);

  // Мгновенное обновление одного результата (соло-тест) — без перезагрузки.
  const mergeSingleResult = useCallback((res) => {
    if (!res?.strategy) return;
    // Игровой результат не трогает ресурсный тиер — только game-балл в БД.
    if (res.game) return;
    const pct = res.pct ?? 0;
    setTestResults(prev => ({
      ...prev,
      [res.strategy]: { ...prev[res.strategy], strategy: res.strategy, pct, ok_count: res.ok_count, total: res.total },
    }));
  }, []);

  useEffect(() => {
    loadStrategies();
    loadTestResults();
  }, [loadStrategies, loadTestResults]);

  // Живые данные: события бэкенда (смена стратегии, игровой фильтр, ipset,
  // завершение подбора) + мягкий поллинг на случай пропущенных событий.
  useEffect(() => {
    const refresh = () => { loadStrategies(); loadTestResults(); };
    const offs = [
      subscribeEvent('zapret:strategies-changed', refresh),
      subscribeEvent('strategy:changed', refresh),
      subscribeEvent('autoselect:done', refresh),
    ];
    return () => offs.forEach((off) => off());
  }, [loadStrategies, loadTestResults]);

  usePolling(() => { loadStrategies(); loadTestResults(); }, 10000, [loadStrategies, loadTestResults]);

  // Правый клик → SingleStrategyTestModal (свой polling + отмена).
  // Событие strategy:single_test слушает только модалка — дублирующий
  // обработчик здесь вызывал спам тостов.

  const handleCtxMenu = useCallback((e, filename) => {
    e.preventDefault();
    e.stopPropagation();
    // Координаты курсора: позиционирование/флип делает useLayoutEffect ниже.
    setCtxMenu({ x: e.clientX, y: e.clientY, filename });
  }, []);

  // Меню рендерится порталом в body: fixed-предки со transform (например
  // .stagger после анимации — transform сохраняется fill-mode'ом both и
  // становится containing block для fixed) больше не сбивают координаты.
  // Точка появления = курсор, у краёв окна меню флипается и клампится;
  // transform-origin выставляется по флипу (анимация растёт от угла).
  const [ctxPos, setCtxPos] = useState(null);
  const ctxRef = useRef(null);
  useLayoutEffect(() => {
    if (!ctxMenu || !ctxRef.current) { setCtxPos(null); return; }
    const b = ctxRef.current.getBoundingClientRect();
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    let x = ctxMenu.x;
    let y = ctxMenu.y;
    let ox = 'left';
    let oy = 'top';
    if (x + b.width + 8 > vw) { x = vw - b.width - 8; ox = 'right'; }
    if (y + b.height + 8 > vh) { y = ctxMenu.y - b.height - 4; oy = 'bottom'; }
    x = Math.max(8, Math.min(x, vw - b.width - 8));
    y = Math.max(8, Math.min(y, vh - b.height - 8));
    setCtxPos({ x: Math.round(x), y: Math.round(y), origin: `${oy} ${ox}` });
  }, [ctxMenu]);

  // Выход меню — анимированный: узел держится 180мс с .is-closing
  // (данные последнего меню сохраняем, чтобы пункт не мигнул при закрытии).
  const [ctxRender, ctxClosing] = useDelayedUnmount(!!ctxMenu, 180);
  const ctxDataRef = useRef(null);
  if (ctxMenu) ctxDataRef.current = ctxMenu;

  const runSingleTest = useCallback((filename, game = false) => {
    setCtxMenu(null);
    // Идёт переключение стратегии — одиночный тест сейчас не запускаем
    // (меню доступно и на залоченных карточках: просмотр/ПКМ всегда работают).
    // Раньше гард молчал — клик выглядел как «не сработало» (репорт владельца
    // о «двух нажатиях»); теперь явный тост.
    if (changing !== null) {
      showToast(t('zapret.stratTestBusy'), 'info');
      return;
    }
    if (!zRun) {
      showToast(t('zapret.stratLockedOff'), 'warning');
      return;
    }
    setSingleTestGame(game);
    setSingleTestFile(filename); // открывает отдельную модалку проверки
  }, [zRun, changing, showToast, t]);

  // Закрытие контекстного меню при клике ВНЕ его.
  // mousedown на самой кнопке меню НЕ закрывает — иначе click не сработает
  // (React размонтирует кнопку до события click).
  useEffect(() => {
    if (!ctxMenu) return;
    const close = (e) => {
      if (e.target.closest && e.target.closest('.strat-ctx-menu')) return;
      setCtxMenu(null);
    };
    document.addEventListener('mousedown', close);
    return () => document.removeEventListener('mousedown', close);
  }, [ctxMenu]);

  // Тир стратегии: грейд из оценок системы (StrategyScores); в результатах
  // автотеста грейда нет — считаем по проценту теми же порогами, что GradeOf
  // (дефолт 90/80/70/60; серверный набор перекрывает только в модалке подбора).
  const gradeOfStrategy = useCallback((s) => {
    if (s.grade) return s.grade;
    const tr = testResults[s.filename];
    if (tr && tr.pct) {
      if (tr.pct >= 90) return 'S';
      if (tr.pct >= 80) return 'A';
      if (tr.pct >= 70) return 'B';
      if (tr.pct >= 60) return 'C';
      return 'D';
    }
    return '';
  }, [testResults]);

  // Сортировка: по баллу — чем выше балл, тем выше в списке; стратегии
  // без балла (не тестировались) — в конце, по имени.
  const sortedStrategies = useMemo(() => {
    return [...strategies].sort((a, b) => {
      const sa = a.score || 0;
      const sb = b.score || 0;
      if ((sa > 0) !== (sb > 0)) return sa > 0 ? -1 : 1;
      if (sa !== sb) return sb - sa;
      return cmpStrategiesNatural(a, b);
    });
  }, [strategies]);

  // Фильтр по тумблерам тиров: S видна всегда, текущая стратегия видна всегда
  // (её выбор должен быть заметен). Непроверенные (и без тира) — тумблер
  // «непроверенные».
  const filteredStrategies = useMemo(() => {
    return sortedStrategies.filter(s => {
      if (s.current) return true;
      const g = gradeOfStrategy(s);
      if (!g) return tierToggles.untested;
      if (g === 'S') return true;
      return tierToggles[g.toLowerCase()];
    });
  }, [sortedStrategies, tierToggles, gradeOfStrategy]);

  const hiddenCount = sortedStrategies.length - filteredStrategies.length;

  const setTierToggleSaved = (id, on) => {
    setTierToggles(prev => {
      const next = { ...prev, [id]: on };
      // Прямой POST полным набором из 5 ключей (патч одного поля конфига);
      // '/api/config' никуда не кэшируется — инвалидация не нужна.
      api('POST', '/api/config', { strat_tier_toggles: next }).catch(() => {});
      return next;
    });
  };

  useEffect(() => {
    if (!hideMenu) return;
    const close = (e) => {
      if (e.target.closest && e.target.closest('.strat-hide-menu')) return;
      setShowHideMenu(false);
    };
    document.addEventListener('mousedown', close);
    return () => document.removeEventListener('mousedown', close);
  }, [hideMenu]);

  // Контрол скрытия живёт в ряду подвкладок (справа) — рендерится порталом
  // в слот, который ZapretPage оставляет в строке «Стратегии / Списки».
  const [hideSlot, setHideSlot] = useState(null);
  useEffect(() => {
    setHideSlot(document.getElementById('strat-hide-slot'));
  }, []);

  const handleSet = async (fn) => {
    setChanging(fn);
    const ok = await apiCall(() => api('POST', '/api/zapret/set-strategy', { filename: fn }), t('zapret.strategyApplied'), showToast);
    await loadStrategies();
    setChanging(null);
  };

  // Стратегии заблокированы, пока запрет выключен (в т.ч. стартует/перезапускается)
  // или идёт переключение стратегии.
  const stratLocked = !zRun || changing !== null;

  return (
    <>
      {hideSlot && pageVisible && createPortal(
        <>
          {hiddenCount > 0 && (
            <span className="zp-strat-hidden mono" data-tooltip={t('zapret.stratHiddenTip')} data-tooltip-pos="bottom">
              {t('zapret.stratHiddenCount', { n: hiddenCount })}
            </span>
          )}
          <span className="strat-hide-wrap" ref={hideMenuRef}>
            <button
              className={'zp-gear-btn' + (hideMenu ? ' open' : '')}
              onClick={() => setShowHideMenu(!hideMenu)}
              data-tooltip={t('zapret.stratHideMenu')}
              data-tooltip-pos="bottom"
              aria-label={t('zapret.stratHideMenu')}
            >
              <Ellipsis size={14} />
            </button>
            {hideMenuRender && (
              <div className={'zp-autoswitch-menu strat-hide-menu' + (hideMenuClosing ? ' is-closing' : '')} role="menu">
                <div className="zp-autoswitch-menu-header">{t('zapret.stratHideMenu')}</div>
                {[
                  { id: 'a', label: t('zapret.stratTierA') },
                  { id: 'b', label: t('zapret.stratTierB') },
                  { id: 'c', label: t('zapret.stratTierC') },
                  { id: 'd', label: t('zapret.stratTierD') },
                  { id: 'untested', label: t('zapret.stratUntested') },
                ].map(m => (
                  <label
                    key={m.id} role="menuitemcheckbox" aria-checked={tierToggles[m.id]}
                    className="strat-hide-opt"
                    onClick={e => e.preventDefault()}
                  >
                    {m.label}
                    <Switch checked={!!tierToggles[m.id]} onChange={() => setTierToggleSaved(m.id, !tierToggles[m.id])} />
                  </label>
                ))}
              </div>
            )}
          </span>
        </>,
        hideSlot
      )}
      {/* Тулбар рисуем только с содержимым: пустой контейнер давал лишний
          промежуток под рядом подвкладок после переноса контрола скрытия */}
      {!zRun && (
        <div className="zp-strat-toolbar">
          <span className="strat-lock-hint">{t('zapret.stratLockedOff')}</span>
        </div>
      )}

      <div className="strat-grid">
        {!stratLoaded ? (
          Array.from({ length: 8 }, (_, i) => (
            <div key={i} className="strat-card-skel skeleton skeleton-pulse"><div className="skeleton-line" style={{ width: '64%' }} /></div>
          ))
        ) : filteredStrategies.map((s, ci) => {
          return (
            <button
              key={s.filename}
              style={{ '--ci': ci }}
              className={'strat-card' + (s.current ? ' active' : '') + (stratLocked && !s.current ? ' locked' : '')}
              onClick={() => !s.current && !stratLocked && handleSet(s.filename)}
              onContextMenu={(e) => handleCtxMenu(e, s.filename)}
              aria-disabled={stratLocked}
            >
              {s.grade && (
                <StratTip build={() => <TierTip s={s} />}>
                  <span className={'strat-card-tier t-' + s.grade}>
                    {s.grade}
                  </span>
                </StratTip>
              )}
              <span className="strat-card-name">{s.name}</span>
              {(s.game_badge || (s.game_score || 0) > 0) && (
                <StratTip build={() => <GameTip s={s} />}>
                  <span
                    className={'strat-card-game' + ((s.game_score || 0) >= 80 ? '' : (s.game_score || 0) >= 60 ? ' mid' : ' low')}
                  >
                    <Gamepad2 size={15} strokeWidth={2.2} />
                  </span>
                </StratTip>
              )}
              {changing === s.filename && <Spinner size={10} />}
            </button>
          );
        })}
        {stratLoaded && filteredStrategies.length === 0 && <div className="strat-empty">{t('zapret.noStrategies')}</div>}
      </div>

      {ctxRender && ctxDataRef.current && pageVisible && createPortal(
        <div
          ref={ctxRef}
          className={'strat-ctx-menu' + (ctxClosing ? ' is-closing' : '')}
          style={ctxPos ? { left: ctxPos.x, top: ctxPos.y, transformOrigin: ctxPos.origin } : { left: -9999, top: -9999 }}
          onMouseDown={e => e.stopPropagation()}
        >
          <button
            className="strat-ctx-item"
            disabled={!zRun}
            onMouseDown={e => e.stopPropagation()}
            onClick={() => runSingleTest(ctxDataRef.current.filename)}
          >
            <RefreshCw size={12} strokeWidth={2.2} />
            {t('zapret.testSingleStrategy')}
          </button>
          <button
            className="strat-ctx-item"
            disabled={!zRun}
            onMouseDown={e => e.stopPropagation()}
            onClick={() => runSingleTest(ctxDataRef.current.filename, true)}
          >
            <Gamepad2 size={12} strokeWidth={2.2} />
            {t('zapret.ctxGameTest')}
          </button>
        </div>,
        document.body
      )}

      <SingleStrategyTestModal
        open={!!singleTestFile}
        filename={singleTestFile}
        game={singleTestGame}
        onClose={() => { setSingleTestFile(null); setSingleTestGame(false); }}
        onDone={(res) => { mergeSingleResult(res); loadStrategies(); }}
      />
    </>
  );
}
