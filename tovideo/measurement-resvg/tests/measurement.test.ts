import { existsSync } from 'node:fs';

import { describe, expect, it } from 'vitest';

import {
  breakUnits,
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

  // Delivery audit R-09 visual review: a hero-title subtitle drew a line that
  // OPENED with "、" (…不裁字 / 、不溢出安全区。) because the greedy breaker
  // had no kinsoku rule and full-width marks were glued to the word before.
  // A closed font set keeps this fast (system fonts are re-scanned per
  // measurement otherwise) and the check deterministic.
  const CJK_FONT = [
    process.env.RESVG_TEST_CJK_FONT,
    'C:/Windows/Fonts/msyh.ttc',
    'C:/Windows/Fonts/simkai.ttf',
    '/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc',
    '/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc',
  ].find((candidate): candidate is string => typeof candidate === 'string' && candidate.length > 0 && existsSync(candidate));

  it.skipIf(CJK_FONT === undefined)(
    'never starts a line with a closing mark and never ends one with an opening mark',
    async () => {
      const NO_START = '，。、！？；：）】」”’,.!?:;)]}';
      const NO_END = '（【「『“‘([{';
      // Each wrap measures one prefix string per break unit (a quarter of a
      // second each), so the texts are short and each covers one hazard.
      const cases: Array<{ text: string; maxWidths: number[] }> = [
        { text: '不裁字、不溢出安全区，仍然保持可读。', maxWidths: [70, 95] }, // 、 and ， must not open a line
        { text: '把“引文”和标点，都当成可移动的单位。', maxWidths: [110] }, // quotes are their own units
        { text: '一张（很长的）括号说明，后面跟着更多的话。', maxWidths: [90] }, // （ must not end a line
      ];
      const style = { fontSize: 20, fontFamily: 'Microsoft YaHei, Noto Sans CJK SC, sans-serif', lineHeight: 1.4 };
      // wrapText directly: the provider's per-text slack search re-wraps up to
      // 64 times, which would turn four wraps into a minute of measurement.
      const font = CJK_FONT as string;
      for (const c of cases) {
        for (const maxWidth of c.maxWidths) {
          const text = c.text;
          const lines = wrapText(text, style, maxWidth, [font]);
          const where = JSON.stringify({ text, maxWidth, lines });
          expect(lines.length, where).toBeGreaterThan(1);
          expect(lines.join('').replace(/\s+/gu, ''), where).toBe(text.replace(/\s+/gu, ''));
          lines.forEach((line, index) => {
            if (index > 0) expect(NO_START.includes(line[0] as string), `line starts with a closing mark: ${where}`).toBe(false);
            if (index < lines.length - 1) {
              expect(NO_END.includes(line[line.length - 1] as string), `line ends with an opening mark: ${where}`).toBe(false);
            }
          });
        }
      }
    },
  );

  // Type-scale review 2026-12-05: at the 1080p type scale a hero title ended
  // "…的口 / 号" and a card's example line "… 组 / 合" — one character alone on
  // the last line. CJK typesetting moves one more character down instead.
  it.skipIf(CJK_FONT === undefined)(
    'never leaves a lone CJK character on the last line while the previous line can spare one',
    () => {
      const style = { fontSize: 20, fontFamily: 'Microsoft YaHei, Noto Sans CJK SC, sans-serif', lineHeight: 1.4 };
      const font = CJK_FONT as string;
      // Three 1em characters per line (budget = 62 - 2).
      const width = 62;
      // Greedy: 长文案 / 不是口 / 号  →  长文案 / 不是 / 口号
      expect(wrapText('长文案不是口号', style, width, [font])).toEqual(['长文案', '不是', '口号']);
      // A closing mark rides with its character: 号。 is still a lone character.
      expect(wrapText('长文案不是口号。', style, width, [font])).toEqual(['长文案', '不是', '口号。']);
      // Nothing to spare: one character per line stays as it is.
      expect(wrapText('口号', style, 22, [font])).toEqual(['口', '号']);
      // No orphan to fix: an ordinary last line is untouched.
      expect(wrapText('长文案不是', style, width, [font])).toEqual(['长文案', '不是']);
    },
  );

  it('treats full-width marks and curly quotes as their own break units', () => {
    expect(breakUnits('字，下一句')).toEqual(['字', '，', '下', '一', '句']);
    expect(breakUnits('说“引文”后')).toEqual(['说', '“', '引', '文', '”', '后']);
    // Latin words stay whole and whitespace is one unit.
    expect(breakUnits('Go 模板 test')).toEqual(['Go', ' ', '模', '板', ' ', 'test']);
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
