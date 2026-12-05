import { useState, useEffect } from 'react';
import Modal from './ui/Modal';
import { useT } from '../i18n';
import { isValidDnsIp } from '../utils';
import { PenLine } from 'lucide-react';

const emptyForm = { name: '', type: 'plain', primary: '', secondary: '', doh: '' };

// DnsCustomModal — создание/редактирование пользовательской DNS-записи:
// имя, тип соединения (plain — IP-адреса, DoT — host[:port], DoH — шаблон
// URL) и адреса. Типы DoT/DoH обслуживаются локальным резолвером приложения,
// поэтому в адресах допустимы домены и IPv6 (не только IPv4).
const DOT_RE = /^[a-zа-яё0-9._-]+(:\d{1,5})?$/i;
const DOH_RE = /^https?:\/\/\S+\/?\S*$/i;

export default function DnsCustomModal({ open, entry, busy, onSave, onClose }) {
  const { t } = useT();
  const [form, setForm] = useState(emptyForm);
  const [errs, setErrs] = useState({});

  useEffect(() => {
    if (!open) return;
    setErrs({});
    setForm(entry ? {
      name: entry.name || '',
      type: entry.type || 'plain',
      primary: entry.primary || '',
      secondary: entry.secondary || '',
      doh: entry.doh || '',
    } : { ...emptyForm });
  }, [open, entry]);

  const set = (k, v) => setForm((f) => ({ ...f, [k]: v }));

  const validAddr = (typ, addr) => {
    const a = addr.trim();
    if (!a) return false;
    if (typ === 'plain') return isValidDnsIp(a); // любой семье — v4 и v6
    if (typ === 'dot') return DOT_RE.test(a);
    return DOH_RE.test(a); // doh
  };

  const submit = () => {
    const e = {};
    if (!form.name.trim()) e.name = true;
    const typ = form.type || 'plain';
    if (!validAddr(typ, form.primary)) e.primary = true;
    if (typ !== 'doh' && form.secondary.trim() && !validAddr(typ, form.secondary)) e.secondary = true;
    // doh-шаблон поверх plain/dot-записи — необязательный второй путь
    if (typ !== 'doh' && form.doh.trim() && !DOH_RE.test(form.doh.trim())) e.doh = true;
    setErrs(e);
    if (Object.keys(e).length > 0) return;
    onSave({
      id: entry?.id || '',
      name: form.name.trim(),
      type: typ,
      primary: form.primary.trim(),
      secondary: typ !== 'doh' ? form.secondary.trim() : '',
      doh: typ !== 'doh' && form.doh.trim() ? form.doh.trim() : '',
      enable: entry ? !!entry.enabled : false,
    });
  };

  const isDoh = (form.type || 'plain') === 'doh';
  const addrPh = isDoh ? t('dns.primaryDohPh') : (form.type === 'dot' ? t('dns.primaryDotPh') : t('dns.primaryPh'));

  return (
    <Modal
      open={open}
      title={t(entry ? 'dns.customEdit' : 'dns.customAdd')}
      icon={<PenLine size={16} strokeWidth={2} />}
      onClose={onClose}
      footer={
        <>
          <button className="btn btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
          <button className="btn btn-accent" onClick={submit} disabled={busy}>{t('common.save')}</button>
        </>
      }
    >
      <div className="dns-form">
        <label className="dns-form-field">
          <span className="dns-form-label">{t('dns.nameLabel')}</span>
          <input
            className={'form-input' + (errs.name ? ' invalid' : '')}
            value={form.name}
            placeholder={t('dns.namePh')}
            maxLength={40}
            spellCheck={false}
            onChange={(e) => set('name', e.target.value)}
          />
        </label>
        <label className="dns-form-field">
          <span className="dns-form-label">{t('dns.typeLabel')}</span>
          <select
            className="form-input"
            value={form.type || 'plain'}
            onChange={(e) => set('type', e.target.value)}
          >
            <option value="plain">{t('dns.typePlain')}</option>
            <option value="dot">{t('dns.typeDot')}</option>
            <option value="doh">{t('dns.typeDoh')}</option>
          </select>
          <span className="dns-form-hint">{t('dns.typeHint')}</span>
        </label>
        <label className="dns-form-field">
          <span className="dns-form-label">{t('dns.primaryLabel')}</span>
          <input
            className={'form-input mono' + (errs.primary ? ' invalid' : '')}
            value={form.primary}
            placeholder={addrPh}
            spellCheck={false}
            onChange={(e) => set('primary', e.target.value)}
          />
        </label>
        {!isDoh && (
          <label className="dns-form-field">
            <span className="dns-form-label">{t('dns.secondaryLabel')}</span>
            <input
              className={'form-input mono' + (errs.secondary ? ' invalid' : '')}
              value={form.secondary}
              placeholder={addrPh}
              spellCheck={false}
              onChange={(e) => set('secondary', e.target.value)}
            />
            <span className="dns-form-hint">{t('dns.addrHint')}</span>
          </label>
        )}
        {!isDoh && (
          <label className="dns-form-field">
            <span className="dns-form-label">{t('dns.dohLabel')}</span>
            <input
              className={'form-input mono' + (errs.doh ? ' invalid' : '')}
              value={form.doh}
              placeholder={t('dns.dohPh')}
              spellCheck={false}
              onChange={(e) => set('doh', e.target.value)}
            />
            <span className="dns-form-hint">{t('dns.dohExtraHint')}</span>
          </label>
        )}
      </div>
    </Modal>
  );
}
