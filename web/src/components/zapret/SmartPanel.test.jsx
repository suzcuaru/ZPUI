import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { render, screen, waitFor, fireEvent } from '@testing-library/react';
import SmartPanel from './SmartPanel';
import { I18nProvider } from '../../i18n';
import { ToastProvider } from '../../context/ToastContext';
import { ConfirmProvider } from '../ui/ConfirmDialog';

// SmartPanel — «ZPUI SMART» на вкладке Запрета (редизайн 2026-12-07):
// герой отвечает по порядку «работает ли» (статус+балл/тесты), «что это»
// (паспорт: id/дата/оператор с ASN; строка авто-настройки), «что делать»
// (контекстная главная кнопка по applied_reason; красный тон только для
// реальной поломки), версии/хеш — вторичный ряд. Группы параметров:
// Файлы приёмов (файловые селекты + lua-чипы) / YouTube / Discord и голос /
// Общие; блок «Файлы движка» (счётчики, используемые файлы, инвентарь с
// ленивой загрузкой и пересканированием). Деградация без новых полей
// (passport/files/tuner_last) — без паспорта и блока файлов.
// Контракт — internal/zapret/smart_constructor.go (спека 2026-12-07).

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
  {
    key: 'quic_blob', type: 'file', role: 'quic', default: 'quic_initial_www_google_com.bin',
    options: [
      { value: 'quic_initial_www_google_com.bin', label: 'quic_initial_www_google_com.bin', default: true },
      { value: 'quic_initial_4pda_to.bin', label: 'quic_initial_4pda_to.bin', default: false },
    ],
  },
  {
    key: 'http_blob', type: 'file', role: 'http', default: 'tls_clienthello_www_sferum_ru.bin',
    options: [
      { value: 'tls_clienthello_www_sferum_ru.bin', label: 'tls_clienthello_www_sferum_ru.bin', default: true },
    ],
  },
  {
    key: 'discord_blob', type: 'file', role: 'discord', default: 'ACTIVE_DISCORD_UDP.bin',
    options: [
      { value: 'ACTIVE_DISCORD_UDP.bin', label: 'ACTIVE_DISCORD_UDP.bin', default: true },
    ],
  },
  {
    key: 'game_blob', type: 'file', role: 'game', default: 'ACTIVE_GAME_UDP.bin',
    options: [
      { value: 'ACTIVE_GAME_UDP.bin', label: 'ACTIVE_GAME_UDP.bin', default: true },
    ],
  },
  {
    key: 'lua_init_extra', type: 'lua', default: [],
    options: [
      { value: 'zapret-lib.lua', label: 'zapret-lib.lua' },
      { value: 'fake-pack.lua', label: 'fake-pack.lua' },
    ],
  },
];

const localDT = (iso, withYear) => {
  const d = new Date(iso);
  const p = (n) => String(n).padStart(2, '0');
  const date = p(d.getDate()) + '.' + p(d.getMonth() + 1) + (withYear ? '.' + d.getFullYear() : '');
  return date + ' ' + p(d.getHours()) + ':' + p(d.getMinutes());
};

const PASSPORT = {
  id: 'sm-7f3a91c2d4be',
  created_at: '2026-12-07T16:07:41+03:00',
  operator: 'PJSC Rostelecom',
  asn: 'AS12389',
  app_version: '2.1.5',
  engine_version: '2.0.0',
  hash: 'b646248abc'.padEnd(40, '0'),
};

const FILES_COUNTS = { blob: 27, lua: 6, list: 11, strategy: 24 };

const SNAP = (over = {}) => ({
  status: 'ok',
  available: true,
  schema: SCHEMA,
  config: {
    version: 'v6',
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
    quic_blob: '',
    http_blob: '',
    discord_blob: '',
    game_blob: '',
    lua_init_extra: [],
  },
  applied: true,
  applied_reason: '',
  score: 89,
  tests: { freeze: 91, video: 84, avail: 86 },
  passport: PASSPORT,
  files: { scanned_at: '2026-12-07T16:06:55+03:00', counts: FILES_COUNTS },
  ...over,
});

const INV = {
  status: 'ok',
  scanned_at: '2026-12-07T16:06:55+03:00',
  zapret_path: 'C:\\zapret',
  counts: FILES_COUNTS,
  blobs: [
    { name: 'quic_initial_www_google_com.bin', role: 'quic', size: 1200, modified: '2026-12-01T10:00:00+03:00' },
    { name: 'tls_clienthello_www_sferum_ru.bin', role: 'tls', size: 1300, modified: '2026-12-01T10:00:00+03:00' },
  ],
  lua: [
    { name: 'zapret-lib.lua', size: 96453, modified: '2026-12-01T10:00:00+03:00', builtin: true },
    { name: 'fake-pack.lua', size: 1000, modified: '2026-12-01T10:00:00+03:00', builtin: false },
  ],
  lists: [{ name: 'ipset-all.txt', kind: 'ipset', size: 543904, lines: 80000, modified: '2026-12-01T10:00:00+03:00' }],
  strategies: [{ name: 'general (ALT2).bat', size: 2841, modified: '2026-12-01T10:00:00+03:00' }],
};

