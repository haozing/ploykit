import type { ChildIntent, NodeIntent } from 'semantic-node-compiler';
import type { NodeDefinition } from 'semantic-node-compiler/algorithms';

import { path, rectPoints } from './sketch.js';

const BOUNDARY = {
  anchors: ['left', 'right', 'top', 'bottom', 'center'],
  events: ['enter', 'complete'],
};

function n(intent: unknown): NodeIntent {
  return intent as NodeIntent;
}


function boxText(
  id: string,
  text: string,
  textStyle: 'title' | 'body' | 'label' | 'caption',
  role: 'title' | 'label' | 'data',
  frame: { x: number; y: number; width: number; height: number },
  fill?: 'muted' | 'accent',
): ChildIntent {
  return {
    id,
    type: 'text',
    text,
    textStyle,
    role,
    frame,
    align: 'left',
    ...(fill !== undefined ? { fill } : {}),
  };
}


function cornerMarks(prefix: string, frame: { x: number; y: number; width: number; height: number }): ChildIntent[] {
  const length = Math.max(14, Math.round(Math.min(frame.width, frame.height) * 0.12));
  return [
    path(`${prefix}-tl`, [{ x: frame.x, y: frame.y + length }, { x: frame.x, y: frame.y }, { x: frame.x + length, y: frame.y }], { stroke: 'accent', strokeWidth: 'bold' }),
    path(`${prefix}-tr`, [{ x: frame.x + frame.width - length, y: frame.y }, { x: frame.x + frame.width, y: frame.y }, { x: frame.x + frame.width, y: frame.y + length }], { stroke: 'accent', strokeWidth: 'bold' }),
    path(`${prefix}-bl`, [{ x: frame.x, y: frame.y + frame.height - length }, { x: frame.x, y: frame.y + frame.height }, { x: frame.x + length, y: frame.y + frame.height }], { stroke: 'accent', strokeWidth: 'bold' }),
    path(`${prefix}-br`, [{ x: frame.x + frame.width - length, y: frame.y + frame.height }, { x: frame.x + frame.width, y: frame.y + frame.height }, { x: frame.x + frame.width, y: frame.y + frame.height - length }], { stroke: 'accent', strokeWidth: 'bold' }),
  ];
}

function notePanel(width: number, height: number, widthRatio: number, heightRatio: number) {
  const depth = Math.max(5, Math.round(height * 0.022));
  const panelWidth = Math.round(width * widthRatio);
  const panelHeight = Math.round(height * heightRatio);
  return {
    depth,
    panel: {
      x: Math.round((width - panelWidth - depth) / 2),
      y: Math.round((height - panelHeight - depth) / 2),
      width: panelWidth,
      height: panelHeight,
    },
  };
}

export function imageWithCaptionDefinition(): NodeDefinition {
  return {
    name: 'image-with-caption',
    version: '2',
    description: 'Hand-drawn image note with a rough frame and handwritten caption.',
    accepts: { elements: ['path', 'image', 'text'], relations: [], motions: ['fade-in', 'zoom-to', 'slide-in', 'pop-in'], instances: false },
    inputs: {
      properties: {
        asset: { type: 'string', required: true },
        caption: { type: 'string' },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const { depth, panel } = notePanel(width, height, 0.88, 0.84);
      const pad = Math.round(Math.min(width, height) * 0.04);
      const captionH = typeof inputs.caption === 'string' ? Math.round(panel.height * 0.10) : 0;
      const imageFrame = {
        x: panel.x + pad,
        y: panel.y + pad,
        width: Math.max(1, panel.width - pad * 2),
        height: Math.max(1, panel.height - pad * 2 - captionH - (captionH > 0 ? 10 : 0)),
      };
      return n({
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('plate', rectPoints(panel.x + depth, panel.y + depth, panel.width, panel.height), {
            fill: 'muted', closed: true,
          }),
          path('panel', rectPoints(panel.x, panel.y, panel.width, panel.height), {
            fill: 'surface', stroke: 'stroke', strokeWidth: 'regular', closed: true,
          }),
          { id: 'image', type: 'image', asset: String(inputs.asset), fit: 'contain', role: 'data', frame: imageFrame },
          ...(typeof inputs.caption === 'string'
            ? [boxText('caption', inputs.caption, 'caption', 'label', {
              x: panel.x + pad,
              y: panel.y + panel.height - pad - captionH,
              width: Math.max(1, panel.width - pad * 2),
              height: captionH,
            }, 'muted')]
            : []),
        ],
        motions: [
          { id: 'plate-in', preset: 'fade-in', target: 'plate' },
          { id: 'panel-in', preset: 'fade-in', target: 'panel' },
          { id: 'image-in', preset: 'fade-in', target: 'image' },
        ],
        timeline: { windows: [{ id: 'complete', from: 0, until: 60 }], end: 60 },
      });
    },
  };
}

