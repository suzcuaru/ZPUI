import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/react';
import { I18nProvider } from '../i18n';
import { ToastProvider } from '../context/ToastContext';
import { ConfirmProvider } from './ui/ConfirmDialog';
import ExtensionModal from './ExtensionModal';
import { resetUpdateFlowForTests } from '../hooks/useUpdateFlow';
import { apiCacheInvalidate } from '../api';
import ru from '../locales/ru.json';

// Модалка «Браузерный плагин»: одна строка состояния на браузер (чекбокс
// только до установки), сводка по всем браузерам в заголовке секции, кнопки
// футера отражают состояние: «Установить» / «Перезапустить браузер» /
// «Удалить» через confirm. server_error из install-ответа — человекочитаемый
// warning-тост («сервер недоступен — включится вручную»).

const BASE_INFO = {
  status: 'ok',
  id: 'zpui-extension',
  version: '1.2.0',
  available: true,
  browsers: [
    { id: 'chrome', name: 'Google Chrome', found: true, running: false, has_extension: true, installed_version: '1.2.0', selected: true },
    { id: 'edge', name: 'Microsoft Edge', found: true, running: false, has_extension: false, installed_version: '', selected: false },
    { id: 'opera', name: 'Opera', found: false, running: false, has_extension: false, installed_version: '', selected: false },
  ],
  latest: '',
  notes: '',
  update_ready: false,
  server_error: '',
  auto_install: true,
};

function makeApp(overrides = {}) {
  return {
    GetExtensionInfo: vi.fn().mockResolvedValue(BASE_INFO),
    InstallExtension: vi.fn().mockResolvedValue({ status: 'ok', enable_mode: 'policy', requires_restart: true }),
    UninstallExtension: vi.fn().mockResolvedValue({ status: 'ok' }),
    UninstallExtensionFull: vi.fn().mockResolvedValue({ status: 'ok' }),
    OpenExtensionPage: vi.fn().mockResolvedValue({ status: 'ok' }),
    RestartExtensionBrowsers: vi.fn().mockResolvedValue({ status: 'ok' }),
    UpdateExtension: vi.fn().mockResolvedValue({ status: 'ok' }),
    ...overrides,
  };
}

function renderModal(toast = () => {}) {
  return render(
    <I18nProvider>
      <ToastProvider value={toast}>
        <ConfirmProvider>
          <ExtensionModal open onClose={() => {}} />
        </ConfirmProvider>
      </ToastProvider>
    </I18nProvider>
  );
}

function toastCalls(toast, text, type) {
  return toast.mock.calls.filter(([m, tp]) => m === text && (type === undefined || tp === type));
}

async function waitInfo(app) {
  await waitFor(() => expect(app.GetExtensionInfo).toHaveBeenCalled());
  await waitFor(() => expect(document.querySelector('.ext-browser')).toBeTruthy());
}

let app;

beforeEach(() => {
  apiCacheInvalidate();
  app = makeApp();
  window.go = { app: { App: app } };
});

afterEach(() => {
  delete window.go;
  resetUpdateFlowForTests();
});

