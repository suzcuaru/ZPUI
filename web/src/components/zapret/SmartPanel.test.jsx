import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { render, screen, waitFor, fireEvent } from '@testing-library/react';
import SmartPanel from './SmartPanel';
import { I18nProvider } from '../../i18n';
import { ToastProvider } from '../../context/ToastContext';

// SmartPanel — «Наша стратегия» на вкладке Запрета: снимок (версия/хеш/бейдж
// applied + балл и тесты), редактор параметров (человекочитаемые подписи и
// описания, рецепты селектами с тултипами), кнопки Перестроить/Применить.
// Бейджи — по applied-статусам из спеки 04.12 §2; «служба не тот набор» —
// с пояснением под бейджем и уходом в зелёный после Применить (поллинг);
// нет маршрута/конфига — заглушка. Конфиг/схема — контракт бэка
// (internal/zapret/smart_constructor.go SmartSnapshot/SmartSchema).

const SCHEMA = [
  { key: 'googlevideo_recipe', type: 'select', options: ['v3', 'off'], labels: { v3: 'v3', off: 'off' } },
  { key: 'youtube_web_recipe', type: 'select', options: ['v4', 'v3', 'off'], labels: { v4: 'v4', v3: 'v3', off: 'off' } },
  { key: 'googlevideo_repeats', type: 'int', min: 1, max: 30 },
  { key: 'youtube_repeats', type: 'int', min: 1, max: 30 },
  { key: 'disorder_positions', type: 'string' },
  { key: 'blob_quic_fake', type: 'bool' },
  { key: 'blob_http_fake', type: 'bool' },
  { key: 'blob_discord_fake', type: 'bool' },
  { key: 'blob_game_fake', type: 'bool' },
  { key: 'freeze_probe', type: 'bool' },
];

const SNAP = (over = {}) => ({
  status: 'ok',
  available: true,
  schema: SCHEMA,
  config: {
    version: 5,
    hash: 'abcdef1234567890',
    googlevideo_recipe: 'v3',
    youtube_web_recipe: 'v4',
    googlevideo_repeats: 6,
    youtube_repeats: 2,
    disorder_positions: '1,sld+2,midsld+2',
    blob_quic_fake: true,
    blob_http_fake: false,
    blob_discord_fake: true,
    blob_game_fake: true,
    freeze_probe: false,
  },
  applied: true,
  applied_reason: '',
  score: 87,
  tests: { freeze: 91, video: 84, avail: 96 },
  ...over,
});

function makeApp(snap) {
  return {
    SmartGet: vi.fn().mockResolvedValue(snap),
    SmartSet: vi.fn().mockResolvedValue({ status: 'ok' }),
    SmartApply: vi.fn().mockResolvedValue({ status: 'ok' }),
  };
}

function renderPanel(app, props = {}) {
  window.go = { app: { App: app } };
  return render(
    <I18nProvider>
      <ToastProvider value={() => {}}>
        <SmartPanel zRun={true} {...props} />
      </ToastProvider>
    </I18nProvider>
  );
}

function rows(container) {
  return [...container.querySelectorAll('.smrt-row')];
}

function rowByName(container, name) {
  return rows(container).find((r) => r.textContent.includes(name));
}

async function panel(app, props) {
  const res = renderPanel(app, props);
  await screen.findByText('Наша стратегия');
  return res;
}

beforeEach(() => {
  localStorage.removeItem('zpui-lang');
});

afterEach(() => {
  delete window.go;
});

