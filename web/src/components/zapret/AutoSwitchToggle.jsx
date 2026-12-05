import { useState, useEffect, useRef } from 'react';
import { api, apiCall } from '../../api';
import { useT } from '../../i18n';
import { useToast } from '../../context/ToastContext';
import { Settings } from 'lucide-react';
import { useDebouncedSave } from '../../hooks/useDebouncedSave';
import useDelayedUnmount from '../../hooks/useDelayedUnmount';
import Switch from '../ui/Switch';
import { rangePct } from '../../utils';

export default function AutoSwitchToggle() {
  const showToast = useToast();
  const { t } = useT();
  const [enabled, setEnabled] = useState(false);
  const [busy, setBusy] = useState(false);
  const [threshold, setThreshold] = useState(50);
  const [showMenu, setShowMenu] = useState(false);
  const [asMenuRender, asMenuClosing] = useDelayedUnmount(showMenu, 200);
  const gearRef = useRef(null);
  const saveAutoSwitchConfig = useDebouncedSave('/api/zapret/autoswitch/config', 400);

  useEffect(() => {
    api('GET', '/api/zapret/autoswitch/status').then(d => {
      if (d) {
        setEnabled(d.enabled);
        setThreshold(d.threshold || 50);
      }
    });
  }, []);

  useEffect(() => {
    if (!showMenu) return;
    const handleClick = (e) => {
      if (gearRef.current && !gearRef.current.contains(e.target)) setShowMenu(false);
    };
    document.addEventListener('mousedown', handleClick);
    return () => document.removeEventListener('mousedown', handleClick);
  }, [showMenu]);

  const toggle = async () => {
    if (busy) return;
    const next = !enabled;
    setEnabled(next);
    setBusy(true);
    const ok = await apiCall(() => api('POST', '/api/zapret/autoswitch/toggle', { enabled: next }), next ? t('zapret.autoSwitchEnabled') : t('zapret.autoSwitchDisabled'), showToast);
    setBusy(false);
    if (!ok) setEnabled(!next);
  };

  const saveThreshold = (val) => {
    setThreshold(val);
    saveAutoSwitchConfig({ threshold: val });
  };

  return (
    <div className="zp-autoswitch">
      <Switch checked={enabled} onChange={toggle} loading={busy} label={t('zapret.autoSwitch')} hideState />
      <div className="zp-autoswitch-gear" ref={gearRef}>
        <button className="zp-gear-btn" onClick={() => setShowMenu(!showMenu)}>
          <Settings size={14} />
        </button>
        {asMenuRender && (
          <div className={'zp-autoswitch-menu' + (asMenuClosing ? ' is-closing' : '')}>
            <div className="zp-autoswitch-menu-header">{t('zapret.autoSwitch')}</div>
            <div className="zp-autoswitch-menu-row">
              <div className="zp-autoswitch-menu-label-row">
                <span className="zp-autoswitch-menu-label">{t('zapret.autoSwitchThreshold')}</span>
                <span className="zp-autoswitch-menu-val">{threshold}%</span>
              </div>
              <input type="range" min="50" max="80" step="5" value={threshold}
                onChange={e => saveThreshold(parseInt(e.target.value))}
                className="slider-ui"
                style={{ '--val': rangePct(threshold, 50, 80) + '%' }} />
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
