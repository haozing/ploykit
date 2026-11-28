import type { ChildIntent, JsonObject, NodeIntent } from 'semantic-node-compiler';
import type { NodeDefinition } from 'semantic-node-compiler/algorithms';

import { componentError, standardBoundary } from './layout.js';
import { path } from '../sketch.js';

/** Upper bound that keeps a vertical label inside a normal node viewport. */
export const VERTICAL_LABEL_MAX_CHARACTERS = 12;

export const VERTICAL_LABEL_ALIGNS = ['center', 'start'] as const;
export type VerticalLabelAlign = (typeof VERTICAL_LABEL_ALIGNS)[number];

function inputString(inputs: JsonObject, key: string): string {
  const value = inputs[key];
  return typeof value === 'string' ? value : '';
}

function readAlign(inputs: JsonObject): VerticalLabelAlign {
  return inputs.align === 'start' ? 'start' : 'center';
}

/**
 * `vertical-label@1`: one local text element per character, stacked by a
 * flow column. The artifact therefore needs no backend-private writing-mode or
 * rotation support; every character is ordinary measured text.
 */
export function verticalLabelDefinition(): NodeDefinition {
  return {
    name: 'vertical-label',
    version: '2',
    description: 'Vertical text label split into one local text element per character; no writing-mode dependency.',
    accepts: {
      elements: ['path', 'text'],
      relations: [],
      motions: [],
      instances: false,
    },
    inputs: {
      properties: {
        text: { type: 'string', required: true },
        align: { type: 'string', enum: [...VERTICAL_LABEL_ALIGNS] },
      },
      additionalProperties: false,
    },
    boundary: standardBoundary(),
    template: ({ instanceId, inputs, viewport }): NodeIntent => {
      const text = inputString(inputs, 'text');
      if (text.trim().length === 0) {
        throw componentError('VERTICAL_LABEL_EMPTY', 'vertical-label requires non-empty text.');
      }
      const characters = Array.from(text);
      if (characters.length > VERTICAL_LABEL_MAX_CHARACTERS) {
        throw componentError(
          'VERTICAL_LABEL_TOO_LONG',
          `vertical-label accepts at most ${VERTICAL_LABEL_MAX_CHARACTERS} characters; received ${characters.length}.`,
        );
      }
      const align = readAlign(inputs);
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const lineHeight = Math.max(20, Math.round(height * 0.08));
      const spineLength = Math.min(height * 0.92, characters.length * lineHeight);
      const spineX = align === 'center' ? width / 2 - 14 : Math.max(4, width * 0.16);
      const children: ChildIntent[] = characters.map((character, index) => ({
        id: `char-${index}`,
        type: 'text',
        text: character,
        textStyle: 'label',
        align: align === 'center' ? 'center' : 'left',
        size: 'auto',
        role: 'label',
      }));
      return {
        specVersion: '5',
        nodeId: instanceId,
        layout: {
          mode: 'flow',
          direction: 'column',
          gap: 0,
          padding: 0,
          align: align === 'center' ? 'center' : 'start',
          justify: 'center',
        },
        children: [
          path('spine', [
            { x: spineX, y: Math.round((height - spineLength) / 2) },
            { x: spineX - 2, y: Math.round((height + spineLength) / 2) },
          ], { stroke: 'accent', strokeWidth: 'hairline' }),
          ...children,
        ],
        timeline: { end: 60 },
      } as unknown as NodeIntent;
    },
  };
}