function makeApp(snap) {
  return {
    SmartGet: vi.fn().mockResolvedValue(snap),
    SmartSet: vi.fn().mockResolvedValue({ status: 'ok' }),
    SmartApply: vi.fn().mockResolvedValue({ status: 'ok' }),
    SmartTuneStatus: vi.fn().mockResolvedValue({ status: 'idle', running: false }),
    SmartTuneStart: vi.fn().mockResolvedValue({ status: 'ok', running: true }),
    SmartDnsReset: vi.fn().mockResolvedValue({ status: 'ok', providers: [] }),
    SmartFiles: vi.fn().mockResolvedValue(INV),
    SmartScan: vi.fn().mockResolvedValue(INV),
  };
}

function renderPanel(app, props = {}) {
  window.go = { app: { App: app } };
  return render(
    <I18nProvider>
      <ToastProvider value={() => {}}>
        <ConfirmProvider>
          <SmartPanel zRun={true} {...props} />
        </ConfirmProvider>
      </ToastProvider>
    </I18nProvider>
  );
}

function rows(container) {
  return [...container.querySelectorAll('.smrt-row')];
}

function rowByName(container, name, exact) {
  return rows(container).find((r) => {
    if (!exact) return r.textContent.includes(name);
    const n = r.querySelector('.smrt-row-name');
    return !!n && n.textContent === name;
  });
}

async function panel(app, props) {
  const res = renderPanel(app, props);
  await waitFor(() => {
    expect(res.container.querySelector('.smrt-badge')).toBeTruthy();
  });
  return res;
}

function buttons(container) {
  return [...container.querySelectorAll('.smrt-actions .btn')];
}

beforeEach(() => {
  localStorage.removeItem('zpui-lang');
});

afterEach(() => {
  delete window.go;
});

