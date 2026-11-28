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
