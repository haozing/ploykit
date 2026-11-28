import { randomUUID } from 'node:crypto';
import { existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import { describe, expect, it } from 'vitest';

import {
  createResvgMeasurementProvider,
  measureStrings,
  wrapText,
} from '../src/index.js';

const STYLE = { fontSize: 20, fontFamily: 'Georgia, serif', lineHeight: 1.4 };
const CJK_TEXT = '语义编译器把意图变成产物';

function findFont(envName: string, candidates: readonly string[]): string | undefined {
  const fromEnv = process.env[envName];
  if (fromEnv !== undefined && fromEnv.length > 0) {
    if (existsSync(fromEnv)) return fromEnv;
    console.warn(`[fonts.test] ${envName}=${fromEnv} does not exist; falling back to auto-detection.`);
  }
  return candidates.find((candidate) => existsSync(candidate));
}

/** Windows KaiTi is the documented reference for the CJK check; other OSes opt in. */
const CJK_FONT = findFont('RESVG_TEST_CJK_FONT', [
  'C:/Windows/Fonts/simkai.ttf',
  'C:/Windows/Fonts/msyh.ttc',
  'C:/Windows/Fonts/msyh.ttf',
  '/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc',
  '/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc',
]);

const LATIN_FONT = findFont('RESVG_TEST_LATIN_FONT', [
  'C:/Windows/Fonts/georgia.ttf',
  'C:/Windows/Fonts/arial.ttf',
  '/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf',
  '/usr/share/fonts/truetype/liberation/LiberationSerif-Regular.ttf',
]);

if (CJK_FONT === undefined) {
  console.warn(
    '[fonts.test] skipping CJK font-file tests: no CJK TTF/OTF/TTC found. '
    + 'Set RESVG_TEST_CJK_FONT to enable them (C:/Windows/Fonts/simkai.ttf on Windows).',
  );
}
if (LATIN_FONT === undefined) {
  console.warn(
    '[fonts.test] skipping explicit-font fingerprint tests: no Latin TTF/OTF found. '
    + 'Set RESVG_TEST_LATIN_FONT to enable them.',
  );
}

describe('explicit font files', () => {
  it('rejects a missing font file loudly instead of falling back to system fonts', () => {
    const missing = join(tmpdir(), `measurement-resvg-missing-${randomUUID()}.ttf`);
    expect(existsSync(missing)).toBe(false);
    expect(() => createResvgMeasurementProvider({ fontFiles: [missing] }))
      .toThrow(/font file not found or inaccessible/u);
    expect(() => measureStrings(['Hello'], STYLE, [missing]))
      .toThrow(/font file not found or inaccessible/u);
    expect(() => wrapText('Hello world', STYLE, 100, [missing]))
      .toThrow(/font file not found or inaccessible/u);
  });

  it('rejects relative font paths with an actionable message', () => {
    expect(() => createResvgMeasurementProvider({ fontFiles: ['fonts/simkai.ttf'] }))
      .toThrow(/font file paths must be absolute/u);
  });

  it.skipIf(LATIN_FONT === undefined)(
    'produces a stable content fingerprint that differs from the system-font identity',
    () => {
      const explicit = createResvgMeasurementProvider({ fontFiles: [LATIN_FONT as string] });
      const system = createResvgMeasurementProvider();
      expect(explicit.identity().fontFingerprint).toMatch(/^[0-9a-f]{64}$/u);
      expect(system.identity().fontFingerprint).toMatch(/^[0-9a-f]{64}$/u);
      expect(explicit.identity().fontFingerprint).not.toBe(system.identity().fontFingerprint);

      const again = createResvgMeasurementProvider({ fontFiles: [LATIN_FONT as string] });
      expect(again.identity()).toEqual(explicit.identity());
    },
  );

  it.skipIf(CJK_FONT === undefined || LATIN_FONT === undefined)(
    'changes the font fingerprint when a different font file is used',
    () => {
      const a = createResvgMeasurementProvider({ fontFiles: [CJK_FONT as string] });
      const b = createResvgMeasurementProvider({ fontFiles: [LATIN_FONT as string] });
      expect(a.identity().fontFingerprint).not.toBe(b.identity().fontFingerprint);
    },
  );

  it.skipIf(CJK_FONT === undefined || LATIN_FONT === undefined)(
    'is order-insensitive for the font-set fingerprint',
    () => {
      const ab = createResvgMeasurementProvider({ fontFiles: [CJK_FONT as string, LATIN_FONT as string] });
      const ba = createResvgMeasurementProvider({ fontFiles: [LATIN_FONT as string, CJK_FONT as string] });
      expect(ab.identity().fontFingerprint).toBe(ba.identity().fontFingerprint);
    },
  );

  it.skipIf(CJK_FONT === undefined)(
    'measures a CJK string with an explicit system TTF and keeps widths deterministic',
    () => {
      const font = CJK_FONT as string;
      const first = measureStrings([CJK_TEXT, 'Hello font foundation'], STYLE, [font]);
      const second = measureStrings([CJK_TEXT, 'Hello font foundation'], STYLE, [font]);
      expect(first.get(CJK_TEXT)).toBeGreaterThan(0);
      expect(second.get(CJK_TEXT)).toBe(first.get(CJK_TEXT));
      expect(second.get('Hello font foundation')).toBe(first.get('Hello font foundation'));

      const lines = wrapText(CJK_TEXT, STYLE, 60, [font]);
      expect(lines.length).toBeGreaterThan(1);
      expect(lines.join('')).toBe(CJK_TEXT);
    },
  );

  it.skipIf(CJK_FONT === undefined || LATIN_FONT === undefined)(
    'does not leak cached widths between font sets',
    () => {
      // These faces have different Latin metrics; a shared cache namespace would
      // make the second measurement return the first font's width.
      const text = 'Hamburgefonstiv 12345';
      const withCjk = measureStrings([text], STYLE, [CJK_FONT as string]).get(text);
      const withLatin = measureStrings([text], STYLE, [LATIN_FONT as string]).get(text);
      const withCjkAgain = measureStrings([text], STYLE, [CJK_FONT as string]).get(text);

      expect(withCjk).toBeGreaterThan(0);
      expect(withLatin).toBeGreaterThan(0);
      expect(withCjkAgain).toBe(withCjk);
      expect(withLatin).not.toBe(withCjk);
    },
  );

  it.skipIf(CJK_FONT === undefined || LATIN_FONT === undefined)(
    'publishes different snapshot hashes for the same request under different font sets',
    async () => {
      const request = {
        viewport: { width: 960, height: 540 },
        frameRate: { numerator: 30, denominator: 1 },
        styleRef: { name: 'default', version: '1' },
        texts: [{
          elementId: 'title',
          text: 'Same text, different font provenance 语义',
          fontSize: 20,
          fontFamily: 'Georgia, serif',
          lineHeight: 1.4,
          maxWidth: 200,
          align: 'left' as const,
        }],
      };
      const a = await createResvgMeasurementProvider({ fontFiles: [CJK_FONT as string] }).measure(request);
      const b = await createResvgMeasurementProvider({ fontFiles: [LATIN_FONT as string] }).measure(request);
      expect(a.ok && b.ok).toBe(true);
      if (!a.ok || !b.ok) return;
      expect(a.value.hash).toMatch(/^[0-9a-f]{64}$/u);
      expect(a.value.hash).not.toBe(b.value.hash);
      expect(a.value.provider.fontFingerprint).not.toBe(b.value.provider.fontFingerprint);
    },
  );
});