export function screenshotDefinition(): NodeDefinition {
  return {
    name: 'screenshot',
    version: '2',
    description: 'Hand-drawn full-width screenshot note with an optional caption.',
    accepts: { elements: ['path', 'image', 'text'], relations: [], motions: ['fade-in', 'zoom-to', 'slide-in', 'pop-in'], instances: false },
    inputs: {
      properties: {
        asset: { type: 'string', required: true },
        caption: { type: 'string' },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const { depth, panel } = notePanel(width, height, 0.92, 0.86);
      const pad = Math.round(Math.min(width, height) * 0.035);
      const captionH = typeof inputs.caption === 'string' ? Math.round(panel.height * 0.09) : 0;
      const shotFrame = {
        x: panel.x + pad,
        y: panel.y + pad,
        width: Math.max(1, panel.width - pad * 2),
        height: Math.max(1, panel.height - pad * 2 - captionH - (captionH > 0 ? 8 : 0)),
      };
      return n({
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('plate', rectPoints(panel.x + depth, panel.y + depth, panel.width, panel.height), {
            fill: 'muted', closed: true,
          }),
          path('panel', rectPoints(panel.x, panel.y, panel.width, panel.height), {
            fill: 'surface', stroke: 'stroke', strokeWidth: 'regular', closed: true,
          }),
          { id: 'shot', type: 'image', asset: String(inputs.asset), fit: 'contain', role: 'data', frame: shotFrame },
          ...(typeof inputs.caption === 'string'
            ? [boxText('caption', inputs.caption, 'caption', 'label', {
              x: panel.x + pad,
              y: panel.y + panel.height - pad - captionH,
              width: Math.max(1, panel.width - pad * 2),
              height: captionH,
            }, 'muted')]
            : []),
        ],
        motions: [
          { id: 'plate-in', preset: 'fade-in', target: 'plate' },
          { id: 'panel-in', preset: 'fade-in', target: 'panel' },
          { id: 'shot-in', preset: 'fade-in', target: 'shot' },
        ],
        timeline: { windows: [{ id: 'complete', from: 0, until: 60 }], end: 60 },
      });
    },
  };
}

export function videoClipDefinition(): NodeDefinition {
  return {
    name: 'video-clip',
    version: '3',
    description: 'Video primitive with a rough hand-drawn frame; poster mode emits a still image for static previews.',
    accepts: { elements: ['path', 'image', 'video'], relations: [], motions: ['fade-in', 'zoom-to'], instances: false },
    inputs: {
      properties: {
        asset: { type: 'string', required: true },
        fit: { type: 'string', enum: ['contain', 'cover', 'fill'] },
        // `video` is the default and keeps the original output. `poster` lets a
        // still-image backend (resvg/gallery) render the component without a
        // video element; it never falls back to a remote asset or a script.
        mode: { type: 'string', enum: ['video', 'poster'] },
        poster: { type: 'string' },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const inset = Math.max(5, Math.round(Math.min(width, height) * 0.02));
      const fit = (inputs.fit ?? 'contain') as 'contain' | 'cover' | 'fill';
      const marks = cornerMarks('video', { x: inset, y: inset, width: width - inset * 2, height: height - inset * 2 });
      if (inputs.mode === 'poster') {
        const poster = typeof inputs.poster === 'string' ? inputs.poster.trim() : '';
        if (poster.length === 0) {
          const error = new Error('video-clip poster mode requires a non-empty "poster" asset id.') as Error & { code?: string };
          error.code = 'VIDEO_CLIP_POSTER_MISSING';
          throw error;
        }
        return n({
          specVersion: '5',
          nodeId: instanceId,
          layout: { mode: 'overlay', padding: 0 },
          children: [
            {
              id: 'poster',
              type: 'image',
              asset: poster,
              fit,
              size: 'fill',
              place: { at: 'center' },
              role: 'data',
            },
            ...marks,
          ],
          motions: [{ id: 'poster-in', preset: 'fade-in', target: 'poster' }],
          timeline: { windows: [{ id: 'complete', from: 0, until: 60 }], end: 60 },
        });
      }
      return n({
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'overlay', padding: 0 },
        children: [
          {
            id: 'video',
            type: 'video',
            asset: String(inputs.asset),
            fit,
            size: 'fill',
            place: { at: 'center' },
            role: 'data',
          },
          ...marks,
        ],
        motions: [{ id: 'video-in', preset: 'fade-in', target: 'video' }],
        timeline: { windows: [{ id: 'complete', from: 0, until: 60 }], end: 60 },
      });
    },
  };
}

