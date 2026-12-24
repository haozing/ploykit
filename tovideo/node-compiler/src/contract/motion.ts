import type { Diagnostic } from './diagnostics.js';
import type { MotionTrackEasing } from './vocabulary.js';

export type { MotionPresetName, MotionTrackEasing } from './vocabulary.js';

/**
 * The closed motion property vocabulary. `opacity` and `progress` are scalar
 * paint/geometry properties; the transform properties are composed around the
 * element frame centre (see MOTION_TRANSFORM_ORDER).
 */
export type MotionProperty =
  | 'opacity'
  | 'progress'
  | 'translateX'
  | 'translateY'
  | 'scaleX'
  | 'scaleY'
  | 'rotation';

/** Protocol order is part of the ABI; backends may not reorder it. */
export const MOTION_PROPERTIES = [
  'opacity',
  'progress',
  'translateX',
  'translateY',
  'scaleX',
  'scaleY',
  'rotation',
] as const satisfies readonly MotionProperty[];

/** The transform subset, in composition order. */
export const MOTION_TRANSFORM_PROPERTIES = [
  'translateX',
  'translateY',
  'scaleX',
  'scaleY',
  'rotation',
] as const satisfies readonly MotionProperty[];

/** Fixed transform origin: the centre of the element's resolved frame. */
export const MOTION_TRANSFORM_ORIGIN = 'center' as const;

/** Fixed composition order: translate -> rotate -> scale. */
export const MOTION_TRANSFORM_ORDER = ['translate', 'rotate', 'scale'] as const;

/** Protocol defaults for a target with no track for a property. */
export const MOTION_DEFAULTS = Object.freeze({
  opacity: 1,
  progress: 1,
  translateX: 0,
  translateY: 0,
  scaleX: 1,
  scaleY: 1,
  rotation: 0,
} satisfies MotionSample);

export interface MotionKey {
  frame: number;
  value: number;
}

/**
 * Track protocol semantics: outside the key range the last known value holds.
 * Between two keys, `easing` defines the exact interpolation curve; it is part
 * of the artifact ABI so two backends cannot silently disagree. Adapters must
 * materialize the hold key when the backend interpolates sparse keyframes.
 */
export interface MotionTrack {
  target: string;
  keys: MotionKey[];
  before: 'hold';
  after: 'hold';
  /** Closed curve set. `linear` is piecewise linear between keys. */
  easing: MotionTrackEasing;
}

/**
 * A plan over the renderable frame domain `[0, frameCount - 1]`.
 * `frameCount` is a count, not the last index. A scene object with no track for
 * a property uses the protocol default (see MOTION_DEFAULTS).
 */
export interface MotionPlan {
  frameCount: number;
  tracks: MotionTrack[];
}

/**
 * Clamps a compiled track to the renderable frame domain `[0, frameCount - 1]`.
 *
 * Presets close their track on the window end, and a window may end exactly at
 * the scene end. `frameCount` is a count, not an index, so that closing key
 * moves to the last renderable frame instead of being dropped -- the motion
 * still lands on its final value. When clamping folds two keys onto one frame
 * the later key wins: it carries the value the motion was heading for.
 * In-domain tracks are returned unchanged.
 */
export function clampMotionTrack(track: MotionTrack, frameCount: number): MotionTrack {
  const lastFrame = Math.max(0, frameCount - 1);
  if (track.keys.every((key) => key.frame >= 0 && key.frame <= lastFrame)) return track;
  const keys: MotionKey[] = [];
  for (const key of track.keys) {
    const frame = Math.min(Math.max(key.frame, 0), lastFrame);
    const previous = keys[keys.length - 1];
    // Either key may have been clamped onto the same frame; the later key
    // always wins, keeping the track strictly increasing.
    if (previous !== undefined && frame === previous.frame) {
      keys[keys.length - 1] = { frame, value: key.value };
      continue;
    }
    keys.push({ frame, value: key.value });
  }
  return { ...track, keys };
}

/** Fully sampled motion state for one target at one frame. */
export interface MotionSample {
  opacity: number;
  progress: number;
  translateX: number;
  translateY: number;
  scaleX: number;
  scaleY: number;
  rotation: number;
}

export interface MotionExtent {
  minFrames: number;
  desiredFrames: number;
  maxFrames: number;
}

export interface MotionFragment {
  tracks: MotionTrack[];
  diagnostics: Diagnostic[];
}

export function trackTarget(ref: string, property: MotionProperty): string {
  return `${ref}.${property}`;
}

function isMotionProperty(value: string): value is MotionProperty {
  return (MOTION_PROPERTIES as readonly string[]).includes(value);
}

/**
 * Parses `base.property` using the last dot, so ids may themselves contain
 * dots (`a.b.rotation` -> base `a.b`). Unknown properties are rejected rather
 * than guessed.
 */
export function parseMotionTarget(
  target: string,
): { base: string; property: MotionProperty } | undefined {
  const dot = target.lastIndexOf('.');
  if (dot <= 0 || dot === target.length - 1) return undefined;
  const base = target.slice(0, dot);
  const property = target.slice(dot + 1);
  if (!isMotionProperty(property)) return undefined;
  return { base, property };
}

