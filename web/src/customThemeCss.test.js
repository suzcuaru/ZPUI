import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

// Визуально-критичные правила кастомной темы — на месте и в нужной форме:
// липкие заголовки — фрост (blur + один полупрозрачный слой), scrim — только
// панели/модалки custom с картинкой; пресеты light/dark не переопределены.

const read = (rel) => readFileSync(fileURLToPath(new URL(rel, import.meta.url)), 'utf8');

describe('custom theme CSS: липкие заголовки и scrim', () => {
  it('в custom заголовки — строка-лейбл: sticky + прозрачный фон + blur, БЕЗ плашки', () => {
    const theme = read('./styles/theme.css');
    const block = theme.slice(theme.indexOf(':root[data-theme="custom"] .set-sub-head'));
    const rule = block.slice(0, block.indexOf('}'));
    expect(rule).toContain('position: sticky');
    expect(rule).toContain('background: transparent');
    expect(rule).toContain('backdrop-filter: blur(var(--custom-sticky-blur, 8px))');
    // «панель» не рисуем: ни рамки, ни заливки, ни тени
    expect(rule).not.toContain('border');
    expect(rule).not.toContain('box-shadow');
    expect(rule).not.toContain('color-mix');
  });

  it('blur выезжающих панелей и карточек подключён к переменным темы', () => {
    const theme = read('./styles/theme.css');
    expect(theme).toContain('blur(var(--custom-panel-blur, 8px))');
    expect(theme).toContain('blur(var(--custom-card-blur, 0px))');
    const themeCustom = read('./themeCustom.js');
    expect(themeCustom).toContain("'--custom-panel-blur'");
    expect(themeCustom).toContain("'--custom-card-blur'");
  });

  it('старая статическая правка (полосы-отключение) не осталась в css', () => {
    const theme = read('./styles/theme.css');
    expect(theme).not.toContain('position: static;\n  background: transparent;');
  });

  it('scrim — только .section/.modal внутри has-custom-bg', () => {
    const theme = read('./styles/theme.css');
    expect(theme).toContain(':root[data-theme="custom"] .stand-win.has-custom-bg .section');
    expect(theme).toContain('linear-gradient(var(--panel-scrim, transparent)');
  });

  it('базовый sticky-блок light/dark остался без data-theme-скоупа', () => {
    const proxy = read('./styles/page-proxy.css');
    expect(proxy).toContain('.set-sub-head');
    expect(proxy).toContain('.set-side-col .set-section-title');
    expect(proxy).toContain('position:sticky');
    expect(proxy).toContain('background:var(--bg-card)');
  });

  it('модалки читают --custom-modal-blur (контрол «Размытие под модалками» подключён)', () => {
    const components = read('./styles/components.css');
    expect(components).toContain('blur(var(--custom-modal-blur, 10px))');
  });
});
