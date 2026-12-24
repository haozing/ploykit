export function escapeHtml(value: string): string {
  return value
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;');
}

export function attribute(value: string): string {
  return escapeHtml(value);
}

/**
 * JSON safe to inline inside a `<script>` element: escapes `<` so a value
 * containing `</script>` cannot terminate the element, plus the JS line
 * separators. Use for every value interpolated into an inline script.
 */
export function inlineJson(value: unknown): string {
  return JSON.stringify(value)
    .replace(/</gu, '\\u003c')
    .replace(/\u2028/gu, '\\u2028')
    .replace(/\u2029/gu, '\\u2029');
}

/** Restricts a paint value to a literal colour; anything else falls back. */
export function safePaint(value: string | undefined, fallback: string): string {
  if (value === undefined) return fallback;
  return /^(?:#[0-9a-fA-F]{3,8}|none|currentColor|transparent)$/u.test(value) ? value : fallback;
}

export function num(value: number): string {
  if (!Number.isFinite(value)) throw new Error(`Non-finite geometry value: ${String(value)}`);
  const rounded = Math.round(value * 1000) / 1000;
  return Object.is(rounded, -0) ? '0' : String(rounded);
}

export function seconds(frames: number, fps: number): string {
  return num(frames / fps);
}

export function cssId(value: string): string {
  return value.replace(/[^A-Za-z0-9_-]/gu, '_');
}
