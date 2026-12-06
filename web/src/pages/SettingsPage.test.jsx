import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/react';
import SettingsPage from './SettingsPage';
import { I18nProvider } from '../i18n';
import { ToastProvider } from '../context/ToastContext';
import { ConfirmProvider } from '../components/ui/ConfirmDialog';
import { apiCacheInvalidate } from '../api';
import { resetUpdateFlowForTests } from '../hooks/useUpdateFlow';
import ru from '../locales/ru.json';

// Ряд «Плагин браузера» в панели обновлений настроек: версия пакета,
// «актуально»/«Обновить»/«Установить» (POST /api/extension/update),
// приглушённая подсказка при недоступном сервере.

// Вкладка «Данные и диагностика» — tester-only: гейт по is_tester из
// /api/account/me; нет поля/не тестировщик — вкладки нет вовсе.

const INFO = (over = {}) => ({
  status: 'ok',
  id: 'zpui-extension',
  version: '1.2.0',
  available: true,
  browsers: [],
  latest: '',
  notes: '',
  update_ready: false,
  update_via: 'none',
  server_error: '',
  ...over,
});

function makeApp(info, accountMe) {
  return {
    GetConfig: vi.fn().mockResolvedValue({ theme: 'dark', language: 'ru' }),
    CheckVersionsPanel: vi.fn().mockResolvedValue(null),
    CheckZapretVersionsPanel: vi.fn().mockResolvedValue(null),
    GetSyncInfo: vi.fn().mockResolvedValue(null),
    GetUpdatesSource: vi.fn().mockResolvedValue(null),
    GetVersions: vi.fn().mockResolvedValue(null),
    GetZsvcPanel: vi.fn().mockResolvedValue(null),
    GetZapretServiceAutostart: vi.fn().mockResolvedValue(null),
    GetCustomThemes: vi.fn().mockResolvedValue(null),
    GetExtensionInfo: vi.fn().mockResolvedValue(info),
    UpdateExtension: vi.fn().mockResolvedValue({ status: 'ok', via: 'setup', version: '1.3.0', browsers: [] }),
    // is_tester приходит из AccountMe; нет поля/ответа — вкладка скрыта (graceful)
    AccountMe: vi.fn().mockResolvedValue(accountMe === undefined ? { login: 'u' } : accountMe),
    // компонентные обновления (tray/tgproxy/service) — биндинги go-агента
    GetComponents: vi.fn().mockResolvedValue(
      info && info.compUpdates !== undefined ? { components: info.compUpdates } : null,
    ),
    GetComponentUpdateStatus: vi.fn().mockResolvedValue(null),
    UpdateComponent: vi.fn().mockResolvedValue({ status: 'ok' }),
    SetConfig: vi.fn().mockResolvedValue({ status: 'ok' }),
  };
}

function renderPage() {
  return render(
    <I18nProvider>
      <ToastProvider value={() => {}}>
        <ConfirmProvider>
          <SettingsPage status={{}} onOpenLogs={() => {}} />
        </ConfirmProvider>
      </ToastProvider>
    </I18nProvider>
  );
}

function extCard() {
  return [...document.querySelectorAll('.upd-card')]
    .find((c) => c.textContent.includes('Браузерный плагин'));
}

beforeEach(() => {
  apiCacheInvalidate();
  resetUpdateFlowForTests();
});

afterEach(() => {
  delete window.go;
  resetUpdateFlowForTests();
});

