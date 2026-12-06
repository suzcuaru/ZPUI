import { useState, useEffect, useCallback, useRef } from 'react';
import Drawer from './ui/Drawer';
import StatePill from './ui/StatePill';
import Spinner from './ui/Spinner';
import { api, apiCacheGet, apiCachePut } from '../api';
import { useT } from '../i18n';
import { useToast } from '../context/ToastContext';
import { useConfirm } from './ui/ConfirmDialog';
import { usePolling } from '../hooks/usePolling';
import { useWailsEvent } from '../hooks/useWailsEvent';
import { useUpdateFlow, startExtensionUpdate } from '../hooks/useUpdateFlow';
import { CircleCheck, CircleOff, CircleSlash, Clock, MonitorCheck, Puzzle, RefreshCw } from 'lucide-react';

const EXT_INFO_ROUTE = '/api/extension/info';

// Ждёт перезапуска: регистрация/политика записаны, но профиль браузера ещё
// не показывает плагин (pending_restart) и браузер сейчас запущен — перечитать
// реестр он сможет только при перезапуске.
const pendingRestart = (b) => b.pending_restart && b.running;

// Шкала состояний строки — только поля, которые отдаёт GetExtensionInfo
// (internal/extension deriveStates): enabled / pending_restart /
// needs_confirmation, running различает «перезапустить» и «сам применится
// при старте»:
// enabled (зелёный) / restart, await, confirm (жёлтые) / none (нейтральный).
const statusFor = (b) => {
  if (!b.has_extension) return 'none';
  // Удаление выполнено, но запущенный браузер держит CRX в профиле до
  // рестарта — показываем «Удалено», а не «Включён» (владелец 06.12:
  // после удаления висел зелёный «включено» и «предлагал обновить»).
  if (b.pending_remove) return 'removed';
  if (b.pending_restart) return b.running ? 'restart' : 'await';
  if (b.needs_confirmation) return 'confirm';
  // Профиль браузера показывает старую версию пакета (обновили пакет, браузер
  // не перезапускался) — переживает до его рестарта, как pending_restart.
  if (b.outdated_in_profile) return 'stale';
  if (b.enabled) return 'enabled';
  return 'await';
};

// Чип строки — КОРОТКИЙ статус (длинные пояснения — в тултипе чипа и в
// приглушённой подсказке под списком): на минимальной ширине модалки длинный
// текст чипа сжимал имя браузера и наезжал на кнопку действия.
const STATUS_VIEW = {
  enabled: { Icon: CircleCheck, key: 'extension.stOn', tip: 'extension.stateEnabled', on: true },
  removed: { Icon: CircleOff, key: 'extension.stRemoved', tip: 'extension.stateRemoved', on: true, variant: 'warn' },
  restart: { Icon: RefreshCw, key: 'extension.stRestart', tip: 'extension.statePending', on: true, variant: 'warn' },
  stale: { Icon: RefreshCw, key: 'extension.stStale', tip: '', on: true, variant: 'warn' },
  confirm: { Icon: CircleOff, key: 'extension.stOff', tip: 'extension.stateConfirm', on: true, variant: 'warn' },
  await: { Icon: Clock, key: 'extension.stAwait', tip: 'extension.stateAwait', on: true, variant: 'warn' },
  none: { Icon: CircleSlash, key: 'extension.stNone', tip: 'extension.notInstalled', on: false },
};

const STATUS_ORDER = ['enabled', 'removed', 'restart', 'stale', 'confirm', 'await', 'none'];

