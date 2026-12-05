import { useState, useCallback } from 'react';
import { api, apiCall } from '../../api';
import { useT } from '../../i18n';
import { useToast } from '../../context/ToastContext';
import { usePolling } from '../../hooks/usePolling';
import { Gamepad2, SlidersHorizontal, Shield, Gauge } from 'lucide-react';
import Modal from '../ui/Modal';
import { formatDateSafe } from '../../utils';

export default function FiltersPanel() {
  const showToast = useToast();
  const { t } = useT();
  const [gameFilter, setGameFilter] = useState('disabled');
  const [gameBadge, setGameBadge] = useState(false);
  const [ipset, setIpset] = useState({ status: 'loaded' });
  const [gameRefusal, setGameRefusal] = useState(null); // {current, strategies}
  const [portsOpen, setPortsOpen] = useState(false);
  const [ports, setPorts] = useState({ tcp: '', udp: '' });
  const [strategyPorts, setStrategyPorts] = useState(null); // {tcp, udp} лучшей стратегии
  const [gameOpt, setGameOpt] = useState(null); // {applied, interfaces, with_tweaks, throttling_off}

  const loadFilters = useCallback(async () => {
    const gf = await api('GET', '/api/zapret/game-filter');
    if (gf) {
      setGameFilter(gf.mode || 'disabled');
      setGameBadge(!!gf.game_badge);
      if (gf.strategy_gf_tcp || gf.strategy_gf_udp) {
        setStrategyPorts({ tcp: gf.strategy_gf_tcp || '', udp: gf.strategy_gf_udp || '' });
      } else {
        setStrategyPorts(null);
      }
    }
    const p = await api('GET', '/api/zapret/game-filter/ports');
    if (p) setPorts({ tcp: p.tcp_ports || '', udp: p.udp_ports || '' });
    const ip = await api('GET', '/api/zapret/ipset-status');
    if (ip) setIpset(ip);
    const go = await api('GET', '/api/game-optimize');
    if (go && !go.error) setGameOpt(go);
  }, []);

  // Полоса теперь постоянная (обе подвкладки Запрета) — состояния (режим
  // фильтра, ipset, оптимизация) обновляются мягким поллингом; скрытая
  // вкладка/окно его не будят (usePolling).
  usePolling(loadFilters, 15000);

  const handleGameOpt = async () => {
    const next = !(gameOpt && gameOpt.applied);
    const res = await api('POST', '/api/game-optimize', { enabled: next });
    if (res?.error) {
      showToast(typeof res.error === 'string' ? res.error : t('common.error'), 'error');
      return;
    }
    setGameOpt(res);
    showToast(next ? t('zapret.gameOptOn') : t('zapret.gameOptOff'), 'success');
  };

  const savePorts = async () => {
    const res = await api('POST', '/api/zapret/game-filter/ports', { tcp_ports: ports.tcp.trim(), udp_ports: ports.udp.trim() });
    if (res?.error) {
      showToast(t('zapret.portsInvalid'), 'error');
      return;
    }
    showToast(t('zapret.portsSaved'), 'success');
    setPortsOpen(false);
    loadFilters();
  };

  const handleGameFilter = async (mode, force = false) => {
    const res = await api('POST', '/api/zapret/game-filter', { mode, force });
    if (res?.error) {
      showToast(typeof res.error === 'string' ? res.error : t('common.error'), 'error');
      loadFilters();
      return;
    }
    if (res?.warning === 'game_no_badge') {
      // Текущая стратегия без игрового балла: предупреждаем и предлагаем
      // либо игровую стратегию, либо принудительное включение.
      setGameRefusal({ current: res.current || '', strategies: res.game_strategies || [], mode });
      loadFilters();
      return;
    }
    if (force) showToast(t('zapret.gameForcedToast'), 'warning');
    setGameFilter(mode);
    const gf = await api('GET', '/api/zapret/game-filter');
    if (gf) setGameBadge(!!gf.game_badge);
  };

  const applyGameStrategy = async (filename) => {
    const ok = await apiCall(() => api('POST', '/api/zapret/set-strategy', { filename }), t('zapret.strategyApplied'), showToast);
    if (ok) {
      setGameRefusal(null);
      await apiCall(() => api('POST', '/api/zapret/game-filter', { mode: 'all' }), null, showToast);
      loadFilters();
      setTimeout(() => { api('GET', '/api/resource-status/refresh'); }, 2500);
    }
  };

  const handleIpsetMode = async (mode) => {
    await apiCall(() => api('POST', '/api/zapret/ipset-toggle', { mode }), null, showToast);
    loadFilters();
  };

  return (
    <div className="zp-filter-bar">
      <span className="zp-filter-bar-label" data-tooltip={t('zapret.gameFilterTip')} data-tooltip-pos="top-left">
        <Gamepad2 size={12} />
        {t('zapret.gameFilter')}
      </span>
      <div className="zp-filter-bar-pills">
        {[
          { v: 'disabled', l: t('zapret.off') },
          { v: 'all', l: t('zapret.filterAll') },
          { v: 'tcp', l: t('zapret.filterTcp') },
          { v: 'udp', l: t('zapret.filterUdp') },
        ].map(o => (
          <button key={o.v} className={'flt2-pill' + (gameFilter === o.v ? ' active' : '')} onClick={() => handleGameFilter(o.v)}>
            {o.l}
          </button>
        ))}
        <button
          className="flt2-pill"
          data-tooltip={t('zapret.gamePortsTip')}
          data-tooltip-pos="top-left"
          onClick={() => setPortsOpen(true)}
        >
          <SlidersHorizontal size={11} strokeWidth={2.2} />
          {t('zapret.gamePortsBtn')}
        </button>
        <button
          className={'flt2-pill' + (gameOpt?.applied ? ' active' : '')}
          data-tooltip={t('zapret.gameOptTip')}
          data-tooltip-pos="top-left"
          onClick={handleGameOpt}
        >
          <Gauge size={11} strokeWidth={2.2} />
          {t('zapret.gameOptLabel')}
        </button>
      </div>

      <Modal
        open={portsOpen}
        onClose={() => setPortsOpen(false)}
        title={t('zapret.gamePortsTitle')}
        icon={<SlidersHorizontal size={18} strokeWidth={2} />}
        footer={(
          <>
            <button className="btn btn-ghost btn-sm" onClick={() => setPortsOpen(false)}>{t('common.cancel')}</button>
            <button className="btn btn-accent btn-sm" onClick={savePorts}>{t('common.save')}</button>
          </>
        )}
      >
        <div className="game-ports">
          <p className="game-ports-hint">{t('zapret.gamePortsHint')}</p>
          <label className="game-ports-field">
            <span>TCP</span>
            <input
              className="form-input"
              placeholder="1024-65535"
              value={ports.tcp}
              onChange={e => setPorts(p => ({ ...p, tcp: e.target.value }))}
            />
          </label>
          <label className="game-ports-field">
            <span>UDP</span>
            <input
              className="form-input"
              placeholder="1024-65535"
              value={ports.udp}
              onChange={e => setPorts(p => ({ ...p, udp: e.target.value }))}
            />
          </label>
          <div className="game-ports-actions">
            <button className="btn btn-ghost btn-sm" onClick={() => setPorts(p => ({ ...p, tcp: '1024-1934,1936-65535', udp: '1024-1934,1936-65535' }))}>
              {t('zapret.gamePortsNoRtmp')}
            </button>
            <button className="btn btn-ghost btn-sm" onClick={() => setPorts(p => ({ ...p, tcp: '', udp: '' }))}>
              {t('zapret.gamePortsReset')}
            </button>
          </div>
          {strategyPorts && (
            <p className="game-ports-strategy">
              {t('zapret.gamePortsStrategy', { ports: strategyPorts.tcp === strategyPorts.udp ? strategyPorts.tcp : `TCP ${strategyPorts.tcp}, UDP ${strategyPorts.udp}` })}
            </p>
          )}
        </div>
      </Modal>

      <span className="zp-filter-bar-sep" />

      <span className="zp-filter-bar-label" data-tooltip={t('zapret.ipsetTip')}>
        <Shield size={12} />
        {t('zapret.ipsetFilter')}
      </span>
      <div className="zp-filter-bar-pills">
        {[
          { v: 'loaded', l: t('zapret.ipsetModeLoaded') },
          { v: 'none', l: t('zapret.ipsetModeNone') },
          { v: 'any', l: t('zapret.ipsetModeAny') },
        ].map(o => (
          <button key={o.v} className={'flt2-pill' + (ipset.status === o.v ? ' active' : '')} onClick={() => handleIpsetMode(o.v)}>
            {o.l}
          </button>
        ))}
      </div>
      {/* Статистика всегда по реальному списку: режим ipset живёт в конфиге
          и список больше не затирает */}
      <span className="zp-filter-ipset-stats" data-tooltip={t('zapret.ipsetStatsTip')} data-tooltip-pos="top">
        {ipset.entries ?? 0} IP{ipset.invalid > 0 ? ` · ⚠ ${ipset.invalid}` : ''}
        {ipset.updated_at ? ` · ${t('zapret.ipsetUpdatedAt', { date: formatDateSafe(ipset.updated_at, { seconds: true }) })}`
          : typeof ipset.age_days === 'number' && ipset.age_days > 0 ? ` · ${ipset.age_days} ${t('zapret.ipsetAgeDays')}` : ''}
      </span>

      <span className="zp-filter-bar-sep" />

      <Modal
        open={!!gameRefusal}
        onClose={() => setGameRefusal(null)}
        title={t('zapret.gameRefusalTitle')}
        icon={<Gamepad2 size={18} strokeWidth={2} />}
        tone="warning"
        footer={(
          <>
            <button className="btn btn-ghost btn-sm" onClick={() => setGameRefusal(null)}>{t('common.cancel')}</button>
            <button className="btn btn-accent btn-sm" onClick={() => handleGameFilter(gameRefusal?.mode || 'all', true)}>
              {t('zapret.gameForceBtn')}
            </button>
          </>
        )}
      >
        <div className="game-refusal">
          <p className="game-refusal-text">
            {t('zapret.gameRefusalText', { strategy: (gameRefusal?.current || '').replace('.bat', '') })}
          </p>
          {gameRefusal?.strategies?.length > 0 ? (
            <>
              <div className="game-refusal-sub">{t('zapret.gameRefusalList')}</div>
              <div className="game-refusal-list">
                {gameRefusal.strategies.map(g => (
                  <button key={g.strategy} className="game-refusal-item" onClick={() => applyGameStrategy(g.strategy)}>
                    <span className="game-refusal-name"><Gamepad2 size={12} strokeWidth={2.2} />{g.strategy.replace('.bat', '')}</span>
                    <span className="game-refusal-score mono">{Math.round(g.score)}</span>
                  </button>
                ))}
              </div>
              <div className="game-refusal-hint">{t('zapret.gameRefusalHint')}</div>
            </>
          ) : (
            <div className="game-refusal-hint">{t('zapret.gameRefusalNone')}</div>
          )}
        </div>
      </Modal>
    </div>
  );
}
