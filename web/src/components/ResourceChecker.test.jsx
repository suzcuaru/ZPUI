import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { I18nProvider } from '../i18n';
import { ToastProvider } from '../context/ToastContext';
import ResourceChecker from './ResourceChecker';
import { apiCacheInvalidate } from '../api';
import ru from '../locales/ru.json';

// «Проверить адрес»: сводка (вердикт + счётчики), единый список ресурсов
// с сортировкой по severity и статус-чипами, точечные «В обход»/«В DoH»
// (биндинг dns_suffix — graceful, если маршрута нет), история прогонов
// в localStorage со сравнением «до/после».

const QUICK_CLEAN = {
  report: {
    URL: 'https://example.com', Host: 'example.com',
    Direct: {
      Verdict: 'OK', Confidence: 'HIGH',
      TCP: { Ok: true, TimeMs: 12 }, TLS: { Ok: true, TimeMs: 30, Cert: 'example.com' },
      HTTP: { Ok: true, Status: 200, TimeMs: 60 },
    },
    Provider: { IP: '1.2.3.4', ISP: 'Test ISP', ASN: 'AS123', City: 'Москва', Country: 'RU' },
    Bypass: { Verdict: 'OK' },
    Status: 'WORKS', StatusNotes: [],
    Blocked: false, InUserList: false, CheckedAt: '',
  },
};

const DEEP_MIXED = {
  report: {
    host: 'example.com', url: 'https://example.com',
    main_verdict: 'OK', main_blocked: false,
    fetched: true, body_bytes: 1000,
    sub_resources: [
      { host: 'cdn.example.com', verdict: 'OK', blocked: false, ok: true, latency_ms: 20, reason: '' },
      { host: 'ads.example.net', verdict: 'TLS_BLOCK', blocked: true, ok: false, latency_ms: 0, reason: 'сброс соединения' },
      { host: 'slow.example.org', verdict: 'TIMEOUT', blocked: false, ok: false, latency_ms: 5000, reason: '' },
    ],
    subdomains: {
      candidates: 5, existing: 1,
      sub_resources: [
        { host: 'api.example.com', verdict: 'OK', blocked: false, ok: true, latency_ms: 30, reason: '' },
      ],
    },
    total: 4, blocked_count: 1, ok_count: 2, checked_at: '',
  },
};

const DEEP_FIXED = {
  report: {
    ...DEEP_MIXED.report,
    sub_resources: [
      { host: 'cdn.example.com', verdict: 'OK', blocked: false, ok: true, latency_ms: 20, reason: '' },
      { host: 'ads.example.net', verdict: 'OK', blocked: false, ok: true, latency_ms: 25, reason: '' },
      { host: 'slow.example.org', verdict: 'OK', blocked: false, ok: true, latency_ms: 90, reason: '' },
    ],
    blocked_count: 0, ok_count: 3,
  },
};

function makeApp({ quick = QUICK_CLEAN, deepFirst = DEEP_MIXED, deepSecond = DEEP_FIXED, suffixBinding = false } = {}) {
  let deepCalls = 0;
  return {
    CheckResource: vi.fn().mockResolvedValue(quick),
    CheckResourceDeep: vi.fn().mockImplementation(() => {
      deepCalls += 1;
      return Promise.resolve(deepCalls === 1 ? deepFirst : deepSecond);
    }),
    AddHostToUserList: vi.fn().mockResolvedValue({ status: 'ok', added: 1 }),
    AddHostsToUserList: vi.fn().mockResolvedValue({ status: 'ok', added: 1 }),
    AddDnsPoisonSuffix: vi.fn().mockImplementation((domain) => {
      if (!suffixBinding) return Promise.resolve(null);
      if (!domain) return Promise.resolve({ error: 'домен не задан' });
      return Promise.resolve({ status: 'ok', added: true });
    }),
  };
}

let app;
let toast;

function setup(opts) {
  app = makeApp(opts);
  toast = vi.fn();
  window.go = { app: { App: app } };
  render(
    <I18nProvider>
      <ToastProvider value={toast}>
        <ResourceChecker onClose={() => {}} />
      </ToastProvider>
    </I18nProvider>,
  );
}

async function runCheck(deep = false) {
  if (deep) {
    fireEvent.click(screen.getByRole('switch'));
  }
  fireEvent.change(screen.getByPlaceholderText(ru.checker.placeholder), { target: { value: 'example.com' } });
  fireEvent.click(screen.getByRole('button', { name: ru.common.check }));
  await waitFor(() => expect(document.querySelector('.rc-summary')).toBeTruthy());
}