describe('SmartPanel: снимок и applied-бейджи', () => {
  it('применена и совпадает: версия, хеш, балл и тесты видны', async () => {
    const { container } = await panel(makeApp(SNAP()));
    const badge = container.querySelector('.smrt-badge');
    expect(badge).toBeTruthy();
    expect(badge.className).toContain('ok');
    expect(badge.textContent).toContain('применена и совпадает');
    expect(container.querySelector('.smrt-ver').textContent).toBe('v5');
    // Хеш показывается укороченным (первые 7 знаков)
    expect(container.querySelector('.smrt-hash').textContent).toBe('abcdef1');
    const score = container.querySelector('.smrt-score');
    expect(score.textContent).toContain('87');
    expect(score.className).toContain('ok');
    const tests = [...container.querySelectorAll('.smrt-test')];
    expect(tests).toHaveLength(3);
    expect(tests[0].textContent).toContain('Заморозка');
    expect(tests[0].textContent).toContain('91%');
    expect(tests[2].textContent).toContain('Доступность');
  });

  it('файл устарел: жёлтый бейдж с призывом перестроить', async () => {
    const { container } = await panel(makeApp(SNAP({ applied: false, applied_reason: 'file_stale' })));
    const badge = container.querySelector('.smrt-badge');
    expect(badge.className).toContain('warn');
    expect(badge.textContent).toContain('файл устарел — перестрой');
  });

  it('служба не тот набор: красный бейдж + пояснение под ним', async () => {
    const { container } = await panel(makeApp(SNAP({ applied: false, applied_reason: 'service_mismatch' })));
    const badge = container.querySelector('.smrt-badge');
    expect(badge.className).toContain('bad');
    expect(badge.textContent).toContain('служба не тот набор');
    // Пояснение прямо под бейджем: что случилось и что нажать
    const hint = container.querySelector('.smrt-badge-hint');
    expect(hint).toBeTruthy();
    expect(hint.textContent).toContain('прежнем наборе');
    expect(hint.textContent).toContain('Применить');
  });

  it('служба переустанавливается (applying): нейтральный бейдж-прогресс', async () => {
    const { container } = await panel(makeApp(SNAP({ applied: false, applied_reason: 'applying' })));
    const badge = container.querySelector('.smrt-badge');
    expect(badge.className).toContain('neutral');
    expect(badge.classList.contains('bad')).toBe(false);
    expect(badge.classList.contains('warn')).toBe(false);
    expect(badge.textContent).toContain('переустанавливается');
    // Прогресс: спиннер вместо тревожной иконки
    expect(badge.querySelector('.spinner, [class*="spin"]')).toBeTruthy();
  });

  it('файла нет: жёлтый бейдж «файла нет», без пояснения', async () => {
    const { container } = await panel(makeApp(SNAP({ applied: false, applied_reason: 'file_missing' })));
    const badge = container.querySelector('.smrt-badge');
    expect(badge.className).toContain('warn');
    expect(badge.textContent).toContain('файла нет');
    expect(container.querySelector('.smrt-badge-hint')).toBeNull();
  });
});

describe('SmartPanel: редактор параметров', () => {
  it('подписи и описания человекочитаемые: название + вторичная строка', async () => {
    const { container } = await panel(makeApp(SNAP()));
    const names = rows(container).map((r) => r.textContent).join(' ');
    expect(names).toContain('Рецепт googlevideo');
    expect(names).toContain('Рецепт youtube-web');
    expect(names).toContain('Повторы googlevideo');
    expect(names).toContain('Позиции разбиения');
    expect(names).toContain('QUIC-фейк');
    expect(names).toContain('Проба заморозки');
    // Голых ключей больше нет
    expect(names).not.toContain('blob_quic_fake');
    expect(names).not.toContain('disorder_positions');
    // Описание под названием — вторичная строка как в настройках
    const quicRow = rowByName(container, 'QUIC-фейк');
    expect(quicRow.querySelector('.smrt-row-desc').textContent).toContain('quic_initial_www_google_com.bin');
  });

  it('рецепты — селекты с человеческим именем выбранного варианта', async () => {
    const { container } = await panel(makeApp(SNAP()));
    const gvBtn = rowByName(container, 'Рецепт googlevideo').querySelector('.ui-select-btn');
    expect(gvBtn.textContent).toContain('multidisorder');
    const ytBtn = rowByName(container, 'Рецепт youtube-web').querySelector('.ui-select-btn');
    expect(ytBtn.textContent).toContain('hostfakesplit');
  });

  it('варианты селекта — с тултипами; выбор варианта уходит в draft', async () => {
    const { container } = await panel(makeApp(SNAP()));
    const btn = rowByName(container, 'Рецепт googlevideo').querySelector('.ui-select-btn');
    fireEvent.click(btn);
    const opt = await screen.findByRole('option', { name: 'Выключить — без отдельного профиля' });
    expect(opt.getAttribute('data-tooltip')).toContain('googlevideo');
    fireEvent.click(opt);
    const gvBtn = rowByName(container, 'Рецепт googlevideo').querySelector('.ui-select-btn');
    expect(gvBtn.textContent).toContain('Выключить');
  });

  it('bool/int/string контролы по schema: тумблеры, число, текст', async () => {
    const { container } = await panel(makeApp(SNAP()));
    const quic = rowByName(container, 'QUIC-фейк').querySelector('[role="switch"]');
    expect(quic.getAttribute('aria-checked')).toBe('true');
    const http = rowByName(container, 'HTTP-фейк').querySelector('[role="switch"]');
    expect(http.getAttribute('aria-checked')).toBe('false');
    const num = rowByName(container, 'Повторы googlevideo').querySelector('.smrt-num');
    expect(num.value).toBe('6');
    const txt = rowByName(container, 'Позиции разбиения').querySelector('.smrt-txt');
    expect(txt.value).toBe('1,sld+2,midsld+2');
  });

  it('незнакомые ключи и значения деградируют к сырому имени', async () => {
    const snap = SNAP({
      config: { ...SNAP().config, future_key: 'thing', googlevideo_recipe: 'vX' },
      schema: SCHEMA.filter((s) => s.key !== 'googlevideo_recipe'),
    });
    const { container } = await panel(makeApp(snap));
    const unknownRow = rowByName(container, 'future_key');
    expect(unknownRow).toBeTruthy();
    expect(unknownRow.querySelector('.smrt-row-desc')).toBeNull();
    expect(unknownRow.querySelector('.smrt-raw').textContent).toBe('thing');
    // Незнакомое значение рецепта без schema: селект по фолбэку-контракту,
    // текущее значение показывается как есть
    const gvBtn = rowByName(container, 'Рецепт googlevideo').querySelector('.ui-select-btn');
    expect(gvBtn.textContent).toBe('vX');
  });
});