describe('ExtensionModal', () => {
  it('показывает только найденные браузеры', async () => {
    renderModal();
    await waitInfo(app);
    const rows = [...document.querySelectorAll('.ext-browser-name')].map((n) => n.textContent);
    expect(rows).toEqual(['Google Chrome', 'Microsoft Edge']);
    expect(document.body.textContent).not.toContain('Opera');
  });

  it('у всех строк чекбокс выбора, никто не выбран заранее; «Установить» и «Удалить» выключены без выбора', async () => {
    renderModal();
    await waitInfo(app);
    const boxes = [...document.querySelectorAll('.ext-browser input[type="checkbox"]')];
    expect(boxes).toHaveLength(2);
    expect(boxes.every((b) => !b.checked)).toBe(true);
    expect(screen.getByRole('button', { name: 'Установить' }).disabled).toBe(true);
    expect(screen.getByRole('button', { name: 'Удалить' }).disabled).toBe(true);
    const chromeRow = document.querySelectorAll('.ext-browser')[0];
    expect(chromeRow.textContent).toContain('При запуске');
  });

  it('сводка по всем браузерам: счётчики включено / ждут перезапуска / ждут подтверждения', async () => {
    app.GetExtensionInfo.mockResolvedValue({
      ...BASE_INFO,
      browsers: [
        { id: 'chrome', name: 'Google Chrome', found: true, running: false, has_extension: true, enabled: true, installed_version: '1.2.0', selected: true },
        { id: 'edge', name: 'Microsoft Edge', found: true, running: true, has_extension: true, enabled: false, pending_restart: true, installed_version: '1.2.0', selected: true },
        { id: 'opera', name: 'Opera', found: true, running: false, has_extension: true, enabled: false, needs_confirmation: true, installed_version: '1.2.0', selected: true },
      ],
    });
    renderModal();
    await waitInfo(app);
    const chips = [...document.querySelectorAll('.ext-sum-chip')].map((c) => c.textContent);
    expect(chips).toEqual([
      ru.extension.sumEnabled.replace('{n}', '1'),
      ru.extension.sumRestart.replace('{n}', '1'),
      ru.extension.sumConfirm.replace('{n}', '1'),
    ]);
  });

  it('без поводов для сводки счётчики не показываются', async () => {
    renderModal();
    await waitInfo(app);
    expect(document.querySelector('.ext-summary')).toBeNull();
  });

  it('установка: выбор браузеров → InstallExtension с id тех, где плагина нет → тост «включится политикой» (requires_restart)', async () => {
    app.GetExtensionInfo.mockResolvedValue({
      ...BASE_INFO,
      browsers: BASE_INFO.browsers.map((b) => (b.id === 'chrome' ? { ...b, enabled: false, needs_confirmation: true } : b)),
    });
    const toast = vi.fn();
    renderModal(toast);
    await waitInfo(app);
    const boxes = [...document.querySelectorAll('.ext-browser input[type="checkbox"]')];
    expect(boxes).toHaveLength(2);
    fireEvent.click(boxes[1]);
    const installBtn = screen.getByRole('button', { name: 'Установить' });
    expect(installBtn.disabled).toBe(false);
    fireEvent.click(installBtn);
    await waitFor(() => expect(app.InstallExtension).toHaveBeenCalledTimes(1));
    expect(app.InstallExtension).toHaveBeenCalledWith(['edge']);
    await waitFor(() =>
      expect(toastCalls(toast, ru.extension.installDonePolicy, 'success')).toHaveLength(1));
    // needs_confirmation у chrome остался — строка даёт «Включить» → страница расширений
    const enableBtn = await waitFor(() => screen.getByRole('button', { name: 'Включить' }));
    fireEvent.click(enableBtn);
    await waitFor(() => expect(app.OpenExtensionPage).toHaveBeenCalledWith('chrome'));
  });

  it('установка при недоступном сервере: enable_mode external + server_error → человекочитаемый warning-тост', async () => {
    app.InstallExtension.mockResolvedValue({
      status: 'ok',
      enable_mode: 'external',
      server_error: 'сервер недоступен: dial tcp 127.0.0.1:8080',
      requires_restart: true,
    });
    const toast = vi.fn();
    renderModal(toast);
    await waitInfo(app);
    const boxes = [...document.querySelectorAll('.ext-browser input[type="checkbox"]')];
    fireEvent.click(boxes[1]);
    fireEvent.click(screen.getByRole('button', { name: 'Установить' }));
    await waitFor(() => expect(app.InstallExtension).toHaveBeenCalledTimes(1));
    await waitFor(() =>
      expect(toastCalls(toast, ru.extension.installServerUnavailable, 'warning')).toHaveLength(1));
    expect(toastCalls(toast, ru.extension.installDoneExternal, 'success')).toHaveLength(0);
    expect(toastCalls(toast, ru.extension.installDonePolicy, 'success')).toHaveLength(0);
  });

  it('busy: пока установка идёт — кнопка выключена, спиннер и «Установка...»', async () => {
    let resolveInstall;
    app.InstallExtension.mockImplementation(() => new Promise((res) => { resolveInstall = res; }));
    const toast = vi.fn();
    renderModal(toast);
    await waitInfo(app);
    const boxes = [...document.querySelectorAll('.ext-browser input[type="checkbox"]')];
    fireEvent.click(boxes[1]);
    const installBtn = screen.getByRole('button', { name: 'Установить' });
    fireEvent.click(installBtn);
    await waitFor(() => expect(installBtn.disabled).toBe(true));
    expect(installBtn.textContent).toContain(ru.extension.installing);
    expect(document.querySelector('.dwr-footer .spinner')).toBeTruthy();
    resolveInstall({ status: 'ok', enable_mode: 'policy', requires_restart: true });
    await waitFor(() =>
      expect(toastCalls(toast, ru.extension.installDonePolicy, 'success')).toHaveLength(1));
  });

  it('браузер запущен и не применял регистрацию: статус «требует перезапуска», кнопка ведёт через confirm в RestartExtensionBrowsers', async () => {
    app.GetExtensionInfo.mockResolvedValue({
      ...BASE_INFO,
      browsers: BASE_INFO.browsers.map((b) => (b.id === 'chrome'
        ? { ...b, running: true, pending_restart: true, enabled: false }
        : b)),
    });
    renderModal();
    await waitInfo(app);
    const row = document.querySelector('.ext-browser');
    expect(row.textContent).toContain('Перезапуск');
    const btn = screen.getByRole('button', { name: 'Перезапустить браузер' });
    expect(btn.disabled).toBe(false);
    fireEvent.click(btn);
    const cfm = await waitFor(() => document.querySelector('.cfm-modal'));
    fireEvent.click(within(cfm).getByRole('button', { name: 'Перезапустить' }));
    await waitFor(() => expect(app.RestartExtensionBrowsers).toHaveBeenCalledTimes(1));
    expect(app.RestartExtensionBrowsers).toHaveBeenCalledWith(['chrome']);
  });

  it('перезапуск применён не был (браузер не запущен): кнопки перезапуска нет', async () => {
    renderModal();
    await waitInfo(app);
    expect(screen.queryByRole('button', { name: 'Перезапустить браузер' })).toBeNull();
    expect(document.body.textContent).not.toContain('требует перезапуска');
  });

  it('пакета нет: список браузеров и выбор остались, «Скачать и установить» ведёт в модалку прогресса', async () => {
    app.GetExtensionInfo.mockResolvedValue({
      ...BASE_INFO,
      version: '',
      available: false,
      latest: '1.2.0',
      update_ready: true,
      browsers: BASE_INFO.browsers.map((b) => ({ ...b, has_extension: false, installed_version: '', selected: false })),
    });
    renderModal();
    await waitFor(() => expect(document.querySelector('.ext-browser')).toBeTruthy());
    expect(document.body.textContent).toContain('Пакет плагина не найден');
    const boxes = [...document.querySelectorAll('.ext-browser input[type="checkbox"]')];
    expect(boxes).toHaveLength(2);
    fireEvent.click(boxes[1]);
    const btn = screen.getByRole('button', { name: 'Скачать и установить' });
    expect(btn.disabled).toBe(false);
    fireEvent.click(btn);
    await waitFor(() => expect(app.UpdateExtension).toHaveBeenCalledTimes(1));
    expect(app.UpdateExtension).toHaveBeenCalledWith('edge');
    expect(app.InstallExtension).not.toHaveBeenCalled();
  });

  it('update_ready при установленном пакете: баннер с версией, «Обновить» вызывает UpdateExtension', async () => {
    app.GetExtensionInfo.mockResolvedValue({
      ...BASE_INFO,
      latest: '1.3.0',
      notes: 'Что нового',
      update_ready: true,
    });
    renderModal();
    await waitInfo(app);
    expect(document.body.textContent).toContain(ru.extension.updateAvailable.replace('{version}', '1.3.0'));
    expect(document.body.textContent).toContain('Что нового');
    const btn = screen.getByRole('button', { name: ru.extension.update });
    fireEvent.click(btn);
    await waitFor(() => expect(app.UpdateExtension).toHaveBeenCalledTimes(1));
    expect(app.InstallExtension).not.toHaveBeenCalled();
  });

  it('сервер недоступен (server_error в info, выпуска нет): inline-подсказка показана пользователю', async () => {
    app.GetExtensionInfo.mockResolvedValue({
      ...BASE_INFO,
      server_error: 'сервер: http 503',
    });
    renderModal();
    await waitInfo(app);
    await waitFor(() => expect(document.querySelector('.ext-server-hint')).toBeTruthy());
    expect(document.querySelector('.ext-server-hint').textContent).toBe(ru.extension.serverOffline);
  });

  it('плагин есть в браузере, но выключен: виден как «выключен» с кнопкой «Включить»', async () => {
    app.GetExtensionInfo.mockResolvedValue({
      ...BASE_INFO,
      browsers: BASE_INFO.browsers.map((b) => (b.id === 'chrome' ? { ...b, enabled: false, needs_confirmation: true } : b)),
    });
    renderModal();
    await waitInfo(app);
    const row = document.querySelector('.ext-browser');
    expect(row.textContent).toMatch(/выключен/i);
    expect(document.body.textContent).toContain('Браузер добавляет сторонние плагины выключенными');
    expect(screen.getByRole('button', { name: 'Включить' })).toBeTruthy();
  });

  it('удаление: выбор установленных, confirm перечисляет выбранных, UninstallExtension — только их', async () => {
    renderModal();
    await waitInfo(app);
    const boxes = [...document.querySelectorAll('.ext-browser input[type="checkbox"]')];
    fireEvent.click(boxes[0]);
    const deleteBtn = screen.getByRole('button', { name: 'Удалить' });
    expect(deleteBtn.disabled).toBe(false);
    fireEvent.click(deleteBtn);
    const cfm = await waitFor(() => document.querySelector('.cfm-modal'));
    expect(cfm.textContent).toContain('Google Chrome');
    expect(cfm.textContent).not.toContain('Microsoft Edge');
    fireEvent.click(within(cfm).getByRole('button', { name: 'Удалить' }));
    await waitFor(() => expect(app.UninstallExtension).toHaveBeenCalledTimes(1));
    expect(app.UninstallExtension).toHaveBeenCalledWith(['chrome']);
  });

  it('выбор неустановленного не включает «Удалить», выбор установленного не включает «Установить»', async () => {
    renderModal();
    await waitInfo(app);
    const boxes = [...document.querySelectorAll('.ext-browser input[type="checkbox"]')];
    fireEvent.click(boxes[1]);
    expect(screen.getByRole('button', { name: 'Удалить' }).disabled).toBe(true);
    expect(screen.getByRole('button', { name: 'Установить' }).disabled).toBe(false);
    fireEvent.click(boxes[1]);
    fireEvent.click(boxes[0]);
    expect(screen.getByRole('button', { name: 'Установить' }).disabled).toBe(true);
    expect(screen.getByRole('button', { name: 'Удалить' }).disabled).toBe(false);
  });

  it('обновление: выбор передаётся в UpdateExtension', async () => {
    app.GetExtensionInfo.mockResolvedValue({
      ...BASE_INFO,
      latest: '1.3.0',
      update_ready: true,
    });
    renderModal();
    await waitInfo(app);
    const boxes = [...document.querySelectorAll('.ext-browser input[type="checkbox"]')];
    fireEvent.click(boxes[0]);
    fireEvent.click(screen.getByRole('button', { name: ru.extension.update }));
    await waitFor(() => expect(app.UpdateExtension).toHaveBeenCalledTimes(1));
    expect(app.UpdateExtension).toHaveBeenCalledWith('chrome');
  });

  it('после обновления: confirm «перезапустить для применения» → RestartExtensionBrowsers для запущенных с плагином', async () => {
    app.GetExtensionInfo.mockResolvedValue({
      ...BASE_INFO,
      browsers: BASE_INFO.browsers.map((b) => (b.id === 'chrome' ? { ...b, running: true } : b)),
    });
    renderModal();
    await waitInfo(app);
    window.dispatchEvent(new CustomEvent('zpui:extension-restart-needed', { detail: { needRestart: true } }));
    const cfm = await waitFor(() => {
      const el = document.querySelector('.cfm-modal');
      expect(el).toBeTruthy();
      return el;
    });
    expect(cfm.textContent).toContain('Google Chrome');
    fireEvent.click(within(cfm).getByRole('button', { name: 'Перезапустить' }));
    await waitFor(() => expect(app.RestartExtensionBrowsers).toHaveBeenCalledWith(['chrome']));
  });

  it('перезапуск после обновления отклонён: тост-подсказка, рестарта нет', async () => {
    app.GetExtensionInfo.mockResolvedValue({
      ...BASE_INFO,
      browsers: BASE_INFO.browsers.map((b) => (b.id === 'chrome' ? { ...b, running: true } : b)),
    });
    const toast = vi.fn();
    renderModal(toast);
    await waitInfo(app);
    window.dispatchEvent(new CustomEvent('zpui:extension-restart-needed', { detail: { needRestart: true } }));
    const cfm = await waitFor(() => {
      const el = document.querySelector('.cfm-modal');
      expect(el).toBeTruthy();
      return el;
    });
    fireEvent.click(within(cfm).getByRole('button', { name: ru.common.cancel }));
    await waitFor(() =>
      expect(toastCalls(toast, ru.extension.updateRestartHint, 'info')).toHaveLength(1));
    expect(app.RestartExtensionBrowsers).not.toHaveBeenCalled();
  });

  it('полное удаление: кнопка → confirm → UninstallExtensionFull для выбранных', async () => {
    renderModal();
    await waitInfo(app);
    const boxes = [...document.querySelectorAll('.ext-browser input[type="checkbox"]')];
    fireEvent.click(boxes[0]);
    const btn = screen.getByRole('button', { name: ru.extension.uninstallFull });
    expect(btn.disabled).toBe(false);
    fireEvent.click(btn);
    const cfm = await waitFor(() => document.querySelector('.cfm-modal'));
    expect(cfm.textContent).toContain('Google Chrome');
    fireEvent.click(within(cfm).getByRole('button', { name: 'Удалить' }));
    await waitFor(() => expect(app.UninstallExtensionFull).toHaveBeenCalledWith(['chrome']));
    expect(app.UninstallExtension).not.toHaveBeenCalled();
  });

  it('outdated_in_profile: чип «Обновится» с тултипом про версии профиля и пакета', async () => {
    app.GetExtensionInfo.mockResolvedValue({
      ...BASE_INFO,
      browsers: BASE_INFO.browsers.map((b) => (b.id === 'chrome'
        ? { ...b, outdated_in_profile: true, profile_version: '1.1.0', installed_version: '1.2.0' }
        : b)),
    });
    renderModal();
    await waitInfo(app);
    const row = document.querySelectorAll('.ext-browser')[0];
    expect(row.textContent).toContain(ru.extension.stStale);
    const tip = row.querySelector('.ext-pill-wrap');
    expect(tip.getAttribute('data-tooltip')).toBe(
      ru.extension.staleTip.replace('{profile}', '1.1.0').replace('{package}', '1.2.0'));
  });

  it('auto_install=false: тонкая подсказка на модалке', async () => {
    app.GetExtensionInfo.mockResolvedValue({ ...BASE_INFO, auto_install: false });
    renderModal();
    await waitInfo(app);
    expect(screen.getByText(ru.extension.autoOff)).toBeTruthy();
  });

  it('браузеры с плагином не запущены: диалога перезапуска после обновления нет', async () => {
    renderModal();
    await waitInfo(app);
    window.dispatchEvent(new CustomEvent('zpui:extension-restart-needed', { detail: { needRestart: true } }));
    await new Promise((r) => setTimeout(r, 60));
    expect(document.querySelector('.cfm-modal')).toBeNull();
  });
});
