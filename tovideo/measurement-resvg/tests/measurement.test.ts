import { describe, expect, it } from 'vitest';

import {
  createResvgMeasurementProvider,
  measureStrings,
  wrapText,
} from '../src/index.js';

const STYLE = { fontSize: 20, fontFamily: 'Georgia, serif', lineHeight: 1.4 };

describe('resvg measurement provider', () => {
  it('publishes a stable identity with a font fingerprint', () => {
    const provider = createResvgMeasurementProvider();
    const identity = provider.identity();
    expect(identity.id).toBe('resvg-measurement');
    expect(identity.version).toBe('1');
    expect(identity.fontFingerprint).toMatch(/^[0-9a-f]{64}$/u);
    expect(provider.identity()).toEqual(identity);
  });

  it('measures ink widths and caches repeated strings', () => {
    const widths = measureStrings(['A', 'AA', 'Hello'], STYLE);
    expect(widths.get('A')).toBeGreaterThan(0);
    expect(widths.get('AA')).toBeGreaterThan(widths.get('A') ?? 0);
    expect(widths.get('Hello')).toBeGreaterThan(widths.get('AA') ?? 0);
    expect(measureStrings(['Hello'], STYLE).get('Hello')).toBe(widths.get('Hello'));
  });

  it('wraps at max width without ending lines on spaces', () => {
    const lines = wrapText('alpha beta gamma delta', STYLE, 90);
    expect(lines.length).toBeGreaterThan(1);
    expect(lines.every((line) => !line.endsWith(' '))).toBe(true);
  });

  it('breaks CJK text without spaces', () => {
    const lines = wrapText('语义编译器把意图变成产物', STYLE, 60);
    expect(lines.length).toBeGreaterThan(1);
    expect(lines.join('')).toBe('语义编译器把意图变成产物');
  });

  it('returns a snapshot with provider identity, lines and context hash', async () => {
    const provider = createResvgMeasurementProvider();
    const result = await provider.measure({
      viewport: { width: 960, height: 540 },
      frameRate: { numerator: 30, denominator: 1 },
      styleRef: { name: 'default', version: '1' },
      texts: [{
        elementId: 'title',
        text: 'Hello measurement',
        fontSize: 20,
        fontFamily: 'Georgia, serif',
        lineHeight: 1.4,
        maxWidth: 200,
        align: 'left',
      }],
    });

    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const measured = result.value.texts.title;
    expect(measured).toBeDefined();
    expect(measured?.lines.length).toBeGreaterThan(0);
    expect(measured?.width).toBeGreaterThan(0);
    expect(result.value.provider.id).toBe('resvg-measurement');
    expect(result.value.hash).toMatch(/^[0-9a-f]{64}$/u);
    const context = JSON.parse(result.value.contextHash) as { texts: Array<{ elementId: string }> };
    expect(context.texts[0]?.elementId).toBe('title');
    expect(provider.calls).toBe(1);
  });
});