describe('SmartPanel: герой — работает/паспорт/вторичный ряд', () => {
  it('применена: «Работает», балл и тесты, паспорт с id, датой и оператором (ASN)', async () => {
    const { container } = await panel(makeApp(SNAP()));
    const badge = container.querySelector('.smrt-badge');
    expect(badge).toBeTruthy();
    expect(badge.className).toContain('ok');
    expect(badge.textContent).toContain('Работает');
    // Паспортная полоса под героем: id, дата, оператор + ASN отдельным элементом
    const passport = container.querySelector('.smrt-passband .smrt-passport');
    expect(passport).toBeTruthy();
    expect(passport.querySelector('.smrt-passport-id').textContent).toBe('sm-7f3a91c2d4be');
    expect(passport.textContent).toContain(localDT(PASSPORT.created_at, true));
    expect(passport.textContent).toContain('PJSC Rostelecom');
    expect(passport.querySelector('.smrt-pass-asn').textContent).toBe('AS12389');
    // Циферблат балла: число тоном балла, стратегия в работе
    const dial = container.querySelector('.smrt-dial.live');
    expect(dial).toBeTruthy();
    const score = dial.querySelector('.smrt-score');
    expect(score.textContent).toBe('89');
    expect(score.className).toContain('ok');
    // Балл и доступность рядом со статусом
    const availStat = [...container.querySelectorAll('.smrt-stat')].find((m) => m.textContent.includes('Доступность'));
    expect(availStat).toBeTruthy();
    expect(availStat.querySelector('.smrt-avail').textContent).toContain('86');
    const tests = [...container.querySelectorAll('.smrt-test')];
    expect(tests).toHaveLength(2);
    expect(tests[0].textContent).toContain('Заморозка');
    // Версия/хеш/грейд — в хвосте паспортной полосы, не у заголовка
    const ver = container.querySelector('.smrt-ver');
    expect(ver).toBeTruthy();
    expect(ver.textContent).toBe('v6');
    expect(container.querySelector('.smrt-hash').textContent).toBe('abcdef1');
    expect(container.querySelector('.smrt-hero-info .smrt-hero-chips')).toBeNull();
    expect(container.querySelector('.smrt-passband > .smrt-hero-chips .smrt-ver')).toBe(ver);
  });

  it('неизвестный оператор в паспорте — подпись «оператор не определён», не голый unknown', async () => {
    const { container } = await panel(makeApp(SNAP({ passport: { ...PASSPORT, operator: 'unknown', asn: '' } })));
    const passport = container.querySelector('.smrt-passport');
    expect(passport.textContent).toContain('оператор не определён');
    expect(passport.textContent).not.toContain('unknown');
  });

  it('passport:null (файла нет) — паспортной ячейки с данными нет, подсказка «появится после сборки»; герой работает, циферблат нейтральный', async () => {
    const { container } = await panel(makeApp(SNAP({ passport: null })));
    expect(container.querySelector('.smrt-passport-id')).toBeNull();
    expect(container.querySelector('.smrt-passport').textContent).toContain('появится после сборки стратегии');
    expect(container.querySelector('.smrt-badge').textContent).toContain('Работает');
  });

  it('стратегия не в работе — циферблат без live (окраска нейтральная через CSS), балл по последним тестам', async () => {
    const { container } = await panel(makeApp(SNAP({ applied: false, applied_reason: 'service_mismatch' })));
    const dial = container.querySelector('.smrt-dial');
    expect(dial.classList.contains('live')).toBe(false);
    expect(dial.querySelector('.smrt-dial-fill').getAttribute('style')).toContain('stroke-dasharray: 89 100');
    expect(dial.querySelector('.smrt-score').textContent).toBe('89');
  });

  it('tuner_last: ячейка авто-настройки с датой и «86 → 89», улучшение подсвечено', async () => {
    const { container } = await panel(makeApp(SNAP({
      tuner_last: { at: '2026-12-07T15:40:00+03:00', score_before: 86.2, score_after: 89.35, improved: true },
    })));
    const tuner = container.querySelector('.smrt-tuner');
    expect(tuner).toBeTruthy();
    expect(tuner.querySelector('.smrt-pass-k').textContent).toBe('Автонастройка');
    expect(tuner.textContent).toContain(localDT('2026-12-07T15:40:00+03:00', false));
    expect(tuner.textContent).toContain('86 → 89');
    expect(tuner.querySelector('.up').textContent).toBe('89');
  });

  it('без tuner_last — строки авто-настройки нет', async () => {
    const { container } = await panel(makeApp(SNAP()));
    expect(container.querySelector('.smrt-tuner')).toBeNull();
  });

  it('грейд из снимка рендерится бейджем во вторичном ряду; без грейда — бейджа нет', async () => {
    const { container } = await panel(makeApp(SNAP({ grade: 'S' })));
    const g = container.querySelector('.smrt-grade');
    expect(g).toBeTruthy();
    expect(g.textContent).toBe('S');
    expect(g.className).toContain('g-S');
    const { container: c2 } = await panel(makeApp(SNAP()));
    expect(c2.querySelector('.smrt-grade')).toBeNull();
  });
});

