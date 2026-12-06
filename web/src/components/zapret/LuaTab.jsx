import { useState, useEffect, useCallback, useRef } from 'react';
import { api } from '../../api';
import { useT } from '../../i18n';
import { useToast } from '../../context/ToastContext';
import { errorText } from '../../errors';
import { useConfirm } from '../ui/ConfirmDialog';
import Modal from '../ui/Modal';
import Spinner from '../ui/Spinner';
import { FileCode2, FolderOpen, Plus, ShieldCheck, Trash2 } from 'lucide-react';

// LuaTab — «Lua-списки» на вкладке Запрета (спека 06.12, R5). Список файлов
// каталога <zapret>/lua — GET /api/zapret/lua {available, files:[{name,size,
// modified,builtin}]}. Добавление пользовательского .lua (≤256 КБ) —
// POST /lua/add, удаление — POST /lua/remove (дистрибутивные защищены на
// бэкенде, кнопка скрыта), открыть папку — POST /lua/open.
// Подвкладка видна только на движке zapret2 ≥ 2.0.0 (гейт ZapretPage по
// status.zapret.lua.available); если бэк отдал available:false — заглушка.

const MAX_LUA_BYTES = 256 * 1024;
const LUA_NAME_RE = /\.lua$/i;

function sizeKb(size) {
  const n = Number(size);
  if (!isFinite(n) || n <= 0) return null;
  return Math.max(1, Math.round(n / 1024));
}

function modifiedText(raw) {
  if (!raw) return '';
  const d = new Date(raw);
  if (isNaN(d.getTime())) return '';
  return d.toLocaleDateString(undefined, { day: '2-digit', month: '2-digit', year: '2-digit' });
}

