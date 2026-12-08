import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import TuneModal from './TuneModal';
import { I18nProvider } from '../../i18n';
import { ToastProvider } from '../../context/ToastContext';

// TuneModal — авто-тюнер SMART: фазы с прогрессом и живым логом (события
// smart_tune:phase/log/done/error), применение ПОЛНОСТЬЮ автоматическое
// (кнопки «Применить» нет), повторный запуск во время работы запрещён,
// при blocks_remain — «Запустить Умный подбор» (событие zpui:open-autoselect).

function makeApp(over = {}) {
  return {
    SmartTuneStatus: vi.fn().mockResolvedValue({ status: 'idle', running: false, ...over.status }),
    SmartTuneStart: vi.fn().mockResolvedValue({ status: 'ok', running: true }),
    SmartTuneCancel: vi.fn().mockResolvedValue({ status: 'cancelling' }),
    ...over.app,
  };
}

function renderModal(app, props = {}) {
  window.go = { app: { App: app } };
  return render(
    <I18nProvider>
      <ToastProvider value={() => {}}>
        <TuneModal open={true} onClose={props.onClose || (() => {})} onApplied={props.onApplied || (() => {})} />
      </ToastProvider>
    </I18nProvider>
  );
}

beforeEach(() => {
  localStorage.removeItem('zpui-lang');
  // Шина событий ZPUI: capture-хендлеры для эмуляции smart_tune:*.
  const handlers = {};
  window.runtime = {
    EventsOn: (name, cb) => {
      (handlers[name] = handlers[name] || []).push(cb);
      return () => {};
    },
    EventsOff: () => {},
  };
  window.__tuneEmit = (name, data) => {
    for (const h of handlers[name] || []) h(data);
  };
});

afterEach(() => {
  delete window.go;
  delete window.runtime;
  delete window.__tuneEmit;
});

describe('TuneModal: запуск и фазы', () => {
  it('пока не запускали: интро, «Запустить» доступна, кнопки «Применить» нет', async () => {
    const app = makeApp();
    renderModal(app);
    await screen.findByText('Авто-настройка SMART');
    expect(screen.getByText('Запустить')).toBeTruthy();
    expect(screen.queryByText('Применить')).toBeNull();
    // Стартовый статус: не running
    expect(app.SmartTuneStatus).toHaveBeenCalled();
  });

  it('«Запустить» вызывает SmartTuneStart и блокирует повторный запуск', async () => {
    const app = makeApp();
    renderModal(app);
    await screen.findByText('Авто-настройка SMART');
    const startBtn = screen.getByText('Запустить');
    fireEvent.click(startBtn);
    await waitFor(() => {
      expect(app.SmartTuneStart).toHaveBeenCalledTimes(1);
    });
    await waitFor(() => {
      expect(screen.getByText('Отмена')).toBeTruthy();
    });
    // Повторный запуск во время работы запрещён
    expect(screen.getByText('Запустить').closest('button').disabled).toBe(true);
  });

  it('фаза и лог приходят событиями: заголовок фазы, прогресс, строки лога', async () => {
    const app = makeApp();
    renderModal(app);
    await screen.findByText('Авто-настройка SMART');
    fireEvent.click(screen.getByText('Запустить'));
    await waitFor(() => {
      expect(screen.getByText('Отмена')).toBeTruthy();
    });
    window.__tuneEmit('smart_tune:phase', { phase: 'audit', phase_index: 1, phases_total: 6, title: 'audit', progress: 20 });
    window.__tuneEmit('smart_tune:log', { msg: 'YouTube: блокирован' });
    window.__tuneEmit('smart_tune:log', { msg: 'Discord: блокирован голос' });
    await screen.findByText('Проверяем ресурсы');
    // Человеческая нумерация фазы: index+1/total (текст разбит на узлы — снимаем textContent)
    const phaseNum = document.querySelector('.tune-phase-num');
    expect(phaseNum).toBeTruthy();
    expect(phaseNum.textContent).toBe('2/6');
    const logBox = document.querySelector('.tune-log');
    expect(logBox.textContent).toContain('YouTube: блокирован');
    expect(logBox.textContent).toContain('Discord: блокирован голос');
  });

  it('модалка открыта во время работы тюнера — состояние подхватывается', async () => {
    const app = makeApp({ status: { status: 'running', running: true, phase: 'generate', phase_index: 2, phases_total: 6, progress: 45 } });
    renderModal(app);
    await screen.findByText('Подбираем настройки');
    expect(screen.getByText('Запустить').closest('button').disabled).toBe(true);
    expect(screen.getByText('Отмена')).toBeTruthy();
  });

  it('«Отмена» вызывает SmartTuneCancel', async () => {
    const app = makeApp({ status: { status: 'running', running: true, phase: 'audit', progress: 10 } });
    renderModal(app);
    await screen.findByText('Отмена');
    fireEvent.click(screen.getByText('Отмена'));
    await waitFor(() => {
      expect(app.SmartTuneCancel).toHaveBeenCalledTimes(1);
    });
  });
});

