import { useState, useEffect, useCallback, useMemo, useRef } from 'react';
import Switch from '../components/ui/Switch';
import DnsCustomModal from '../components/DnsCustomModal';
import { useConfirm } from '../components/ui/ConfirmDialog';
import { api, apiCacheGet, apiCachePut } from '../api';
import { useT } from '../i18n';
import { usePolling } from '../hooks/usePolling';
import { isValidDnsIp } from '../utils';
import { errorText } from '../errors';
import { logError } from '../frontlog';
import { useToast } from '../context/ToastContext';
import { subscribeEvent } from '../events';
import { Plus, Trash2, Network, User, PenLine, ShieldCheck, RefreshCw } from 'lucide-react';
import Spinner from '../components/ui/Spinner';
import { formatSyncTime } from '../utils';
import { buildUpstreamRows, upstreamStat } from './dnsModel';
import DnsAntipoison from '../components/DnsAntipoison';
import DnsSuffixLists from '../components/DnsSuffixLists';

// Модель провайдеров: бэкенд сводит базовых провайдеров и пользовательские
// записи в один системный список. Тумблеры оптимистичные: клик мгновенно
// красит состояние, применение идёт в фоне, ошибка откатывает состояние
// (свежий конфиг приходит в ответе каждого POST). В системе стоит 127.0.0.1/::1:
// запросы обслуживает локальный резолвер приложения (plain/DoT/DoH-апстримы).
// Страница целиком вписана в минимальную высоту окна (650px) компактной сеткой:
// строка-сводка (статус · режим · апстримы), системная строка (в системе +
// статический IP), три равные колонки (резолвер · свои записи · провайдеры),
// WARP одной строкой вниз. Прокрутка — только внутри списков колонок.
const normCfg = (d) => ({
  enabled: d?.enabled === true,
  xbox_enabled: d?.xbox_enabled === true,
  // Взаимная блокировка источников: включённые провайдеры блокируют
  // пользовательские записи (locked_custom) и наоборот (locked_providers).
  locked_custom: d?.locked_custom === true,
  locked_providers: d?.locked_providers === true,
  // Снимок доступности серверов (health) нужен индикаторам провайдеров;
  // blocked/reason — провайдер выключен или авто-заблокирован на сервере:
  // виден в списке, включить нельзя.
  health: d?.health || null,
  proxy_running: d?.proxy_running === true,
  proxy_mode: d?.proxy_mode === true,
  providers: Array.isArray(d?.providers) ? d.providers.map((p) => ({
    id: String(p?.id || ''),
    name: String(p?.name || ''),
    enabled: p?.enabled === true,
    ipv4: Array.isArray(p?.ipv4) ? p.ipv4 : [],
    ipv6: Array.isArray(p?.ipv6) ? p.ipv6 : [],
    doh: String(p?.doh || ''),
    blocked: p?.blocked === true,
    reason: String(p?.reason || ''),
  })) : [],
  custom: Array.isArray(d?.custom) ? d.custom.map((c) => ({
    id: String(c?.id || ''),
    name: String(c?.name || ''),
    type: String(c?.type || 'plain'),
    primary: String(c?.primary || ''),
    secondary: String(c?.secondary || ''),
    doh: String(c?.doh || ''),
    enabled: c?.enabled === true,
    system: c?.system === true,
  })) : [],
  // ── Антиподмена (спека 04.12 §3): режим + суффикс-лист. Поля аддитивные:
  // старый бэкенд их не присылает → дефолт спеки (nxdomain_wait), суффиксы —
  // встроенный список. Элементы суффиксов не нормализуем здесь: строки конфига
  // и будущие объекты {value, source} от бэкенда разбирает dnsSuffixes.js.
  antipoison: ['off', 'nxdomain_wait', 'suffix_doh', 'warm_grace'].includes(d?.dns_antipoison)
    ? d.dns_antipoison
    : 'nxdomain_wait',
  antipoison_suffix_enabled: d?.dns_antipoison_suffixes_enabled === true,
  antipoison_suffixes: Array.isArray(d?.dns_antipoison_suffixes)
    ? d.dns_antipoison_suffixes
    : (typeof d?.dns_antipoison_suffixes === 'string' && d.dns_antipoison_suffixes.trim()
        ? d.dns_antipoison_suffixes.split(/[\n,;]+/)
        : null),
});

const normProxy = (d) => ({
  running: d?.running === true,
  active: d?.active || null,
  // Пул мультиапстрима (race всех активных, приоритет DoH) — аддитивное поле:
  // старый бэкенд его не присылает, тогда строки строим из upstreams.
  pool: Array.isArray(d?.pool) ? d.pool : null,
  upstreams: Array.isArray(d?.upstreams) ? d.upstreams.map((u) => ({
    id: String(u?.id || ''),
    addr: String(u?.addr || ''),
    type: String(u?.type || 'plain'),
    alive: u?.alive === true,
    rtt_ms: Number(u?.rtt_ms) || 0,
    last_error: String(u?.last_error || ''),
    active: u?.active === true,
  })) : [],
  queries: Number(d?.queries) || 0,
  cached: Number(d?.cached) || 0,
});

