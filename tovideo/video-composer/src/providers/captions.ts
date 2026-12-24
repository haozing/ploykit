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
const CJK_CHAR = /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}]/u;

function displayLength(text: string): number {
  return Array.from(text).reduce(
    (total, char) => total + (/\s/u.test(char) ? 0.5 : ASCII_WORD.test(char) ? 0.55 : 1),
    0,
  );
}

/** Splits text into break units: Latin words stay whole, CJK chars break singly. */
function tokenizeCaption(text: string): string[] {
  const tokens: string[] = [];
  let word = '';
  const flushWord = (): void => {
    if (word.length > 0) {
      tokens.push(word);
      word = '';
    }
  };
  for (const char of Array.from(text)) {
    if (/\s/u.test(char)) {
      flushWord();
      if (tokens.length > 0 && /^\s+$/u.test(tokens[tokens.length - 1] as string)) {
        tokens[tokens.length - 1] = `${tokens[tokens.length - 1]} `;
      } else {
        tokens.push(' ');
      }
    } else if (CJK_CHAR.test(char) || CJK_BREAK.has(char)) {
      flushWord();
      tokens.push(char);
    } else {
      word += char;
    }
  }
  flushWord();
  return tokens;
}

function splitOversized(token: string, maxColumns: number): string[] {
  const parts: string[] = [];
  let current = '';
  for (const char of Array.from(token)) {
    if (displayLength(current + char) > maxColumns && current.length > 0) {
      parts.push(current);
      current = '';
    }
    current += char;
  }
  if (current.length > 0) parts.push(current);
  return parts;
}

function foldSeparator(previous: string, next: string): string {
  const left = previous.at(-1) ?? '';
  const right = next[0] ?? '';
  return ASCII_WORD.test(left) && ASCII_WORD.test(right) ? ' ' : '';
}

/**
 * Deterministic line layout for one caption cue, used by the adapter. It never
 * substitutes characters; it only chooses break points. CJK characters break
 * individually and Latin words/numbers stay whole (unless a single token is
 * wider than a line); punctuation never starts a line on its own. The result
 * is clamped to `maxLines` by folding the tail into the last line.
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

  const lines: string[] = [];
  let current = '';
  for (const token of tokenizeCaption(text)) {
    if (/^\s+$/u.test(token)) {
      if (current.length > 0) current += token;
      continue;
    }
    if (displayLength(current + token) <= maxColumns) {
      current += token;
      continue;
    }
    if (CJK_BREAK.has(token) && current.trim().length > 0) {
      // Keep closing punctuation with the text before it.
      current += token;
      continue;
    }
    if (current.trim().length > 0) {
      lines.push(current.trimEnd());
      current = '';
    }
    if (displayLength(token) <= maxColumns) {
      current = token;
      continue;
    }
    const parts = splitOversized(token, maxColumns);
    for (const part of parts.slice(0, -1)) lines.push(part);
    current = parts[parts.length - 1] ?? '';
  }
  if (current.trim().length > 0) lines.push(current.trimEnd());

  const nonEmpty = lines.filter((line) => line.length > 0);
  if (nonEmpty.length === 0) return [text.trim()];
  if (nonEmpty.length <= maxLines) return nonEmpty;
  const folded = nonEmpty.slice(maxLines - 1);
  let tail = folded[0] ?? '';
  for (const line of folded.slice(1)) {
    tail += `${foldSeparator(tail, line)}${line}`;
  }
  return [...nonEmpty.slice(0, maxLines - 1), tail];
}
