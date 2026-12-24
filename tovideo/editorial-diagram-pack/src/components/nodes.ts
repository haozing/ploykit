import type { JsonObject, NodeIntent } from 'semantic-node-compiler';
import type { NodeDefinition, Paint } from 'semantic-node-compiler/algorithms';

import { componentError, standardBoundary } from './layout.js';
import { path, rectPoints } from '../sketch.js';

export const FLOW_NODE_TONES = ['default', 'accent', 'muted'] as const;
export type FlowNodeTone = (typeof FLOW_NODE_TONES)[number];

export const PROTOCOL_NODE_TONES = ['default', 'accent'] as const;
export type ProtocolNodeTone = (typeof PROTOCOL_NODE_TONES)[number];

const FLOW_TONE_PAINT: Readonly<Record<FlowNodeTone, Paint>> = Object.freeze({
  default: 'stroke',
  accent: 'accent',
  muted: 'muted',
});

const PROTOCOL_TONE_PAINT: Readonly<Record<ProtocolNodeTone, Paint>> = Object.freeze({
  default: 'stroke',
  accent: 'accent',
});

function inputString(inputs: JsonObject, key: string): string {
  const value = inputs[key];
  return typeof value === 'string' ? value : '';
}

function readTone<T extends string>(inputs: JsonObject, allowed: readonly T[], fallback: T): T {
  const value = inputs.tone;
  return typeof value === 'string' && (allowed as readonly string[]).includes(value)
    ? value as T
    : fallback;
}

/**
 * `flow-node@1`: one labelled flow step. A hairline rounded card plus centred
 * label; tone selects the semantic stroke/accent/muted colour.
 */
export function flowNodeDefinition(): NodeDefinition {
  return {
    name: 'flow-node',
    version: '2',
    description: 'Hand-drawn flow step: rough card with a hairline tone stroke and handwritten label.',
    accepts: {
      elements: ['path', 'text'],
      relations: [],
      motions: [],
      instances: false,
    },
    inputs: {
      properties: {
        label: { type: 'string', required: true },
        tone: { type: 'string', enum: [...FLOW_NODE_TONES] },
      },
      additionalProperties: false,
    },
    boundary: standardBoundary(),
    template: ({ instanceId, inputs, viewport }): NodeIntent => {
      const label = inputString(inputs, 'label');
      if (label.trim().length === 0) {
        throw componentError('FLOW_NODE_EMPTY_LABEL', 'flow-node requires a non-empty label.');
      }
      const tone = readTone(inputs, FLOW_NODE_TONES, 'default');
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const inset = 4;
      return {
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('panel', rectPoints(inset, inset, width - inset * 2, height - inset * 2), {
            fill: 'surface', stroke: FLOW_TONE_PAINT[tone], strokeWidth: 'hairline', closed: true,
          }),
          {
            id: 'label',
            type: 'text',
            text: label,
            textStyle: 'label',
            align: 'center',
            role: 'title',
            frame: { x: 12, y: Math.max(8, Math.round((height - Math.min(80, height - 16)) / 2)), width: Math.max(1, width - 24), height: Math.min(80, Math.max(18, height - 16)) },
          },
        ],
        timeline: { end: 60 },
      } as unknown as NodeIntent;
    },
  };
}

/**
 * `protocol-node@1`: a heavier hub node. A regular-weight pill with a centred
 * label, intended for protocol/hub roles that must read stronger than a
 * flow-node.
 */
export function protocolNodeDefinition(): NodeDefinition {
  return {
    name: 'protocol-node',
    version: '2',
    description: 'Hand-drawn protocol hub: rough pill with a heavier tone stroke and centred label.',
    accepts: {
      elements: ['path', 'text'],
      relations: [],
      motions: [],
      instances: false,
    },
    inputs: {
      properties: {
        label: { type: 'string', required: true },
        tone: { type: 'string', enum: [...PROTOCOL_NODE_TONES] },
      },
      additionalProperties: false,
    },
    boundary: standardBoundary(),
    template: ({ instanceId, inputs, viewport }): NodeIntent => {
      const label = inputString(inputs, 'label');
      if (label.trim().length === 0) {
        throw componentError('PROTOCOL_NODE_EMPTY_LABEL', 'protocol-node requires a non-empty label.');
      }
      const tone = readTone(inputs, PROTOCOL_NODE_TONES, 'default');
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const inset = 4;
      return {
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('panel', rectPoints(inset, inset, width - inset * 2, height - inset * 2), {
            fill: 'surface', stroke: PROTOCOL_TONE_PAINT[tone], strokeWidth: 'regular', closed: true,
          }),
          {
            id: 'label',
            type: 'text',
            text: label,
            textStyle: 'body',
            align: 'center',
            role: 'title',
            frame: { x: 14, y: Math.max(8, Math.round((height - Math.min(80, height - 16)) / 2)), width: Math.max(1, width - 28), height: Math.min(80, Math.max(18, height - 16)) },
          },
        ],
        timeline: { end: 60 },
      } as unknown as NodeIntent;
    },
  };
}