describe('SmartPanel: все состояния героя и контекстная кнопка', () => {
  it('применена: главная кнопка — «Авто-настройка», «Перестроить» без правок скрыта', async () => {
    const { container } = await panel(makeApp(SNAP()));
    const btns = buttons(container);
    expect(btns).toHaveLength(1);
    expect(btns[0].textContent).toContain('Авто-настройка');
    expect(btns[0].className).toContain('smrt-auto');
    expect(btns[0].className).toContain('btn-accent');
  });

  it('служба на другой стратегии: внимание (не красный), имя чужой стратегии, главная «Применить»', async () => {
    const snap = SNAP({
      applied: false,
      applied_reason: 'service_other_strategy',
      applied_strategy: 'general (SIMPLE FAKE ALT2).bat',
    });
    const { container } = await panel(makeApp(snap));
    const badge = container.querySelector('.smrt-badge');
    expect(badge.className).toContain('warn');
    expect(badge.classList.contains('bad')).toBe(false);
    expect(badge.textContent).toContain('Служба на другой стратегии');
    const desc = container.querySelector('.smrt-hero-desc');
    expect(desc.textContent).toContain('SIMPLE FAKE ALT2');
    expect(desc.textContent).toContain('Примените');
    const btns = buttons(container);
    const main = btns.find((b) => b.className.includes('smrt-main'));
    expect(main.textContent).toBe('Применить');
    expect(btns.some((b) => b.textContent.includes('Авто-настройка'))).toBe(true);
    expect(btns.some((b) => b.textContent.includes('Перестроить'))).toBe(false);
  });

  it('служба не установлена: внимание, главная «Применить»', async () => {
    const { container } = await panel(makeApp(SNAP({ applied: false, applied_reason: 'service_missing' })));
    const badge = container.querySelector('.smrt-badge');
    expect(badge.className).toContain('warn');
    expect(badge.textContent).toContain('Служба не установлена');
    expect(buttons(container).find((b) => b.className.includes('smrt-main')).textContent).toBe('Применить');
  });

  it('файл устарел: внимание, главная «Перестроить и применить» (одно действие)', async () => {
    const { container } = await panel(makeApp(SNAP({ applied: false, applied_reason: 'file_stale' })));
    const badge = container.querySelector('.smrt-badge');
    expect(badge.className).toContain('warn');
    expect(badge.textContent).toContain('Файл устарел');
    expect(buttons(container).find((b) => b.className.includes('smrt-main')).textContent).toContain('Перестроить и применить');
  });

  it('файла нет: внимание «Стратегия не собрана», главная «Собрать и применить»', async () => {
    const { container } = await panel(makeApp(SNAP({ applied: false, applied_reason: 'file_missing' })));
    const badge = container.querySelector('.smrt-badge');
    expect(badge.className).toContain('warn');
    expect(badge.textContent).toContain('Стратегия не собрана');
    expect(buttons(container).find((b) => b.className.includes('smrt-main')).textContent).toContain('Собрать и применить');
  });

  it('расхождение аргументов: красный «Нужна переустановка», вторичные Авто и Перестроить', async () => {
    const { container } = await panel(makeApp(SNAP({ applied: false, applied_reason: 'service_mismatch' })));
    const badge = container.querySelector('.smrt-badge');
    expect(badge.className).toContain('bad');
    expect(badge.textContent).toContain('Нужна переустановка');
    // «Файл обновлён…» — только здесь (реальное расхождение аргументов)
    expect(container.querySelector('.smrt-hero-desc').textContent).toContain('Файл обновлён');
    const btns = buttons(container);
    expect(btns.find((b) => b.className.includes('smrt-main')).textContent).toBe('Применить');
    expect(btns.some((b) => b.textContent.includes('Авто-настройка'))).toBe(true);
    expect(btns.some((b) => b.textContent.includes('Перестроить'))).toBe(true);
  });

  it('нет движка (engine_missing): нейтральный статус, кнопок нет', async () => {
    const { container } = await panel(makeApp(SNAP({ applied: false, applied_reason: 'engine_missing' })));
    const badge = container.querySelector('.smrt-badge');
    expect(badge.className).toContain('neutral');
    expect(badge.textContent).toContain('Нужен движок zapret2');
    expect(container.querySelector('.smrt-actions')).toBeNull();
  });

  it('переустанавливается (applying): нейтральный статус со спиннером, кнопок нет', async () => {
    const { container } = await panel(makeApp(SNAP({ applied: false, applied_reason: 'applying' })));
    const badge = container.querySelector('.smrt-badge');
    expect(badge.className).toContain('neutral');
    expect(badge.classList.contains('bad')).toBe(false);
    expect(badge.classList.contains('warn')).toBe(false);
    expect(badge.textContent).toContain('Переустанавливается');
    expect(badge.querySelector('.spinner, [class*="spin"]')).toBeTruthy();
    expect(container.querySelector('.smrt-actions')).toBeNull();
  });

  it('«Перестроить» отдельно — только при правках: появилась после правки параметра', async () => {
    const { container } = await panel(makeApp(SNAP()));
    expect(buttons(container).some((b) => b.textContent.includes('Перестроить'))).toBe(false);
    fireEvent.click(rowByName(container, 'HTTP-фейк', true).querySelector('[role="switch"]'));
    await waitFor(() => {
      expect(buttons(container).some((b) => b.textContent.includes('Перестроить'))).toBe(true);
    });
    expect(container.querySelector('.smrt-dirty').textContent).toContain('изменено');
  });

  it('«Перестроить и применить»: SmartSet(rebuild:true) затем SmartApply, файл и служба одним нажатием', async () => {
    const app = makeApp(SNAP({ applied: false, applied_reason: 'file_stale' }));
    const { container } = await panel(app);
    fireEvent.click(rowByName(container, 'HTTP-фейк', true).querySelector('[role="switch"]'));
    fireEvent.click(buttons(container).find((b) => b.textContent.includes('Перестроить и применить')));
    await waitFor(() => {
      expect(app.SmartSet).toHaveBeenCalledTimes(1);
    });
    expect(app.SmartSet.mock.calls[0][1]).toBe(true);
    expect(app.SmartSet.mock.calls[0][0].blob_http_fake).toBe(true);
    await waitFor(() => {
      expect(app.SmartApply).toHaveBeenCalledTimes(1);
    });
  });

  it('«Применить» вызывает SmartApply, бейдж уходит в зелёный по поллингу', async () => {
    let current = SNAP({ applied: false, applied_reason: 'service_mismatch' });
    const app = makeApp(current);
    app.SmartGet.mockImplementation(() => Promise.resolve(current));
    // «Применить» на бэке переключает состояние: следующий снимок — применён
    app.SmartApply.mockImplementation(async () => {
      current = SNAP();
      return { status: 'ok' };
    });
    const { container } = await panel(app);
    expect(container.querySelector('.smrt-badge').className).toContain('bad');
    fireEvent.click(screen.getByText('Применить'));
    await waitFor(() => {
      expect(app.SmartApply).toHaveBeenCalledTimes(1);
    });
    await waitFor(() => {
      expect(container.querySelector('.smrt-badge').className).toContain('ok');
    });
    expect(container.querySelector('.smrt-badge').textContent).toContain('Работает');
  });

  it('движок выключен (zRun=false): «Применить» заблокирован с подсказкой, «Авто-настройка» доступна', async () => {
    const snap = SNAP({ applied: false, applied_reason: 'service_other_strategy', applied_strategy: 'general (ALT2).bat' });
    const { container } = await panel(makeApp(snap), { zRun: false });
    await screen.findByText('Служба на другой стратегии');
    const apply = buttons(container).find((b) => b.className.includes('smrt-main'));
    expect(apply.disabled).toBe(true);
    expect(container.querySelector('.smrt-lock').textContent).toContain('Включите Запрет');
    const auto = buttons(container).find((b) => b.textContent.includes('Авто-настройка'));
    expect(auto.disabled).toBe(false);
  });

  it('движок выключен при правках: «Перестроить» доступна (движок не нужен)', async () => {
    const { container } = await panel(makeApp(SNAP()), { zRun: false });
    await screen.findByText('Работает');
    fireEvent.click(rowByName(container, 'HTTP-фейк', true).querySelector('[role="switch"]'));
    await waitFor(() => {
      expect(buttons(container).some((b) => b.textContent.includes('Перестроить'))).toBe(true);
    });
    const rebuild = buttons(container).find((b) => b.textContent.includes('Перестроить'));
    expect(rebuild.disabled).toBe(false);
  });
});