describe('SmartPanel: действия', () => {
  it('переключения параметров и «Перестроить»: SmartSet получает merged-конфиг', async () => {
    const app = makeApp(SNAP());
    const { container } = await panel(app);
    // blob_http_fake false → включаем тумблер
    fireEvent.click(rowByName(container, 'HTTP-фейк').querySelector('[role="switch"]'));
    // googlevideo_repeats 6 → 9
    fireEvent.change(rowByName(container, 'Повторы googlevideo').querySelector('.smrt-num'), { target: { value: '9' } });
    // youtube_web_recipe v4 → v3 через селект
    fireEvent.click(rowByName(container, 'Рецепт youtube-web').querySelector('.ui-select-btn'));
    fireEvent.click(await screen.findByRole('option', { name: 'v3 — fake + hostfakesplit (на Ростелекоме замораживал TLS)' }));
    // disorder_positions правим текстом
    fireEvent.change(rowByName(container, 'Позиции разбиения').querySelector('.smrt-txt'), { target: { value: '1,midsld+2' } });
    fireEvent.click(screen.getByText('Перестроить'));
    await waitFor(() => {
      expect(app.SmartSet).toHaveBeenCalledTimes(1);
    });
    const cfg = app.SmartSet.mock.calls[0][0];
    expect(cfg.blob_http_fake).toBe(true);
    expect(cfg.googlevideo_repeats).toBe(9);
    expect(cfg.youtube_web_recipe).toBe('v3');
    expect(cfg.disorder_positions).toBe('1,midsld+2');
    expect(cfg.googlevideo_recipe).toBe('v3');
    expect(cfg.hash).toBe('abcdef1234567890');
  });

  it('«Применить» вызывает SmartApply и бейдж уходит в зелёный по поллингу', async () => {
    const app = makeApp(SNAP());
    // Первый снимок (монтирование) — «служба не тот набор», после apply — применена
    app.SmartGet.mockImplementationOnce(() => Promise.resolve(SNAP({ applied: false, applied_reason: 'service_mismatch' })));
    const { container } = await panel(app);
    expect(container.querySelector('.smrt-badge').className).toContain('bad');
    fireEvent.click(screen.getByText('Применить'));
    await waitFor(() => {
      expect(app.SmartApply).toHaveBeenCalledTimes(1);
    });
    await waitFor(() => {
      expect(container.querySelector('.smrt-badge').className).toContain('ok');
    });
    expect(container.querySelector('.smrt-badge-hint')).toBeNull();
  });

  it('движок выключен: «Применить» заблокирован, «Перестроить» доступен', async () => {
    const app = makeApp(SNAP());
    const { container } = renderPanel(app, { zRun: false });
    await screen.findByText('Наша стратегия');
    const buttons = [...container.querySelectorAll('.smrt-actions .btn')];
    const rebuild = buttons.find((b) => b.textContent.includes('Перестроить'));
    const apply = buttons.find((b) => b.textContent.includes('Применить'));
    expect(rebuild.disabled).toBe(false);
    expect(apply.disabled).toBe(true);
  });
});

describe('SmartPanel: graceful fallback', () => {
  it('нет данных (маршрут/конфиг недоступен) — заглушка вместо панели', async () => {
    const app = makeApp({ error: 'method_missing' });
    const { container } = renderPanel(app);
    await screen.findByText('Конструктор недоступен');
    expect(container.querySelector('.smrt-badge')).toBeNull();
    expect(screen.queryByText('Перестроить')).toBeNull();
  });

  it('available=false (SMART-конфиг не собран) — та же заглушка', async () => {
    const app = makeApp(SNAP({ available: false, config: null }));
    renderPanel(app);
    await screen.findByText('Конструктор недоступен');
    expect(screen.queryByText('Перестроить')).toBeNull();
  });

  it('фолбэк на снимок статуса: бейдж из status.zapret.smart', async () => {
    const app = { SmartGet: vi.fn().mockResolvedValue({ error: 'x' }) };
    window.go = { app: { App: app } };
    const { container, unmount } = render(
      <I18nProvider>
        <ToastProvider value={() => {}}>
          <SmartPanel zRun={true} status={{ zapret: { smart: SNAP({ applied: false, applied_reason: 'file_stale' }) } }} />
        </ToastProvider>
      </I18nProvider>
    );
    await screen.findByText('Наша стратегия');
    await waitFor(() => {
      const badge = container.querySelector('.smrt-badge');
      expect(badge).toBeTruthy();
      expect(badge.textContent).toContain('файл устарел');
    });
    unmount();
    delete window.go;
  });
});
