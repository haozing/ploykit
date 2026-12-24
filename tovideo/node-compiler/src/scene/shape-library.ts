import type { JsonObject } from '../contract/json.js';
import type { SpatialFrame, SpatialPoint } from '../contract/spatial.js';
import type { NodeInputSchema } from '../contract/inputs.js';
import {
  ShapeDefinitionRegistry,
  type ShapeDefinition,
  validateShapeInputs,
} from './shapes.js';

const EMPTY_INPUTS: NodeInputSchema = { properties: {}, additionalProperties: false };

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

function finitePoint(x: number, y: number): SpatialPoint {
  return {
    x: Number.isFinite(x) ? x : 0,
    y: Number.isFinite(y) ? y : 0,
  };
}

function invalid(definition: ShapeDefinition, message: string) {
  return {
    ok: false as const,
    errors: [{
      code: 'SHAPE_INPUT_INVALID',
      phase: 'spatial' as const,
      severity: 'error' as const,
      path: `$.children.${definition.name}`,
      message,
    }],
    diagnostics: [],
  };
}

export function arrowShapeDefinition(): ShapeDefinition {
  return {
    name: 'arrow',
    version: 'v1',
    description: 'Horizontal arrow: a shaft plus a triangular head, both derived from the allocated frame.',
    inputs: EMPTY_INPUTS,
    anchors: ['tail', 'tip', 'center'],
    resolveGeometry({ frame, inputs }) {
      const issue = validateShapeInputs(this, inputs);
      if (issue !== undefined) return invalid(this, issue);
      const w = Math.max(1, frame.width);
      const h = Math.max(1, frame.height);
      const cy = frame.y + h / 2;
      const tailX = frame.x + w * 0.08;
      const headX = frame.x + w * 0.68;
      const tipX = frame.x + w * 0.98;
      const headHalf = clamp(h * 0.32, 1, h / 2);
      return {
        ok: true,
        value: {
          paths: [
            {
              points: [
                finitePoint(tailX, cy),
                finitePoint(headX, cy),
              ],
              closed: false,
            },
            {
              points: [
                finitePoint(headX, cy - headHalf),
                finitePoint(tipX, cy),
                finitePoint(headX, cy + headHalf),
              ],
              closed: true,
            },
          ],
          anchors: {
            tail: finitePoint(tailX, cy),
            tip: finitePoint(tipX, cy),
            center: finitePoint(frame.x + w / 2, cy),
          },
        },
        diagnostics: [],
      };
    },
  };
}

export function bracketShapeDefinition(): ShapeDefinition {
  return {
    name: 'bracket',
    version: 'v1',
    description: 'Open square bracket occupying the left edge of the allocated frame.',
    inputs: EMPTY_INPUTS,
    anchors: ['top', 'bottom', 'center'],
    resolveGeometry({ frame, inputs }) {
      const issue = validateShapeInputs(this, inputs);
      if (issue !== undefined) return invalid(this, issue);
      const w = Math.max(1, frame.width);
      const h = Math.max(1, frame.height);
      const inset = Math.min(w * 0.05, 8);
      const x = frame.x + inset;
      const arm = Math.max(1, w * 0.28);
      return {
        ok: true,
        value: {
          paths: [{
            points: [
              finitePoint(x + arm, frame.y + inset),
              finitePoint(x, frame.y + inset),
              finitePoint(x, frame.y + h - inset),
              finitePoint(x + arm, frame.y + h - inset),
            ],
            closed: false,
          }],
          anchors: {
            top: finitePoint(x, frame.y + inset),
            bottom: finitePoint(x, frame.y + h - inset),
            center: finitePoint(x, frame.y + h / 2),
          },
        },
        diagnostics: [],
      };
    },
  };
}

export function badgeShapeDefinition(): ShapeDefinition {
  return {
    name: 'badge',
    version: 'v1',
    description: 'Closed octagonal badge outline derived from the allocated frame.',
    inputs: EMPTY_INPUTS,
    anchors: ['center', 'top', 'bottom', 'left', 'right'],
    resolveGeometry({ frame, inputs }) {
      const issue = validateShapeInputs(this, inputs);
      if (issue !== undefined) return invalid(this, issue);
      const w = Math.max(1, frame.width);
      const h = Math.max(1, frame.height);
      const x = frame.x + w * 0.04;
      const y = frame.y + h * 0.04;
      const right = frame.x + w * 0.96;
      const bottom = frame.y + h * 0.96;
      const cut = Math.min(w, h) * 0.18;
      return {
        ok: true,
        value: {
          paths: [{
            points: [
              finitePoint(x + cut, y),
              finitePoint(right - cut, y),
              finitePoint(right, y + cut),
              finitePoint(right, bottom - cut),
              finitePoint(right - cut, bottom),
              finitePoint(x + cut, bottom),
              finitePoint(x, bottom - cut),
              finitePoint(x, y + cut),
            ],
            closed: true,
          }],
          anchors: {
            center: finitePoint(frame.x + w / 2, frame.y + h / 2),
            top: finitePoint(frame.x + w / 2, y),
            bottom: finitePoint(frame.x + w / 2, bottom),
            left: finitePoint(x, frame.y + h / 2),
            right: finitePoint(right, frame.y + h / 2),
          },
        },
        diagnostics: [],
      };
    },
  };
}

export function createDefaultShapeRegistry(): ShapeDefinitionRegistry {
  const registry = new ShapeDefinitionRegistry();
  registry.register(arrowShapeDefinition());
  registry.register(bracketShapeDefinition());
  registry.register(badgeShapeDefinition());
  return registry;
}

/** Shape inputs are JSON objects; this guard is used by the semantic layer. */
export function isShapeInputs(value: unknown): value is JsonObject {
  return value === undefined
    || (value !== null && typeof value === 'object' && !Array.isArray(value));
}

export type { SpatialFrame };
