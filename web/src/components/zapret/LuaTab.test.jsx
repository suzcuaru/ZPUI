import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import LuaTab from './LuaTab';
import { I18nProvider } from '../../i18n';
import { ToastProvider } from '../../context/ToastContext';
import { ConfirmProvider } from '../ui/ConfirmDialog';

// LuaTab — «Lua-списки»: файлы каталога <zapret>/lua (имя/размер/дата/метка
// «из дистрибутива»), добавление пользовательского .lua (≤256 КБ, имя и
// содержимое), удаление только пользовательских с подтверждением, открыть
// папку. available:false / нет маршрута — заглушка (гейт подвкладки —
// status.zapret.lua.available в ZapretPage).

const FILES = [
  { name: 'zapret-antidpi.lua', size: 45 * 1024, modified: '2026-11-02T10:00:00Z', builtin: true },
  { name: 'blobs.lua', size: 1200, modified: '', builtin: true },
  { name: 'my-list.lua', size: 3 * 1024, modified: '2026-12-01T08:30:00Z', builtin: false },
];

function makeApp(list = { status: 'ok', available: true, files: FILES }) {
  return {
    LuaList: vi.fn().mockResolvedValue(list),
    LuaAdd: vi.fn().mockResolvedValue({ status: 'ok' }),
    LuaRemove: vi.fn().mockResolvedValue({ status: 'ok' }),
    LuaOpenFolder: vi.fn().mockResolvedValue({ status: 'ok' }),
  };
}

function renderTab(app) {
  window.go = { app: { App: app } };
  return render(
    <I18nProvider>
      <ToastProvider value={() => {}}>
        <ConfirmProvider>
          <LuaTab />
        </ConfirmProvider>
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

describe('LuaTab: список файлов', () => {
  it('файлы: имя, размер в КБ, дата; метка «из дистрибутива» на builtin', async () => {
    const app = makeApp();
    const { container } = renderTab(app);
    await screen.findByText('zapret-antidpi.lua');
    const rows = [...container.querySelectorAll('.lua-row')];
    expect(rows).toHaveLength(3);
    // Builtin-метка только на дистрибутивных
    const badges = rows.filter((r) => r.querySelector('.lua-badge'));
    expect(badges).toHaveLength(2);
    expect(rows[2].querySelector('.lua-badge')).toBeNull();
    // Размер в КБ: 45 КБ ровно, 1200 байт → 1 КБ минимум
    expect(rows[0].textContent).toContain('45');
    expect(rows[1].textContent).toContain('КБ');
    // Дата модификации юзер-формат; пустая — не рисуется
    expect(rows[2].querySelector('.lua-meta').textContent).not.toBe('');
    expect(rows[1].querySelector('.lua-meta').textContent).not.toContain('2026');
  });

  it('удаление скрыто у дистрибутивных, доступно у пользовательских', async () => {
    const app = makeApp();
    const { container } = renderTab(app);
    await screen.findByText('my-list.lua');
    const rows = [...container.querySelectorAll('.lua-row')];
    expect(rows[0].querySelector('.lua-del')).toBeNull();
    expect(rows[1].querySelector('.lua-del')).toBeNull();
    expect(rows[2].querySelector('.lua-del')).toBeTruthy();
  });

  it('удаление пользовательского файла — после подтверждения LuaRemove', async () => {
    const app = makeApp();
    const { container } = renderTab(app);
    await screen.findByText('my-list.lua');
    fireEvent.click(container.querySelector('.lua-del'));
    // ConfirmDialog: подтверждение (кнопка диалога — внутри .cfm-modal;
    // имя «Удалить» совпадает с aria-label кнопки-инициатора)
    const dlgBtn = await waitFor(() => {
      const btns = [...screen.getAllByRole('button', { name: 'Удалить' })].filter((b) => b.closest('.cfm-modal'));
      expect(btns).toHaveLength(1);
      return btns[0];
    });
    fireEvent.click(dlgBtn);
    await waitFor(() => {
      expect(app.LuaRemove).toHaveBeenCalledTimes(1);
    });
    // Биндинг api() разворачивает body: LuaRemove(name)
    expect(app.LuaRemove.mock.calls[0][0]).toBe('my-list.lua');
  });

  it('пустой каталог — пустое состояние, но кнопки живы', async () => {
    const app = makeApp({ status: 'ok', available: true, files: [] });
    renderTab(app);
    await screen.findByText('Файлов нет');
    expect(screen.getByText('Добавить файл')).toBeTruthy();
    expect(screen.getByText('Открыть папку')).toBeTruthy();
  });

  it('available:false (zapret1 / версия < 2.0.0) — заглушка', async () => {
    const app = makeApp({ status: 'ok', available: false, files: [] });
    renderTab(app);
    await screen.findByText('Lua-списки недоступны');
    expect(screen.queryByText('Открыть папку')).toBeNull();
  });

  it('ошибка списка — заглушка, а не падение', async () => {
    const app = makeApp({ error: 'method_missing' });
    renderTab(app);
    await screen.findByText('Lua-списки недоступны');
  });
});

describe('LuaTab: добавление файла', () => {
  it('модалка добавления: имя + содержимое → LuaAdd({name, content})', async () => {
    const app = makeApp();
    renderTab(app);
    fireEvent.click(await screen.findByText('Добавить файл'));
    await screen.findByText('Имя файла');
    fireEvent.change(document.querySelector('.lua-name-input'), { target: { value: 'my-list.lua' } });
    fireEvent.change(document.querySelector('.lua-content'), { target: { value: '-- rule\nreturn {}' } });
    // Кнопок «Добавить файл» две (шапка + футер модалки) — жмём модальную
    const saveBtn = [...screen.getAllByRole('button', { name: 'Добавить файл' })].find((b) => b.closest('.modal'));
    fireEvent.click(saveBtn);
    await waitFor(() => {
      expect(app.LuaAdd).toHaveBeenCalledTimes(1);
    });
    // Биндинг api() разворачивает body: LuaAdd(name, content)
    expect(app.LuaAdd.mock.calls[0][0]).toBe('my-list.lua');
    expect(app.LuaAdd.mock.calls[0][1]).toBe('-- rule\nreturn {}');
  });

  it('имя без .lua — LuaAdd не вызывается', async () => {
    const app = makeApp();
    renderTab(app);
    fireEvent.click(await screen.findByText('Добавить файл'));
    await screen.findByText('Имя файла');
    fireEvent.change(document.querySelector('.lua-name-input'), { target: { value: 'notes.txt' } });
    fireEvent.change(document.querySelector('.lua-content'), { target: { value: 'x' } });
    const saveBtn = [...screen.getAllByRole('button', { name: 'Добавить файл' })].find((b) => b.closest('.modal'));
    fireEvent.click(saveBtn);
    await waitFor(() => {
      expect(app.LuaAdd).not.toHaveBeenCalled();
    });
  });

  it('«Открыть папку» вызывает LuaOpenFolder', async () => {
    const app = makeApp();
    renderTab(app);
    fireEvent.click(await screen.findByText('Открыть папку'));
    await waitFor(() => {
      expect(app.LuaOpenFolder).toHaveBeenCalledTimes(1);
    });
  });
});
