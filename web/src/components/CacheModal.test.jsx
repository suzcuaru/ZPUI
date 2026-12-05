import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { I18nProvider } from '../i18n';
import CacheModal from './CacheModal';
import { apiCacheInvalidate } from '../api';
import ru from '../locales/ru.json';

// Модалка очистки кешей: списки кешей + настройка «Авто-очистка при запуске»
// (config.cache_autoclean — тот же ключ, что и ряд в настройках; поле
// аддитивное, бэкенд может ещё не знать ключ — чтение даёт «выкл»).

const INFO = {
  items: [
    { key: 'network', label: 'Кеш сети', status: 'ok', detail: '' },
    { key: 'discord', label: 'Кеш Discord', status: 'warn', detail: '240 МБ' },
  ],
};

function makeApp(cfg = {}) {
  return {
    GetCacheInfo: vi.fn().mockResolvedValue(INFO),
    GetConfig: vi.fn().mockResolvedValue({ theme: 'dark', ...cfg }),
    SetConfig: vi.fn().mockResolvedValue({ status: 'ok' }),
    ClearZapretCache: vi.fn().mockResolvedValue({ lines: ['очищено'] }),
  };
}

function setup(cfg) {
  const app = makeApp(cfg);
  window.go = { app: { App: app } };
  const utils = render(
    <I18nProvider>
      <CacheModal open onClose={() => {}} />
    </I18nProvider>,
  );
  return { app, utils };
}

beforeEach(() => {
  apiCacheInvalidate();
});

afterEach(() => {
  delete window.go;
});

describe('CacheModal: авто-очистка при запуске', () => {
  it('тумблер с подписью виден и отражает config.cache_autoclean', async () => {
    const { app } = setup({ cache_autoclean: true });
    const sw = await waitFor(() => {
      const el = screen.getByRole('switch');
      expect(el.getAttribute('aria-checked')).toBe('true');
      return el;
    });
    expect(screen.getByText(ru.cache.autoclean)).toBeTruthy();
    expect(screen.getByText(ru.cache.autocleanDesc)).toBeTruthy();
    await waitFor(() => expect(app.GetConfig).toHaveBeenCalled());
    expect(sw.getAttribute('aria-checked')).toBe('true');
  });

  it('клик по тумблеру пишет cache_autoclean через SetConfig (debounced)', async () => {
    const { app } = setup({});
    const sw = await waitFor(() => screen.getByRole('switch'));
    expect(sw.getAttribute('aria-checked')).toBe('false');
    fireEvent.click(sw);
    expect(sw.getAttribute('aria-checked')).toBe('true');
    await waitFor(() => expect(app.SetConfig).toHaveBeenCalledWith({ cache_autoclean: true }), { timeout: 2000 });
  });

  it('ключа нет в конфиге (старый бэкенд): тумблер выключен, клик работает', async () => {
    const { app } = setup(null);
    const sw = await waitFor(() => screen.getByRole('switch'));
    expect(sw.getAttribute('aria-checked')).toBe('false');
    fireEvent.click(sw);
    await waitFor(() => expect(app.SetConfig).toHaveBeenCalledWith({ cache_autoclean: true }), { timeout: 2000 });
  });

  it('выбор кешей: чекбоксы, «Очистить выбранное» гонит маршрут по таргету, выбор сохраняется', async () => {
    const { app } = setup({});
    const cb = await screen.findByRole('checkbox', { name: 'Кеш Discord' });
    fireEvent.click(cb);
    const clearBtn = screen.getByRole('button', { name: ru.zapret.cacheClearSelected.replace('{n}', '1') });
    fireEvent.click(clearBtn);
    await waitFor(() => expect(app.ClearZapretCache).toHaveBeenCalledWith('discord'));
    expect(JSON.parse(localStorage.getItem('zpui:cache-clear-sel'))).toEqual(['discord']);
  });
});
