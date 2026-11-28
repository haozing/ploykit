import type { ChildIntent, JsonObject, NodeIntent } from 'semantic-node-compiler';
import type { NodeDefinition } from 'semantic-node-compiler/algorithms';

import { componentError, standardBoundary } from './layout.js';
import { path, rectPoints } from '../sketch.js';

function inputString(inputs: JsonObject, key: string): string {
  const value = inputs[key];
  return typeof value === 'string' ? value : '';
}

/**
 * Capability titles are labels, not paragraphs. Estimate how many lines the
 * header can hold and clip pathological strings with an ellipsis; normal
 * one-to-three-line titles keep their exact text.
 */
function fitTitle(value: string, titleWidth: number, headerHeight: number, compact: boolean): string {
  const lineHeight = compact ? 28 : 39;
  const maxLines = Math.max(1, Math.floor(headerHeight / lineHeight));
  const charsPerLine = Math.max(1, Math.floor(titleWidth / (compact ? 24 : 30)));
  const maxChars = Math.max(8, maxLines * charsPerLine);
  const chars = [...value];
  if (chars.length <= maxChars) return value;
  return `${chars.slice(0, Math.max(1, maxChars - 1)).join('')}…`;
}

/**
 * `capability-card@3`: compact header (icon + title) plus a description region.
 * Explicit frames keep a wrapped title from pushing the description out of the
 * card; compact cards use a smaller title style and pathological titles clip.
 */
export function capabilityCardDefinition(): NodeDefinition {
  return {
    name: 'capability-card',
    version: '4',
    description: 'Capability card with a compact icon/title header, a contained description region and title clipping.',
    accepts: {
      elements: ['path', 'image', 'text'],
      relations: [],
      motions: [],
      instances: false,
      groups: true,
    },
    inputs: {
      properties: {
        title: { type: 'string', required: true },
        description: { type: 'string', required: true },
        iconAsset: { type: 'string' },
      },
      additionalProperties: false,
    },
    boundary: standardBoundary(),
    template: ({ instanceId, inputs, viewport }): NodeIntent => {
      const title = inputString(inputs, 'title');
      if (title.trim().length === 0) {
        throw componentError('CAPABILITY_CARD_EMPTY_TITLE', 'capability-card requires a non-empty title.');
      }
      const description = inputString(inputs, 'description');
      const iconAsset = inputString(inputs, 'iconAsset');
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const compact = width < 340;
      const padding = Math.max(8, Math.round(Math.min(width, height) * 0.08));
      const iconSize = Math.max(14, Math.round(Math.min(width, height) * 0.12));
      const gap = Math.max(4, Math.round(Math.min(width, height) * 0.05));
      const headerHeight = Math.max(iconSize, Math.round(height * 0.3));
      const hasIcon = iconAsset.trim().length > 0;
      const titleLeft = hasIcon ? padding + iconSize + gap : padding;
      const titleWidth = Math.max(1, width - titleLeft - padding);

      const icon: ChildIntent | undefined = hasIcon
        ? {
          id: 'icon',
          type: 'image',
          asset: iconAsset,
          fit: 'contain',
          role: 'decoration',
          frame: { x: padding, y: padding, width: iconSize, height: iconSize },
        }
        : undefined;
      const titleChild: ChildIntent = {
        id: 'title',
        type: 'text',
        text: fitTitle(title, titleWidth, headerHeight, compact),
        textStyle: compact ? 'label' : 'title',
        align: 'left',
        role: 'title',
        frame: { x: titleLeft, y: padding, width: titleWidth, height: headerHeight },
      };
      const descriptionChild: ChildIntent = {
        id: 'description',
        type: 'text',
        text: description,
        textStyle: 'caption',
        align: 'left',
        role: 'data',
        frame: {
          x: padding,
          y: padding + headerHeight + gap,
          width: width - padding * 2,
          height: Math.max(16, height - (padding + headerHeight + gap) - padding),
        },
      };

      return {
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('card', rectPoints(0, 0, width, height), {
            fill: 'surface', stroke: 'muted', strokeWidth: 'hairline', closed: true,
          }),
          ...(icon !== undefined ? [icon] : []),
          titleChild,
          descriptionChild,
        ],
        timeline: { windows: [{ id: 'complete', from: 0, until: 60 }], end: 60 },
      } as unknown as NodeIntent;
    },
  };
}
