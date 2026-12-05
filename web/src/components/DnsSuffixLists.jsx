import { useState, useEffect } from 'react';
import { api } from '../api';
import { useT } from '../i18n';
import { useToast } from '../context/ToastContext';
import { errorText } from '../errors';
import { ListFilter, RotateCcw, Trash2 } from 'lucide-react';
import { DEFAULT_SUFFIXES, isValidSuffix, suffixEntries } from './dnsSuffixes';

// DnsSuffixLists — подвкладка «Списки» вкладки DNS: суффикс-лист антиподмены
// вместо прежней модалки (фидбек 04.12). Список доменов с источником каждого
// (встроенный/сервер/ручной — поле source придёт от бэкенда, строки конфига
// читаются как ручные), удаление только ручных, добавление строкой ввода,
// «Встроенный список» возвращает дефолтный набор. Сохранение — явным POST
// dns_antipoison_suffixes в /api/config (валидация домена), оптимистично:
// локальный draft сразу, ошибка откатывает к конфигу.

export default function DnsSuffixLists({ cfg, onApplied }) {
  const showToast = useToast();
  const { t } = useT();

  const [draft, setDraft] = useState(null);
  const [input, setInput] = useState('');
  const [saving, setSaving] = useState(false);

  useEffect(() => { setDraft(null); }, [cfg?.antipoison_suffixes]);

  const entries = draft ?? suffixEntries(cfg);
  const values = entries.map((e) => e.value);

  const inputNorm = input.trim().toLowerCase();
  const inputInvalid = inputNorm.length > 0 && !isValidSuffix(inputNorm);
  const inputDup = inputNorm.length > 0 && values.includes(inputNorm);
  const srcKey = (s) => 'dns.antipoison.source' + (s === 'builtin' ? 'Builtin' : s === 'server' ? 'Server' : 'Manual');

  const saveList = async (next) => {
    if (saving) return;
    setSaving(true);
    setDraft(next);
    const r = await api('POST', '/api/config', { dns_antipoison_suffixes: next.map((e) => e.value) });
    setSaving(false);
    if (r && r.error) {
      showToast(errorText(t, r.error), 'error');
      setDraft(null);
      return;
    }
    showToast(t('dns.antipoison.saved'), 'success');
    setInput('');
    if (onApplied) onApplied();
  };

  const addSuffix = () => {
    if (saving || inputInvalid || inputDup || !inputNorm) return;
    saveList([...entries, { value: inputNorm, source: 'manual' }]);
  };

  const removeSuffix = (value) => {
    if (saving) return;
    saveList(entries.filter((e) => e.value !== value));
  };

  const resetBuiltin = () => {
    if (saving) return;
    saveList(DEFAULT_SUFFIXES.map((v) => ({ value: v, source: 'builtin' })));
  };

  const note = inputInvalid
    ? t('dns.antipoison.invalidOne')
    : inputDup
      ? t('dns.antipoison.duplicate')
      : '';

  return (
    <div className="section dns-section dns-lists">
      <div className="dns-section-head">
        <ListFilter size={14} strokeWidth={2} />
        <span className="section-title" data-tooltip={t('dns.antipoison.tip')} data-tooltip-pos="bottom">
          {t('dns.antipoison.editorTitle')}
        </span>
        <span className="dns-head-actions">
          <span className="dns-lists-count mono">{t('dns.antipoison.countLabel', { n: entries.length })}</span>
          <button
            className="btn btn-sm"
            onClick={resetBuiltin}
            disabled={saving}
            data-tooltip={t('dns.antipoison.editorResetTip')}
            data-tooltip-pos="bottom"
          >
            <RotateCcw size={12} strokeWidth={2.2} />
            {t('dns.antipoison.editorReset')}
          </button>
        </span>
      </div>
      <p className="dns-section-sub">{t('dns.antipoison.editorHint')}</p>

      <div className="dns-lists-add">
        <input
          className={'form-input mono dns-lists-input' + (inputInvalid ? ' invalid' : '')}
          value={input}
          onChange={(e) => setInput(e.target.value)}
          onKeyDown={(e) => { if (e.key === 'Enter') addSuffix(); }}
          placeholder={t('dns.antipoison.addPlaceholder')}
          spellCheck={false}
          aria-label={t('dns.add')}
        />
        <button className="btn btn-sm btn-accent" onClick={addSuffix} disabled={saving || !inputNorm || inputInvalid || inputDup}>
          {t('dns.add')}
        </button>
        {note && <span className="dns-ap-note err dns-lists-note">{note}</span>}
      </div>

      <div className="dns-lists-body">
        {entries.map((e) => (
          <div key={e.value} className="dns-prow dns-lists-row">
            <span className="dns-lists-domain mono">{e.value}</span>
            <span className={'dns-lists-src ' + e.source} data-tooltip={t('dns.antipoison.sourceTip')} data-tooltip-pos="top">
              {t(srcKey(e.source))}
            </span>
            <button
              className="dns-row-del"
              aria-label={t('common.delete')}
              disabled={saving || e.source !== 'manual'}
              onClick={() => removeSuffix(e.value)}
              data-tooltip={e.source !== 'manual' ? t('dns.antipoison.delLockedTip') : undefined}
              data-tooltip-pos="top"
            >
              <Trash2 size={13} strokeWidth={2} />
            </button>
          </div>
        ))}
        {entries.length === 0 && <div className="dns-empty">{t('dns.antipoison.empty')}</div>}
      </div>
    </div>
  );
}