function propertyOf(track: MotionTrack): MotionProperty {
  const parsed = parseMotionTarget(track.target);
  if (parsed === undefined) {
    throw new Error(`Motion track target "${track.target}" does not name a known motion property.`);
  }
  return parsed.property;
}

export function motionDefault(property: MotionProperty): number {
  return MOTION_DEFAULTS[property];
}

/**
 * Samples one track at `frame` with `before: 'hold'` / `after: 'hold'`
 * semantics. A missing key list falls back to the protocol default.
 */
export function sampleMotionTrack(track: MotionTrack, frame: number): number {
  if (track.easing !== 'linear') {
    throw new Error(
      `Motion track "${track.target}" uses unsupported easing "${String(track.easing)}"; only linear is defined.`,
    );
  }
  const property = propertyOf(track);
  const keys = track.keys;
  if (keys.length === 0) return motionDefault(property);
  const first = keys[0];
  const last = keys[keys.length - 1];
  if (first === undefined) return motionDefault(property);
  if (last === undefined) return first.value;
  if (frame <= first.frame) return first.value;
  if (frame >= last.frame) return last.value;
  for (let index = 1; index < keys.length; index += 1) {
    const left = keys[index - 1];
    const right = keys[index];
    if (left === undefined || right === undefined) break;
    if (frame <= right.frame) {
      const span = right.frame - left.frame;
      const progress = span === 0 ? 1 : (frame - left.frame) / span;
      return left.value + (right.value - left.value) * progress;
    }
  }
  return last.value;
}

/**
 * Samples every track that belongs to `target`. Properties without a track
 * receive the protocol default. The result is always a fresh object.
 */
export function sampleMotionPlan(plan: MotionPlan, target: string, frame: number): MotionSample {
  const sample: MotionSample = { ...MOTION_DEFAULTS };
  for (const track of plan.tracks) {
    const parsed = parseMotionTarget(track.target);
    if (parsed === undefined || parsed.base !== target) continue;
    sample[parsed.property] = sampleMotionTrack(track, frame);
  }
  return sample;
}

/** Tracks whose property a backend does not implement, in plan order. */
export function unsupportedMotionTracks(
  plan: MotionPlan,
  supported: readonly MotionProperty[],
): MotionTrack[] {
  return plan.tracks.filter((track) => {
    const parsed = parseMotionTarget(track.target);
    return parsed === undefined || !supported.includes(parsed.property);
  });
}

/**
 * Deterministic number formatting for transform strings: no `-0`, no
 * exponential notation, and no float noise from arithmetic (10 + 1e-7 must
 * serialize as 10.0000001).
 */
function formatNumber(value: number): string {
  if (!Number.isFinite(value)) {
    throw new Error(`Cannot serialize a non-finite transform component: ${String(value)}`);
  }
  const normalized = Object.is(value, -0) ? 0 : value;
  let text = normalized.toFixed(12);
  if (text.includes('e')) text = String(normalized);
  if (text.includes('.')) {
    text = text.replace(/0+$/u, '');
    text = text.replace(/\.$/u, '');
  }
  return Object.is(Number(text), -0) ? '0' : text;
}

/** True when the sample is the identity transform (no motion to emit). */
export function isTransformIdentity(sample: MotionSample): boolean {
  return sample.translateX === 0
    && sample.translateY === 0
    && sample.rotation === 0
    && sample.scaleX === 1
    && sample.scaleY === 1;
}

/**
 * Composes the canonical transform string around the element frame centre.
 * Both backends must use this same order: translate -> rotate -> scale.
 * SVG coordinates are node coordinates; CSS output is the equivalent
 * node-coordinate string (the reference adapter applies it with a zero-origin
 * host, while its DOM backend uses `composeLocalMotionTransform`).
 */
export function composeMotionTransform(
  sample: MotionSample,
  center: { x: number; y: number },
  backend: 'svg' | 'css',
): string {
  if (isTransformIdentity(sample)) return backend === 'css' ? 'none' : '';
  const x = formatNumber(center.x + sample.translateX);
  const y = formatNumber(center.y + sample.translateY);
  const rotation = formatNumber(sample.rotation);
  const scaleX = formatNumber(sample.scaleX);
  const scaleY = formatNumber(sample.scaleY);
  const originX = formatNumber(-center.x);
  const originY = formatNumber(-center.y);
  if (backend === 'svg') {
    return `translate(${x} ${y}) rotate(${rotation}) scale(${scaleX} ${scaleY}) translate(${originX} ${originY})`;
  }
  return `translate(${x}px, ${y}px) rotate(${rotation}deg) scale(${scaleX}, ${scaleY}) translate(${originX}px, ${originY}px)`;
}

/**
 * Center-origin transform in the element's own border box. Mathematically
 * equivalent to `composeMotionTransform` but suitable for a positioned DOM
 * wrapper whose CSS transform origin is its own centre.
 */
export function composeLocalMotionTransform(sample: MotionSample): string {
  if (isTransformIdentity(sample)) return 'none';
  return `translate(${formatNumber(sample.translateX)}px, ${formatNumber(sample.translateY)}px) `
    + `rotate(${formatNumber(sample.rotation)}deg) `
    + `scale(${formatNumber(sample.scaleX)}, ${formatNumber(sample.scaleY)})`;
}
