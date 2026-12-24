import { describe, expect, it } from 'vitest';

import { evenFrames } from '../src/index.js';
import { buildSheetSvg } from '../src/svg.js';

describe('authoring-review hardening', () => {
  it('evenFrames returns [] for zero, negative and NaN counts', () => {
    expect(evenFrames(0, 3, 0)).toEqual([]);
    expect(evenFrames(0, 3, -2)).toEqual([]);
    expect(evenFrames(0, 3, Number.NaN)).toEqual([]);
  });

  it('buildSheetSvg clamps invalid and oversized geometry to positive finite sizes', () => {
    const cells = [{ label: 'a', frame: 0, content: '<rect width="1" height="1"/>' }];
    const svg = buildSheetSvg({
      title: 't',
      subtitle: 's',
      cells,
      viewport: { width: 960, height: 1_000_000 },
      background: '#ffffff',
      columns: Number.NaN,
      panelWidth: -200,
    });
    expect(svg).not.toMatch(/width="-|height="-|NaN/u);
    expect(svg).toMatch(/<svg xmlns="http:\/\/www.w3.org\/2000\/svg" width="\d/u);
  });
});