export default function DnsPage({ status }) {
  const showToast = useToast();
  const { t } = useT();
  const confirm = useConfirm();
  const [cfg, setCfg] = useState(null);
  const [current, setCurrent] = useState(null);
  const [proxy, setProxy] = useState(null);
  const [warp, setWarp] = useState(null);
  const [warpBusy, setWarpBusy] = useState(false);
  const [modalOpen, setModalOpen] = useState(false);
  const [editEntry, setEditEntry] = useState(null);
  const [busy, setBusy] = useState(false);
  const [staticBusy, setStaticBusy] = useState(false);
  // Подвкладки контента: «Основное» (сетка колонок) и «Списки»
  // (суффикс-лист антиподмены) — по образцу подвкладок страницы Запрета.
  const [subtab, setSubtab] = useState('main');
  // Метаданные системного списка провайдеров (version/synced_at из
  // GET /api/dns/remote): показываются в панели базовых провайдеров.
  // Поллит не нужно — сетевой pull на каждый тик лишний; обновляется
  // на монтировании и после принудительного обновления списков.
  const [sysMeta, setSysMeta] = useState(null);
  const [sysRefreshing, setSysRefreshing] = useState(false);
  // Строка, чьё применение DNS идёт прямо сейчас (scope от бэкенда):
  // тумблер блокируется, рядом крутится спиннер «Включение/Отключение…».
  const [pending, setPending] = useState(null);
  const busyRef = useRef(false);
  // Момент последнего успешного применения: статус /api/status может
  // запаздывать, поэтому сразу после POST верим конфигу, а не dnsUi.
  const touchedAtRef = useRef(0);

  const load = useCallback(async () => {
    if (busyRef.current) return;
    const cached = apiCacheGet('/api/dns/config');
    if (cached) setCfg(normCfg(cached));
    const d = await api('GET', '/api/dns/config');
    if (d && !d.error) {
      apiCachePut('/api/dns/config', d);
      setCfg(normCfg(d));
    }
  }, []);

  // Серверный список теперь живёт в dns-system.json (синк с сервером заменяет
  // файл целиком) и приходит через /api/dns/config — отдельный «remote»-запрос
  // больше не нужен.
  const loadCurrent = useCallback(async () => {
    if (document.hidden) return;
    const cached = apiCacheGet('/api/dns/current');
    if (cached) setCurrent(cached);
    const d = await api('GET', '/api/dns/current');
    if (d && !d.error) {
      apiCachePut('/api/dns/current', d);
      setCurrent(d);
    }
  }, []);

  // Статус локального резолвера: пул апстримов, RTT, живость.
  const loadProxy = useCallback(async () => {
    const d = await api('GET', '/api/dns/proxy');
    if (d && !d.error) setProxy(normProxy(d));
  }, []);

  // Cloudflare WARP: бэкенд (WireGuard/warp-cli), регистрация, факт туннеля.
  const loadWarp = useCallback(async () => {
    const d = await api('GET', '/api/warp/status');
    if (d && !d.error) setWarp(d);
  }, []);

  useEffect(() => { load(); loadCurrent(); loadProxy(); loadWarp(); }, [load, loadCurrent, loadProxy, loadWarp]);
  // Внешние изменения DNS (руками в Windows / другим ПО) — состояние гаснет.
  // Тот же поллинг держит свежим факт статического IP (static_ip в ответе).
  usePolling(loadCurrent, 12000);
  usePolling(load, 12000);
  usePolling(loadProxy, 6000);
  usePolling(loadWarp, 15000);

  // Итог асинхронного применения DNS (бэкенд): снимаем pending, показываем
  // факт; ошибка — тостом.
  useEffect(() => subscribeEvent('dns:apply', (d) => {
    setPending(null);
    if (d && d.phase === 'failed') {
      showToast(errorText(t, d.error || ''), 'error');
    }
    load();
    loadCurrent();
    loadProxy();
  }), [load, loadCurrent, loadProxy, showToast, t]);

  // Сменился активный апстрим резолвера (failover/перепробы) — статус сразу.
  useEffect(() => subscribeEvent('dns:proxy', () => loadProxy()), [loadProxy]);

  // Бэкенд сам выключил источник (взаимная блокировка с другим включённым
  // источником) — перечитываем конфиг, тумблеры и блокировки обновятся.
  useEffect(() => subscribeEvent('xboxdns:source_auto_off', () => load()), [load]);

  const loadMeta = useCallback(async () => {
    const d = await api('GET', '/api/dns/remote');
    if (d && !d.error) {
      setSysMeta({ version: Number(d.version) || 0, syncedAt: String(d.synced_at || '') });
    }
  }, []);

  useEffect(() => { loadMeta(); }, [loadMeta]);

  // Принудительное обновление системных списков (DNS + исключения) с сервера,
  // затем перечитываем всё, от чего зависит страница.
  const refreshLists = async () => {
    if (sysRefreshing) return;
    setSysRefreshing(true);
    const r = await api('POST', '/api/lists/refresh', {});
    setSysRefreshing(false);
    if (r && r.error) {
      logError('dns', r.error, '/api/lists/refresh');
      showToast(errorText(t, r.error), 'error');
    } else {
      showToast(t('common.listsRefreshed'), 'success');
    }
    load();
    loadCurrent();
    loadMeta();
  };

  // POST + мгновенный отклик: успешный ответ несёт свежий конфиг. Запросы не
  // отбрасываются, а выстраиваются в цепочку: раньше второй тумблер во время
  // первого запроса молча терялся (busyRef), а ответ первого затирал его
  // оптимистичное состояние — «включался только один».
  const pushTailRef = useRef(Promise.resolve());
  const pushDepthRef = useRef(0);
  const push = useCallback((route, body, scope) => {
    const run = async () => {
      pushDepthRef.current++;
      busyRef.current = true; // фоновый load не перетирает оптимистичные тумблеры
      try {
        const r = await api('POST', route, body);
        if (r && r.error) {
          logError('dns', r.error, route);
          if (r.error === 'dns_busy') showToast(t('dns.applyingBusy'), 'error');
          else if (r.error === 'dns_unreachable') showToast(t('dns.unreachable'), 'error');
          else if (r.error === 'source_locked') showToast(t('dns.sourceLocked'), 'error');
          else showToast(errorText(t, r.error), 'error');
          setPending(null);
          await load();
          loadCurrent();
          return false;
        }
        if (r && r.applying) {
          // Применение ушло в фон: строка остаётся в «Включение…» до события
          // dns:apply; оптимистичное состояние не трогаем.
          setPending(scope || r.scope || null);
          loadCurrent();
          return true;
        }
        if (r && r.status === 'ok' && r.providers) {
          touchedAtRef.current = Date.now();
          apiCachePut('/api/dns/config', r);
          setCfg(normCfg(r));
        }
        setPending(null);
        loadCurrent();
        return true;
      } finally {
        pushDepthRef.current--;
        if (pushDepthRef.current === 0) busyRef.current = false;
      }
    };
    const p = pushTailRef.current.then(run, run);
    pushTailRef.current = p.catch(() => {});
    return p;
  }, [load, loadCurrent, showToast, t]);

  // Включение источника при выключенном мастере неявно включает мастер
  // (так же ведёт себя бэкенд: источники есть → master=true). Оптимистично
  // поднимаем мастер вместе с тумблером — иначе переключатель мигал.
  const toggleProvider = (p) => {
    setCfg((c) => ({
      ...c,
      enabled: c.enabled || !p.enabled,
      providers: c.providers.map((x) => (x.id === p.id ? { ...x, enabled: !p.enabled } : x)),
    }));
    setPending('provider:' + p.id);
    push('/api/dns/provider/toggle', { id: p.id, on: !p.enabled }, 'provider:' + p.id);
  };

  const toggleCustom = (entry) => {
    setCfg((c) => ({
      ...c,
      enabled: c.enabled || !entry.enabled,
      custom: c.custom.map((x) => (x.id === entry.id ? { ...x, enabled: !entry.enabled } : x)),
    }));
    setPending('custom:' + entry.id);
    push('/api/dns/custom/toggle', { id: entry.id, on: !entry.enabled }, 'custom:' + entry.id);
  };

  const saveCustom = async (data) => {
    setModalOpen(false);
    await push('/api/dns/custom/save', data);
  };

  const removeCustom = async (entry) => {
    const ok = await confirm({
      title: t('dns.deleteTitle'),
      message: t('dns.deleteConfirm', { name: entry.name }),
      variant: 'danger',
      confirmText: t('common.delete'),
    });
    if (!ok) return;
    // Оптимистично убираем строку; ошибка вернёт конфиг из ответа/GET.
    setCfg((c) => ({ ...c, custom: c.custom.filter((x) => x.id !== entry.id) }));
    setPending('custom:' + entry.id);
    push('/api/dns/custom/delete', { id: entry.id }, 'custom:' + entry.id);
  };

  // Статический IP — факт адаптера (EnableDHCP реестра): включение фиксирует
  // текущий IPv4/DNS как статические, выключение возвращает DHCP.
  // Предупреждение при включении — только на ноутбуках (есть аккумулятор):
  // на стационарном ПК статика включается без подтверждения.
  const isLaptop = status?.power_battery?.has !== false;
  const toggleStatic = async () => {
    if (staticBusy) return;
    const target = !(current?.static_ip === true);
    if (target && isLaptop) {
      const ok = await confirm({
        title: t('dns.staticConfirmTitle'),
        message: t('dns.staticConfirmText'),
        confirmText: t('common.enable'),
        variant: 'warning',
      });
      if (!ok) return;
    }
    setStaticBusy(true);
    const r = await api('POST', '/api/socks/static-ip', { on: target });
    setStaticBusy(false);
    if (r?.error) {
      showToast(r.error, 'error');
      return;
    }
    showToast(target ? t('socks.staticApplied') : t('socks.staticRestored'), 'success');
    loadCurrent();
  };

  const openAdd = () => { setEditEntry(null); setModalOpen(true); };
  const openEdit = (entry) => { setEditEntry(entry); setModalOpen(true); };

  // WARP — ручной тумблер туннеля. VPN меняет маршрутизацию всего трафика:
  // включение подтверждаем диалогом.
  const toggleWarp = async () => {
    if (warpBusy) return;
    const target = !(warp?.connected === true);
    if (target) {
      const ok = await confirm({
        title: t('dns.warpConfirmTitle'),
        message: t('dns.warpConfirmText'),
        confirmText: t('common.enable'),
        variant: 'warning',
      });
      if (!ok) return;
    }
    setWarpBusy(true);
    const r = await api('POST', '/api/warp/toggle', { on: target });
    setWarpBusy(false);
    if (r?.error) {
      showToast(errorText(t, r.error), 'error');
      loadWarp();
      return;
    }
    showToast(target ? t('dns.warpOn') : t('dns.warpOff'), target ? 'success' : 'info');
    loadWarp();
  };

  const sysAddrs = useMemo(
    () => [...(current?.ipv4 || []), ...(current?.ipv6 || [])].map((a) => String(a).trim().toLowerCase()),
    [current]
  );

  // Контакты в системной строке показываем ЧЕЛОВЕЧЕСКИМИ именами: адрес,
  // принадлежащий известному провайдеру/записи, подписывается именем
  // (IP — в тултипе). Loopback — наш локальный резолвер. Незнакомые адреса
  // (роутер по DHCP и пр.) — как есть.
  const addrName = useMemo(() => {
    const m = new Map();
    m.set('127.0.0.1', t('dns.proxyName'));
    m.set('::1', t('dns.proxyName'));
    if (!cfg) return m;
    for (const p of cfg.providers) {
      for (const ip of p.ipv4) m.set(String(ip).trim().toLowerCase(), t('dns.provider.' + p.id));
    }
    for (const c of cfg.custom) {
      for (const ip of [c.primary, c.secondary]) {
        if (ip && isValidDnsIp(ip)) m.set(String(ip).trim().toLowerCase(), c.name);
      }
    }
    return m;
  }, [cfg, t]);

  // «Сейчас в системе» компактно: человеческие имена адресов (чип, адреса —
  // в тултипе). Только известные провайдеры/записи; роутер по DHCP и прочий
  // «мусор» в чип не попадает.
  const sysPills = useMemo(() => {
    const byName = new Map();
    for (const a of sysAddrs) {
      const label = addrName.get(a);
      if (!label) continue;
      if (!byName.has(label)) byName.set(label, []);
      byName.get(label).push(a);
    }
    return [...byName.entries()];
  }, [sysAddrs, addrName]);

  // В сводке имя нашего резолвера — короткое («ZPUI DNS»), полное остаётся
  // в тултипе чипа и в списках колонок.
  const shortSysLabel = (label) => (label === t('dns.proxyName') ? t('dns.proxyNameShort') : label);

  const enabledAddrs = useMemo(() => {
    if (!cfg) return [];
    const out = [];
    for (const p of cfg.providers) {
      if (!p.enabled) continue;
      out.push(...p.ipv4);
    }
    for (const c of cfg.custom) {
      if (!c.enabled) continue;
      out.push(c.primary, c.secondary);
    }
    return out.filter((a) => isValidDnsIp(a))
      .map((a) => a.trim().toLowerCase());
  }, [cfg]);

  // appliedOk: proxy-режим — в системе наш loopback (апстримы проверяет сам
  // резолвер); plain-фолбэк — совпадение адресов источников с системными.
  const appliedOk = useMemo(() => {
    if (!cfg?.enabled) return false;
    if (sysAddrs.includes('127.0.0.1') || sysAddrs.includes('::1')) return true;
    if (enabledAddrs.length === 0) return false;
    return enabledAddrs.every((a) => sysAddrs.includes(a));
  }, [cfg, enabledAddrs, sysAddrs]);

  // Доступность источников по последнему снимку health: имя провайдера
  // светится зелёным, если его серверы отвечают, красным — если нет;
  // тумблер мёртвого источника заблокирован.
  const healthMap = useMemo(() => {
    const m = new Map();
    for (const s of cfg?.health?.servers || []) {
      if (s?.server) m.set(String(s.server).trim().toLowerCase(), s.ok === true);
    }
    return m;
  }, [cfg]);

  // 'ok' — отвечает хотя бы один адрес, 'dead' — все не отвечают,
  // null — данных ещё нет (источник не успели проверить).
  const srcState = useMemo(() => {
    return (ips) => {
      const known = (ips || [])
        .map((ip) => String(ip).trim().toLowerCase())
        .filter((ip) => healthMap.has(ip));
      if (!known.length) return null;
      return known.some((ip) => healthMap.get(ip)) ? 'ok' : 'dead';
    };
  }, [healthMap]);

  const stateClass = (st) => (st === 'ok' ? ' ok' : st === 'dead' ? ' dead' : '');

  // Имя апстрима резолвера: известный провайдер/запись по адресу, иначе
  // имя пользовательской записи по id, иначе адрес как есть (в этом случае
  // строка списка показывает адрес один раз — без дублей).
  const upName = useCallback((u) => {
    const known = addrName.get(String(u.addr).trim().toLowerCase());
    if (known) return known;
    if (String(u.id).startsWith('custom:')) {
      const c = (cfg?.custom || []).find((x) => x.id === String(u.id).slice(7));
      if (c) return c.name;
    }
    return u.addr;
  }, [addrName, cfg]);

  // Строки пула апстримов: pool мультиапстрима либо легаси upstreams
  // (аддитивно, см. dnsModel.js).
  const upRows = useMemo(() => buildUpstreamRows(proxy, upName), [proxy, upName]);
  const upStat = useMemo(() => upstreamStat(upRows), [upRows]);

  if (!cfg) {
    return (
      <div className="dns-page">
        <div className="dns-summary skeleton skeleton-pulse"><div className="skeleton-line" style={{ width: '40%' }} /></div>
        <div className="dns-cols">
          <div className="section dns-panel skeleton skeleton-pulse"><div className="skeleton-line" style={{ width: '70%' }} /></div>
          <div className="section dns-panel skeleton skeleton-pulse"><div className="skeleton-line" style={{ width: '70%' }} /></div>
          <div className="section dns-panel skeleton skeleton-pulse"><div className="skeleton-line" style={{ width: '70%' }} /></div>
        </div>
        <div className="dns-warp skeleton skeleton-pulse" style={{ minHeight: 32 }}><div className="skeleton-line" style={{ width: '50%' }} /></div>
      </div>
    );
  }

  // Сводка: мастер = конфиг + ФАКТ применения из /api/dns/current (active —
  // наш DNS стоит на адаптере; источник живее /api/status, который отстаёт).
  // Сразу после своего применения (окно свежести) верим конфигу.
  // Пока факт ещё не загружен (netsh отвечает с задержкой), верим только
  // конфигу: иначе сводка показывает «выключен» и перещёлкивается после
  // загрузки факта.
  const appliedNow = current?.active === true;
  const fresh = Date.now() - touchedAtRef.current < 8000;
  const on = cfg.enabled && (current == null ? true : (appliedNow || fresh));

  const stateLabel = on ? t('dns.stateUser') : t('dns.stateOff');

  // Режим применения: локальный резолвер (в системе 127.0.0.1) или
  // прямые адреса источников.
  const modeLabel = cfg.proxy_mode ? t('dns.modeResolverShort') : t('dns.modePlain');

  let upstreamSummary;
  if (proxy == null) upstreamSummary = '…';
  else if (!proxy.running) upstreamSummary = t('dns.proxyOff');
  else if (upStat.total === 0) upstreamSummary = t('dns.upstreamsNone');
  else if (upStat.best > 0) upstreamSummary = t('dns.upstreamsStat', { ok: upStat.ok, total: upStat.total, ms: upStat.best });
  else upstreamSummary = t('dns.upstreamsStatNoMs', { ok: upStat.ok, total: upStat.total });

  // Взаимная блокировка источников: пока включены пользовательские записи,
  // тумблеры провайдеров заблокированы (и наоборот).
  const lockedCustom = cfg.locked_custom === true;
  const lockedProviders = cfg.locked_providers === true;

  // WARP — одна строка состояния: проверка бэкенда / нет бэкенда /
  // факт туннеля (+ подсказка конфига у зарегистрированного устройства).
  const warpNote = warp == null
    ? t('dns.warpChecking')
    : !warp.available
      ? t('dns.warpNoBackend')
      : (warp.detail || (warp.connected ? '' : t('dns.warpIdle')))
        + (warp.registered && warp.config_hint ? ` · ${warp.config_hint}` : '');

  return (
    <div className="dns-page stagger">
      {/* Панель-сводка, единая с героями других вкладок (.dns-hero/.zp-service-bar):
          статус · режим · апстримы · применение, справа компактно — «в системе»
          (чип, адреса в тултипе) и статический IP. При минимальной ширине окна
          хвост переносится на вторую строку ВНУТРИ панели. Чип состояния —
          короткий, полный текст в тултипе. Пока факт не загружен (netsh
          отвечает с задержкой) — скелетоны вместо чипов. */}
      <div className={'dns-summary' + (on ? ' on' : '')}>
        {/* ГЛАВНОЕ (слева): статус · название · чип состояния · сегмент резолвера.
            Разнородные подписи собраны в один чип-сегмент, между группами —
            воздух и тонкая граница. */}
        <span className={'dns-summary-icon' + (on ? ' on' : '')}><Network size={13} strokeWidth={2.2} /></span>
        <span className="dns-summary-title">{t('dns.title')}</span>
        <span className="dns-apply-chip" data-tooltip={stateLabel}>
          {t(on ? 'dns.stateOnChip' : 'dns.stateOffChip')}
        </span>
        <span className="dns-summary-gap" />
        <span className="dns-summary-seg" data-tooltip={t('dns.proxyDesc')}>
          <span className="dns-summary-seg-label">{modeLabel}</span>
          <span className="dns-summary-seg-dot" />
          <span className="dns-summary-seg-val mono">{upstreamSummary}</span>
        </span>
        <span className="dns-summary-sep dns-summary-boundary" />
        {/* СИСТЕМНОЕ (справа, приглушённо): применение · «в системе» (короткое
            имя чипом, полные имена и адреса в тултипе) · статический IP.
            При нехватке ширины группа целиком уезжает на вторую строку панели
            с тем же выравниванием по оси. Чип применения — только когда факт
            загружен: до того он мигал «Не применён» перед «Применён». */}
        <span className="dns-summary-tail">
          {on && current != null && (
            <span
              className={'dns-apply-chip' + (appliedOk ? ' ok' : '')}
              data-tooltip={t('dns.applyStateTip')}
            >
              {t(appliedOk ? 'dns.applied' : 'dns.notApplied')}
            </span>
          )}
          {current == null ? (
            <span className="dns-current-skel" />
          ) : sysPills.length === 0 ? (
            <span className="dns-current-addr">{t('dns.currentNone')}</span>
          ) : (
            <span
              className="dns-current-addr mono"
              data-tooltip={sysPills.map(([label, ips]) => `${label}: ${ips.join(', ')}`).join('\n')}
            >
              {sysPills.map(([label]) => shortSysLabel(label)).join(' · ')}
            </span>
          )}
          <span className="dns-summary-static">
            <span className="dns-status-label" data-tooltip={t('dns.staticLabel')}>{t('dns.staticShort')}</span>
            <Switch size="sm" checked={current?.static_ip === true} disabled={current == null} loading={staticBusy} onChange={toggleStatic} hideState />
            {current == null ? (
              <span className="dns-static-skel" style={{ width: 96 }} />
            ) : (
              <span
                className={'dns-static-net mono' + (current?.static_ip === true ? ' ok' : '')}
                data-tooltip={t('dns.staticNet', { ip: current?.ip || '—', subnet: current?.subnet || '—' })}
              >
                {t('dns.staticNetShort', { ip: current?.ip || '—', subnet: current?.subnet || '—' })}
              </span>
            )}
          </span>
        </span>
      </div>

      {/* Защита от подмены DNS: режим + тумблер + счётчик-ссылка на «Списки»
          (спека 04.12 §3). Компактная строка-панель, состояние — config-поля
          dns_antipoison*. */}
      <DnsAntipoison cfg={cfg} onOpenLists={() => setSubtab('lists')} />

      {/* Подвкладки контента — по образцу подвкладок страницы Запрета */}
      <div className="subtabs">
        <button className={'subtab' + (subtab === 'main' ? ' active' : '')} onClick={() => setSubtab('main')}>{t('dns.subtabMain')}</button>
        <button className={'subtab' + (subtab === 'lists' ? ' active' : '')} onClick={() => setSubtab('lists')}>{t('dns.subtabLists')}</button>
      </div>

      {subtab === 'lists' ? (
        /* «Списки»: суффикс-лист антиподмены (бывшая модалка) — список
           доменов с источником, добавление строкой, сброс к встроенному. */
        <DnsSuffixLists cfg={cfg} onApplied={load} />
      ) : (
      /* Три равные колонки: резолвер · свои записи · базовые провайдеры.
          Списки скроллятся внутри колонок, сама страница не скроллится. */
      <div className="dns-cols">
        {/* Локальный резолвер: пул апстримов с чипами ms (адрес — один раз). */}
        <div className="section dns-section dns-panel">
          <div className="dns-section-head">
            <ShieldCheck size={14} strokeWidth={2} />
            <span className="section-title" data-tooltip={t('dns.proxyDesc')}>{t('dns.proxyTitle')}</span>
            <span className="dns-head-actions">
              <span
                className={'dns-apply-chip' + (proxy?.running ? ' ok' : '')}
                data-tooltip={proxy?.running ? t('dns.proxyOnTip') : undefined}
              >
                {proxy == null ? '…' : t(proxy?.running ? 'dns.proxyOn' : 'dns.proxyOff')}
              </span>
            </span>
          </div>
          <div className="dns-panel-list">
            {upRows.map((r) => (
              <div key={r.key} className={'dns-prow dns-uprow' + (r.active ? ' on' : '')}>
                <div className="dns-prow-main">
                  <span
                    className={'dns-prow-name' + (r.showAddr ? '' : ' mono') + (r.alive ? ' ok' : ' dead')}
                    data-tooltip={[r.display !== r.addr ? r.addr : '', r.err].filter(Boolean).join('\n') || undefined}
                  >
                    {r.display}
                  </span>
                </div>
                <div className="dns-prow-actions">
                  {r.type === 'dot' && (
                    <span className="dns-badge" data-tooltip={t('dns.dotBadgeTip')}>
                      <ShieldCheck size={10} strokeWidth={2.2} />
                      DoT
                    </span>
                  )}
                  {r.type === 'doh' && (
                    <span className="dns-badge" data-tooltip={t('dns.dohBadgeTip')}>
                      <ShieldCheck size={10} strokeWidth={2.2} />
                      DoH
                    </span>
                  )}
                  {r.active && <span className="dns-badge">{t('dns.proxyActive')}</span>}
                  <span className={'dns-prow-rtt' + (r.alive && r.rtt_ms > 0 ? ' ok' : '')}>
                    {r.rtt_ms > 0 ? `${r.rtt_ms} ms` : '—'}
                  </span>
                </div>
              </div>
            ))}
            {proxy != null && upRows.length === 0 && (
              <div className="dns-empty">{t('dns.proxyEmpty')}</div>
            )}
          </div>
        </div>

        {/* DNS: пользовательские записи — тип соединения выбирается в модалке */}
        <div className="section dns-section dns-panel">
          <div className="dns-section-head">
            <User size={14} strokeWidth={2} />
            <span className="section-title">{t('dns.customTitle')}</span>
            <button className="btn btn-sm dns-add-btn" onClick={openAdd}>
              <Plus size={12} strokeWidth={2.4} />
              {t('dns.add')}
            </button>
          </div>

          <div className="dns-panel-list">
            {cfg.custom.map((entry) => {
              const st = srcState([entry.primary, entry.secondary]);
              const dead = st === 'dead';
              return (
                <div key={entry.id} className={'dns-prow dns-prow-wide' + (entry.enabled ? ' on' : '')}>
                  <div className="dns-prow-main">
                    <span
                      className={'dns-prow-name' + stateClass(st)}
                      title={entry.name}
                      data-tooltip={st ? t(st === 'ok' ? 'dns.stateOkTip' : 'dns.stateDeadTip') : undefined}
                    >
                      {entry.name}
                    </span>
                    <span className="dns-prow-addr mono">
                      {[entry.primary, entry.secondary].filter(Boolean).join(' · ')}
                    </span>
                  </div>
                  <div className="dns-prow-actions">
                    {entry.type === 'dot' && (
                      <span className="dns-badge" data-tooltip={t('dns.dotBadgeTip')}>
                        <ShieldCheck size={10} strokeWidth={2.2} />
                        DoT
                      </span>
                    )}
                    {entry.type === 'doh' && (
                      <span className="dns-badge" data-tooltip={t('dns.dohBadgeTip')}>
                        <ShieldCheck size={10} strokeWidth={2.2} />
                        DoH
                      </span>
                    )}
                    {entry.doh && entry.type !== 'doh' && (
                      <span className="dns-badge" data-tooltip={t('dns.dohBadgeTip')}>
                        <ShieldCheck size={10} strokeWidth={2.2} />
                        DoH
                      </span>
                    )}
                    <button className="dns-row-del" aria-label={t('common.edit')} onClick={() => openEdit(entry)}>
                      <PenLine size={12} strokeWidth={2} />
                    </button>
                    <button className="dns-row-del" aria-label={t('common.delete')} onClick={() => removeCustom(entry)}>
                      <Trash2 size={13} strokeWidth={2} />
                    </button>
                    <span className="dns-lock-wrap" data-tooltip={lockedCustom ? t('dns.sourceLocked') : undefined}>
                      <Switch size="sm" checked={entry.enabled} disabled={dead || !!pending || lockedCustom} loading={pending === 'custom:' + entry.id} onChange={() => toggleCustom(entry)} hideState />
                    </span>
                  </div>
                </div>
              );
            })}
            {cfg.custom.length === 0 && <div className="dns-empty">{t('dns.customEmpty')}</div>}
          </div>
        </div>

        {/* Базовые провайдеры: публичные пары (список с сервера) */}
        <div className="section dns-section dns-panel">
          <div className="dns-section-head">
            <Network size={14} strokeWidth={2} />
            <span className="section-title" data-tooltip={t('dns.baseDesc')}>{t('dns.baseTitle')}</span>
            <span className="dns-head-actions">
              {sysMeta && sysMeta.version > 0 && (
                <span
                  className="dns-sys-meta mono"
                  data-tooltip={t('dns.sysVersionTip', { date: formatSyncTime(sysMeta.syncedAt) })}
                >
                  v{sysMeta.version}{sysMeta.syncedAt ? ` · ${formatSyncTime(sysMeta.syncedAt)}` : ''}
                </span>
              )}
              <button
                className="refresh-icon-btn"
                aria-label={t('common.refresh')}
                onClick={refreshLists}
                disabled={sysRefreshing}
              >
                {sysRefreshing ? <Spinner size={12} /> : <RefreshCw size={12} strokeWidth={2} />}
              </button>
            </span>
          </div>

          <div className="dns-panel-list">
            {cfg.providers.map((p) => {
              // имя: локаль для известных провайдеров, серверное name для
              // подгруженных с сервера (у них ключа локали нет)
              const key = 'dns.provider.' + p.id;
              const localized = t(key);
              const label = localized !== key ? localized : (p.name || p.id);
              const blocked = !!p.blocked;
              const st = srcState(p.ipv4);
              const dead = st === 'dead';
              return (
                <div key={p.id}
                  className={'dns-prow dns-prow-wide' + (p.enabled ? ' on' : '') + (blocked ? ' blocked' : '')}
                  data-tooltip={blocked ? t('dns.blockedTip', { reason: p.reason || '' }) : undefined}>
                  <div className="dns-prow-main">
                    <span
                      className={'dns-prow-name' + stateClass(st)}
                      data-tooltip={st ? t(st === 'ok' ? 'dns.stateOkTip' : 'dns.stateDeadTip') : undefined}
                    >
                      {label}
                      {p.doh && (
                        <span className="dns-badge" data-tooltip={t('dns.dohBadgeTip')}>
                          <ShieldCheck size={10} strokeWidth={2.2} />
                          DoH
                        </span>
                      )}
                      {blocked && (
                        <span className="dns-badge" data-tooltip={t('dns.blockedTip', { reason: p.reason || '' })}>
                          {t('dns.blockedBadge')}
                        </span>
                      )}
                    </span>
                    <span className="dns-prow-addr mono">{p.ipv4.join(' · ')}</span>
                  </div>
                  <span className="dns-lock-wrap" data-tooltip={lockedProviders ? t('dns.sourceLocked') : undefined}>
                    <Switch size="sm" checked={p.enabled} disabled={blocked || dead || !!pending || lockedProviders} loading={pending === 'provider:' + p.id} onChange={() => toggleProvider(p)} hideState />
                  </span>
                </div>
              );
            })}
          </div>
        </div>
      </div>
      )}

      {/* Cloudflare WARP: одна строка внизу — название, статус-текст,
          чипы и тумблер справа. Бэкенд не найден — строка-подсказка. */}
      <div className="section dns-section dns-warp">
        <div className="dns-warp-row">
          <ShieldCheck size={14} strokeWidth={2} className="dns-warp-ico" />
          <span className="dns-warp-title" data-tooltip={t('dns.warpDesc')}>{t('dns.warpTitle')}</span>
          <span className="dns-warp-note mono">{warpNote}</span>
          <span className="dns-warp-actions">
            {warp?.backend && <span className="dns-sys-meta mono">{warp.backend}</span>}
            {warp != null && warp.available && (
              <span className={'dns-apply-chip' + (warp.connected ? ' ok' : '')}>
                {t(warp.connected ? 'dns.warpConnected' : 'dns.warpDisconnected')}
              </span>
            )}
            {warp != null && warp.available && (
              <Switch size="sm" checked={warp.connected === true} loading={warpBusy} onChange={toggleWarp} hideState />
            )}
          </span>
        </div>
      </div>

      <DnsCustomModal
        open={modalOpen}
        entry={editEntry}
        busy={busy}
        onSave={saveCustom}
        onClose={() => setModalOpen(false)}
      />
    </div>
  );
}
