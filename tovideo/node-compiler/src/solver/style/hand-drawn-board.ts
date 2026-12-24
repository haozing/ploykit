import type { ExpandedStyle, HexColor } from '../../contract/style.js';
import type { StyleExpander } from '../../registry/contracts.js';
import { createHandDrawnZhStyleExpander } from './hand-drawn.js';

/**
 * Warm board color used for the page background. It is deliberately darker
 * than the paper `surface` (#fffdf5) so child panels read as note cards
 * pinned to one board instead of separate sheets floating on a blank page.
 */
export const HAND_DRAWN_BOARD_BACKGROUND: HexColor = '#efe3cf';

/**
 * `hand-drawn-board@v1`: the `hand-drawn-zh@v1` ink/paper system with a warm
 * board-colored page background and an unchanged paper `surface`.
 *
 * Additive by construction: every token except `colors.background` is taken
 * from the existing Chinese kai expander, so fonts, rough path, line boil,
 * spacing, motion and capabilities are byte-identical. `hand-drawn-zh@v1`
 * itself is not modified.
 */
export function createHandDrawnBoardStyleExpander(): StyleExpander {
  const paper = createHandDrawnZhStyleExpander();
  return (input) => {
    const base = paper(input);
    if (!base.ok) return base;
    const value: ExpandedStyle = {
      ...base.value,
      profile: {
        ...base.value.profile,
        visual: { ...base.value.profile.visual, palette: 'ink-board' },
      },
      tokens: {
        ...base.value.tokens,
        colors: { ...base.value.tokens.colors, background: HAND_DRAWN_BOARD_BACKGROUND },
      },
    };
    return { ok: true, value, diagnostics: base.diagnostics };
  };
}