describe('SmartPanel: тюнер и «Авто-настройка»', () => {
  it('кнопка «Авто» открывает модалку тюнера', async () => {
    const app = makeApp(SNAP());
    const { container } = await panel(app);
    fireEvent.click(screen.getByText('Авто-настройка'));
    await screen.findByText('Авто-настройка SMART');
    expect(app.SmartTuneStatus).toHaveBeenCalled();
    expect(screen.getByText('Запустить')).toBeTruthy();
    expect(container.querySelector('.smrt-hero')).toBeTruthy();
  });

  it('тюнер работает: «Авто» становится пилюлей «тюнер работает»', async () => {
    const app = makeApp(SNAP());
    app.SmartTuneStatus.mockResolvedValue({ status: 'running', running: true, phase: 'audit', progress: 40 });
    const { container } = await panel(app);
    await waitFor(() => {
      expect(container.querySelector('.smrt-tune-on')).toBeTruthy();
    });
    expect(container.querySelector('.smrt-tune-on').textContent).toContain('тюнер работает');
  });
});

describe('SmartPanel: параметры по группам', () => {
  it('четыре группы в порядке: Файлы приёмов / YouTube / Discord и голос / Общие', async () => {
    const { container } = await panel(makeApp(SNAP()));
    const heads = [...container.querySelectorAll('.smrt-group-name')].map((h) => h.textContent);
    expect(heads).toEqual(['Файлы приёмов', 'YouTube', 'Discord и голос', 'Общие']);
    // Резюме файловой группы: по умолчанию — замен нет
    const sums = [...container.querySelectorAll('.smrt-group-sum')].map((s) => s.textContent);
    expect(sums[0]).toContain('по умолчанию');
    expect(container.querySelectorAll('.smrt-group .smrt-row').length).toBeGreaterThanOrEqual(10);
  });

  it('незнакомые ключи снимка уходят в «Прочее»', async () => {
    const snap = SNAP({ config: { ...SNAP().config, future_key: 'thing' } });
    const { container } = await panel(makeApp(snap));
    const heads = [...container.querySelectorAll('.smrt-group-name')].map((h) => h.textContent);
    expect(heads[heads.length - 1]).toBe('Прочее');
    const unknownRow = rowByName(container, 'future_key');
    expect(unknownRow).toBeTruthy();
    expect(unknownRow.closest('.smrt-group').textContent).toContain('Прочее');
  });

  it('подписи человекочитаемые: файловые поля и старые приёмы на месте', async () => {
    const { container } = await panel(makeApp(SNAP()));
    const names = rows(container).map((r) => r.textContent).join(' ');
    expect(names).toContain('Файл QUIC-фейка');
    expect(names).toContain('Файл HTTP-фейка');
    expect(names).toContain('Файл Discord-фейка');
    expect(names).toContain('Файл игрового UDP-фейка');
    expect(names).toContain('Доп. lua-скрипты');
    expect(names).toContain('Рецепт googlevideo');
    expect(names).toContain('QUIC-фейк');
    // Голых ключей нет
    expect(names).not.toContain('blob_quic_fake');
    expect(names).not.toContain('quic_blob');
  });

  it('файловое поле: селект с именами файлов, первый пункт «По умолчанию — …»', async () => {
    const { container } = await panel(makeApp(SNAP()));
    const btn = rowByName(container, 'Файл QUIC-фейка').querySelector('.ui-select-btn');
    expect(btn.textContent).toContain('По умолчанию');
    expect(btn.textContent).toContain('quic_initial_www_google_com.bin');
    fireEvent.click(btn);
    expect(await screen.findByRole('option', { name: 'quic_initial_4pda_to.bin' })).toBeTruthy();
    fireEvent.click(screen.getByRole('option', { name: 'quic_initial_4pda_to.bin' }));
    await waitFor(() => {
      expect(rowByName(container, 'Файл QUIC-фейка').querySelector('.ui-select-btn').textContent).toContain('4pda');
    });
    // Резюме группы отразило замену
    const sums = [...container.querySelectorAll('.smrt-group-sum')].map((s) => s.textContent);
    expect(sums[0]).toContain('1 файл заменён');
  });

  it('выбранный файл уходит в SmartSet при перестроении', async () => {
    const app = makeApp(SNAP());
    const { container } = await panel(app);
    const btn = rowByName(container, 'Файл QUIC-фейка').querySelector('.ui-select-btn');
    fireEvent.click(btn);
    fireEvent.click(await screen.findByRole('option', { name: 'quic_initial_4pda_to.bin' }));
    fireEvent.click(buttons(container).find((b) => b.textContent.includes('Перестроить')));
    await waitFor(() => {
      expect(app.SmartSet).toHaveBeenCalledTimes(1);
    });
    expect(app.SmartSet.mock.calls[0][1]).toBe(true);
    expect(app.SmartSet.mock.calls[0][0].quic_blob).toBe('quic_initial_4pda_to.bin');
  });

  it('пустой options у файлового поля — подпись «файлов нет»', async () => {
    const schema = SCHEMA.map((s) => (s.key === 'http_blob' ? { ...s, options: [] } : s));
    const { container } = await panel(makeApp(SNAP({ schema })));
    expect(rowByName(container, 'Файл HTTP-фейка').textContent).toContain('файлов нет');
  });

  it('lua_init_extra: чипы-переключатели, выбор уходит в SmartSet списком', async () => {
    const app = makeApp(SNAP());
    const { container } = await panel(app);
    const luaRow = rowByName(container, 'Доп. lua-скрипты');
    const chips = [...luaRow.querySelectorAll('.smrt-lua-chip')];
    expect(chips).toHaveLength(2);
    expect(chips[0].getAttribute('aria-pressed')).toBe('false');
    fireEvent.click(chips[1]);
    await waitFor(() => {
      expect(luaRow.querySelector('.smrt-lua-chip[aria-pressed="true"]').textContent).toContain('fake-pack');
    });
    fireEvent.click(buttons(container).find((b) => b.textContent.includes('Перестроить')));
    await waitFor(() => {
      expect(app.SmartSet).toHaveBeenCalledTimes(1);
    });
    expect(app.SmartSet.mock.calls[0][0].lua_init_extra).toEqual(['fake-pack.lua']);
  });

  it('bool/int/string контролы по schema: тумблеры, число, текст', async () => {
    const { container } = await panel(makeApp(SNAP()));
    const quic = rowByName(container, 'QUIC-фейк', true).querySelector('[role="switch"]');
    expect(quic.getAttribute('aria-checked')).toBe('true');
    const num = rowByName(container, 'Повторы googlevideo').querySelector('.smrt-num');
    expect(num.value).toBe('6');
    const txt = rowByName(container, 'Позиции разбиения').querySelector('.smrt-txt');
    expect(txt.value).toBe('1,sld+2,midsld+2');
  });

  it('без schema рецепты деградируют к сырому значению (без клиентских фолбэков)', async () => {
    const snap = SNAP({
      config: { ...SNAP().config, googlevideo_recipe: 'vX' },
      schema: SCHEMA.filter((s) => s.key !== 'googlevideo_recipe'),
    });
    const { container } = await panel(makeApp(snap));
    const row = rowByName(container, 'Рецепт googlevideo');
    expect(row.querySelector('.ui-select-btn')).toBeNull();
    expect(row.querySelector('.smrt-raw').textContent).toBe('vX');
  });
});

