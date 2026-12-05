import { describe, it, expect, afterEach } from 'vitest';
import { render, fireEvent, cleanup } from '@testing-library/react';
import TooltipLayer from './TooltipLayer';

// Механизм тултипов (фидбек 04.12): показ по наведению, скрытие по любому
// pointerdown (клик открывает попап — висящий тултип не остаётся) и полное
// подавление подсказок, пока в DOM есть открытый попап-меню (.ui-select-pop):
// длинный тултип не должен перекрывать пункты меню.

function Harness() {
  return (
    <>
      <TooltipLayer />
      <button id="trg" data-tooltip="подсказка">trigger</button>
    </>
  );
}

const tip = () => document.querySelector('.ttl');

afterEach(() => {
  cleanup();
  document.querySelectorAll('.ui-select-pop').forEach((el) => el.remove());
});

describe('TooltipLayer: показ и скрытие', () => {
  it('показывает подсказку при наведении на триггер', () => {
    render(<Harness />);
    fireEvent.pointerOver(document.getElementById('trg'));
    expect(tip().textContent).toBe('подсказка');
  });

  it('прячет подсказку по pointerdown (открытие попапа кликом)', () => {
    render(<Harness />);
    const trg = document.getElementById('trg');
    fireEvent.pointerOver(trg);
    expect(tip().textContent).toBe('подсказка');
    fireEvent.pointerDown(trg);
    expect(tip().textContent).toBe('');
  });
});

describe('TooltipLayer: подавление при открытом попапе', () => {
  it('показанная подсказка прячется, новые не показываются; после закрытия — снова работают', () => {
    render(<Harness />);
    const trg = document.getElementById('trg');
    fireEvent.pointerOver(trg);
    expect(tip().textContent).toBe('подсказка');

    const pop = document.createElement('div');
    pop.className = 'ui-select-pop';
    document.body.appendChild(pop);
    fireEvent.pointerOver(trg);
    expect(tip().textContent).toBe('');

    // Движение указателя по пунктам открытого меню тоже без тултипов
    const item = document.createElement('button');
    item.setAttribute('data-tooltip', 'пункт меню');
    pop.appendChild(item);
    fireEvent.pointerOver(item);
    expect(tip().textContent).toBe('');

    // Попап закрылся — подсказки снова работают
    pop.remove();
    fireEvent.pointerOver(trg);
    expect(tip().textContent).toBe('подсказка');
  });
});
