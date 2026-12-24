import type { Quantization } from './vocabulary.js';

export type { Quantization } from './vocabulary.js';

/**
 * Exact rational numbers. Public rationals use safe integers so they can be
 * serialized; internal frame arithmetic uses BigInt and normalizes on output.
 */
export interface Rational {
  numerator: number;
  denominator: number;
}

export class RationalError extends Error {
  override readonly name = 'RationalError';
  readonly code: string;

  constructor(code: string, message: string) {
    super(message);
    this.code = code;
  }
}

function abs(value: bigint): bigint {
  return value < 0n ? -value : value;
}

function gcd(a: bigint, b: bigint): bigint {
  let left = abs(a);
  let right = abs(b);
  while (right !== 0n) {
    const remainder = left % right;
    left = right;
    right = remainder;
  }
  return left;
}

export function isRational(value: unknown): value is Rational {
  if (value === null || typeof value !== 'object') return false;
  const candidate = value as Record<string, unknown>;
  return Number.isSafeInteger(candidate.numerator)
    && Number.isSafeInteger(candidate.denominator)
    && (candidate.denominator as number) > 0;
}

export function rational(numerator: number, denominator: number): Rational {
  if (!Number.isSafeInteger(numerator) || !Number.isSafeInteger(denominator)) {
    throw new RationalError('INVALID_RATIONAL', 'Rational components must be safe integers.');
  }
  if (denominator === 0) throw new RationalError('ZERO_DENOMINATOR', 'Rational denominator cannot be zero.');
  let top = BigInt(numerator);
  let bottom = BigInt(denominator);
  if (bottom < 0n) {
    top = -top;
    bottom = -bottom;
  }
  const divisor = gcd(top, bottom) || 1n;
  const normalizedTop = Number(top / divisor);
  const normalizedBottom = Number(bottom / divisor);
  if (!Number.isSafeInteger(normalizedTop) || !Number.isSafeInteger(normalizedBottom)) {
    throw new RationalError('RATIONAL_OVERFLOW', 'Rational cannot be represented with safe integers.');
  }
  return { numerator: normalizedTop, denominator: normalizedBottom };
}

export function rationalEquals(left: Rational, right: Rational): boolean {
  return BigInt(left.numerator) * BigInt(right.denominator)
    === BigInt(right.numerator) * BigInt(left.denominator);
}

export function rationalToNumber(value: Rational): number {
  return value.numerator / value.denominator;
}

export function framesToSeconds(frames: number, frameRate: Rational): Rational {
  if (!Number.isSafeInteger(frames) || frames < 0) {
    throw new RationalError('INVALID_FRAME_COUNT', 'Frame count must be a non-negative integer.');
  }
  if (!isRational(frameRate) || frameRate.numerator <= 0) {
    throw new RationalError('INVALID_FRAME_RATE', 'Frame rate must be a positive rational.');
  }
  let numerator = BigInt(frames) * BigInt(frameRate.denominator);
  let denominator = BigInt(frameRate.numerator);
  const gcd = (left: bigint, right: bigint): bigint => {
    let a = left < 0n ? -left : left;
    let b = right < 0n ? -right : right;
    while (b !== 0n) {
      const next = a % b;
      a = b;
      b = next;
    }
    return a === 0n ? 1n : a;
  };
  const divisor = gcd(numerator, denominator);
  numerator /= divisor;
  denominator /= divisor;
  if (denominator < 0n) {
    numerator = -numerator;
    denominator = -denominator;
  }
  if (!Number.isSafeInteger(Number(numerator)) || !Number.isSafeInteger(Number(denominator))) {
    throw new RationalError('FRAME_OVERFLOW', 'Seconds rational exceeds the safe integer range.');
  }
  return { numerator: Number(numerator), denominator: Number(denominator) };
}

export function secondsToFrames(seconds: Rational, frameRate: Rational, quantization: Quantization = 'round'): number {
  if (!isRational(seconds) || seconds.numerator < 0) {
    throw new RationalError('INVALID_DURATION', 'Seconds must be a non-negative rational.');
  }
  if (!isRational(frameRate) || frameRate.numerator <= 0) {
    throw new RationalError('INVALID_FRAME_RATE', 'Frame rate must be a positive rational.');
  }
  const numerator = BigInt(seconds.numerator) * BigInt(frameRate.numerator);
  const denominator = BigInt(seconds.denominator) * BigInt(frameRate.denominator);
  if (quantization === 'error' && numerator % denominator !== 0n) {
    throw new RationalError('NON_EXACT_FRAME_DURATION', 'Duration does not land on an exact frame boundary.');
  }
  let frames: bigint;
  switch (quantization) {
    case 'floor':
      frames = numerator / denominator;
      break;
    case 'ceil':
      frames = (numerator + denominator - 1n) / denominator;
      break;
    case 'error':
      frames = numerator / denominator;
      break;
    case 'round':
      frames = (numerator * 2n + denominator) / (denominator * 2n);
      break;
    default:
      throw new RationalError('INVALID_QUANTIZATION', `Unknown quantization "${String(quantization)}".`);
  }
  const result = Number(frames);
  if (!Number.isSafeInteger(result)) {
    throw new RationalError('FRAME_OVERFLOW', 'Frame count exceeds the safe integer range.');
  }
  return result;
}
