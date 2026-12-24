import type { SpatialMap2D, SpatialPoint } from '../../contract/spatial.js';

export function mapPoint(map: SpatialMap2D, point: SpatialPoint): SpatialPoint {
  return {
    x: point.x * map.scale.x + map.translate.x,
    y: point.y * map.scale.y + map.translate.y,
  };
}

export function invertMap(map: SpatialMap2D): SpatialMap2D {
  return {
    translate: { x: -map.translate.x / map.scale.x, y: -map.translate.y / map.scale.y },
    scale: { x: 1 / map.scale.x, y: 1 / map.scale.y },
  };
}
