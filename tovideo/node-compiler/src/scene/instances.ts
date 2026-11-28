import type { PublicNodeBoundary } from '../contract/boundary.js';
import type { SpatialMap2D, SpatialPoint } from '../contract/spatial.js';

/**
 * Maps a child boundary into parent coordinates and frames. Only translation
 * and scale are modeled; scale that changes text metrics or collisions must be
 * recompiled at the new viewport instead (the compiler does exactly that).
 */
export function mapInstanceBoundary(
  boundary: PublicNodeBoundary,
  map: SpatialMap2D,
  frameOffset = 0,
): PublicNodeBoundary {
  const mapPoint = (point: SpatialPoint): SpatialPoint => ({
    x: point.x * map.scale.x + map.translate.x,
    y: point.y * map.scale.y + map.translate.y,
  });

  const anchors: PublicNodeBoundary['anchors'] = {};
  for (const [name, value] of Object.entries(boundary.anchors)) {
    anchors[name] = 'width' in value
      ? {
        ...mapPoint(value),
        width: value.width * map.scale.x,
        height: value.height * map.scale.y,
      }
      : mapPoint(value);
  }

  const events: PublicNodeBoundary['events'] = {};
  for (const [name, window] of Object.entries(boundary.events)) {
    events[name] = { start: window.start + frameOffset, end: window.end + frameOffset };
  }

  return {
    bounds: {
      ...mapPoint(boundary.bounds),
      width: boundary.bounds.width * map.scale.x,
      height: boundary.bounds.height * map.scale.y,
    },
    frameDomain: {
      frameRate: { ...boundary.frameDomain.frameRate },
      frameCount: boundary.frameDomain.frameCount + frameOffset,
    },
    anchors,
    events,
    capabilities: {
      required: [...boundary.capabilities.required],
      optional: [...boundary.capabilities.optional],
    },
  };
}
