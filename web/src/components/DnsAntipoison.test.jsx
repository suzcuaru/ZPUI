import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { render, waitFor, fireEvent } from '@testing-library/react';
import DnsAntipoison from './DnsAntipoison';
import { I18nProvider } from '../i18n';
import { ToastProvider } from '../context/ToastContext';

// DNS-антиподмена (спека 04.12 §3): селектор режима (4 значения) и тумблер
// суффикс-листа сохраняются через useDebouncedSave('/api/config'); счётчик
// «Доменов: N» — ссылка на подвкладку «Списки» (модалка редактора убрана).

const CFG = (over = {}) => ({
  antipoison: 'nxdomain_wait',
  antipoison_suffix_enabled: false,
  antipoison_suffixes: null,
  ...over,
});

function makeApp() {
  return {
    SetConfig: vi.fn().mockResolvedValue({ status: 'ok' }),
  };
}

function renderPanel(app, cfg, { onOpenLists } = {}) {
  window.go = { app: { App: app } };
  return render(
    <I18nProvider>
      <ToastProvider value={() => {}}>
        <DnsAntipoison cfg={cfg} onOpenLists={onOpenLists} />
      </ToastProvider>
    </I18nProvider>
  );
}

beforeEach(() => {
  localStorage.removeItem('zpui-lang');
});

afterEach(() => {
  delete window.go;
});

describe('DnsAntipoison: селектор режима', () => {
  it('показывает текущий режим и все четыре варианта в попапе', async () => {
    const app = makeApp();
    const { container } = renderPanel(app, CFG());
    const trigger = await waitFor(() => {
      const el = container.querySelector('.dns-antipoison-mode .ui-select-btn');
      expect(el).toBeTruthy();
      return el;
    });
    expect(trigger.textContent).toContain('Ждать DoH при NXDOMAIN');
    fireEvent.click(trigger);
    const pop = await waitFor(() => {
      const el = document.querySelector('.ui-select-pop');
      expect(el).toBeTruthy();
      return el;
    });
    const opts = [...pop.querySelectorAll('.ui-select-item')].map((b) => b.textContent);
    expect(opts).toHaveLength(4);
    expect(opts.join(' ')).toContain('Выкл');
    expect(opts.join(' ')).toContain('Суффикс-список DoH');
    expect(opts.join(' ')).toContain('Прогрев');
  });

  it('выбор «Выкл» сохраняет dns_antipoison=off (debounced)', async () => {
    const app = makeApp();
    const { container } = renderPanel(app, CFG());
    const trigger = await waitFor(() => {
      const el = container.querySelector('.dns-antipoison-mode .ui-select-btn');
      expect(el).toBeTruthy();
      return el;
    });
    fireEvent.click(trigger);
    await waitFor(() => expect(document.querySelector('.ui-select-pop')).toBeTruthy());
    const offBtn = [...document.querySelectorAll('.ui-select-item')]
      .find((b) => b.textContent.includes('Выкл'));
    fireEvent.click(offBtn);
    // Триггер оптимистично показывает новый режим
    expect(trigger.textContent).toContain('Выкл');
    await waitFor(() => {
      expect(app.SetConfig).toHaveBeenCalledTimes(1);
    });
    expect(app.SetConfig.mock.calls[0][0]).toEqual({ dns_antipoison: 'off' });
  });

  it('выбор warm_grace сохраняет режим «прогрев»', async () => {
    const app = makeApp();
    const { container } = renderPanel(app, CFG());
    const trigger = await waitFor(() => {
      const el = container.querySelector('.dns-antipoison-mode .ui-select-btn');
      expect(el).toBeTruthy();
      return el;
    });
    fireEvent.click(trigger);
    await waitFor(() => expect(document.querySelector('.ui-select-pop')).toBeTruthy());
    const warm = [...document.querySelectorAll('.ui-select-item')]
      .find((b) => b.textContent.includes('Прогрев'));
    fireEvent.click(warm);
    await waitFor(() => {
      expect(app.SetConfig).toHaveBeenCalledWith(expect.objectContaining({ dns_antipoison: 'warm_grace' }));
    });
  });
});

describe('DnsAntipoison: суффикс-лист', () => {
  it('тумблер суффикс-листа сохраняется', async () => {
    const app = makeApp();
    const { container } = renderPanel(app, CFG());
    const sw = await waitFor(() => {
      const el = container.querySelector('.dns-antipoison-suffix [role="switch"]');
      expect(el).toBeTruthy();
      return el;
    });
    expect(sw.getAttribute('aria-checked')).toBe('false');
    fireEvent.click(sw);
    await waitFor(() => {
      expect(app.SetConfig).toHaveBeenCalledWith({ dns_antipoison_suffixes_enabled: true });
    });
  });

  it('нет поля в конфиге — счётчик показывает встроенный список (4 домена)', async () => {
    const app = makeApp();
    const { container } = renderPanel(app, CFG());
    const count = await waitFor(() => {
      const el = container.querySelector('.dns-antipoison-count');
      expect(el).toBeTruthy();
      return el;
    });
    expect(count.textContent).toContain('4');
  });

  it('кнопка «Изменить» удалена; счётчик — ссылка, ведёт на подвкладку «Списки»', async () => {
    const app = makeApp();
    const onOpenLists = vi.fn();
    const { container } = renderPanel(app, CFG({ antipoison_suffixes: ['youtube.com'] }), { onOpenLists });
    // Кнопки редактора больше нет
    expect(container.querySelector('.dns-antipoison-edit')).toBeNull();
    expect(container.querySelector('.modal')).toBeNull();
    // Счётчик считается по конфиг-списку (1 домен), клик открывает подвкладку
    const count = await waitFor(() => {
      const el = container.querySelector('.dns-antipoison-count');
      expect(el).toBeTruthy();
      return el;
    });
    expect(count.textContent).toContain('1');
    fireEvent.click(count);
    expect(onOpenLists).toHaveBeenCalledTimes(1);
  });
});