// ExtensionModal — «Браузерный плагин»: регистрация расширения ZPUI в
// Chromium-браузерах (forced-install через политику — браузер включает сам),
// обновление пакета с сервера и ведение до рабочего состояния. У каждой
// строки браузера — чекбокс выбора и индикатор состояния: выбор общий,
// а сценарии берут из него свою часть — «Установить» (выбранные без плагина),
// «Обновить» (выбор целиком) и «Удалить» (выбранные с плагином, confirm
// перечисляет поимённо). Статусы считаются из полей бэка (enabled /
// pending_restart / needs_confirmation, см. deriveStates). После обновления
// пакета плагин в браузерах не оживает сам — приходит событие
// zpui:extension-restart-needed и модалка предлагает перезапустить
// запущенные браузеры с плагином (отказ — тост-подсказка). Каркас и
// поведение — McpModal: SWR-кэш + поллинг + тосты + confirm. Скачивание и
// установка — через общую модалку прогресса (useUpdateFlow, component
// "extension"), эта модалка остаётся под ней и досматривает итог.
export default function ExtensionModal({ open, onClose }) {
  const showToast = useToast();
  const { t } = useT();
  const confirm = useConfirm();
  const flow = useUpdateFlow();
  const [info, setInfo] = useState(null);
  const [loadError, setLoadError] = useState('');
  const [selected, setSelected] = useState(() => new Set());
  const [busy, setBusy] = useState(false);
  const [restarting, setRestarting] = useState(false);
  const [watching, setWatching] = useState(false);
  const [restartPrompt, setRestartPrompt] = useState(false);
  const restartPromptRef = useRef(false);

  const load = useCallback(async () => {
    const r = await api('GET', EXT_INFO_ROUTE);
    if (!r || r.error) {
      const msg = r ? (r.detail || (r.error !== 'client_exception' ? r.error : '')) : '';
      setLoadError(msg);
      return;
    }
    setLoadError('');
    apiCachePut(EXT_INFO_ROUTE, r);
    setInfo(r);
  }, []);

  useEffect(() => {
    if (!open) return;
    setSelected(new Set());
    setRestarting(false);
    const cached = apiCacheGet(EXT_INFO_ROUTE);
    if (cached) setInfo(cached);
    load();
  }, [open, load]);

  // Итог установки из модалки прогресса: перечитать инфо.
  useEffect(() => {
    if (!open) return;
    const onInstalled = () => load();
    window.addEventListener('zpui:extension-installed', onInstalled);
    return () => window.removeEventListener('zpui:extension-installed', onInstalled);
  }, [open, load]);

  // После обновления пакета предложить перезапуск запущенных браузеров.
  // stopImmediatePropagation: модалка и карточка настроек слушают тот же
  // сигнал — диалог подтверждения должен прийти ровно один.
  useEffect(() => {
    if (!open) return undefined;
    const onRestartNeeded = (e) => {
      if (!e.detail || !e.detail.needRestart) return;
      e.stopImmediatePropagation();
      restartPromptRef.current = false;
      setRestartPrompt(true);
    };
    window.addEventListener('zpui:extension-restart-needed', onRestartNeeded);
    return () => window.removeEventListener('zpui:extension-restart-needed', onRestartNeeded);
  }, [open]);

  // После перезапуска браузера поллинг сам проверяет живость плагина —
  // на время «дежурства» интервал короче, до появления «включён».
  usePolling(load, watching ? 3000 : 10000, [load], open);

  // Дежурство заканчивается, когда перезапускать больше нечего.
  useEffect(() => {
    if (!watching || !info) return;
    const waiting = (info.browsers || []).some(pendingRestart);
    if (!waiting) setWatching(false);
  }, [info, watching]);

  const toggle = useCallback((id) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }, []);

  // Идёт скачивание/установка плагина (модалка прогресса поверх).
  const updating = flow.open && flow.component === 'extension'
    && (flow.phase === 'downloading' || flow.phase === 'installing');
  const working = busy || updating || !!info?.updating;

  const allBrowsers = info?.browsers || [];
  const browsers = allBrowsers.filter((b) => b.found);
  const statuses = Object.fromEntries(browsers.map((b) => [b.id, statusFor(b)]));
  // Сценарии берут из общего выбора свою часть:
  // установка — выбранные без плагина (или с «удалено — ждёт рестарта»:
  // переустановка перепишет регистрацию), удаление — выбранные с плагином,
  // обновление — весь выбор (ничего не выбрано — бэкенд сам берёт всех).
  const installIds = browsers
    .filter((b) => (!b.has_extension || b.pending_remove) && selected.has(b.id))
    .map((b) => b.id);
  const removeIds = browsers
    .filter((b) => b.has_extension && !b.pending_remove && selected.has(b.id))
    .map((b) => b.id);
  const nameOf = Object.fromEntries(browsers.map((b) => [b.id, b.name]));
  // Ждут подтверждения (внешний CRX без политики) — включаются кнопкой на
  // строке, открывающей страницу расширений браузера.
  const confirmBrowsers = browsers.filter((b) => statuses[b.id] === 'confirm');
  // Ждут перезапуска: браузер запущен, регистрацию/политику ещё не применил.
  const restartList = browsers.filter(pendingRestart);
  const serverOffline = !!info?.server_error && !info?.latest;
  // Сводка по всем браузерам — та же шкала, что на карточке в настройках:
  // сколько включено / ждут перезапуска / ждут подтверждения.
  const summary = [
    { key: 'extension.sumEnabled', n: browsers.filter((b) => statuses[b.id] === 'enabled').length, cls: 'on' },
    { key: 'extension.sumRemoved', n: browsers.filter((b) => b.pending_remove).length, cls: 'warn' },
    { key: 'extension.sumRestart', n: browsers.filter((b) => b.pending_restart).length, cls: 'warn' },
    { key: 'extension.sumConfirm', n: confirmBrowsers.length, cls: 'warn' },
  ].filter((s) => s.n > 0);

  // Сводное состояние плагина для шапки: позитив отвечает на «включён ли
  // плагин», жёлтые подсказывают, что до рабочего состояния ещё не доехал.
  const overallState = !info ? null
    : STATUS_ORDER.find((s) => Object.values(statuses).includes(s)) || 'none';
  const overall = overallState ? STATUS_VIEW[overallState] : null;

  const doUpdate = async () => {
    if (working) return;
    // Обновляем выбранные; ничего не выбрано — все найденные (бэкенд).
    startExtensionUpdate([...selected]);
  };

  // В браузерах стоит не тот пакет, что есть сейчас (например, после
  // обновления программы) — предложить перерегистрировать.
  // В браузерах стоит не тот пакет, что есть сейчас (например, после
  // обновления программы) — предложить перерегистрировать. «Удалено, ждёт
  // рестарта» — не предлагать: обновлять нечего.
  const outdated = browsers.filter((b) => b.has_extension && !b.pending_remove && b.installed_version !== info?.version);

  const clearSelection = (ids) => {
    setSelected((prev) => {
      const next = new Set(prev);
      ids.forEach((id) => next.delete(id));
      return next;
    });
  };

  const doInstall = async (ids) => {
    const want = ids || installIds;
    if (working || want.length === 0) return;
    // Пакета нет — качаем с сервера и ставим в выбранные той же модалкой.
    if (!info.available) {
      startExtensionUpdate(want);
      return;
    }
    setBusy(true);
    const r = await api('POST', '/api/extension/install', { ids: want });
    setBusy(false);
    if (r && r.error) {
      showToast(r.error, 'error');
      return;
    }
    // Честный итог по режиму включения из ответа: политика — браузер включит
    // сам после перезапуска; внешний CRX — ждёт подтверждения пользователя.
    // server_error — регистрация удалась, но политика не записана (обычно
    // сервер недоступен): предупреждение вместо «зелёного» успеха.
    if (r && r.server_error) {
      showToast(t('extension.installServerUnavailable'), 'warning');
    } else {
      showToast(t(r && r.enable_mode === 'external'
        ? 'extension.installDoneExternal'
        : 'extension.installDonePolicy'), 'success');
    }
    // Установленные строки выпадают из выбора: чекбокс теперь значил бы «удалить».
    clearSelection(want);
    load();
  };

  const doUninstall = async () => {
    if (working || removeIds.length === 0) return;
    const names = removeIds.map((id) => nameOf[id]).join(', ');
    const ok = await confirm({
      message: t('extension.uninstallConfirm', { browsers: names }),
      variant: 'danger',
      confirmText: t('common.delete'),
    });
    if (!ok) return;
    setBusy(true);
    const r = await api('POST', '/api/extension/uninstall', { ids: removeIds });
    setBusy(false);
    if (r && r.error) showToast(r.error, 'error');
    else showToast(t('extension.uninstallDone'), 'success');
    clearSelection(removeIds);
    load();
  };

  // «Удалить полностью»: регистрация + пакет + запрет авто-переустановки —
  // переживает перезапуск ZPUI (обычное удаление откатывается авто-установкой).
  const doUninstallFull = async () => {
    if (working || removeIds.length === 0) return;
    const names = removeIds.map((id) => nameOf[id]).join(', ');
    const ok = await confirm({
      message: t('extension.uninstallFullConfirm', { browsers: names }),
      variant: 'danger',
      confirmText: t('common.delete'),
    });
    if (!ok) return;
    setBusy(true);
    const r = await api('POST', '/api/extension/uninstall-full', { ids: removeIds });
    setBusy(false);
    if (r && r.error) showToast(r.error, 'error');
    else showToast(t('extension.uninstallFullDone'), 'success');
    clearSelection(removeIds);
    load();
  };

  const openPage = async (id) => {
    const r = await api('POST', '/api/extension/open', { id });
    if (r && r.error) showToast(r.error, 'error');
  };

  // Корректный перезапуск списка браузеров (WM_CLOSE на бэке без форса),
  // дальше поллинг на коротком интервале досматривает итог.
  const restartBrowsers = async (list) => {
    const r = await api('POST', '/api/extension/restart', { ids: list });
    if (r && r.error) {
      showToast(r.error, 'error');
      return false;
    }
    setRestarting(true);
    setWatching(true);
    return true;
  };

  const doRestart = async () => {
    if (restarting || working) return;
    const list = restartList.map((b) => b.id);
    if (list.length === 0) return;
    const names = restartList.map((b) => b.name).join(', ');
    const okc = await confirm({
      message: t('extension.restartConfirm', { browsers: names }),
      confirmText: t('extension.restartBtn'),
    });
    if (!okc) return;
    restartBrowsers(list);
  };

  useWailsEvent('extension:restart', (d) => {
    if (d && d.ok === false && d.error) showToast(d.error, 'error');
  });

  // Перезапуск завершён — сразу проверить живость и наблюдать
  // на коротком интервале, пока плагин не покажет «включён».
  useWailsEvent('extension:restart-done', (d) => {
    setRestarting(false);
    setWatching(true);
    load();
    if (d && d.ok === false) showToast(t('extension.restartPartial'), 'error');
    else showToast(t('extension.restartSent'), 'success');
  });

  // Диалог «перезапустить для применения обновления»: цель — браузеры
  // с плагином, которые сейчас запущены (именно они не увидят новый пакет,
  // пока не перечитают реестр). Отказ — тост-подсказка про перезапуск.
  useEffect(() => {
    if (!restartPrompt || !info || working || restartPromptRef.current) return;
    restartPromptRef.current = true;
    const targets = browsers.filter((b) => b.has_extension && b.running).map((b) => b.id);
    setRestartPrompt(false);
    if (targets.length === 0) return;
    (async () => {
      const names = targets.map((id) => nameOf[id]).join(', ');
      const ok = await confirm({
        message: t('extension.updateRestartConfirm', { browsers: names }),
        confirmText: t('extension.restartBtn'),
      });
      if (!ok) {
        showToast(t('extension.updateRestartHint'), 'info');
        return;
      }
      restartBrowsers(targets);
    })();
  }, [restartPrompt, info, working]);

  // Пилюля состояния строки — единый индикатор вместо чекбокса + чипа.
  const pillFor = (st, b) => {
    const v = STATUS_VIEW[st];
    const tip = st === 'stale'
      ? t('extension.staleTip', { profile: b.profile_version || '—', package: b.installed_version || '—' })
      : t(v.tip);
    return (
      <span className="ext-pill-wrap" data-tooltip={tip}>
        <StatePill on={v.on} variant={v.variant}>
          <v.Icon size={11} strokeWidth={2.2} />
          {t(v.key)}
          {st !== 'none' && b.installed_version && <span className="mono">{` · ${b.installed_version}`}</span>}
        </StatePill>
      </span>
    );
  };

  return (
    <Drawer
      open={open}
      onClose={onClose}
      title={t('extension.title')}
      icon={<Puzzle size={18} strokeWidth={2} />}
      tone={!info ? 'neutral' : restartList.length > 0 || confirmBrowsers.length > 0 ? 'warning' : 'accent'}
      width={480}
      titleExtra={info && overall ? (
        <span className="ext-head-extra" data-tooltip={t(overall.tip)}>
          <StatePill on={overall.on} variant={overall.variant}>
            <overall.Icon size={11} strokeWidth={2.2} />
            {t(overall.key)}
          </StatePill>
        </span>
      ) : null}
      footer={
        <>
          <button
            className="btn btn-accent"
            onClick={() => doInstall()}
            disabled={working || installIds.length === 0}
          >
            {(busy || updating) && <Spinner size={12} />}
            {busy || updating ? t('extension.installing') : !info?.available ? t('extension.installDownload') : t('extension.install')}
          </button>
          {restartList.length > 0 && (
            <button className="btn" onClick={doRestart} disabled={restarting || working}>
              {restarting ? <Spinner size={12} /> : <RefreshCw size={13} strokeWidth={2.2} />}
              {restarting ? t('extension.restarting') : t('extension.restartAction')}
            </button>
          )}
          <button className="btn" onClick={doUninstall} disabled={working || removeIds.length === 0}>
            {t('common.delete')}
          </button>
          {browsers.some((b) => b.has_extension) && (
            <button className="btn btn-danger-ghost" onClick={doUninstallFull} disabled={working || removeIds.length === 0}>
              {t('extension.uninstallFull')}
            </button>
          )}
        </>
      }
    >
      <div className="ext-body">
        {!info && !loadError ? (
          <div className="modal-loading">
            <Spinner size={20} className="ext-spinner" />
            {t('common.loading')}
          </div>
        ) : loadError && !info ? (
          <div className="modal-loading" role="alert">
            <span className="modal-error-text">{t('extension.loadError')}</span>
            {loadError && <span className="ext-error-detail mono">{loadError}</span>}
            <button className="btn btn-sm" onClick={load}>{t('common.retry')}</button>
          </div>
        ) : (
          <>
            {!info.available && (
              <div className="ext-missing">
                <span className="ext-missing-text">
                  {info.latest ? t('extension.packageWillDownload') : serverOffline ? t('extension.packageMissingOffline') : t('extension.packageMissing')}
                </span>
              </div>
            )}
            {info.update_ready && info.available && (
              <div className="ext-update">
                <span className="ext-update-text">
                  <span className="ext-update-title">{t('extension.updateAvailable', { version: info.latest })}</span>
                  {info.notes && <span className="ext-update-notes">{info.notes}</span>}
                </span>
                <button className="btn btn-accent btn-sm" onClick={doUpdate} disabled={working}>
                  <RefreshCw size={13} strokeWidth={2.2} />
                  {updating ? t('extension.updating') : t('extension.update')}
                </button>
              </div>
            )}
            {serverOffline && (
              <div className="ext-server-hint">{t('extension.serverOffline')}</div>
            )}
            {info.available && outdated.length > 0 && !info.update_ready && (
              <div className="ext-update">
                <span className="ext-update-text">
                  <span className="ext-update-title">
                    {t('extension.outdatedInBrowsers', { browsers: outdated.map((b) => b.name).join(', '), version: info.version })}
                  </span>
                </span>
                <button
                  className="btn btn-accent btn-sm"
                  onClick={() => doInstall(outdated.map((b) => b.id))}
                  disabled={working}
                >
                  <RefreshCw size={13} strokeWidth={2.2} />
                  {t('extension.updateBrowsers')}
                </button>
              </div>
            )}

            <div className="ext-section">
              <div className="section-title set-section-title">
                <span>{t('extension.secBrowsers')}</span>
                {summary.length > 0 && (
                  <span className="ext-summary">
                    {summary.map((s) => (
                      <span key={s.key} className={'ext-sum-chip ' + s.cls}>{t(s.key, { n: s.n })}</span>
                    ))}
                  </span>
                )}
              </div>
              {browsers.length > 0 ? (
                <div className="ext-browsers">
                  {browsers.map((b) => {
                    const st = statuses[b.id];
                    return (
                      <div key={b.id} className="ext-browser selectable">
                        <input
                          id={'ext-b-' + b.id}
                          type="checkbox"
                          checked={selected.has(b.id)}
                          onChange={() => toggle(b.id)}
                          aria-label={t(b.has_extension ? 'extension.pickRemove' : 'extension.pickInstall')}
                        />
                        <label htmlFor={'ext-b-' + b.id} className="ext-browser-name">{b.name}</label>
                        {pillFor(st, b)}
                        {st === 'confirm' && (
                          <button className="btn btn-sm" onClick={() => openPage(b.id)}>
                            <MonitorCheck size={13} strokeWidth={2.2} />
                            {t('extension.enable')}
                          </button>
                        )}
                      </div>
                    );
                  })}
                </div>
              ) : (
                <div className="ext-empty">{t('extension.noBrowsers')}</div>
              )}
              {confirmBrowsers.length > 0 && (
                <div className="ext-note">{t('extension.enableHint')}</div>
              )}
              {info.available && (
                <div className="ext-note ext-meta">
                  {t('extension.packageAt', {
                    version: info.version,
                    source: info.package_source === 'local' ? t('extension.sourceLocal') : t('extension.sourceApp'),
                  })}
                </div>
              )}
            </div>
          </>
        )}
      </div>
    </Drawer>
  );
}
