import type { ChildIntent, NodeIntent } from 'semantic-node-compiler';
import type { NodeDefinition } from 'semantic-node-compiler/algorithms';
import { path, rectPoints } from './sketch.js';
import { readTone, TONE_STROKE, toneInputProperty } from './tone.js';

const BOUNDARY = {
  anchors: ['left', 'right', 'top', 'bottom', 'center'],
  events: ['enter', 'complete'],
};

function n(intent: unknown): NodeIntent {
  return intent as NodeIntent;
}


function framedText(
  id: string,
  value: string,
  style: 'display' | 'title' | 'body' | 'label' | 'caption',
  role: 'title' | 'label' | 'data',
  frame: { x: number; y: number; width: number; height: number },
  fill?: 'muted' | 'accent',
): ChildIntent {
  return {
    id,
    type: 'text',
    text: value,
    textStyle: style,
    role,
    frame,
    align: 'left',
    ...(fill !== undefined ? { fill } : {}),
  };
}

function strings(value: unknown): string[] {
  return Array.isArray(value) ? value.filter((entry): entry is string => typeof entry === 'string') : [];
}

function numbers(value: unknown): number[] {
  return Array.isArray(value) ? value.filter((entry): entry is number => typeof entry === 'number') : [];
}

function withTimeline(intent: Record<string, unknown>, frames = 60): NodeIntent {
  return n({
    ...intent,
    specVersion: '5',
    timeline: { windows: [{ id: 'complete', from: 0, until: frames }], end: frames },
  });
}

/**
 * Metric cards are headline surfaces, not paragraphs. Keep a pathological
 * string from overflowing the card by clipping it with an ellipsis.
 */
function clipMetricText(value: string, maxChars: number): string {
  const chars = [...value];
  if (chars.length <= maxChars) return value;
  return `${chars.slice(0, Math.max(1, maxChars - 1)).join('')}…`;
}

export function metricCardDefinition(): NodeDefinition {
  return {
    name: 'metric-card',
    version: '7',
    description: 'Hand-drawn metric note: a big handwritten value, ink label and optional tone delta.',
    accepts: { elements: ['path', 'text'], relations: [], motions: ['pop-in', 'fade-in', 'slide-in'], instances: false },
    inputs: {
      properties: {
        label: { type: 'string', required: true },
        value: { type: 'string', required: true },
        delta: { type: 'string' },
        tone: toneInputProperty(),
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const tone = readTone(inputs, 'accent');
      const labelText = clipMetricText(String(inputs.label), 16);
      const valueText = clipMetricText(String(inputs.value), 12);
      const deltaText = typeof inputs.delta === 'string' ? clipMetricText(inputs.delta, 10) : undefined;
      const contentTargets = ['label', 'value', ...(deltaText !== undefined ? ['delta'] : [])];
      const depth = Math.max(5, Math.round(height * 0.03));
      const compact = Math.min(width, height) < 400;
      const panelWidth = Math.round(width * (compact ? 0.92 : 0.72));
      const panelHeight = Math.round(height * (compact ? 0.88 : 0.62));
      const panel = {
        x: Math.round((width - panelWidth - depth) / 2),
        y: Math.round((height - panelHeight - depth) / 2),
        width: panelWidth,
        height: panelHeight,
      };
      const padding = Math.max(8, Math.round(Math.min(width, height) * (compact ? 0.03 : 0.07)));
      const labelTop = panel.y + padding;
      const labelHeight = Math.max(20, Math.round(panel.height * 0.13));
      const deltaHeight = Math.max(24, Math.round(panel.height * 0.18));
      const gap = Math.max(4, Math.round(panel.height * 0.03));
      const deltaTop = panel.y + panel.height - padding - deltaHeight;
      const valueTop = labelTop + labelHeight + gap;
      const valueHeight = Math.max(28, (deltaText !== undefined ? deltaTop - gap : panel.y + panel.height - padding) - valueTop);
      const chipW = Math.max(compact ? 120 : 72, Math.min(panel.width - padding * 2, Math.round(panel.width * (compact ? 0.42 : 0.32))));
      return withTimeline({
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('plate', rectPoints(panel.x + depth, panel.y + depth, panel.width, panel.height), {
            fill: 'muted', closed: true,
          }),
          path('panel', rectPoints(panel.x, panel.y, panel.width, panel.height), {
            fill: 'surface', stroke: TONE_STROKE[tone], strokeWidth: 'regular', closed: true,
          }),
          path('tone-band', [
            { x: panel.x + padding, y: panel.y + padding - 8 },
            { x: panel.x + padding + Math.round(panel.width * 0.30), y: panel.y + padding - 12 },
          ], { stroke: TONE_STROKE[tone], strokeWidth: 'bold' }),
          {
            id: 'label',
            type: 'text',
            text: labelText,
            textStyle: 'caption',
            fill: 'muted',
            role: 'label',
            align: 'left',
            frame: { x: panel.x + padding, y: labelTop, width: Math.max(1, panel.width - padding * 2), height: labelHeight },
          },
          {
            id: 'value',
            type: 'text',
            text: valueText,
            textStyle: 'display',
            role: 'title',
            align: 'left',
            frame: { x: panel.x + padding, y: valueTop, width: Math.max(1, panel.width - padding * 2), height: valueHeight },
          },
          ...(deltaText !== undefined
            ? [
              path('delta-chip', rectPoints(panel.x + panel.width - padding - chipW, deltaTop, chipW, deltaHeight), {
                fill: TONE_STROKE[tone], closed: true,
              }),
              {
                id: 'delta' as const,
                type: 'text' as const,
                text: deltaText,
                textStyle: 'label' as const,
                role: 'data' as const,
                align: 'center' as const,
                fill: 'surface' as const,
                frame: { x: panel.x + panel.width - padding - chipW, y: deltaTop, width: chipW, height: deltaHeight },
              },
            ]
            : []),
        ],
        motions: [
          { id: 'panel-in', preset: 'fade-in', target: ['plate', 'panel', 'tone-band'] },
          { id: 'content-in', preset: 'pop-in', target: deltaText !== undefined ? [...contentTargets, 'delta-chip'] : contentTargets },
        ],
      });
    },
  };
}

