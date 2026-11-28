import type { JsonObject, NodeIntent } from 'semantic-node-compiler';
import type { NodeDefinition, Paint } from 'semantic-node-compiler/algorithms';

import { componentError, standardBoundary } from './layout.js';
import { circlePoints, path } from '../sketch.js';

export const ICON_TONES = ['default', 'accent'] as const;
export type IconTone = (typeof ICON_TONES)[number];

const ICON_TONE_PAINT: Readonly<Record<IconTone, Paint>> = Object.freeze({
  default: 'stroke',
  accent: 'accent',
});

function inputString(inputs: JsonObject, key: string): string {
  const value = inputs[key];
  return typeof value === 'string' ? value : '';
}

function readTone(inputs: JsonObject): IconTone {
  return inputs.tone === 'accent' ? 'accent' : 'default';
}

/**
 * `icon@1`: a contained image over a circular tone-colored backdrop. Tone is
 * expressed by the backdrop stroke/fill only; raster or SVG pixels are never
 * recolored at runtime.
 */
export function iconDefinition(): NodeDefinition {
  return {
    name: 'icon',
    version: '2',
    description: 'Hand-drawn circular icon note with a contained glyph; tone never recolors the asset.',
    accepts: {
      elements: ['path', 'image'],
      relations: [],
      motions: [],
      instances: false,
    },
    inputs: {
      properties: {
        asset: { type: 'string', required: true },
        tone: { type: 'string', enum: [...ICON_TONES] },
      },
      additionalProperties: false,
    },
    boundary: standardBoundary(),
    template: ({ instanceId, inputs, viewport }): NodeIntent => {
      const asset = inputString(inputs, 'asset');
      if (asset.trim().length === 0) {
        throw componentError('ICON_ASSET_REQUIRED', 'icon requires a non-empty asset id.');
      }
      const tone = readTone(inputs);
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const radius = Math.max(1, Math.min(width, height) / 2 - 3);
      const glyphSize = Math.max(1, Math.round(radius * 1.45));
      return {
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('backdrop', circlePoints(width / 2, height / 2, radius, 32), {
            fill: 'surface', stroke: ICON_TONE_PAINT[tone], strokeWidth: 'hairline', closed: true,
          }),
          {
            id: 'glyph',
            type: 'image',
            asset,
            fit: 'contain',
            role: 'decoration',
            frame: {
              x: Math.round(width / 2 - glyphSize / 2),
              y: Math.round(height / 2 - glyphSize / 2),
              width: glyphSize,
              height: glyphSize,
            },
          },
        ],
        timeline: { end: 60 },
      } as unknown as NodeIntent;
    },
  };
}
