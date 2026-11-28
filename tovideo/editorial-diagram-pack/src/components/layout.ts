import type { ChildIntent, NodeIntent, SpatialFrame } from 'semantic-node-compiler';
import type { NodeDefinition } from 'semantic-node-compiler/algorithms';
import { path, rectPoints } from '../sketch.js';

/** Fixed component error carrying a stable diagnostic code. */
export class EditorialComponentError extends Error {
  override readonly name = 'EditorialComponentError';
  readonly code: string;

  constructor(code: string, message: string) {
    super(message);
    this.code = code;
  }
}

export function componentError(code: string, message: string): EditorialComponentError {
  return new EditorialComponentError(code, message);
}

export interface SplitColumnsOptions {
  /** Horizontal gap between the two columns. Default 24. */
  gap?: number;
  /** Inset kept around the whole split. Default 0. */
  padding?: number;
}

/** A viewport may be a plain width/height pair or a positioned frame. */
export interface ColumnViewport {
  x?: number;
  y?: number;
  width: number;
  height: number;
}

export interface SplitColumns {
  left: SpatialFrame;
  right: SpatialFrame;
}

/**
 * Splits a viewport into two equal columns with a fixed gap and optional
 * padding. Pure and deterministic; domain packs use it to build their own
 * scenes without inheriting a specific reference layout.
 */
export function splitColumns(
  viewport: ColumnViewport,
  options: SplitColumnsOptions = {},
): SplitColumns {
  const gap = options.gap ?? 24;
  const padding = options.padding ?? 0;
  const originX = viewport.x ?? 0;
  const originY = viewport.y ?? 0;
  const width = Math.max(1, (viewport.width - padding * 2 - gap) / 2);
  const height = Math.max(1, viewport.height - padding * 2);
  return {
    left: { x: originX + padding, y: originY + padding, width, height },
    right: { x: originX + padding + width + gap, y: originY + padding, width, height },
  };
}

export const STANDARD_BOUNDARY: Readonly<{ anchors: readonly string[]; events: readonly string[] }> = Object.freeze({
  anchors: Object.freeze(['left', 'right', 'top', 'bottom', 'center']),
  events: Object.freeze(['enter', 'complete']),
});

/** Standard five-anchor boundary declaration for every shared component. */
export function standardBoundary(): { anchors: string[]; events: string[] } {
  return {
    anchors: [...STANDARD_BOUNDARY.anchors],
    events: [...STANDARD_BOUNDARY.events],
  };
}

function textChild(
  id: string,
  text: string,
  textStyle: 'title' | 'body' | 'label' | 'caption',
  align: 'left' | 'center',
  role: 'title' | 'label' | 'data',
): ChildIntent {
  return {
    id,
    type: 'text',
    text,
    textStyle,
    align,
    size: { width: 'fill', height: 'auto' },
    role,
  };
}

export interface ComparisonSplitInputs {
  leftTitle?: string;
  rightTitle?: string;
}

function columnGroup(
  id: string,
  frame: SpatialFrame,
  titleId: string,
  title: string | undefined,
): ChildIntent {
  return {
    id,
    type: 'group',
    frame,
    layout: {
      mode: 'flow',
      direction: 'column',
      gap: 'tight',
      padding: 'normal',
      align: 'start',
      justify: 'start',
    },
    children: title !== undefined ? [textChild(titleId, title, 'title', 'left', 'title')] : [],
  };
}

/**
 * `comparison-split@1`: two equal columns with optional column titles. The
 * pure `splitColumns` helper is the reusable part; domain packs place their
 * own children into the same frames.
 */
export function comparisonSplitDefinition(): NodeDefinition {
  return {
    name: 'comparison-split',
    version: '2',
    description: 'Two equal columns with optional column titles; the reusable split is exposed as splitColumns().',
    accepts: {
      elements: ['path', 'text'],
      relations: [],
      motions: [],
      instances: false,
      groups: true,
    },
    inputs: {
      properties: {
        leftTitle: { type: 'string' },
        rightTitle: { type: 'string' },
      },
      additionalProperties: false,
    },
    boundary: standardBoundary(),
    template: ({ instanceId, inputs, viewport }): NodeIntent => {
      const leftTitle = typeof inputs.leftTitle === 'string' ? inputs.leftTitle : undefined;
      const rightTitle = typeof inputs.rightTitle === 'string' ? inputs.rightTitle : undefined;
      const split = splitColumns(viewport, { gap: 24, padding: 0 });
      return {
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('left-panel', rectPoints(split.left.x, split.left.y, split.left.width, split.left.height), {
            fill: 'surface', stroke: 'muted', strokeWidth: 'hairline', closed: true,
          }),
          path('right-panel', rectPoints(split.right.x, split.right.y, split.right.width, split.right.height), {
            fill: 'surface', stroke: 'muted', strokeWidth: 'hairline', closed: true,
          }),
          columnGroup('left-column', split.left, 'left-title', leftTitle),
          columnGroup('right-column', split.right, 'right-title', rightTitle),
        ],
        timeline: { end: 60 },
      } as unknown as NodeIntent;
    },
  };
}
