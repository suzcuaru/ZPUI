import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { render, waitFor, within, fireEvent } from '@testing-library/react';
import DnsPage from './DnsPage';
import { I18nProvider } from '../i18n';
import { ToastProvider } from '../context/ToastContext';
import { ConfirmProvider } from '../components/ui/ConfirmDialog';
import { apiCacheInvalidate } from '../api';

// Компактная сетка вкладки DNS: строка-сводка (статус · режим · апстримы),
// три равные колонки, WARP одной строкой. Пул апстримов резолвера читается
// из нового поля pool (мультиапстрим), при его отсутствии — fallback на
// легаси upstreams. Адрес DoH-шаблона показывается один раз (без дублей).

const CFG = (over = {}) => ({
  status: 'ok',
  enabled: true,
  xbox_enabled: false,
  locked_custom: false,
  locked_providers: false,
  health: null,
  proxy_running: true,
  proxy_mode: true,
  providers: [
    { id: 'cloudflare', name: 'Cloudflare', enabled: true, ipv4: ['1.1.1.1', '1.0.0.1'], ipv6: [], doh: 'https://cloudflare-dns.com/dns-query', blocked: false, reason: '' },
    { id: 'google', name: 'Google', enabled: false, ipv4: ['8.8.8.8', '8.8.4.4'], ipv6: [], doh: '', blocked: false, reason: '' },
  ],
  custom: [],
  ...over,
});

const CURRENT = {
  status: 'ok',
  active: true,
  static_ip: false,
  ipv4: ['127.0.0.1'],
  ipv6: [],
  ip: '192.168.1.10',
  subnet: '255.255.255.0',
};

const PROXY_POOL = {
  status: 'ok',
  running: true,
  pool: [
    { server: 'https://dns.google/dns-query', doh: true, ok: true, last_ms: 12 },
    { server: '9.9.9.9', ok: true, last_ms: 31 },
  ],
  queries: 100,
  cached: 20,
};

const PROXY_LEGACY = {
  status: 'ok',
  running: true,
  upstreams: [
    { id: 'custom:abc', addr: '127.0.0.1', type: 'plain', alive: true, rtt_ms: 3, last_error: '', active: true },
    { id: '', addr: 'https://dns.adguard-dns.com/dns-query', type: 'doh', alive: false, rtt_ms: 0, last_error: 'timeout', active: false },
  ],
};

function makeApp({ cfg = CFG(), current = CURRENT, proxy = PROXY_POOL, warp = { status: 'ok', available: false } } = {}) {
  return {
    GetDnsConfig: vi.fn().mockResolvedValue(cfg),
    GetCurrentDns: vi.fn().mockResolvedValue(current),
    GetDnsProxyStatus: vi.fn().mockResolvedValue(proxy),
    GetWarpStatus: vi.fn().mockResolvedValue(warp),
    GetDnsRemoteProviders: vi.fn().mockResolvedValue({ status: 'ok', version: 2, synced_at: '2026-12-01T10:00:00Z' }),
  };
}

function renderPage(app) {
  window.go = { app: { App: app } };
  return render(
    <I18nProvider>
      <ToastProvider value={() => {}}>
        <ConfirmProvider>
          <DnsPage status={{}} />
        </ConfirmProvider>
      </ToastProvider>
    </I18nProvider>
  );
}

function cols(container) {
  return container.querySelectorAll('.dns-cols > .dns-panel');
}

beforeEach(() => {
  apiCacheInvalidate();
});

afterEach(() => {
  delete window.go;
});