export default function LuaTab() {
  const showToast = useToast();
  const { t } = useT();
  const confirm = useConfirm();
  const [data, setData] = useState(null);
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState('');
  const [addOpen, setAddOpen] = useState(false);
  const [name, setName] = useState('');
  const [content, setContent] = useState('');
  const fileRef = useRef(null);

  const load = useCallback(async () => {
    const d = await api('GET', '/api/zapret/lua');
    if (d && !d.error) setData(d);
    setLoaded(true);
  }, []);

  useEffect(() => { load(); }, [load]);

  const openFolder = async () => {
    if (busy) return;
    setBusy('open');
    const r = await api('POST', '/api/zapret/lua/open');
    setBusy('');
    if (r && r.error) showToast(errorText(t, r.error), 'error');
  };

  const onPickFile = (e) => {
    const f = e.target.files && e.target.files[0];
    e.target.value = '';
    if (!f) return;
    if (!LUA_NAME_RE.test(f.name)) {
      showToast(t('zapret.lua.errName'), 'error');
      return;
    }
    if (f.size > MAX_LUA_BYTES) {
      showToast(t('zapret.lua.errBig'), 'error');
      return;
    }
    const rd = new FileReader();
    rd.onload = () => {
      setName(f.name);
      setContent(String(rd.result || ''));
    };
    rd.onerror = () => showToast(t('zapret.lua.errRead'), 'error');
    rd.readAsText(f);
  };

  const addSave = async () => {
    const n = name.trim();
    if (!n || !LUA_NAME_RE.test(n)) {
      showToast(t('zapret.lua.errName'), 'error');
      return;
    }
    if (!content) {
      showToast(t('zapret.lua.errEmpty'), 'error');
      return;
    }
    if (content.length > MAX_LUA_BYTES) {
      showToast(t('zapret.lua.errBig'), 'error');
      return;
    }
    setBusy('add');
    const r = await api('POST', '/api/zapret/lua/add', { name: n, content });
    setBusy('');
    if (r && r.error) {
      showToast(errorText(t, r.error), 'error');
      return;
    }
    setAddOpen(false);
    setName('');
    setContent('');
    showToast(t('zapret.lua.added'), 'success');
    load();
  };

  const removeFile = async (fileName) => {
    const ok = await confirm({
      title: t('zapret.lua.removeTitle'),
      message: t('zapret.lua.confirmRemove', { name: fileName }),
      variant: 'danger',
      confirmText: t('zapret.lua.remove'),
    });
    if (!ok) return;
    setBusy('remove:' + fileName);
    const r = await api('POST', '/api/zapret/lua/remove', { name: fileName });
    setBusy('');
    if (r && r.error) {
      showToast(errorText(t, r.error), 'error');
      return;
    }
    showToast(t('zapret.lua.removed'), 'success');
    load();
  };

  if (!loaded) {
    return (
      <div className="lua-wrap">
        <div className="lua-row skeleton skeleton-pulse"><div className="skeleton-line" style={{ width: '52%' }} /></div>
        <div className="lua-row skeleton skeleton-pulse"><div className="skeleton-line" style={{ width: '38%' }} /></div>
      </div>
    );
  }

  // Движок без lua-каталога (zapret1 / версия < 2.0.0) — честная заглушка.
  if (!data || data.available === false) {
    return (
      <div className="lua-wrap stagger">
        <div className="smrt-stub">
          <FileCode2 size={16} strokeWidth={2} />
          <div className="smrt-stub-text">
            <strong>{t('zapret.lua.unavailable')}</strong>
            <p>{t('zapret.lua.unavailableHint')}</p>
          </div>
        </div>
      </div>
    );
  }

  const files = Array.isArray(data.files) ? data.files : [];

  return (
    <div className="lua-wrap stagger">
      <div className="lua-head">
        <div className="lua-head-text">
          <strong>{t('zapret.lua.title')}</strong>
          <p>{t('zapret.lua.hint')}</p>
        </div>
        <div className="lua-head-actions">
          <button className="btn btn-sm" onClick={openFolder} disabled={!!busy}>
            {busy === 'open' ? <Spinner size={10} /> : <FolderOpen size={12} strokeWidth={2.2} />}
            {t('zapret.lua.open')}
          </button>
          <button className="btn btn-accent btn-sm" onClick={() => setAddOpen(true)}>
            <Plus size={12} strokeWidth={2.2} />
            {t('zapret.lua.add')}
          </button>
        </div>
      </div>

      <div className="lua-list">
        {files.length === 0 && (
          <div className="smrt-stub">
            <FileCode2 size={16} strokeWidth={2} />
            <div className="smrt-stub-text">
              <strong>{t('zapret.lua.empty')}</strong>
              <p>{t('zapret.lua.emptyHint')}</p>
            </div>
          </div>
        )}
        {files.map((f) => {
          const fn = String((f && f.name) || '');
          const builtin = f && f.builtin === true;
          const kb = sizeKb(f && f.size);
          const mod = modifiedText(f && f.modified);
          const removing = busy === 'remove:' + fn;
          return (
            <div className="lua-row" key={fn}>
              <FileCode2 size={13} strokeWidth={2} className="lua-row-ico" />
              <span className="lua-name mono">{fn}</span>
              {builtin && (
                <span className="lua-badge" data-tooltip={t('zapret.lua.builtInTip')}>
                  <ShieldCheck size={10} strokeWidth={2.2} />
                  {t('zapret.lua.builtIn')}
                </span>
              )}
              <span className="lua-meta mono">
                {kb != null && <span>{t('zapret.lua.kb', { n: kb })}</span>}
                {kb != null && mod && <span className="lua-meta-dot">·</span>}
                {mod && <span>{mod}</span>}
              </span>
              {!builtin && (
                <button
                  className="btn btn-sm lua-del"
                  onClick={() => removeFile(fn)}
                  disabled={!!busy}
                  data-tooltip={t('zapret.lua.remove')}
                  data-tooltip-pos="top"
                  aria-label={t('zapret.lua.remove')}
                >
                  {removing ? <Spinner size={10} /> : <Trash2 size={12} strokeWidth={2.2} />}
                </button>
              )}
            </div>
          );
        })}
      </div>

      <Modal
        open={addOpen}
        onClose={() => setAddOpen(false)}
        title={t('zapret.lua.addTitle')}
        icon={<Plus size={16} strokeWidth={2} />}
        tone="accent"
        size="sm"
        footer={(
          <button className="btn btn-accent btn-sm" onClick={addSave} disabled={!!busy}>
            {busy === 'add' ? <Spinner size={10} /> : <Plus size={12} strokeWidth={2.2} />}
            {t('zapret.lua.add')}
          </button>
        )}
      >
        <div className="lua-add-form">
          <label className="lua-field">
            <span className="lua-field-label">{t('zapret.lua.name')}</span>
            <input
              type="text"
              className="smrt-txt mono lua-name-input"
              value={name}
              placeholder={t('zapret.lua.namePh')}
              spellCheck={false}
              onChange={(e) => setName(e.target.value)}
            />
          </label>
          <button type="button" className="btn btn-sm" onClick={() => fileRef.current && fileRef.current.click()}>
            {t('zapret.lua.pick')}
          </button>
          <input ref={fileRef} type="file" accept=".lua,text/plain" className="lua-file" onChange={onPickFile} />
          <label className="lua-field">
            <span className="lua-field-label">{t('zapret.lua.content')}</span>
            <textarea
              className="lua-content mono"
              value={content}
              spellCheck={false}
              onChange={(e) => setContent(e.target.value)}
            />
          </label>
        </div>
      </Modal>
    </div>
  );
}
