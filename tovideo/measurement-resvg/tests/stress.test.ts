import { describe, expect, it } from 'vitest';

import { measureStrings, wrapText } from '../src/index.js';

const STYLE = { fontSize: 20, fontFamily: 'Georgia, serif', lineHeight: 1.4 };

describe('batched measurement on longer inputs', () => {
  it('wraps a long unbreakable token without prefix width materialization', () => {
    const token = 'A'.repeat(60);
    const lines = wrapText(token, STYLE, 80);
    expect(lines.length).toBeGreaterThan(1);
    expect(lines.join('')).toBe(token);
    expect(lines.every((line) => !line.endsWith(' '))).toBe(true);
  });

  it('wraps a paragraph with many distinct words and preserves the text', () => {
    const text = Array.from({ length: 60 }, (_, index) => `word${index}`).join(' ');
    const lines = wrapText(text, STYLE, 140);
    expect(lines.length).toBeGreaterThan(1);
    expect(lines.every((line) => !line.endsWith(' '))).toBe(true);
    expect(lines.join(' ').replace(/\s+/gu, ' ')).toBe(text);
  });

  it('measures a large batch of distinct strings before hitting the cache bound', () => {
    const texts = Array.from({ length: 40 }, (_, index) => `sample-${index}-中文`);
    const widths = measureStrings(texts, STYLE);
    expect(widths.size).toBe(texts.length);
    for (const text of texts) {
      expect(widths.get(text)).toBeGreaterThan(0);
    }
    // Repeated measurements hit the bounded cache and return identical values.
    const again = measureStrings(texts, STYLE);
    for (const text of texts) {
      expect(again.get(text)).toBe(widths.get(text));
    }
  });

  it('returns no lines for empty or whitespace-only text', () => {
    expect(wrapText('', STYLE, 100)).toEqual([]);
    expect(wrapText('   ', STYLE, 100)).toEqual([]);
  });
});