export function lineChartDefinition(): NodeDefinition {
  return {
    name: 'line-chart',
    version: '2',
    description: 'Hand-drawn line chart on a paper note with a rough frame and ink line.',
    accepts: { elements: ['path', 'ellipse', 'text'], relations: [], motions: ['draw', 'fade-in'], instances: false },
    inputs: {
      properties: {
        values: { type: 'array', required: true, items: { type: 'number', minimum: 0 }, minItems: 2, maxItems: 24 },
        caption: { type: 'string' },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const values = numbers(inputs.values);
      const max = Math.max(1, ...values);
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const inset = Math.round(Math.min(width, height) * 0.06);
      const depth = Math.max(5, Math.round(height * 0.025));
      const panel = {
        x: inset,
        y: inset,
        width: Math.max(1, width - inset * 2 - depth),
        height: Math.max(1, height - inset * 2 - depth),
      };
      const pad = Math.max(20, Math.round(Math.min(width, height) * 0.07));
      const plot = {
        x: panel.x + pad,
        y: panel.y + pad,
        width: Math.max(1, panel.width - pad * 2),
        height: Math.max(1, panel.height - pad * 2),
      };
      const points = values.map((value, index) => ({
        x: plot.x + (plot.width * index) / Math.max(1, values.length - 1),
        y: plot.y + plot.height - (value / max) * plot.height,
      }));
      const last = points[points.length - 1];
      return withTimeline({
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('frame-plate', rectPoints(panel.x + depth, panel.y + depth, panel.width, panel.height), {
            fill: 'muted', closed: true,
          }),
          path('chart-frame', rectPoints(panel.x, panel.y, panel.width, panel.height), {
            fill: 'surface', stroke: 'stroke', strokeWidth: 'regular', closed: true,
          }),
          path('baseline', [
            { x: plot.x, y: plot.y + plot.height + 2 },
            { x: plot.x + plot.width, y: plot.y + plot.height - 1 },
          ], { stroke: 'muted', strokeWidth: 'hairline' }),
          { id: 'line', type: 'path', points, stroke: 'accent', strokeWidth: 4, role: 'data' },
          ...(last !== undefined
            ? [{ id: 'end-dot', type: 'ellipse' as const, fill: 'accent' as const, role: 'decoration' as const, frame: { x: last.x - 5, y: last.y - 5, width: 10, height: 10 } }]
            : []),
          ...(typeof inputs.caption === 'string'
            ? [{
              id: 'caption' as const,
              type: 'text' as const,
              text: inputs.caption,
              textStyle: 'caption' as const,
              fill: 'muted' as const,
              role: 'label' as const,
              align: 'left' as const,
              frame: { x: panel.x + pad, y: panel.y + panel.height - pad + 6, width: Math.max(1, panel.width - pad * 2), height: Math.max(26, Math.round(height * 0.06)) },
            }]
            : []),
        ],
        motions: [
          { id: 'frame-in', preset: 'fade-in', target: ['frame-plate', 'chart-frame', 'baseline'] },
          { id: 'line-in', preset: 'fade-in', target: 'line' },
          ...(typeof inputs.caption === 'string' ? [{ id: 'caption-in', preset: 'fade-in', target: 'caption' }] : []),
        ],
      });
    },
  };
}