export function deviceFrameDefinition(): NodeDefinition {
  return {
    name: 'device-frame',
    version: '2',
    description: 'Hand-drawn device bezel containing a screenshot.',
    accepts: { elements: ['path', 'image'], relations: [], motions: ['fade-in', 'pop-in'], instances: false },
    inputs: {
      properties: {
        asset: { type: 'string', required: true },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const pad = Math.round(Math.min(width, height) * 0.08);
      const bezel = { x: pad, y: pad, width: Math.max(1, width - pad * 2), height: Math.max(1, height - pad * 2) };
      const screen = { x: bezel.x + 18, y: bezel.y + 18, width: Math.max(1, bezel.width - 36), height: Math.max(1, bezel.height - 36) };
      return n({
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('bezel', rectPoints(bezel.x, bezel.y, bezel.width, bezel.height), {
            fill: 'surface', stroke: 'stroke', strokeWidth: 'bold', closed: true,
          }),
          { id: 'screen', type: 'image', asset: String(inputs.asset), fit: 'contain', role: 'data', frame: screen },
        ],
        motions: [{ id: 'bezel-in', preset: 'fade-in', target: 'bezel' }],
        timeline: { windows: [{ id: 'complete', from: 0, until: 60 }], end: 60 },
      });
    },
  };
}

export function pictureInPictureDefinition(): NodeDefinition {
  return {
    name: 'picture-in-picture',
    version: '2',
    description: 'Hand-drawn main screenshot with a smaller inset note.',
    accepts: { elements: ['path', 'image'], relations: [], motions: ['fade-in', 'slide-in', 'pop-in'], instances: false },
    inputs: {
      properties: {
        mainAsset: { type: 'string', required: true },
        insetAsset: { type: 'string', required: true },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const pad = Math.round(Math.min(width, height) * 0.07);
      const main = { x: pad, y: pad, width: Math.round(width * 0.72), height: Math.round(height * 0.66) };
      const insetW = Math.round(width * 0.28);
      const insetH = Math.round(height * 0.30);
      const inset = { x: width - pad - insetW, y: height - pad - insetH, width: insetW, height: insetH };
      return n({
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('main-frame', rectPoints(main.x, main.y, main.width, main.height), {
            fill: 'surface', stroke: 'stroke', strokeWidth: 'regular', closed: true,
          }),
          { id: 'main', type: 'image', asset: String(inputs.mainAsset), fit: 'contain', role: 'data', frame: {
            x: main.x + 10, y: main.y + 10, width: Math.max(1, main.width - 20), height: Math.max(1, main.height - 20),
          } },
          path('inset-frame', rectPoints(inset.x, inset.y, inset.width, inset.height), {
            fill: 'surface', stroke: 'accent', strokeWidth: 'regular', closed: true,
          }),
          { id: 'inset', type: 'image', asset: String(inputs.insetAsset), fit: 'cover', role: 'data', frame: {
            x: inset.x + 8, y: inset.y + 8, width: Math.max(1, inset.width - 16), height: Math.max(1, inset.height - 16),
          } },
        ],
        motions: [
          { id: 'main-in', preset: 'fade-in', target: ['main-frame', 'main'] },
          { id: 'inset-in', preset: 'slide-in', target: ['inset-frame', 'inset'] },
        ],
        timeline: { windows: [{ id: 'complete', from: 0, until: 60 }], end: 60 },
      });
    },
  };
}

export function cameraRigDefinition(): NodeDefinition {
  return {
    name: 'camera-rig',
    version: '2',
    description: 'Hand-drawn focusable media container; framing is semantic, never a pixel crop.',
    accepts: { elements: ['path', 'image', 'video'], relations: [], motions: ['zoom-to', 'move-to', 'fade-in'], instances: false },
    inputs: {
      properties: {
        asset: { type: 'string', required: true },
        kind: { type: 'string', enum: ['image', 'video'] },
        framing: { type: 'string', enum: ['wide', 'medium', 'close'] },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const kind = inputs.kind === 'video' ? 'video' : 'image';
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const ratio = inputs.framing === 'wide'
        ? { w: 0.9, h: 0.72 }
        : inputs.framing === 'medium'
          ? { w: 0.74, h: 0.56 }
          : { w: 1, h: 1 };
      const edgeInset = inputs.framing === 'close' ? 6 : 0;
      const frame = {
        x: Math.round((width - width * ratio.w) / 2) + edgeInset,
        y: Math.round((height - height * ratio.h) / 2) + edgeInset,
        width: Math.max(1, Math.round(width * ratio.w) - edgeInset * 2),
        height: Math.max(1, Math.round(height * ratio.h) - edgeInset * 2),
      };
      return n({
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          {
            id: 'focus',
            type: kind,
            asset: String(inputs.asset),
            fit: 'cover',
            role: 'data',
            frame,
          },
          ...cornerMarks('camera', frame),
        ],
        motions: [{ id: 'focus-in', preset: 'zoom-to', target: 'focus' }],
        timeline: { windows: [{ id: 'complete', from: 0, until: 60 }], end: 60 },
      });
    },
  };
}
