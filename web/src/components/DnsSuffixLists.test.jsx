import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { render, waitFor, fireEvent } from '@testing-library/react';
import DnsSuffixLists from './DnsSuffixLists';
import { I18nProvider } from '../i18n';
import { ToastProvider } from '../context/ToastContext';

// Подвкладка «Списки» (суффикс-лист антиподмены, спека 04.12 §3): список
// доменов с источником, удаление ручных, добавление строкой, сброс к
// встроенному. Сохранение — явный POST dns_antipoison_suffixes.

const CFG = (suffixes) => ({
  antipoison: 'nxdomain_wait',
  antipoison_suffix_enabled: true,
  antipoison_suffixes: suffixes === undefined ? null : suffixes,
});

function makeApp() {
  return {
    SetConfig: vi.fn().mockResolvedValue({ status: 'ok' }),
  };
}

function renderPanel(app, cfg, onApplied) {
  window.go = { app: { App: app } };
  return render(
    <I18nProvider>
      <ToastProvider value={() => {}}>
        <DnsSuffixLists cfg={cfg} onApplied={onApplied} />
      </ToastProvider>
    </I18nProvider>
  );
}

function rows(container) {
  return [...container.querySelectorAll('.dns-lists-row')];
}

beforeEach(() => {
  localStorage.removeItem('zpui-lang');
});

afterEach(() => {
  delete window.go;
});

describe('DnsSuffixLists: список доменов', () => {
  it('нет поля в конфиге — встроенный список: 4 домена с источником «Встроенный», удаление заблокировано', async () => {
    const app = makeApp();
    const { container } = renderPanel(app, CFG());
    const list = await waitFor(() => {
      const el = container.querySelector('.dns-lists-body');
      expect(el).toBeTruthy();
      return el;
    });
    const rws = rows(container);
    expect(rws).toHaveLength(4);
    expect(list.textContent).toContain('youtube.com');
    expect(list.textContent).toContain('googlevideo.com');
    for (const r of rws) {
      expect(r.textContent).toContain('Встроенный');
      const del = r.querySelector('.dns-row-del');
      expect(del.disabled).toBe(true);
    }
    expect(container.textContent).toContain('Доменов: 4');
    expect(app.SetConfig).not.toHaveBeenCalled();
  });

  it('ручной список из конфига: источник «Ручной», удаление сохраняет список без удалённого домена', async () => {
    const app = makeApp();
    const onApplied = vi.fn();
    const { container } = renderPanel(app, CFG(['youtube.com', 'example.org']), onApplied);
    await waitFor(() => expect(rows(container)).toHaveLength(2));
    for (const r of rows(container)) {
      expect(r.textContent).toContain('Ручной');
      expect(r.querySelector('.dns-row-del').disabled).toBe(false);
    }
    const del = rows(container)[1].querySelector('.dns-row-del');
    fireEvent.click(del);
    await waitFor(() => {
      expect(app.SetConfig).toHaveBeenCalledWith({ dns_antipoison_suffixes: ['youtube.com'] });
    });
    expect(onApplied).toHaveBeenCalledTimes(1);
  });

  it('объекты {value, source} от бэкенда читаются: server-домен показан и защищён от удаления', async () => {
    const app = makeApp();
    const { container } = renderPanel(app, CFG([
      { value: 'push.services.mozilla.com', source: 'server' },
      'my-list.example',
    ]));
    await waitFor(() => expect(rows(container)).toHaveLength(2));
    expect(rows(container)[0].textContent).toContain('Сервер');
    expect(rows(container)[0].querySelector('.dns-row-del').disabled).toBe(true);
    expect(rows(container)[1].textContent).toContain('Ручной');
  });
});

describe('DnsSuffixLists: добавление и сброс', () => {
  it('валидный домен добавляется строкой (Enter или кнопка) и сохраняется', async () => {
    const app = makeApp();
    const onApplied = vi.fn();
    const { container } = renderPanel(app, CFG(['youtube.com']), onApplied);
    const input = await waitFor(() => {
      const el = container.querySelector('.dns-lists-input');
      expect(el).toBeTruthy();
      return el;
    });
    fireEvent.change(input, { target: { value: 'Example.ORG' } });
    // Регистр нормализуется, кнопка активна
    const add = [...container.querySelectorAll('.dns-lists-add .btn')]
      .find((b) => b.textContent.includes('Добавить'));
    await waitFor(() => expect(add.disabled).toBe(false));
    fireEvent.click(add);
    await waitFor(() => {
      expect(app.SetConfig).toHaveBeenCalledWith({ dns_antipoison_suffixes: ['youtube.com', 'example.org'] });
    });
    expect(onApplied).toHaveBeenCalledTimes(1);
    expect(input.value).toBe('');
  });

  it('невалидный или дублирующий домен блокирует добавление с пояснением', async () => {
    const app = makeApp();
    const { container } = renderPanel(app, CFG(['youtube.com']));
    const input = await waitFor(() => {
      const el = container.querySelector('.dns-lists-input');
      expect(el).toBeTruthy();
      return el;
    });
    const add = [...container.querySelectorAll('.dns-lists-add .btn')]
      .find((b) => b.textContent.includes('Добавить'));

    fireEvent.change(input, { target: { value: 'bad domain!' } });
    await waitFor(() => expect(add.disabled).toBe(true));
    expect(container.querySelector('.dns-ap-note.err').textContent).toContain('Некорректный');
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(app.SetConfig).not.toHaveBeenCalled();

    fireEvent.change(input, { target: { value: 'youtube.com' } });
    await waitFor(() => {
      expect(container.querySelector('.dns-ap-note.err').textContent).toContain('уже в списке');
    });
    expect(add.disabled).toBe(true);
    expect(app.SetConfig).not.toHaveBeenCalled();
  });

  it('«Встроенный список» возвращает дефолтный набор и сохраняет его', async () => {
    const app = makeApp();
    const { container } = renderPanel(app, CFG(['example.org']));
    await waitFor(() => expect(rows(container)).toHaveLength(1));
    const reset = [...container.querySelectorAll('.dns-head-actions .btn')]
      .find((b) => b.textContent.includes('Встроенный список'));
    fireEvent.click(reset);
    await waitFor(() => {
      expect(app.SetConfig).toHaveBeenCalledWith({
        dns_antipoison_suffixes: [
          'youtube.com',
          'googlevideo.com',
          'youtubei.googleapis.com',
          'youtube-nocookie.com',
        ],
      });
    });
    await waitFor(() => expect(rows(container)).toHaveLength(4));
    expect(container.textContent).toContain('googlevideo.com');
  });
});
