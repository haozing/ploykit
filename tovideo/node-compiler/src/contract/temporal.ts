import type { Rational } from './rational.js';
import type { Quantization } from './vocabulary.js';

/** Node-local integer frame index. */
export type FrameIndex = number;

/** Half-open frame window: [start, end). */
export interface TemporalWindow {
  start: FrameIndex;
  end: FrameIndex;
}

/** A point in time, expressed as an integer frame. */
export type TemporalInstant = FrameIndex;

export interface TemporalExtent {
  frames: number;
}

/**
 * Restricted temporal reference grammar. Semantic validation rejects anything
 * outside this union; the solver never evaluates arbitrary expressions.
 */
export type TemporalRef =
  | FrameIndex
  | 'start'
  | string
  | { op: 'latest'; refs: TemporalRef[] }
  | { op: 'earliest'; refs: TemporalRef[] }
  | { base: TemporalRef; offsetFrames?: number };

export type WindowDuration =
  | { frames: number }
  | { seconds: Rational }
  | { extent: string }
  | { motion: string };

export interface WindowIntent {
  id: string;
  from?: TemporalRef;
  until?: TemporalRef;
  for?: WindowDuration;
}

export interface InstantIntent {
  id: string;
  at: TemporalRef;
}

export type TimelineEndIntent = FrameIndex | { op: 'latest' | 'earliest'; refs: TemporalRef[] };

export interface MediaExtentIntent {
  id: string;
  frameRate: Rational;
  frameCount: number;
}

export interface TimelineIntent {
  windows?: WindowIntent[];
  instants?: InstantIntent[];
  extents?: MediaExtentIntent[];
  end?: TimelineEndIntent;
  /** Quantization for seconds → frames. Defaults to `round`. */
  quantize?: Quantization;
}

/** Normalized timeline: exactly the data the temporal resolver consumes. */
export interface TemporalSpec {
  windows: WindowIntent[];
  instants: InstantIntent[];
  extents: MediaExtentIntent[];
  end?: TimelineEndIntent;
  quantize: Quantization;
}

export interface ResolvedTemporalPlan {
  frameRate: Rational;
  frameCount: number;
  windows: Record<string, TemporalWindow>;
  instants: Record<string, FrameIndex>;
}