describe('DnsPage: компактная сетка и пул апстримов', () => {
  it('объединённая сводка: главная группа + сегмент резолвера, системная группа приглушена справа', async () => {
    const app = makeApp();
    const { container } = renderPage(app);
    const summary = await waitFor(() => {
      const el = container.querySelector('.dns-summary');
      expect(el).toBeTruthy();
      expect(el.textContent).toContain('Включён');
      return el;
    });
    // Левая группа — главное: режим и апстримы собраны в один чип-сегмент,
    // «Локальный резолвер» сокращён до «Резолвер» (полное имя — только в
    // заголовке колонки резолвера)
    const seg = summary.querySelector('.dns-summary-seg');
    expect(seg).toBeTruthy();
    expect(seg.textContent).toContain('Резолвер');
    expect(seg.textContent).toContain('Апстримы: 2/2 · 12 ms');
    expect(summary.querySelector('.dns-summary-gap')).toBeTruthy();
    expect(summary.querySelector('.dns-summary-boundary')).toBeTruthy();
    // Правая группа — системное, короткие подписи (полные — в тултипах)
    expect(summary.textContent).toContain('Применён');
    expect(summary.textContent).toContain('ZPUI DNS');
    expect(summary.textContent).not.toContain('ZPUI · локальный DNS');
    expect(summary.textContent).not.toContain('Локальный резолвер');
    const staticGrp = summary.querySelector('.dns-summary-static');
    expect(staticGrp).toBeTruthy();
    expect(staticGrp.textContent).toContain('Статический IP');
    expect(summary.textContent).toContain('192.168.1.10 · 255.255.255.0');
    // Отдельной полосы больше нет
    expect(container.querySelector('.dns-status')).toBeNull();
    // Три колонки: резолвер · свои записи · провайдеры
    const panels = cols(container);
    expect(panels).toHaveLength(3);
    expect(within(panels[0]).getByText('Локальный резолвер')).toBeTruthy();
    expect(within(panels[1]).getByText('DNS', { exact: false })).toBeTruthy();
    expect(within(panels[2]).getByText('Базовые провайдеры')).toBeTruthy();
    // WARP — одна строка внизу
    const warp = container.querySelector('.dns-warp');
    expect(warp).toBeTruthy();
    expect(warp.querySelector('.dns-warp-row')).toBeTruthy();
    expect(warp.textContent).toContain('Cloudflare WARP');
  });

  it('подвкладки: по умолчанию «Основное» (колонки), «Списки» показывает суффикс-лист', async () => {
    const app = makeApp();
    const { container } = renderPage(app);
    await waitFor(() => expect(cols(container)).toHaveLength(3));
    const subtabLists = [...container.querySelectorAll('.subtab')]
      .find((b) => b.textContent.includes('Списки'));
    expect(subtabLists).toBeTruthy();
    fireEvent.click(subtabLists);
    const lists = await waitFor(() => {
      const el = container.querySelector('.dns-lists');
      expect(el).toBeTruthy();
      return el;
    });
    // Встроенный суффикс-лист антиподмены вместо колонок
    expect(lists.textContent).toContain('youtube.com');
    expect(lists.querySelectorAll('.dns-lists-row')).toHaveLength(4);
    expect(container.querySelector('.dns-cols')).toBeNull();
    // Назад — колонки возвращаются
    const subtabMain = [...container.querySelectorAll('.subtab')]
      .find((b) => b.textContent.includes('Основное'));
    fireEvent.click(subtabMain);
    await waitFor(() => expect(cols(container)).toHaveLength(3));
  });

  it('счётчик-ссылка антиподмены открывает подвкладку «Списки»', async () => {
    const app = makeApp();
    const { container } = renderPage(app);
    const count = await waitFor(() => {
      const el = container.querySelector('.dns-antipoison-count');
      expect(el).toBeTruthy();
      return el;
    });
    expect(count.textContent).toContain('4');
    fireEvent.click(count);
    await waitFor(() => expect(container.querySelector('.dns-lists')).toBeTruthy());
  });

  it('пул мультиапстрима: DoH-шаблон показан один раз (хост вместо полного URL)', async () => {
    const { container } = renderPage(makeApp());
    const resolver = await waitFor(() => {
      const p = cols(container)[0];
      expect(p.textContent).toContain('dns.google');
      return p;
    });
    const rows = resolver.querySelectorAll('.dns-uprow');
    expect(rows).toHaveLength(2);
    // Полный адрес не дублируется и вообще не выступает текстом строки
    expect(resolver.textContent).not.toContain('https://dns.google/dns-query');
    expect(within(rows[0]).getByText('dns.google')).toBeTruthy();
    expect(within(rows[0]).getByText('DoH')).toBeTruthy();
    expect(within(rows[0]).getByText('12 ms')).toBeTruthy();
    // Незнакомый адрес — как есть моно-шрифтом, с чипом ms
    expect(within(rows[1]).getByText('9.9.9.9')).toBeTruthy();
    expect(within(rows[1]).getByText('31 ms')).toBeTruthy();
  });

  it('нет поля pool — fallback на легаси upstreams (active и last_error читаются)', async () => {
    const { container } = renderPage(makeApp({ proxy: PROXY_LEGACY }));
    const resolver = await waitFor(() => {
      const p = cols(container)[0];
      expect(p.querySelectorAll('.dns-uprow')).toHaveLength(2);
      return p;
    });
    const rows = resolver.querySelectorAll('.dns-uprow');
    // Известный адрес (loopback) показан человеческим именем, адрес — в тултипе
    expect(within(rows[0]).getByText('ZPUI · локальный DNS')).toBeTruthy();
    expect(rows[0].className).toContain('on');
    // Мёртвый DoH-апстрим: хост из URL, одна строка, без дублей
    expect(rows[1].textContent).toContain('dns.adguard-dns.com');
    expect(rows[1].textContent).not.toContain('https://dns.adguard-dns.com/dns-query');
    expect(within(rows[1]).getByText('—')).toBeTruthy();
    // Сводка по легаси-строкам: 1 из 2 живых, лучший RTT 3 ms
    const summary = container.querySelector('.dns-summary');
    expect(summary.textContent).toContain('Апстримы: 1/2 · 3 ms');
  });
});
