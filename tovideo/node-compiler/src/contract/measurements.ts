import { stableStringify } from './json.js';
import type { Rational } from './rational.js';
import type { StyleRef } from './style.js';
import type { TextAlign } from './vocabulary.js';

export type { TextAlign } from './vocabulary.js';

/**
 * Identity of the measurement implementation. Two providers with different
 * `fontFingerprint` are not interchangeable: the same text can wrap differently.
 */
export interface MeasurementProviderIdentity {
  /** Stable implementation id, e.g. "playwright-chromium". */
  id: string;
  /** Implementation version, bumped when the metric algorithm changes. */
  version: string;
  /**
   * Stable fingerprint of the fonts and shaping engine that produced the
   * metrics. Production providers must derive it from the actual font files /
   * engine version, not from a configuration string.
   */
  fontFingerprint: string;
}

export interface TextLine {
  text: string;
  width: number;
}

export interface MeasuredText {
  text: string;
  /**
   * Widest wrapped line at the requested `maxWidth`. This is the ink width the
   * solver grades against a frame; it cannot be used to recover the unwrapped
   * text width once the text wraps.
   */
  width: number;
  height: number;
  lines: TextLine[];
  fontSize: number;
  fontFamily: string;
  lineHeight: number;
  /**
   * Ink width of the whole (trailing-whitespace-trimmed) text with no wrapping,
   * measured at `fontSize`. Optional so snapshots produced before this field
   * existed still validate; new providers should always publish it.
   *
   * A template that wants the text on one line sizes its frame to
   * `naturalWidth + wrapSlack` (the provider's wrap budget is
   * `maxWidth - wrapSlack`), not to `width`, which is already wrapped.
   */
  naturalWidth?: number;
  /**
   * Width the provider reserves inside `maxWidth` for its own wrapping budget
   * (resvg: `maxWidth - 2`, fake: `0`). A frame of
   * `naturalWidth + wrapSlack` therefore holds the text on a single line. When
   * absent, treat it as `0`.
   */
  wrapSlack?: number;

  /**
   * Ink width of the widest single code point in the text (0 when empty).
   * Together with `naturalWidth` it bounds any prefix: a prefix of `n` code
   * points is at most `n * widestCharWidth` wide, so a template can truncate
   * a long line to a guaranteed-safe length in one step. Averages over the
   * whole string are not safe for that: space/dot-heavy runs pull the mean
   * below the real width of the characters kept.
   */
  widestCharWidth?: number;
}

export interface TextMeasureRequest {
  /** Stable node-local element id. The snapshot is keyed by it. */
  elementId: string;
  text: string;
  fontSize: number;
  fontFamily: string;
  lineHeight: number;
  maxWidth: number;
  align: TextAlign;
}

export interface MeasurementRequest {
  viewport: { width: number; height: number };
  frameRate: Rational;
  styleRef: StyleRef;
  texts: TextMeasureRequest[];
}

/**
 * Canonical identity of everything that can change a measurement: viewport,
 * frame rate, style reference and the per-element typography request. The core
 * and every provider derive `contextHash` from this function, so a snapshot
 * produced for different metrics can never pass as the current one.
 */
export function measurementContextKey(request: MeasurementRequest): string {
  return stableStringify({
    viewport: { width: request.viewport.width, height: request.viewport.height },
    frameRate: { numerator: request.frameRate.numerator, denominator: request.frameRate.denominator },
    styleRef: { name: request.styleRef.name, version: request.styleRef.version },
    texts: request.texts.map((item) => ({
      elementId: item.elementId,
      text: item.text,
      fontSize: item.fontSize,
      fontFamily: item.fontFamily,
      lineHeight: item.lineHeight,
      maxWidth: item.maxWidth,
      align: item.align,
    })),
  });
}

/**
 * A frozen measurement snapshot. `contextHash` binds it to the exact viewport,
 * font and style inputs so a solver can never observe a moving target.
 */
export interface MeasurementSnapshot {
  hash: string;
  contextHash: string;
  viewport: { width: number; height: number };
  texts: Record<string, MeasuredText>;
  /**
   * Echo of the provider identity that produced this snapshot. Providers
   * should include it in `hash`, so a font/metric change changes the snapshot
   * identity, not just the provenance field.
   */
  provider: MeasurementProviderIdentity;}
