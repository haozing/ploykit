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

function strings(value: unknown): string[] {
  return Array.isArray(value) ? value.filter((entry): entry is string => typeof entry === 'string') : [];
}


function framedText(
  id: string,
  value: string,
  style: 'title' | 'body' | 'label' | 'caption',
  role: 'title' | 'label' | 'data',
  frame: { x: number; y: number; width: number; height: number },
  align: 'left' | 'center' = 'left',
): ChildIntent {
  return {
    id,
    type: 'text',
    text: value,
    textStyle: style,
    role,
    frame,
    align,
  };
}

function timelineEnd(intent: unknown, frames = 90): NodeIntent {
  return n({
    ...(intent as Record<string, unknown>),
    specVersion: '5',
    timeline: { windows: [{ id: 'complete', from: 0, until: frames }], end: frames },
  });
}

export function processStepsDefinition(): NodeDefinition {
  return {
    name: 'process-steps',
    version: '3',
    description: 'Hand-drawn horizontal/vertical numbered process cards.',
    accepts: { elements: ['path', 'text'], relations: [], motions: ['stagger-in', 'fade-in'], instances: false },
    inputs: {
      properties: {
        steps: { type: 'array', required: true, items: { type: 'string', maxLength: 24 }, minItems: 2, maxItems: 3 },
        tone: toneInputProperty(),
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const steps = strings(inputs.steps);
      const tone = readTone(inputs, 'accent');
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const landscape = width >= height;
      const pad = Math.round(Math.min(width, height) * 0.06);
      const gap = Math.round(Math.min(width, height) * 0.04);
      const cardW = landscape
        ? Math.round((width - pad * 2 - gap * (steps.length - 1)) / steps.length)
        : Math.round(width * 0.82);
      const cardH = landscape
        ? Math.round(height * 0.42)
        : Math.round((height - pad * 2 - gap * (steps.length - 1)) / steps.length);
      const children: ChildIntent[] = [];
      steps.forEach((step, index) => {
        const x = landscape ? pad + index * (cardW + gap) : Math.round((width - cardW) / 2);
        const y = landscape ? Math.round((height - cardH) / 2) : pad + index * (cardH + gap);
        children.push(path(`step-${index + 1}-card`, rectPoints(x, y, cardW, cardH), {
          fill: 'surface', stroke: TONE_STROKE[tone], strokeWidth: 'regular', closed: true,
        }));
        children.push(path(`step-${index + 1}-mark`, [
          { x: x + 14, y: y + 14 },
          { x: x + 14, y: y + Math.min(52, cardH - 14) },
        ], { stroke: TONE_STROKE[tone], strokeWidth: 'bold' }));
        children.push(framedText(`step-${index + 1}-label`, `${index + 1}  ${step}`, 'label', 'data', {
          x: x + 26, y: y + 12, width: Math.max(1, cardW - 38), height: Math.max(20, cardH - 24),
        }));
      });
      return timelineEnd({
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children,
        motions: steps.map((_step, index) => ({
          id: `step-${index + 1}-in`, preset: 'fade-in', target: `step-${index + 1}-card`,
        })),
      });
    },
  };
}

export function flowDiagramDefinition(): NodeDefinition {
  return {
    name: 'flow-diagram',
    version: '3',
    description: 'Hand-drawn vertical flow of ink cards joined by connectors.',
    accepts: { elements: ['path', 'text'], relations: ['connect'], motions: ['fade-in', 'draw'], instances: false },
    inputs: {
      properties: {
        steps: { type: 'array', required: true, items: { type: 'string', maxLength: 28 }, minItems: 2, maxItems: 4 },
        tone: toneInputProperty(),
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const steps = strings(inputs.steps);
      const tone = readTone(inputs);
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const cardW = Math.round(width * 0.48);
      const cardH = Math.round(height * 0.17);
      const gap = Math.round(height * 0.065);
      const total = steps.length * cardH + (steps.length - 1) * gap;
      const top = Math.round((height - total) / 2);
      const x = Math.round((width - cardW) / 2);
      const children: ChildIntent[] = [];
      steps.forEach((step, index) => {
        const y = top + index * (cardH + gap);
        children.push(path(`node-${index + 1}`, rectPoints(x, y, cardW, cardH), {
          fill: 'surface', stroke: TONE_STROKE[tone], strokeWidth: 'regular', closed: true,
        }));
        children.push(framedText(`node-${index + 1}-label`, step, 'body', 'data', {
          x: x + 16, y: y + Math.round(cardH * 0.18), width: cardW - 32, height: Math.round(cardH * 0.64),
        }, 'center'));
      });
      return timelineEnd({
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children,
        relations: steps.slice(0, -1).map((_step, index) => ({
          id: `edge-${index + 1}`,
          type: 'connect',
          from: { ref: `node-${index + 1}` },
          to: { ref: `node-${index + 2}` },
        })),
        // A label fades with its card and a connector is drawn once the card
        // it leaves is in: neither may be visible from frame 0, ahead of the
        // cards (2026-12-05 type-scale review, motion strips).
        motions: steps.flatMap((_step, index) => [
          { id: `node-${index + 1}-in`, preset: 'fade-in', target: [`node-${index + 1}`, `node-${index + 1}-label`] },
          ...(index < steps.length - 1
            ? [{ id: `edge-${index + 1}-in`, preset: 'draw', target: `edge-${index + 1}`, after: [`node-${index + 1}.enter.end`] }]
            : []),
        ]),
      });
    },
  };
}

export function comparisonDefinition(): NodeDefinition {
  return {
    name: 'comparison',
    version: '3',
    description: 'Hand-drawn two-panel comparison with titles and ink bullet rows.',
    accepts: { elements: ['path', 'text'], relations: [], motions: ['fade-in', 'slide-in', 'pop-in'], instances: false },
    inputs: {
      properties: {
        leftTitle: { type: 'string', required: true },
        rightTitle: { type: 'string', required: true },
        leftPoints: { type: 'array', items: { type: 'string', maxLength: 28 }, maxItems: 3 },
        rightPoints: { type: 'array', items: { type: 'string', maxLength: 28 }, maxItems: 3 },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const leftPoints = strings(inputs.leftPoints);
      const rightPoints = strings(inputs.rightPoints);
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const landscape = width >= height;
      const pad = Math.round(Math.min(width, height) * 0.06);
      const gap = Math.round(Math.min(width, height) * 0.05);
      const panelW = landscape ? Math.round((width - pad * 2 - gap) / 2) : width - pad * 2;
      const panelH = landscape ? height - pad * 2 : Math.round((height - pad * 2 - gap) / 2);
      const leftFrame = { x: pad, y: pad, width: panelW, height: panelH };
      const rightFrame = landscape
        ? { x: pad + panelW + gap, y: pad, width: panelW, height: panelH }
        : { x: pad, y: pad + panelH + gap, width: panelW, height: panelH };
      const inset = Math.max(14, Math.round(panelW * 0.06));
      const titleH = Math.max(38, Math.round(panelH * 0.18));
      const titleY = (frame: { y: number }) => frame.y + Math.round(panelH * 0.06);
      const pointsTop = (frame: { y: number }) => titleY(frame) + titleH + 18;
      const pointFrame = (frame: typeof leftFrame, index: number, count: number) => {
        const available = frame.y + frame.height - pointsTop(frame) - Math.round(panelH * 0.05);
        const step = count > 0 ? Math.max(30, Math.floor(available / count)) : 46;
        return { x: frame.x + inset, y: pointsTop(frame) + index * step, width: frame.width - inset * 2, height: Math.max(22, step - 6) };
      };
      const children: ChildIntent[] = [
        path('left-panel', rectPoints(leftFrame.x, leftFrame.y, leftFrame.width, leftFrame.height), {
          fill: 'surface', stroke: 'stroke', strokeWidth: 'regular', closed: true,
        }),
        path('right-panel', rectPoints(rightFrame.x, rightFrame.y, rightFrame.width, rightFrame.height), {
          fill: 'surface', stroke: 'accent', strokeWidth: 'regular', closed: true,
        }),
        framedText('left-title', String(inputs.leftTitle), 'title', 'title', {
          x: leftFrame.x + inset, y: titleY(leftFrame), width: leftFrame.width - inset * 2, height: titleH,
        }),
        framedText('right-title', String(inputs.rightTitle), 'title', 'title', {
          x: rightFrame.x + inset, y: titleY(rightFrame), width: rightFrame.width - inset * 2, height: titleH,
        }),
      ];
      const divider = landscape
        ? path('divider', [
          { x: pad + panelW + gap / 2, y: pad + panelH * 0.12 },
          { x: pad + panelW + gap / 2 - 2, y: pad + panelH * 0.88 },
        ], { stroke: 'muted', strokeWidth: 'hairline' })
        : path('divider', [
          { x: pad, y: pad + panelH + gap / 2 },
          { x: pad + panelW, y: pad + panelH + gap / 2 - 2 },
        ], { stroke: 'muted', strokeWidth: 'hairline' });
      children.push(divider);
      const addPoints = (frame: typeof leftFrame, prefix: string, points: string[]) => {
        points.forEach((value, index) => {
          const box = pointFrame(frame, index, points.length);
          children.push(path(`${prefix}-mark-${index + 1}`, [
            { x: box.x, y: box.y + 12 },
            { x: box.x + 12, y: box.y + 12 },
          ], { stroke: 'accent', strokeWidth: 'bold' }));
          children.push(framedText(`${prefix}-point-${index + 1}`, value, 'body', 'data', {
            x: box.x + 24, y: box.y, width: Math.max(1, box.width - 24), height: box.height,
          }));
        });
      };
      addPoints(leftFrame, 'left', leftPoints);
      addPoints(rightFrame, 'right', rightPoints);
      return timelineEnd({
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children,
        motions: [
          // A panel's contents ride with it: an element no motion names is
          // visible from frame 0, i.e. before its panel fades in (caught on
          // the motion strips in the 2026-12-05 type-scale review — titles,
          // bullets and the divider all appeared ahead of their panels).
          { id: 'left-in', preset: 'fade-in', target: children.filter((child) => child.id.startsWith('left-')).map((child) => child.id) },
          { id: 'right-in', preset: 'fade-in', target: children.filter((child) => child.id.startsWith('right-')).map((child) => child.id) },
          { id: 'divider-in', preset: 'fade-in', target: 'divider' },
        ],
      });
    },
  };
}

export function annotatedImageDefinition(): NodeDefinition {
  return {
    name: 'annotated-image',
    version: '3',
    description: 'Hand-drawn screenshot note with a rough frame, highlight region and a leader to a written note.',
    accepts: {
      elements: ['path', 'image', 'text'],
      relations: ['highlight-region'],
      motions: ['fade-in'],
      instances: false,
    },
    inputs: {
      properties: {
        asset: { type: 'string', required: true },
        // 32 code points is the previous callout-label limit, kept so the
        // public input contract does not silently widen.
        note: { type: 'string', required: true, maxLength: 32 },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const minSide = Math.min(width, height);
      const pad = Math.round(minSide * 0.07);
      const gap = Math.max(12, Math.round(minSide * 0.045));
      const shot = { x: pad, y: pad, width: Math.round(width * 0.76), height: Math.round(height * 0.50) };
      // The note is a first-class text element, not a relation label. A label
      // anchored on the 16px callout leader cannot clear the image frame for a
      // normal note, so the spatial solver drops it (RELATION_LABEL_UNPLACED).
      // Text elements are rendered by every backend and keep the leader fully
      // independent of label placement.
      const noteY = shot.y + shot.height + gap;
      const noteFrame = {
        x: shot.x,
        y: noteY,
        width: shot.width,
        height: Math.max(1, Math.min(Math.round(height * 0.30), height - noteY - pad)),
      };
      const leaderX = Math.round(shot.x + shot.width / 2);
      return timelineEnd({
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('shot-frame', rectPoints(shot.x, shot.y, shot.width, shot.height), {
            fill: 'surface', stroke: 'stroke', strokeWidth: 'regular', closed: true,
          }),
          {
            id: 'shot',
            type: 'image',
            asset: String(inputs.asset),
            fit: 'contain',
            role: 'data',
            frame: { x: shot.x + 8, y: shot.y + 8, width: Math.max(1, shot.width - 16), height: Math.max(1, shot.height - 16) },
          },
          path('note-leader', [
            { x: leaderX, y: shot.y + shot.height },
            { x: leaderX, y: noteY },
          ], { stroke: 'stroke', strokeWidth: 'hairline' }),
          framedText('note-text', String(inputs.note), 'caption', 'label', noteFrame),
        ],
        relations: [
          { id: 'focus', type: 'highlight-region', target: { ref: 'shot' }, shape: 'rect' },
        ],
        motions: [
          { id: 'shot-in', preset: 'fade-in', target: 'shot' },
          { id: 'note-leader-in', preset: 'fade-in', target: 'note-leader' },
          { id: 'note-text-in', preset: 'fade-in', target: 'note-text' },
        ],
      });
    },
  };
}