describe('SmartPanel: блок «Файлы движка»', () => {
  it('счётчики из снимка в заголовке, кнопка «Пересканировать»', async () => {
    const app = makeApp(SNAP());
    const { container } = await panel(app);
    const head = container.querySelector('.smrt-files-h');
    expect(head.textContent).toContain('Файлы движка');
    expect(head.textContent).toContain('27 blob');
    expect(head.textContent).toContain('6 lua');
    expect(head.textContent).toContain('11 списков');
    expect(head.textContent).toContain('24 стратегий');
    expect(head.textContent).toContain('Пересканировать');
    // Инвентарь ленивый: до раскрытия списков SmartFiles не дёргается
    expect(app.SmartFiles).not.toHaveBeenCalled();
  });

  it('строка «В стратегии используются»: дефолты из schema + выбранные файлы', async () => {
    const snap = SNAP({
      config: { ...SNAP().config, quic_blob: 'quic_initial_4pda_to.bin', lua_init_extra: ['fake-pack.lua'] },
    });
    const { container } = await panel(makeApp(snap));
    const used = container.querySelector('.smrt-files-used');
    expect(used.textContent).toContain('В стратегии используются');
    expect(used.textContent).toContain('quic_initial_4pda_to.bin');
    expect(used.textContent).toContain('tls_clienthello_www_sferum_ru.bin');
    expect(used.textContent).toContain('ACTIVE_DISCORD_UDP.bin');
    expect(used.textContent).toContain('ACTIVE_GAME_UDP.bin');
    expect(used.textContent).toContain('fake-pack.lua');
    // Инвентарь не загружен — пометки «нет на диске» не ставим
    expect(used.querySelector('.smrt-file-chip.missing')).toBeNull();
  });

  it('файла нет в инвентаре — пометка «нет на диске» после загрузки списков', async () => {
    const snap = SNAP({ config: { ...SNAP().config, quic_blob: 'quic_initial_4pda_to.bin' } });
    const { container } = await panel(makeApp(snap));
    container.querySelector('.smrt-inv').querySelector('summary').click();
    await waitFor(() => {
      expect(container.querySelector('.smrt-file-chip.missing')).toBeTruthy();
    });
    expect(container.querySelector('.smrt-file-chip.missing').textContent).toContain('4pda');
  });

  it('раскрытие списка лениво грузит инвентарь: SmartFiles, имена файлов, строк', async () => {
    const app = makeApp(SNAP());
    const { container } = await panel(app);
    const sections = [...container.querySelectorAll('.smrt-inv')];
    expect(sections).toHaveLength(4);
    sections[0].querySelector('summary').click();
    await waitFor(() => {
      expect(app.SmartFiles).toHaveBeenCalledTimes(1);
    });
    const blobRows = [...sections[0].querySelectorAll('.smrt-inv-row')];
    expect(blobRows).toHaveLength(2);
    expect(blobRows[0].textContent).toContain('quic_initial_www_google_com.bin');
    expect(blobRows[0].textContent).toContain('КБ');
    // Повторное раскрытие другой секции — инвентарь уже в кэше
    sections[2].querySelector('summary').click();
    await waitFor(() => {
      expect(sections[2].querySelectorAll('.smrt-inv-row').length).toBe(1);
    });
    expect(app.SmartFiles).toHaveBeenCalledTimes(1);
    expect(sections[2].textContent).toContain('строк');
    expect(sections[2].textContent).toContain('ipset-all.txt');
  });

  it('«Пересканировать» вызывает SmartScan и перечитывает снимок панели', async () => {
    const app = makeApp(SNAP());
    const { container } = await panel(app);
    const callsBefore = app.SmartGet.mock.calls.length;
    fireEvent.click(screen.getByText('Пересканировать'));
    await waitFor(() => {
      expect(app.SmartScan).toHaveBeenCalledTimes(1);
    });
    await waitFor(() => {
      expect(app.SmartGet.mock.calls.length).toBeGreaterThan(callsBefore);
    });
  });

  it('нет поля files в снимке (старый бэкенд) — блок не рендерится', async () => {
    const snap = SNAP();
    delete snap.files;
    const { container } = await panel(makeApp(snap));
    expect(container.querySelector('.smrt-files')).toBeNull();
    expect(screen.queryByText('Пересканировать')).toBeNull();
  });
});

