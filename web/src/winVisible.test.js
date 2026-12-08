import { afterEach, describe, expect, it, vi } from 'vitest';
import { isInteractive, isWindowShown, onWindowShownChange, setWindowShown } from './winVisible';

describe('winVisible', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    setWindowShown(true);
  });

  it('фокус показанного окна снимает состояние «скрыто» и возвращает подписчиков', () => {
    const seen = [];
    const off = onWindowShownChange((v) => seen.push(v));
    vi.spyOn(document, 'hasFocus').mockReturnValue(true);

    setWindowShown(false);
    expect(isWindowShown()).toBe(false);
    expect(isInteractive()).toBe(false);
    expect(document.body.classList.contains('win-hidden')).toBe(true);

    window.dispatchEvent(new window.FocusEvent('focus'));

    expect(isWindowShown()).toBe(true);
    expect(seen).toEqual([false, true]);
    expect(document.body.classList.contains('win-hidden')).toBe(false);
    off();
  });

  it('фокус без фактического фокуса документа состояние не меняет', () => {
    vi.spyOn(document, 'hasFocus').mockReturnValue(false);
    setWindowShown(false);
    window.dispatchEvent(new window.FocusEvent('focus'));
    expect(isWindowShown()).toBe(false);
  });
});
