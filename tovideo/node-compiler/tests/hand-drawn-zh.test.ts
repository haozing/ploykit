import { describe, expect, it } from 'vitest';

import type { ExpandedStyle } from '../src/contract/style.js';
import { createHandDrawnStyleExpander, createHandDrawnZhStyleExpander } from '../src/solver/style/hand-drawn.js';

function expand(expander: ReturnType<typeof createHandDrawnZhStyleExpander>, name: string): ExpandedStyle {
  const result = expander({
    styleRef: { name, version: 'v1' },
    motionMood: 'normal',
  });
  if (!result.ok) throw new Error(result.errors.map((error) => error.code).join(', '));
  return result.value;
}

describe('style: hand-drawn-zh@v1', () => {
  it('adds a Chinese kai handwriting stack without changing hand-drawn@v1', () => {
    const original = expand(createHandDrawnStyleExpander(), 'hand-drawn');
    const chinese = expand(createHandDrawnZhStyleExpander(), 'hand-drawn-zh');

    expect(original.tokens.fonts.hand).toBe('"Segoe Print", "Comic Sans MS", cursive');
    expect(chinese.tokens.fonts.hand).toContain('KaiTi');
    expect(chinese.tokens.fonts.hand).toContain('楷体');
    expect(chinese.tokens.fonts.hand).toContain('Segoe Print');
  });

  it('keeps the ink/paper/rough-path system of the original style', () => {
    const original = expand(createHandDrawnStyleExpander(), 'hand-drawn');
    const chinese = expand(createHandDrawnZhStyleExpander(), 'hand-drawn-zh');

    expect(chinese.profile).toEqual(original.profile);
    expect(chinese.tokens.colors).toEqual(original.tokens.colors);
    expect(chinese.effects).toEqual(original.effects);
    expect(chinese.capabilities).toEqual(expect.arrayContaining(['rough-path', 'stroke-draw', 'line-boil']));
  });
});