describe('SmartPanel: DNS-чип', () => {
  it('нет блока dns в снимке — чип не рендерится (старые бэкенды)', async () => {
    const { container } = await panel(makeApp(SNAP()));
    expect(container.querySelector('.smrt-dns-chip')).toBeNull();
    expect(screen.queryByText('Вернуть рекомендации SMART')).toBeNull();
  });

  it('mode=user: чип «ваши настройки» + возврат рекомендации через подтверждение', async () => {
    const app = makeApp(SNAP({ dns: { mode: 'user', applied: ['x'], recommended: ['y'] } }));
    const { container } = await panel(app);
    const chip = container.querySelector('.smrt-dns-chip');
    expect(chip.textContent).toContain('ваши настройки');
    fireEvent.click(screen.getByText('Вернуть рекомендации SMART'));
    const dlgBtn = await waitFor(() => {
      const btns = [...screen.getAllByRole('button', { name: 'Вернуть рекомендации SMART' })]
        .filter((b) => b.closest('.cfm-modal'));
      expect(btns).toHaveLength(1);
      return btns[0];
    });
    fireEvent.click(dlgBtn);
    await waitFor(() => {
      expect(app.SmartDnsReset).toHaveBeenCalledTimes(1);
    });
  });

  it('mode=auto: чип «по рекомендации SMART», кнопки возврата нет', async () => {
    const app = makeApp(SNAP({ dns: { mode: 'auto', applied: ['y'], recommended: ['y'] } }));
    const { container } = await panel(app);
    expect(container.querySelector('.smrt-dns-chip').textContent).toContain('по рекомендации SMART');
    expect(screen.queryByText('Вернуть рекомендации SMART')).toBeNull();
  });
});

