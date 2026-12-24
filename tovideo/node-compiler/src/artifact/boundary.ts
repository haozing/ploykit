import type { PublicNodeBoundary } from '../contract/artifact.js';
import { isPublicEventName, matchesEventPattern } from '../contract/boundary.js';
import type { CapabilitySet } from '../contract/capabilities.js';
import type { Rational } from '../contract/rational.js';
import type { SpatialFrame, SpatialPoint } from '../contract/spatial.js';
import type { TemporalWindow } from '../contract/temporal.js';

export function frameAnchors(frame: SpatialFrame): Record<string, SpatialPoint> {
  return {
    left: { x: frame.x, y: frame.y + frame.height / 2 },
    right: { x: frame.x + frame.width, y: frame.y + frame.height / 2 },
    top: { x: frame.x + frame.width / 2, y: frame.y },
    bottom: { x: frame.x + frame.width / 2, y: frame.y + frame.height },
    center: { x: frame.x + frame.width / 2, y: frame.y + frame.height / 2 },
  };
}

/**
 * Publishes only declared events that actually resolved to a window. The
 * definition still has to declare `enter`; an optional event without a
 * matching template window is simply not published, so parents cannot depend
 * on a window that does not exist.
 */
export function selectPublicEvents(
  declared: readonly string[],
  available: Readonly<Record<string, TemporalWindow>>,
  eventPatterns: readonly string[] = [],
): Record<string, TemporalWindow> {
  const selected: Record<string, TemporalWindow> = {};
  const include = (name: string): void => {
    if (selected[name] !== undefined) return;
    if (!isPublicEventName(name)) return;
    const window = available[name];
    if (window === undefined) return;
    selected[name] = { start: window.start, end: window.end };
  };
  for (const name of declared) include(name);
  if (eventPatterns.length > 0) {
    for (const name of Object.keys(available).sort()) {
      if (eventPatterns.some((pattern) => matchesEventPattern(pattern, name))) include(name);
    }
  }
  return selected;
}

export interface BoundaryInput {
  /** Root viewport in local coordinates; the boundary is always (0,0,w,h). */
  viewport: { width: number; height: number };
  frameRate: Rational;
  frameCount: number;
  /** Public root `enter` window, spanning entrance animations only. */
  enter: TemporalWindow;
  capabilities: CapabilitySet;
  /** Publicly declared anchor names; anything else stays private. */
  anchorNames: string[];
  /** Publicly declared event names. */
  eventNames: string[];
  /** Publicly declared dynamic event namespaces (`step.*`). */
  eventPatterns?: string[];
  /** Resolved point values for trusted template publications. */
  namedAnchors?: Record<string, SpatialPoint>;
  /** Resolved windows/instants available for named public events. */
  availableEvents?: Record<string, TemporalWindow>;
}

/**
 * The public boundary is a black-box contract: root viewport bounds, the
 * declared root anchors and the declared root events. Internals stay in the
 * temporal plan and are never exposed to parents.
 *
 * Only anchors/events the node definition declares are published: an
 * undeclared anchor must not leak to consumers even though the node geometry
 * could compute it.
 */
export function createBoundary(input: BoundaryInput): PublicNodeBoundary {
  const bounds: SpatialFrame = { x: 0, y: 0, width: input.viewport.width, height: input.viewport.height };
  const available = frameAnchors(bounds);
  const anchors: Record<string, SpatialPoint> = {};
  for (const name of input.anchorNames) {
    const point = available[name];
    if (point !== undefined) anchors[name] = point;
  }
  for (const [name, point] of Object.entries(input.namedAnchors ?? {})) {
    anchors[name] = point;
  }
  return {
    bounds,
    frameDomain: { frameRate: { ...input.frameRate }, frameCount: input.frameCount },
    anchors,
    events: selectPublicEvents(input.eventNames, {
      ...(input.availableEvents ?? {}),
      enter: { start: input.enter.start, end: input.enter.end },
    }, input.eventPatterns),
    capabilities: {
      required: [...input.capabilities.required],
      optional: [...input.capabilities.optional],
    },
  };
}
