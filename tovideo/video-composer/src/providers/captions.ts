import type { Outcome } from 'semantic-node-compiler';
import type { NarrationCue } from '../contract/timing.js';

/**
 * Caption segmentation happens before rendering. The provider may decide cue
 * granularity, but it must never retranscribe: caption text stays identical to
 * the narration cue text it came from.
 */
export interface CaptionProvider {
  /** Recorded in Video Provenance; optional for local fakes. */
  readonly version?: string;
  segment(input: { cues: NarrationCue[]; maxLines: number }): Outcome<NarrationCue[]>;
}

const CJK_BREAK = new Set(['。', '！', '？', '；', '，', '、', '：']);
const ASCII_WORD = /[A-Za-z0-9]/u;

function displayLength(text: string): number {
  return Array.from(text).reduce(
    (total, char) => total + (/\s/u.test(char) ? 0.5 : ASCII_WORD.test(char) ? 0.55 : 1),
    0,
  );
}

function sliceByDisplay(text: string, maxColumns: number): string[] {
  if (displayLength(text) <= maxColumns) return [text];
  const chars = Array.from(text);
  const lines: string[] = [];
  let current = '';
  for (const char of chars) {
    if (displayLength(current + char) > maxColumns && current.length > 0) {
      lines.push(current);
      current = '';
    }
    current += char;
  }
  if (current.length > 0) lines.push(current);
  return lines;
}

/**
 * Deterministic line layout for one caption cue, used by the adapter. It never
 * substitutes characters; it only chooses break points. Sentence/particle
 * punctuation is preferred, then a hard display-column cut, and the result is
 * clamped to `maxLines` by folding the tail into the last line.
 */
export function layoutCaptionLines(
  text: string,
  options: { maxLines?: number; maxColumns?: number } = {},
): string[] {
  const maxLines = options.maxLines ?? 2;
  const maxColumns = options.maxColumns ?? 26;
  if (!Number.isSafeInteger(maxLines) || maxLines <= 0) {
    throw new Error('maxLines must be a positive integer.');
  }
  if (!Number.isSafeInteger(maxColumns) || maxColumns <= 0) {
    throw new Error('maxColumns must be a positive integer.');
  }
  if (text.length === 0) return [''];

  // First split at semantic punctuation, keeping the punctuation on the left
  // segment. Numbers and Latin words are never split here.
  const segments: string[] = [];
  let buffer = '';
  for (const char of Array.from(text)) {
    buffer += char;
    if (CJK_BREAK.has(char)) {
      segments.push(buffer);
      buffer = '';
    }
  }
  if (buffer.length > 0) segments.push(buffer);

  const lines: string[] = [];
  let current = '';
  for (const segment of segments) {
    if (displayLength(current + segment) <= maxColumns) {
      current += segment;
      continue;
    }
    if (current.length > 0) {
      lines.push(current.trim());
      current = '';
    }
    const parts = sliceByDisplay(segment, maxColumns);
    for (const part of parts) lines.push(part.trim());
  }
  if (current.length > 0) lines.push(current.trim());

  const nonEmpty = lines.filter((line) => line.length > 0);
  if (nonEmpty.length === 0) return [text.trim()];
  if (nonEmpty.length <= maxLines) return nonEmpty;
  return [
    ...nonEmpty.slice(0, maxLines - 1),
    nonEmpty.slice(maxLines - 1).join(''),
  ];
}