export function comparisonTableDefinition(): NodeDefinition {
  return {
    name: 'comparison-table',
    version: '2',
    description: 'Hand-drawn table note with a header rule and aligned text rows.',
    accepts: { elements: ['path', 'text'], relations: [], motions: ['fade-in', 'stagger-in', 'pop-in'], instances: false },
    inputs: {
      properties: {
        headers: { type: 'array', required: true, items: { type: 'string', maxLength: 16 }, minItems: 1, maxItems: 4 },
        rows: { type: 'array', required: true, items: { type: 'string', maxLength: 32 }, minItems: 1, maxItems: 12 },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const headers = strings(inputs.headers);
      const rows = strings(inputs.rows);
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const depth = Math.max(5, Math.round(height * 0.022));
      const panelWidth = Math.round(width * 0.88);
      const panelHeight = Math.round(height * 0.84);
      const panel = {
        x: Math.round((width - panelWidth - depth) / 2),
        y: Math.round((height - panelHeight - depth) / 2),
        width: panelWidth,
        height: panelHeight,
      };
      const pad = Math.round(Math.min(width, height) * 0.05);
      const headerH = Math.round(panel.height * 0.12);
      const rowsTop = panel.y + pad + headerH + 16;
      const rowsH = Math.max(1, panel.y + panel.height - pad - rowsTop);
      const rowH = Math.max(1, Math.floor(rowsH / Math.max(1, rows.length)));
      return withTimeline({
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('plate', rectPoints(panel.x + depth, panel.y + depth, panel.width, panel.height), {
            fill: 'muted', closed: true,
          }),
          path('panel', rectPoints(panel.x, panel.y, panel.width, panel.height), {
            fill: 'surface', stroke: 'stroke', strokeWidth: 'regular', closed: true,
          }),
          framedText('headers', headers.join('    '), 'label', 'title', {
            x: panel.x + pad, y: panel.y + pad - 2, width: Math.max(1, panel.width - pad * 2), height: headerH,
          }),
          path('header-rule', [
            { x: panel.x + pad, y: panel.y + pad + headerH + 4 },
            { x: panel.x + panel.width - pad, y: panel.y + pad + headerH },
          ], { stroke: 'accent', strokeWidth: 'hairline' }),
          ...rows.map((row, index) => framedText(`row-${index + 1}`, row, 'body', 'data', {
            x: panel.x + pad,
            y: rowsTop + index * rowH,
            width: Math.max(1, panel.width - pad * 2),
            height: Math.max(12, Math.round(rowH * 0.70)),
          })),
        ],
        motions: [
          { id: 'plate-in', preset: 'fade-in', target: 'plate' },
          { id: 'panel-in', preset: 'pop-in', target: 'panel' },
          ...rows.map((_, index) => ({ id: `row-${index + 1}-in`, preset: 'stagger-in' as const, target: `row-${index + 1}` })),
        ],
      });
    },
  };
}

export function timelineDefinition(): NodeDefinition {
  return {
    name: 'timeline',
    version: '2',
    description: 'Hand-drawn timeline note with ink dots and event rows.',
    accepts: { elements: ['path', 'text'], relations: [], motions: ['fade-in', 'stagger-in', 'pop-in'], instances: false },
    inputs: {
      properties: {
        items: { type: 'array', required: true, items: { type: 'string', maxLength: 40 }, minItems: 1, maxItems: 8 },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const items = strings(inputs.items);
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const depth = Math.max(5, Math.round(height * 0.022));
      const panelWidth = Math.round(width * 0.84);
      const panelHeight = Math.round(height * 0.80);
      const panel = {
        x: Math.round((width - panelWidth - depth) / 2),
        y: Math.round((height - panelHeight - depth) / 2),
        width: panelWidth,
        height: panelHeight,
      };
      const pad = Math.round(Math.min(width, height) * 0.055);
      const rowsTop = panel.y + pad + 18;
      const rowsH = Math.max(1, panel.y + panel.height - pad - rowsTop);
      const rowH = Math.max(1, Math.floor(rowsH / Math.max(1, items.length)));
      const dotX = panel.x + pad + 5;
      const rows: ChildIntent[] = [];
      items.forEach((item, index) => {
        const y = rowsTop + index * rowH;
        rows.push(path(`mark-${index + 1}`, rectPoints(dotX - 5, y + Math.round(rowH * 0.42), 10, 10), {
          fill: 'accent', closed: true,
        }));
        rows.push(framedText(`event-${index + 1}`, item, 'body', 'data', {
          x: dotX + 18,
          y,
          width: Math.max(1, panel.x + panel.width - pad - (dotX + 18)),
          height: Math.max(12, Math.round(rowH * 0.72)),
        }));
      });
      return withTimeline({
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('plate', rectPoints(panel.x + depth, panel.y + depth, panel.width, panel.height), {
            fill: 'muted', closed: true,
          }),
          path('panel', rectPoints(panel.x, panel.y, panel.width, panel.height), {
            fill: 'surface', stroke: 'stroke', strokeWidth: 'regular', closed: true,
          }),
          path('spine', [
            { x: dotX, y: rowsTop + 6 },
            { x: dotX - 2, y: rowsTop + rowsH - 8 },
          ], { stroke: 'muted', strokeWidth: 'hairline' }),
          ...rows,
        ],
        motions: [
          { id: 'plate-in', preset: 'fade-in', target: 'plate' },
          { id: 'panel-in', preset: 'pop-in', target: 'panel' },
          { id: 'events-in', preset: 'stagger-in', target: items.map((_, index) => `event-${index + 1}`) },
        ],
      });
    },
  };
}