describe('SettingsPage: ряд «Плагин браузера»', () => {
  it('update_ready: версии и кнопка «Обновить», клик открывает модалку прогресса (UpdateExtension), итог перечитывает инфо', async () => {
    const app = makeApp(INFO({ latest: '1.3.0', update_ready: true, update_via: 'setup' }));
    window.go = { app: { App: app } };
    renderPage();
    const btn = await waitFor(() => {
      const card = extCard();
      expect(card).toBeTruthy();
      return within(card).getByRole('button', { name: 'Обновить' });
    });
    const card = extCard();
    expect(card.textContent).toContain('v1.2.0');
    expect(card.textContent).toContain('v1.3.0');
    const callsBefore = app.GetExtensionInfo.mock.calls.length;
    fireEvent.click(btn);
    await waitFor(() => expect(app.UpdateExtension).toHaveBeenCalledTimes(1));
    expect(app.UpdateExtension).toHaveBeenCalledWith();
    // Пока идёт установка — ряда не трогаем повторно: кнопка «Обновить» уступает спиннеру.
    await waitFor(() => expect(card.querySelector('button')).toBeNull());
    window.dispatchEvent(new CustomEvent('zpui:extension-installed'));
    await waitFor(() => expect(app.GetExtensionInfo.mock.calls.length).toBeGreaterThan(callsBefore));
  });

  it('пакет актуален: пилюля «Актуально», кнопки обновления нет (только «Настроить»); без notes версия — не кнопка', async () => {
    const app = makeApp(INFO());
    window.go = { app: { App: app } };
    renderPage();
    const card = await waitFor(() => {
      const c = extCard();
      expect(c).toBeTruthy();
      expect(c.querySelector('.upd-status.latest')).toBeTruthy();
      return c;
    });
    expect(card.textContent).toContain('Актуально');
    expect(within(card).queryByRole('button', { name: 'Обновить' })).toBeNull();
    expect(within(card).queryByRole('button', { name: 'Установить' })).toBeNull();
    // notes пусты → версия просто текст (кликабельной «Что нового» нет)
    expect(within(card).queryByRole('button', { name: 'v1.2.0' })).toBeNull();
    // «Настроить» открывает модалку плагина: событие ловит App
    const opened = vi.fn();
    window.addEventListener('zpui:open-extension', opened);
    fireEvent.click(within(card).getByRole('button', { name: 'Настроить' }));
    expect(opened).toHaveBeenCalledTimes(1);
    window.removeEventListener('zpui:open-extension', opened);
  });

  it('у плагина есть notes: клик по версии открывает «Что нового» с текстом notes (без запроса release-notes)', async () => {
    const app = makeApp(INFO({ notes: '* Быстрая установка в Firefox\n* Мелкие исправления' }));
    window.go = { app: { App: app } };
    renderPage();
    const chip = await waitFor(() => {
      const card = extCard();
      expect(card).toBeTruthy();
      return within(card).getByRole('button', { name: 'v1.2.0' });
    });
    fireEvent.click(chip);
    expect(await screen.findByText('Быстрая установка в Firefox')).toBeTruthy();
    expect(screen.getByText('Мелкие исправления')).toBeTruthy();
  });

  it('пакета нет, на сервере есть выпуск: кнопка «Установить» вызывает UpdateExtension', async () => {
    const app = makeApp(INFO({ version: '', available: false, latest: '1.3.0', update_ready: true, update_via: 'crx' }));
    window.go = { app: { App: app } };
    renderPage();
    const btn = await waitFor(() => {
      const card = extCard();
      expect(card).toBeTruthy();
      return within(card).getByRole('button', { name: 'Установить' });
    });
    fireEvent.click(btn);
    await waitFor(() => expect(app.UpdateExtension).toHaveBeenCalledTimes(1));
  });

  it('сервер недоступен и пакета нет: приглушённая подсказка, без кнопки', async () => {
    const app = makeApp(INFO({ version: '', available: false, server_error: 'сервер: http 503' }));
    window.go = { app: { App: app } };
    renderPage();
    const card = await waitFor(() => {
      const c = extCard();
      expect(c).toBeTruthy();
      expect(c.querySelector('.upd-status.none')).toBeTruthy();
      return c;
    });
    expect(card.textContent).toContain('Сервер недоступен');
    expect(within(card).queryByRole('button', { name: 'Обновить' })).toBeNull();
    expect(within(card).queryByRole('button', { name: 'Установить' })).toBeNull();
  });

  it('is_tester=true: вкладка «Данные и диагностика» видна', async () => {
    const app = makeApp(INFO(), { is_tester: true, login: 'u' });
    window.go = { app: { App: app } };
    renderPage();
    const tab = await waitFor(() => screen.getByRole('tab', { name: 'Данные и диагностика' }));
    expect(tab).toBeTruthy();
    fireEvent.click(tab);
    await waitFor(() => expect(screen.getByText('История запросов')).toBeTruthy());
  });

  it('is_tester=false/нет поля: вкладки «Данные и диагностика» нет вовсе', async () => {
    const app = makeApp(INFO(), { login: 'u' });
    window.go = { app: { App: app } };
    renderPage();
    await waitFor(() => expect(app.AccountMe).toHaveBeenCalled());
    expect(screen.queryByRole('tab', { name: 'Данные и диагностика' })).toBeNull();
  });

  it('компонентные ряды: tray/tgproxy/service, «Обновить» гонит UpdateComponent(id); тумблера «Авто» и blocked-подписи нет', async () => {
    const app = makeApp(INFO({
      compUpdates: {
        tray: { version: '1.0.0', latest: '1.1.0', update_needed: true, notes: '- Новая панель трея' },
        tgproxy: { version: '2.0.0', latest: '2.0.0', update_needed: false },
        service: { version: '', latest: '', update_needed: false, blocked_reason: 'версия X уже входит в полный релиз на этой машине' },
      },
    }));
    window.go = { app: { App: app } };
    renderPage();
    const updBtn = await waitFor(() => screen.getByRole('button', { name: 'Обновить' }));
    expect(screen.getByText('Доступно')).toBeTruthy();
    expect(screen.getByText('v1.1.0')).toBeTruthy();
    expect(screen.getByText('ZPUI-Tray')).toBeTruthy();
    expect(screen.getByText('TG-прокси')).toBeTruthy();
    fireEvent.click(updBtn);
    // биндинг go-агента передаёт в UpdateComponent строку id компонента
    await waitFor(() => expect(app.UpdateComponent).toHaveBeenCalledWith('tray'));
    // тумблер «Авто» убран с карточек: режим один на всех — глобальный
    // тумблер «Авто-установка обновлений»
    expect(screen.queryAllByRole('switch', { name: 'Авто' }).length).toBe(0);
    // blocked_reason не рендерится вовсе (решение владельца 06.12)
    expect(screen.queryByText('версия X уже входит в полный релиз на этой машине')).toBeNull();
  });

  it('компонент с notes: клик по версии открывает «Что нового» без запроса', async () => {
    const app = makeApp(INFO({
      compUpdates: {
        tray: { version: '1.1.0', latest: '', update_needed: false, notes: '- Панель трея обновлена' },
        tgproxy: { version: '2.0.0', notes: '' },
      },
    }));
    window.go = { app: { App: app } };
    renderPage();
    const verBtn = await waitFor(() => screen.getByRole('button', { name: 'v1.1.0' }));
    fireEvent.click(verBtn);
    expect(await screen.findByText('- Панель трея обновлена')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'v2.0.0' })).toBeNull();
  });

  it('нет данных компонентных обновлений: ряды всё равно видны, версия «—», без свитчей', async () => {
    const app = makeApp(INFO());
    window.go = { app: { App: app } };
    renderPage();
    await waitFor(() => expect(app.GetExtensionInfo).toHaveBeenCalled());
    expect(screen.getByText('ZPUI-Tray')).toBeTruthy();
    expect(screen.getByText('TG-прокси')).toBeTruthy();
    expect(screen.getByText('ZPUI-Service')).toBeTruthy();
    const compCards = [...document.querySelectorAll('.upd-card')]
      .filter((c) => /ZPUI-Tray|TG-прокси|ZPUI-Service/.test(c.textContent));
    expect(compCards.length).toBe(3);
    for (const c of compCards) {
      expect(c.textContent).toContain('—');
      expect(c.querySelector('[role="switch"]')).toBeNull();
    }
  });

  it('поведение и запуск: «Проверка обновлений» нет, «Авто-установка обновлений» без описания, пишет auto_install_updates', async () => {
    const app = makeApp(INFO(), { is_tester: true, login: 'u' });
    window.go = { app: { App: app } };
    renderPage();
    // старого тумблера больше нет
    expect(screen.queryByText('Проверка обновлений')).toBeNull();
    // описание под тумблером убрано (решение владельца 06.12)
    expect(screen.queryByText('Приложение скачивает доступные обновления и применяет их при следующем запуске')).toBeNull();
    // тумблер по умолчанию выключен, клик пишет конфиг
    const sw = await waitFor(() => screen.getByRole('switch', { name: 'Авто-установка обновлений' }));
    expect(sw.getAttribute('aria-checked')).toBe('false');
    fireEvent.click(sw);
    expect(sw.getAttribute('aria-checked')).toBe('true');
    await waitFor(() => expect(app.SetConfig).toHaveBeenCalledWith({ auto_install_updates: true }), { timeout: 2000 });
  });
});