describe('SmartPanel: действия с параметрами', () => {
  it('правки параметров и «Перестроить»: SmartSet получает merged-конфиг и rebuild:true', async () => {
    const app = makeApp(SNAP());
    const { container } = await panel(app);
    fireEvent.click(rowByName(container, 'HTTP-фейк', true).querySelector('[role="switch"]'));
    fireEvent.change(rowByName(container, 'Повторы googlevideo').querySelector('.smrt-num'), { target: { value: '9' } });
    fireEvent.click(rowByName(container, 'Рецепт youtube-web').querySelector('.ui-select-btn'));
    fireEvent.click(await screen.findByRole('option', { name: 'v3 — fake + hostfakesplit (на Ростелекоме замораживал TLS)' }));
    fireEvent.change(rowByName(container, 'Позиции разбиения').querySelector('.smrt-txt'), { target: { value: '1,midsld+2' } });
    fireEvent.click(buttons(container).find((b) => b.textContent.includes('Перестроить')));
    await waitFor(() => {
      expect(app.SmartSet).toHaveBeenCalledTimes(1);
    });
    const cfg = app.SmartSet.mock.calls[0][0];
    expect(cfg.blob_http_fake).toBe(true);
    expect(cfg.googlevideo_repeats).toBe(9);
    expect(cfg.youtube_web_recipe).toBe('v3');
    expect(cfg.disorder_positions).toBe('1,midsld+2');
    expect(cfg.hash).toBe('abcdef1234567890');
    expect(app.SmartSet.mock.calls[0][1]).toBe(true);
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

  it('снимок без новых полей (старый бэкенд): герой без паспорта, авто-настройки и файлов', async () => {
    const snap = SNAP();
    delete snap.passport;
    delete snap.files;
    const { container } = await panel(makeApp(snap));
    expect(container.querySelector('.smrt-passport-id')).toBeNull();
    expect(container.querySelector('.smrt-tuner')).toBeNull();
    expect(container.querySelector('.smrt-files')).toBeNull();
    expect(container.querySelector('.smrt-badge').textContent).toContain('Работает');
  });

  it('фолбэк на снимок статуса: бейдж из status.zapret.smart', async () => {
    const app = {
      SmartGet: vi.fn().mockResolvedValue({ error: 'x' }),
      SmartTuneStatus: vi.fn().mockResolvedValue({ running: false }),
    };
    window.go = { app: { App: app } };
    const { container, unmount } = render(
      <I18nProvider>
        <ToastProvider value={() => {}}>
          <ConfirmProvider>
            <SmartPanel zRun={true} status={{ zapret: { smart: SNAP({ applied: false, applied_reason: 'file_stale' }) } }} />
          </ConfirmProvider>
        </ToastProvider>
      </I18nProvider>
    );
    await waitFor(() => {
      const badge = container.querySelector('.smrt-badge');
      expect(badge).toBeTruthy();
      expect(badge.textContent).toContain('Файл устарел');
    });
    unmount();
    delete window.go;
  });
});
