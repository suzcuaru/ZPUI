import { describe, it, expect } from 'vitest';
import {
  defaultTheme, normalizeTheme, buildCustomThemeCss, randomPaletteColors,
} from './themeCustom';

// Движок кастомных тем: подложка панелей (--panel-scrim), виньетка и
// генератор случайной палитры.

describe('themeCustom: panelScrim', () => {
  it('panelScrim: дефолт 0, нормализация зажимает 0..100', () => {
    expect(normalizeTheme(defaultTheme('dark')).effects.panelScrim).toBe(0);
    expect(normalizeTheme({ effects: { panelScrim: 250 } }).effects.panelScrim).toBe(100);
    expect(normalizeTheme({ effects: { panelScrim: -5 } }).effects.panelScrim).toBe(0);
    expect(normalizeTheme({ effects: { panelScrim: '35' } }).effects.panelScrim).toBe(35);
  });

  it('--panel-scrim: тёмная база затемняет, сила 60% → rgba(0,0,0,0.36)', () => {
    const css = buildCustomThemeCss({ base: 'dark', effects: { panelScrim: 60 } });
    expect(css).toContain('--panel-scrim:rgba(0,0,0,0.36)');
  });

  it('--panel-scrim: светлая база осветляет, 0% → прозрачный', () => {
    const light = buildCustomThemeCss({ base: 'light', effects: { panelScrim: 40 } });
    expect(light).toContain('--panel-scrim:rgba(255,255,255,0.26)');
    const off = buildCustomThemeCss(defaultTheme('dark'));
    expect(off).toContain('--panel-scrim:rgba(0,0,0,0)');
  });
});

describe('themeCustom: прозрачные панели при фоновой картинке', () => {
  const alphaOf = (css) => {
    const m = css.match(/--bg-card:rgba\(([^)]*)\)/);
    return m ? Number(m[1].split(',')[3]) : null;
  };

  it('картинка + «Прозрачные панели»: сила добирает прозрачность поверх «Прозрачности панелей»', () => {
    const base = buildCustomThemeCss({
      base: 'dark', bgImage: { url: '/bg/x.jpg' },
      colors: { bgCard: '#20202a' },
    });
    // без translucent: alpha = panelOpacity(85%)
    expect(alphaOf(base)).toBeCloseTo(0.85, 2);
    const withT = buildCustomThemeCss({
      base: 'dark', bgImage: { url: '/bg/x.jpg' },
      colors: { bgCard: '#20202a' },
      effects: { translucent: true, strength: 60 },
    });
    // 0.85 - 0.6*0.45 = 0.58
    expect(alphaOf(withT)).toBeCloseTo(0.58, 2);
    // сила 100: 0.85 - 1.0*0.45 = 0.4 (кламп 0.15 сработает только при
    // «Прозрачности панелей» ниже ~40)
    const maxed = buildCustomThemeCss({
      base: 'dark', bgImage: { url: '/bg/x.jpg' },
      colors: { bgCard: '#20202a' },
      effects: { translucent: true, strength: 100 },
    });
    expect(alphaOf(maxed)).toBeCloseTo(0.4, 2);
  });

  it('stickyBlur: дефолт 8, зажим 0..24, переменная уходит в CSS', () => {
    expect(normalizeTheme({}).effects.stickyBlur).toBe(8);
    expect(normalizeTheme({ effects: { stickyBlur: 99 } }).effects.stickyBlur).toBe(24);
    const css = buildCustomThemeCss({});
    expect(css).toContain('--custom-sticky-blur:8px');
  });
});

describe('themeCustom: vignette и случайная палитра', () => {
  it('выключенная виньетка даёт --custom-bg-vig:0, включённая — долю от силы', () => {
    const off = buildCustomThemeCss({ base: 'dark', bgImage: { url: '/bg/x.jpg' } });
    expect(off).toContain('--custom-bg-vig:0');
    const on = buildCustomThemeCss({
      base: 'dark', bgImage: { url: '/bg/x.jpg' }, effects: { vignette: true, vignetteStrength: 50 },
    });
    expect(on).toContain('--custom-bg-vig:0.5');
  });

  it('randomPaletteColors: четыре валидных hex, разные между собой', () => {
    const c = randomPaletteColors();
    const hexRe = /^#[0-9a-f]{6}$/;
    for (const key of ['accent', 'success', 'warning', 'danger']) {
      expect(hexRe.test(c[key])).toBe(true);
    }
    const set = new Set(Object.values(c));
    expect(set.size).toBe(4);
  });

  it('randomPaletteColors: два вызова дают разные палитры (почти наверняка)', () => {
    const a = JSON.stringify(randomPaletteColors());
    const b = JSON.stringify(randomPaletteColors());
    expect(a).not.toBe(b);
  });
});
