import { useState, useEffect } from 'react';
import { api, apiCall } from '../../api';
import { errorText } from '../../errors';
import { useT } from '../../i18n';
import { useToast } from '../../context/ToastContext';
import { RefreshCw, CloudUpload } from 'lucide-react';
import Switch from '../ui/Switch';
import Spinner from '../ui/Spinner';
import { formatSyncTime } from '../../utils';

export default function ListsTab() {
  const showToast = useToast();
  const { t } = useT();
  const [lists, setLists] = useState([]);
  const [selected, setSelected] = useState(null);
  const [content, setContent] = useState('');
  const [saving, setSaving] = useState(false);
  const [skipRes, setSkipRes] = useState('');
  const [skipSys, setSkipSys] = useState(null);
  // Статус синхронизации скип-листа с сервером (секция data.exclusions
  // из GET /api/sync/info): last_ok — время последней отправки; без него
  // (и при включённом канале) — ещё ни разу не отправлялся.
  const [skipSync, setSkipSync] = useState(null);
  // Авто-добавление мёртвых доменов (NXDOMAIN) в skip-resources.txt —
  // по умолчанию выключено в конфиге.
  const [autoSkip, setAutoSkip] = useState(false);
  const [autoSkipBusy, setAutoSkipBusy] = useState(false);
  // Принудительное обновление системных списков с сервера.
  const [sysRefreshing, setSysRefreshing] = useState(false);

  useEffect(() => { loadLists(); loadSkipRes(); loadSkipSync(); loadAutoSkip(); }, []);

  const loadAutoSkip = async () => {
    const c = await api('GET', '/api/config');
    if (c && !c.error) setAutoSkip(!!c.auto_skip_dead_domains);
  };

  const handleAutoSkip = async (v) => {
    if (autoSkipBusy) return;
    const prev = autoSkip;
    setAutoSkip(v);
    setAutoSkipBusy(true);
    const r = await api('POST', '/api/config', { auto_skip_dead_domains: v });
    setAutoSkipBusy(false);
    if (r && r.error) {
      setAutoSkip(prev);
      showToast(typeof r.error === 'string' ? r.error : t('common.error'), 'error');
    }
  };

  const loadLists = async () => {
    const d = await api('GET', '/api/zapret/lists');
    if (d) {
      setLists(d.lists || []);
      const firstEditable = (d.lists || []).find(l => l.editable);
      if (firstEditable) {
        setSelected(firstEditable.name);
        setContent(firstEditable.lines.join('\n'));
      }
    }
  };

  const loadSkipRes = async () => {
    const d = await api('GET', '/api/zapret/skip-resources');
    if (d && d.content != null) {
      setSkipRes(d.content);
      // system — системный скип-лист (read-only); на старом бэкенде поля нет,
      // тогда блок просто не рисуется.
      if (d.system) setSkipSys(d.system);
    }
  };

  const loadSkipSync = async () => {
    const d = await api('GET', '/api/sync/info');
    if (!d || d.error) { setSkipSync(null); return; }
    // Канал выключен (или не авторизован) — отправки не будет, плашка не нужна.
    if (d.enabled === false) { setSkipSync({ active: false }); return; }
    const sec = (d.sections || []).find((s) => s && s.op === 'data.exclusions');
    // Секции нет (старый бэкенд) — молча скрываем, ничего не выдумываем.
    if (!sec) { setSkipSync(null); return; }
    setSkipSync({ active: true, sentAt: sec.last_ok || '' });
  };

  const refreshSysLists = async () => {
    if (sysRefreshing) return;
    setSysRefreshing(true);
    const r = await api('POST', '/api/lists/refresh', {});
    setSysRefreshing(false);
    if (r && r.error) {
      showToast(errorText(t, r.error), 'error');
    } else {
      showToast(t('common.listsRefreshed'), 'success');
    }
    loadLists();
    loadSkipRes();
    loadSkipSync();
  };

  const handleSelect = (name) => {
    setSelected(name);
    if (name === '__skip_resources__') {
      setContent(skipRes);
    } else if (name === '__skip_system__') {
      setContent(sysLines.join('\n'));
    } else {
      const list = lists.find(l => l.name === name);
      if (list) setContent(list.lines.join('\n'));
    }
  };

  const handleSave = async () => {
    if (!selected) return;
    setSaving(true);
    if (selected === '__skip_resources__') {
      setSkipRes(content);
      await apiCall(() => api('POST', '/api/zapret/skip-resources/save', { content }), t('zapret.skipResSaved'), showToast);
      // После сохранения статус отправки мог измениться (on_change-секция).
      loadSkipSync();
    } else {
      await apiCall(() => api('POST', '/api/zapret/lists/save', { name: selected, content }), t('zapret.listSaved'), showToast);
      loadLists();
    }
    setSaving(false);
  };

  const editableLists = lists.filter(l => l.editable);
  const readonlyLists = lists.filter(l => !l.editable);
  const selectedReadonly = !!selected && !String(selected).startsWith('__') && readonlyLists.some(l => l.name === selected);
  const skipResCount = skipRes ? skipRes.split('\n').filter(l => l.trim()).length : 0;
  const sysLines = skipSys && Array.isArray(skipSys.lines) ? skipSys.lines : [];
  const sysCount = typeof skipSys?.count === 'number' ? skipSys.count : sysLines.length;

  return (
    <div className="zp-lists-tab">
      <div className="lists-2col">
      <div className="lists-left">
        <div className="section lists-list-section">
          <div className="section-title">{t('zapret.userLists')}</div>
          <div className="lists-user-scroll">
            {editableLists.map(l => (
              <button key={l.name} className={'strat-item compact' + (selected === l.name ? ' active' : '')} onClick={() => handleSelect(l.name)}>
                <span className="strat-name">{l.name}</span>
                <span className="strat-badge">{l.count}</span>
              </button>
            ))}
            <button className={'strat-item compact' + (selected === '__skip_resources__' ? ' active' : '')} onClick={() => handleSelect('__skip_resources__')}>
              <span className="strat-name">{t('zapret.skipResourcesTitle')}</span>
              <span className="strat-badge">{skipResCount}</span>
            </button>
          </div>
        </div>

        {(readonlyLists.length > 0 || skipSys) && (
          <div className="section lists-sys-section">
            <div className="lists-sys-head">
              <div className="section-title">{t('zapret.systemLists')}</div>
              <button
                className="refresh-icon-btn"
                aria-label={t('common.refresh')}
                onClick={refreshSysLists}
                disabled={sysRefreshing}
              >
                {sysRefreshing ? <Spinner size={12} /> : <RefreshCw size={12} strokeWidth={2} />}
              </button>
            </div>
            <div className="lists-sys-scroll">
              {skipSys && (
                <button
                  className={'strat-item compact' + (selected === '__skip_system__' ? ' active' : '')}
                  onClick={() => handleSelect('__skip_system__')}
                  data-tooltip={t('zapret.skipSysTip')}
                >
                  <span className="strat-name">{t('zapret.skipSysTitle')}</span>
                  <span className="strat-badge">{sysCount}</span>
                </button>
              )}
              {readonlyLists.length > 0 && (
                <div className="lists-sys-grid">
                  {readonlyLists.map(l => (
                    <button
                      key={l.name}
                      className={'strat-item compact' + (selected === l.name ? ' active' : '')}
                      onClick={() => handleSelect(l.name)}
                    >
                      <span className="strat-name">{l.name}</span>
                      <span className="strat-badge">{l.version > 0 ? `v${l.version} · ` : ''}{l.count}</span>
                    </button>
                  ))}
                </div>
              )}
            </div>
          </div>
        )}
      </div>

      <div className="section lists-editor-section">
        <div className="set-section-title">
          <div className="section-title">
            {selected === '__skip_resources__' ? t('zapret.skipResourcesTitle')
              : selected === '__skip_system__' ? t('zapret.skipSysTitle')
                : selected ? selected : t('zapret.editorTitle')}
          </div>
          {selected === '__skip_system__' && skipSys?.version > 0 && (
            <span
              className="lists-sys-count"
              data-tooltip={skipSys?.last_error ? t('zapret.skipSysSyncError', { error: skipSys.last_error }) : t('zapret.skipSysMetaTip')}
            >
              v{skipSys.version}{skipSys.synced_at ? ` · ${t('zapret.skipSysSynced', { date: formatSyncTime(skipSys.synced_at) })}` : ''}
            </span>
          )}
          {selected === '__skip_system__' && skipSys?.last_error && (
            <div className="lists-sys-err" data-tooltip={skipSys.last_error}>
              {t('zapret.skipSysSyncErrorShort')}
            </div>
          )}
        </div>
        {selected === '__skip_resources__' && (
          <div className="zp-skip-desc">{t('zapret.skipResourcesDesc')}</div>
        )}
        {selected === '__skip_resources__' && (
          <div className="zp-skip-auto" data-tooltip={t('zapret.autoSkipTip')} data-tooltip-pos="top-left">
            <Switch
              checked={autoSkip}
              onChange={handleAutoSkip}
              loading={autoSkipBusy}
              label={t('zapret.autoSkipLabel')}
            />
          </div>
        )}
        {selected === '__skip_resources__' && skipSync && skipSync.active && (
          <div className={'lists-sync-note' + (skipSync.sentAt ? '' : ' wait')}>
            <CloudUpload size={12} strokeWidth={2} />
            {skipSync.sentAt
              ? t('zapret.skipSyncSent', { time: formatSyncTime(skipSync.sentAt) })
              : t('zapret.skipSyncPending')}
          </div>
        )}
        {selected && selected !== '__skip_resources__' && selected !== '__skip_system__' && (
          <div className="zp-lists-hint">{t('zapret.listsSyntaxHint')}</div>
        )}
        {selected === '__skip_system__' || selectedReadonly ? (
          // Системные списки: тот же редактор, что у пользовательских,
          // но read-only — их целиком обновляет приложение/сервер.
          <div className="list-editor">
            <textarea value={content} readOnly spellCheck={false} />
          </div>
        ) : selected ? (
          <div className="list-editor">
            <textarea value={content} onChange={e => setContent(e.target.value)}
              placeholder={selected === '__skip_resources__' ? t('zapret.skipResourcesPlaceholder') : t('zapret.textareaPlaceholder')} />
            <button className="btn btn-accent btn-sm" onClick={handleSave} disabled={saving}>
              {saving ? t('common.saving') : t('common.save')}
            </button>
          </div>
        ) : (
          <div className="proxy-empty">{t('zapret.selectList')}</div>
        )}
      </div>
    </div>
    </div>
  );
}
