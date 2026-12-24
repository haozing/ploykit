import { describe, expect, it } from 'vitest';

import { sanitizeSvg } from '../src/index.js';

describe('sanitizer hardening', () => {
  it('counts implicit repeated path segments', () => {
    const d = `M0 0 L${'1 1 '.repeat(60_000)}`;
    const result = sanitizeSvg(`<svg viewBox="0 0 10 10"><path d="${d}"/></svg>`);
    expect(result.ok).toBe(false);
    if (!result.ok) expect(result.errors.map((error) => error.code)).toContain('SVG_BUDGET_EXCEEDED');
  });

  it('caps number lists (points/polygon)', () => {
    const points = '1 1 '.repeat(12_000);
    const result = sanitizeSvg(`<svg viewBox="0 0 10 10"><polygon points="${points}"/></svg>`);
    expect(result.ok).toBe(false);
    if (!result.ok) expect(result.errors.map((error) => error.code)).toContain('SVG_BUDGET_EXCEEDED');
  });

  it('rejects huge blur and tiny pattern tiles', () => {
    const blur = sanitizeSvg('<svg viewBox="0 0 10 10"><defs><filter id="f"><feGaussianBlur stdDeviation="500000"/></filter></defs><rect width="10" height="10" filter="url(#f)"/></svg>');
    expect(blur.ok).toBe(false);
    const pattern = sanitizeSvg('<svg viewBox="0 0 10 10"><defs><pattern id="p" width="1e-7" height="1e-7"><rect width="1" height="1"/></pattern></defs><rect width="10" height="10" fill="url(#p)"/></svg>');
    expect(pattern.ok).toBe(false);
  });

  it('serialization is idempotent across comments and CDATA inside text', () => {
    const inputs = [
      '<svg viewBox="0 0 10 10"><g>a<!-- -->b<rect width="1" height="1"/></g></svg>',
      '<svg viewBox="0 0 10 10"><g>a<![CDATA[b]]><rect width="1" height="1"/></g></svg>',
    ];
    for (const source of inputs) {
      const first = sanitizeSvg(source);
      expect(first.ok).toBe(true);
      if (!first.ok) continue;
      const second = sanitizeSvg(first.svg);
      expect(second.ok).toBe(true);
      if (!second.ok) continue;
      expect(second.svg).toBe(first.svg);
      expect(second.hash).toBe(first.hash);
    }
    const plain = sanitizeSvg('<svg viewBox="0 0 10 10"><desc>ab</desc></svg>');
    const split = sanitizeSvg('<svg viewBox="0 0 10 10"><desc>a<!-- -->b</desc></svg>');
    expect(plain.ok && split.ok).toBe(true);
    if (plain.ok && split.ok) expect(split.hash).toBe(plain.hash);
  });
});
