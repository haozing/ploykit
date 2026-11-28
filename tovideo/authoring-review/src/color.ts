export interface Rgb {
  r: number;
  g: number;
  b: number;
}

const HEX_SHORT = /^#([0-9a-f])([0-9a-f])([0-9a-f])$/iu;
const HEX_LONG = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/iu;
const RGB_FUNCTION = /^rgba?\(\s*(\d{1,3})\s*[, ]\s*(\d{1,3})\s*[, ]\s*(\d{1,3})\s*(?:[,/]\s*[\d.]+\s*)?\)$/iu;

function channel(value: string, radix: number): number {
  return Math.max(0, Math.min(255, Number.parseInt(value, radix)));
}

/** Parses the concrete colors the artifact publishes (#rgb, #rrggbb, rgb()). */
export function parseColor(value: string | undefined): Rgb | null {
  if (value === undefined) return null;
  const text = value.trim().toLowerCase();
  if (text === 'white') return { r: 255, g: 255, b: 255 };
  if (text === 'black') return { r: 0, g: 0, b: 0 };

  const short = HEX_SHORT.exec(text);
  if (short !== null) {
    const [, r, g, b] = short;
    if (r === undefined || g === undefined || b === undefined) return null;
    return { r: channel(r + r, 16), g: channel(g + g, 16), b: channel(b + b, 16) };
  }
  const long = HEX_LONG.exec(text);
  if (long !== null) {
    const [, r, g, b] = long;
    if (r === undefined || g === undefined || b === undefined) return null;
    return { r: channel(r, 16), g: channel(g, 16), b: channel(b, 16) };
  }
  const functional = RGB_FUNCTION.exec(text);
  if (functional !== null) {
    const [, r, g, b] = functional;
    if (r === undefined || g === undefined || b === undefined) return null;
    return { r: channel(r, 10), g: channel(g, 10), b: channel(b, 10) };
  }
  return null;
}

function linearChannel(value: number): number {
  const normalized = value / 255;
  return normalized <= 0.03928 ? normalized / 12.92 : ((normalized + 0.055) / 1.055) ** 2.4;
}

export function relativeLuminance(color: Rgb): number {
  return 0.2126 * linearChannel(color.r) + 0.7152 * linearChannel(color.g) + 0.0722 * linearChannel(color.b);
}

/** WCAG 2.x contrast ratio, always >= 1. */
export function contrastRatio(foreground: Rgb, background: Rgb): number {
  const a = relativeLuminance(foreground);
  const b = relativeLuminance(background);
  const lighter = Math.max(a, b);
  const darker = Math.min(a, b);
  return (lighter + 0.05) / (darker + 0.05);
}

/** WCAG AA threshold: large text (>=24px) needs 3:1, otherwise 4.5:1. */
export function minimumContrast(fontSize: number): number {
  return fontSize >= 24 ? 3 : 4.5;
}