beforeEach(() => {
  apiCacheInvalidate();
  localStorage.clear();
});

afterEach(() => {
  delete window.go;
  localStorage.clear();
});

describe('ResourceChecker: серьёзный анализ', () => {
  it('быстрая проверка: сводка «Чистый», счётчики, провайдер; списка ресурсов нет', async () => {
    setup();
    await runCheck();
    expect(screen.getByText(ru.checker.verdictClean)).toBeTruthy();
    expect(screen.getByText(ru.checker.sumBlocked.replace('{n}', '0'))).toBeTruthy();
    expect(screen.getByText('Test ISP')).toBeTruthy();
    expect(document.querySelector('.rc-res-row')).toBeNull();
  });

  it('глубокий разбор: сортировка по severity (блокировка сверху), счётчики сводки, чипы', async () => {
    setup();
    await runCheck(true);
    const hosts = [...document.querySelectorAll('.rc-res-row .rc-deep-host')].map((n) => n.textContent);
    expect(hosts[0]).toBe('ads.example.net');
    expect(hosts).toContain('api.example.com');
    expect(screen.getByText(ru.checker.sumBlocked.replace('{n}', '1'))).toBeTruthy();
    expect(screen.getByText(ru.checker.sumIssues.replace('{n}', '1'))).toBeTruthy();
    expect(document.querySelector('.rc-res-chip')).toBeTruthy();
  });

  it('биндинга DoH нет: кнопки «В DoH» скрыты; «В обход» из строки работает и зовёт «Перепроверить»', async () => {
    setup({ suffixBinding: false });
    await runCheck(true);
    expect(screen.queryByRole('button', { name: ru.checker.addToDoh + ' ads.example.net' })).toBeNull();
    const addBtn = screen.getByRole('button', { name: ru.checker.addToBypass + ' ads.example.net' });
    fireEvent.click(addBtn);
    await waitFor(() => expect(app.AddHostToUserList).toHaveBeenCalledWith('ads.example.net'));
    await waitFor(() => expect(screen.getByText(ru.checker.recheckBtn)).toBeTruthy());
    // «Перепроверить» перезапускает ту же цель в том же режиме
    fireEvent.click(screen.getByRole('button', { name: ru.checker.recheckBtn }));
    await waitFor(() => expect(app.CheckResourceDeep).toHaveBeenCalledTimes(2));
  });

  it('биндинг DoH есть: зонд проходит, клик шлёт {domain}, успех — тост', async () => {
    setup({ suffixBinding: true });
    await runCheck(true);
    await waitFor(() => expect(app.AddDnsPoisonSuffix).toHaveBeenCalled());
    const dohBtn = await waitFor(() => screen.getByRole('button', { name: ru.checker.addToDoh + ' ads.example.net' }));
    fireEvent.click(dohBtn);
    await waitFor(() => expect(app.AddDnsPoisonSuffix).toHaveBeenCalledWith('ads.example.net'));
    await waitFor(() => expect(toast).toHaveBeenCalledWith(ru.checker.dohAdded.replace('{host}', 'ads.example.net'), 'success'));
  });

  it('история: прогон сохраняется, «Сравнить» перезапускает цель и показывает «Исправлено»', async () => {
    setup();
    await runCheck(true);
    await waitFor(() => expect(JSON.parse(localStorage.getItem('zpui:checker-history')).length).toBe(1));
    fireEvent.click(screen.getByRole('button', { name: ru.checker.history }));
    const cmpBtn = await waitFor(() => screen.getByRole('button', { name: ru.checker.histCompare }));
    fireEvent.click(cmpBtn);
    await waitFor(() => expect(screen.getByText(ru.checker.diffFixed.replace('{n}', '1'))).toBeTruthy());
    expect(app.CheckResourceDeep).toHaveBeenCalledTimes(2);
  });

  it('второй прогон без блокировок сводится к «Чистый» в сводке', async () => {
    setup({ deepFirst: DEEP_FIXED });
    await runCheck(true);
    expect(screen.getByText(ru.checker.verdictClean)).toBeTruthy();
    expect(screen.getByText(ru.checker.sumBlocked.replace('{n}', '0'))).toBeTruthy();
  });
});
