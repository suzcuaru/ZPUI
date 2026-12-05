import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import { I18nProvider } from '../i18n';
import ThemeEditorTab from './ThemeEditorTab';
import ru from '../locales/ru.json';

// Перегруппировка редактора тем: контролы на своих местах —
// «Панели» (прозрачности/скрим/фрост липких), «Модалки» (размытие,
// прозрачность), в карточке картинки — «Поверх обоев» и «Положение и вид».

const THEME = { base: 'dark' };

function setup() {
  window.go = {
    app: {
      App: {
        GetCustomThemes: vi.fn().mockResolvedValue({
          themes: [{ id: 1, name: 'Тест', theme: THEME }],
          activeId: 1,
        }),
      },
    },
  };
  global.fetch = vi.fn().mockResolvedValue({ json: async () => ({ files: [] }) });
  render(
    <I18nProvider>
      <ThemeEditorTab active slot={{ id: 1, name: 'Тест' }} isActive onDone={() => {}} />
    </I18nProvider>,
  );
}

beforeEach(() => {
  localStorage.clear();
});

afterEach(() => {
  delete window.go;
  delete global.fetch;
});

describe('ThemeEditorTab: подгруппы эффектов', () => {
  it('подгруппы «Панели»/«Модалки»/«Поверх обоев»/«Положение и вид» отрисованы', async () => {
    setup();
    await waitFor(() => expect(screen.getByText(ru.themeEditor.subPanels)).toBeTruthy());
    expect(screen.getByText(ru.themeEditor.subModals)).toBeTruthy();
    expect(screen.getByText(ru.themeEditor.subOverBg)).toBeTruthy();
    expect(screen.getByText(ru.themeEditor.subFit)).toBeTruthy();
  });

  it('панельные прозрачности и фрост — в «Панелях», dim/виньетка — в «Поверх обоев»', async () => {
    setup();
    await waitFor(() => expect(screen.getByText(ru.themeEditor.subPanels)).toBeTruthy());
    const order = [...document.querySelectorAll('.te-group-title, .te-slider-label')]
      .map((n) => n.textContent);
    const gi = order.indexOf(ru.themeEditor.subPanels);
    const mi = order.indexOf(ru.themeEditor.subModals);
    const panels = order.slice(gi, mi).join('|');
    expect(panels).toContain(ru.themeEditor.panelOpacity);
    expect(panels).toContain(ru.themeEditor.panelScrim);
    expect(panels).toContain(ru.themeEditor.stickyBlur);
    const oi = order.indexOf(ru.themeEditor.subOverBg);
    const fi = order.indexOf(ru.themeEditor.subFit);
    const over = order.slice(oi, fi).join('|');
    expect(over).toContain(ru.themeEditor.dim);
    expect(over).toContain(ru.themeEditor.vignette);
    // и панельная прозрачность НЕ осталась в карточке картинки
    expect(over).not.toContain(ru.themeEditor.panelOpacity);
  });

  it('«Размытие липких панелей»: значение по умолчанию 8 px', async () => {
    setup();
    await waitFor(() => expect(screen.getByText(ru.themeEditor.subPanels)).toBeTruthy());
    expect(screen.getAllByText('8 px').length).toBeGreaterThanOrEqual(1);
  });
});