describe('TuneModal: итог «было → стало»', () => {
  const DONE = {
    ok: true,
    applied: true,
    config_before: { version: 'v4', blob_http_fake: false, googlevideo_repeats: 6, freeze_probe: false },
    config_after: { version: 'v5', blob_http_fake: true, googlevideo_repeats: 6, freeze_probe: true },
    blocked: [{ host: 'example.com', group: 'http' }],
    blocks_remain: true,
    strategies_top: [
      { name: 'general (ZPUI SMART).bat', score: 87, grade: 'S' },
      { name: 'general5.bat', score: 64, grade: 'B' },
    ],
  };

  it('после done: применено, дифф только по изменившимся, заблокированные, топ стратегий', async () => {
    const app = makeApp();
    const onApplied = vi.fn();
    renderModal(app, { onApplied });
    await screen.findByText('Авто-настройка SMART');
    window.__tuneEmit('smart_tune:done', DONE);
    await screen.findByText('Лучший вариант подобран и применён');
    expect(onApplied).toHaveBeenCalled();
    // Дифф: только изменившиеся ключи, в порядке групп (blob_http_fake раньше freeze_probe)
    expect(screen.getByText('Было → стало')).toBeTruthy();
    const rows = [...document.querySelectorAll('.tune-diff-row')];
    expect(rows).toHaveLength(2);
    expect(rows[0].textContent).toContain('HTTP-фейк');
    expect(rows[0].textContent).toContain('false');
    expect(rows[0].textContent).toContain('true');
    expect(rows[1].textContent).toContain('Проба заморозки');
    // Ничего не менявшееся (googlevideo_repeats) в диффе не участвует
    expect(rows[0].textContent).not.toContain('Повторы');
    // Заблокированные и топ
    expect(screen.getByText('example.com')).toBeTruthy();
    expect(screen.getByText('Остались заблокированными')).toBeTruthy();
    expect(screen.getByText('general (ZPUI SMART)')).toBeTruthy();
    expect(screen.getByText('87')).toBeTruthy();
  });

  it('blocks_remain: кнопка «Запустить Умный подбор» шлёт zpui:open-autoselect и закрывает модалку', async () => {
    const app = makeApp();
    const onClose = vi.fn();
    renderModal(app, { onClose });
    await screen.findByText('Авто-настройка SMART');
    window.__tuneEmit('smart_tune:done', DONE);
    const spy = vi.fn();
    window.addEventListener('zpui:open-autoselect', spy);
    fireEvent.click(await screen.findByText('Запустить Умный подбор'));
    expect(spy).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
    window.removeEventListener('zpui:open-autoselect', spy);
  });

  it('без изменений: «Параметры не менялись», без блока диффа', async () => {
    const app = makeApp();
    renderModal(app);
    await screen.findByText('Авто-настройка SMART');
    window.__tuneEmit('smart_tune:done', {
      ok: true,
      applied: true,
      config_before: { version: 'v5', blob_http_fake: true },
      config_after: { version: 'v5', blob_http_fake: true },
      blocked: [],
      blocks_remain: false,
    });
    await screen.findByText('Параметры не менялись — текущий вариант уже лучший');
    expect(document.querySelector('.tune-diff')).toBeNull();
    expect(screen.queryByText('Запустить Умный подбор')).toBeNull();
  });

  it('новые поля события done (waves, run_id, паспорт) не ломают итог (спека 2026-12-07)', async () => {
    const app = makeApp();
    const onApplied = vi.fn();
    renderModal(app, { onApplied });
    await screen.findByText('Авто-настройка SMART');
    window.__tuneEmit('smart_tune:done', {
      ok: true,
      applied: true,
      run_id: 'run-20261207-1607',
      passport: { id: 'sm-7f3a91c2d4be', created_at: '2026-12-07T16:07:41+03:00', operator: 'PJSC Rostelecom', asn: 'AS12389' },
      waves: [
        { wave: 0, attempts: 1, best_score: 86.2 },
        { wave: 1, attempts: 4, best_score: 89.35 },
      ],
      config_before: { version: 'v6', blob_http_fake: false },
      config_after: { version: 'v6', blob_http_fake: true },
      blocked: [],
      blocks_remain: false,
    });
    await screen.findByText('Лучший вариант подобран и применён');
    expect(onApplied).toHaveBeenCalled();
    expect(document.querySelector('.tune-diff-row')).toBeTruthy();
    expect(screen.queryByText(/run-20261207/)).toBeNull();
  });

  it('ошибка: сообщение и возможность повторить', async () => {
    const app = makeApp();
    renderModal(app);
    await screen.findByText('Авто-настройка SMART');
    window.__tuneEmit('smart_tune:error', { message: 'движок не отвечает' });
    await screen.findByText('Не получилось');
    expect(screen.getByText(/движок не отвечает/)).toBeTruthy();
    expect(screen.getByText('Запустить').closest('button').disabled).toBe(false);
  });
});
