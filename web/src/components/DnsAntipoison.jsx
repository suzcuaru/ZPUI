import { useState, useEffect } from 'react';
import { useT } from '../i18n';
import { useDebouncedSave } from '../hooks/useDebouncedSave';
import { ShieldAlert } from 'lucide-react';
import Switch from './ui/Switch';
import Select from './ui/Select';
import { suffixEntries } from './dnsSuffixes';

// DnsAntipoison — строка «Защита от подмены DNS»: селектор режима (выкл /
// ждать DoH при NXDOMAIN / суффикс-список DoH / прогрев + большое окно),
// тумблер суффикс-листа и счётчик-ссылка на подвкладку «Списки» (там живёт
// редактор доменов — модалка убрана, спека 04.12 §3). Значения — config-поля
// dns_antipoison* через useDebouncedSave('/api/config').

export default function DnsAntipoison({ cfg, onOpenLists }) {
  const { t } = useT();
  const save = useDebouncedSave('/api/config', 400);

  // Оптимистичное состояние: конфиг приходит поллингом раз в 12с — селектор
  // и тумблер не должны «откатываться» между кликом и свежим конфигом.
  const [modeLocal, setModeLocal] = useState(null);
  const [suffixLocal, setSuffixLocal] = useState(null);

  useEffect(() => { setModeLocal(null); }, [cfg?.antipoison]);
  useEffect(() => { setSuffixLocal(null); }, [cfg?.antipoison_suffix_enabled]);

  const mode = modeLocal ?? cfg?.antipoison ?? 'nxdomain_wait';
  const suffixOn = suffixLocal ?? cfg?.antipoison_suffix_enabled === true;
  const suffixCount = suffixEntries(cfg).length;

  const modeItems = [
    { id: 'off', label: t('dns.antipoison.modeOff'), tooltip: t('dns.antipoison.modeOffTip') },
    { id: 'nxdomain_wait', label: t('dns.antipoison.modeNx'), tooltip: t('dns.antipoison.modeNxTip') },
    { id: 'suffix_doh', label: t('dns.antipoison.modeSuffix'), tooltip: t('dns.antipoison.modeSuffixTip') },
    { id: 'warm_grace', label: t('dns.antipoison.modeWarm'), tooltip: t('dns.antipoison.modeWarmTip') },
  ];
  const modeTip = t('dns.antipoison.mode' + (mode === 'off' ? 'Off' : mode === 'nxdomain_wait' ? 'Nx' : mode === 'suffix_doh' ? 'Suffix' : 'Warm') + 'Tip');

  const setMode = (m) => {
    setModeLocal(m);
    save({ dns_antipoison: m });
  };

  const toggleSuffix = (v) => {
    setSuffixLocal(v);
    save({ dns_antipoison_suffixes_enabled: v });
  };

  return (
    <div className="section dns-section dns-antipoison">
      <div className="dns-antipoison-row">
        <ShieldAlert size={14} strokeWidth={2} className="dns-warp-ico" />
        <span className="dns-antipoison-title" data-tooltip={t('dns.antipoison.tip')} data-tooltip-pos="bottom">
          {t('dns.antipoison.title')}
        </span>
        <span className="dns-summary-sep" />
        <span className="dns-antipoison-mode" data-tooltip={modeTip} data-tooltip-pos="bottom">
          <Select items={modeItems} value={mode} onChange={setMode} ariaLabel={t('dns.antipoison.title')} />
        </span>
        <span className="dns-summary-sep" />
        <span
          className="dns-antipoison-suffix"
          data-tooltip={t('dns.antipoison.suffixToggleTip')}
          data-tooltip-pos="bottom"
        >
          <Switch size="sm" checked={suffixOn} onChange={toggleSuffix} hideState />
          <span className="dns-antipoison-suffix-label">{t('dns.antipoison.suffixToggle')}</span>
        </span>
        <button
          className="dns-antipoison-count mono"
          onClick={onOpenLists}
          disabled={!onOpenLists}
          data-tooltip={t('dns.antipoison.countLinkTip')}
          data-tooltip-pos="bottom"
        >
          {t('dns.antipoison.countLabel', { n: suffixCount })}
        </button>
      </div>
    </div>
  );
}
