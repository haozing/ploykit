import type { CapabilitySet } from './capabilities.js';
import type { Rational } from './rational.js';
import type { SpatialFrame, SpatialPoint } from './spatial.js';
import type { TemporalWindow } from './temporal.js';

/**
 * Public event names a definition may declare. `enter` is mandatory; the
 * others are optional named windows whose frame ranges the template resolves.
 */
export const PUBLIC_EVENT_NAMES = ['enter', 'exit', 'emphasis', 'complete'] as const;
const STEP_EVENT = /^step\.[a-z][a-z0-9-]*$/u;
const NAMESPACE_EVENT = /^(reveal|state|series|item|point)\.[a-z][a-z0-9-]*$/u;

export function isPublicEventName(value: string): boolean {
  return (PUBLIC_EVENT_NAMES as readonly string[]).includes(value)
    || STEP_EVENT.test(value)
    || NAMESPACE_EVENT.test(value);
}

/** The five automatic point anchors of any frame. */
export const POINT_ANCHOR_NAMES = ['left', 'right', 'top', 'bottom', 'center'] as const;
export type PointAnchorName = (typeof POINT_ANCHOR_NAMES)[number];

/** A declared dynamic anchor namespace such as `item.*`. */
export const ANCHOR_PATTERN = /^[a-z][a-z0-9-]*\.\*$/u;
/** A declared dynamic event namespace such as `reveal.*` / `series.*`. */
export const EVENT_PATTERN = /^(step|reveal|state|series|item|point)\.\*$/u;

/** True when a declaration exposes `name` exactly or through a `prefix.*` pattern. */
export function boundaryDeclaresAnchor(
  boundary: { anchors: readonly string[]; anchorPatterns?: readonly string[] },
  name: string,
): boolean {
  if (boundary.anchors.includes(name)) return true;
  return (boundary.anchorPatterns ?? []).some((pattern) => {
    if (!ANCHOR_PATTERN.test(pattern)) return false;
    return name.startsWith(pattern.slice(0, -1));
  });
}

/** True when `name` is a public event covered by a `prefix.*` event pattern. */
export function matchesEventPattern(pattern: string, name: string): boolean {
  if (!EVENT_PATTERN.test(pattern) || !isPublicEventName(name)) return false;
  const prefix = pattern.slice(0, -1);
  return name.startsWith(prefix) && name.length > prefix.length;
}

/** True when a declaration exposes `name` exactly or through an event pattern. */
export function boundaryDeclaresEvent(
  boundary: { events: readonly string[]; eventPatterns?: readonly string[] },
  name: string,
): boolean {
  if (boundary.events.includes(name)) return true;
  return (boundary.eventPatterns ?? []).some((pattern) => matchesEventPattern(pattern, name));
}

/**
 * Everything a parent node may know about this node. Coordinates and frames are
 * the child's own local ones; the parent maps them through a SpatialMap2D and a
 * frame offset.
 *
 * `events` is a window map (not a bare instant map) because the public
 * reference syntax uses `A.enter.end`.
 */
export interface PublicNodeBoundary {
  bounds: SpatialFrame;
  frameDomain: {
    frameRate: Rational;
    frameCount: number;
  };
  anchors: Record<string, SpatialPoint | SpatialFrame>;
  events: Record<string, TemporalWindow>;
  capabilities: CapabilitySet;
}
