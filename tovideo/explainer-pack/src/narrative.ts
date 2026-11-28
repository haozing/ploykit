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
  textStyle: 'display' | 'title' | 'body' | 'label' | 'caption',
  role: 'title' | 'label' | 'data',
  frame: { x: number; y: number; width: number; height: number },
  options: { align?: 'left' | 'center'; fill?: 'muted' | 'accent' | 'text' } = {},
): ChildIntent {
  return {
    id,
    type: 'text',
    text,
    textStyle,
    role,
    frame,
    ...(options.align !== undefined ? { align: options.align } : {}),
    ...(options.fill !== undefined ? { fill: options.fill } : {}),
  };
}


/**
 * Reference line boxes for the largest style set the explainer components are
 * rendered with (`hand-drawn-*`): title 34x1.3, body 26x1.45, label 22x1.4,
 * caption 18x1.4. Frame heights are matched to these boxes so a one-line text
 * is never glyph-clipped by a proportionally-sized frame. The `default` style
 * uses smaller sizes, so it fits the same frames.
 */
const TEXT_BOX = {
  title: { fontSize: 34, lineHeight: 1.3, box: 45 },
  body: { fontSize: 26, lineHeight: 1.45, box: 38 },
  label: { fontSize: 22, lineHeight: 1.4, box: 31 },
  caption: { fontSize: 18, lineHeight: 1.4, box: 26 },
} as const;

type FittedTextStyle = keyof typeof TEXT_BOX;

function estimatedLines(value: string, width: number, fontSize: number): number {
  const units = Array.from(value).reduce((sum, char) => sum + (char.charCodeAt(0) > 127 ? 1 : 0.58), 0);
  const perLine = Math.max(1, width / Math.max(1, fontSize));
  return Math.max(1, Math.ceil(units / perLine));
}

function estimatedTextHeight(value: string, width: number, fontSize: number, lineHeight: number): number {
  return Math.round(estimatedLines(value, width, fontSize) * fontSize * lineHeight);
}

const STEP_EVENTS = ['enter', 'complete', 'step.one', 'step.two', 'step.three', 'step.four', 'step.five'];

function stringArray(value: unknown): string[] {
  return Array.isArray(value) ? value.filter((entry): entry is string => typeof entry === 'string') : [];
}

function timelineFor(total: number, extraWindows: Array<{ id: string; from: number; until: number }> = []) {
  return {
    windows: [
      { id: 'complete', from: 0, until: total },
      ...extraWindows,
    ],
    end: total,
  };
}

export function heroTitleDefinition(): NodeDefinition {
  return {
    name: 'hero-title',
    version: '3',
    measurementFeedback: true,
    description: 'Hand-drawn opening hero: sketchbook frame, handwritten display title and underline.',
    accepts: { elements: ['path', 'text'], relations: [], motions: ['pop-in', 'slide-in', 'fade-in', 'stagger-in'], instances: false },
    inputs: {
      properties: {
        title: { type: 'string', required: true },
        subtitle: { type: 'string' },
        eyebrow: { type: 'string' },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport, measurements }) => {
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const inset = Math.round(Math.min(width, height) * 0.06);
      const pad = Math.round(Math.min(width, height) * 0.055);
      const contentW = Math.max(1, width - (inset + pad) * 2);
      const titleY = Math.round(height * 0.27);
      const titleTextH = Math.ceil(
        measurements?.title?.height
          ?? estimatedTextHeight(String(inputs.title), contentW, 52, 1.2),
      );
      const titleH = titleTextH + 8;
      const underlineY = titleY + titleTextH + 6;
      const subtitleY = underlineY + 18;
      const eyebrowH = Math.max(
        Math.round(height * 0.08),
        Math.ceil(measurements?.eyebrow?.height ?? 0),
      );
      const subtitleH = Math.max(
        Math.round(height * 0.11),
        Math.ceil(measurements?.subtitle?.height ?? 0),
      );
      return n({
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('frame', rectPoints(inset, inset, width - inset * 2, height - inset * 2), {
            stroke: 'muted', strokeWidth: 'hairline', closed: true,
          }),
          ...(typeof inputs.eyebrow === 'string'
            ? [boxText('eyebrow', inputs.eyebrow, 'caption', 'label', {
              x: inset + pad, y: inset + pad, width: contentW, height: eyebrowH,
            }, { align: 'center', fill: 'accent' })]
            : []),
          boxText('title', String(inputs.title), 'display', 'title', {
            x: inset + pad, y: titleY, width: contentW, height: titleH,
          }, { align: 'center' }),
          path('title-underline', [
            { x: width / 2 - contentW * 0.16, y: underlineY },
            { x: width / 2 + contentW * 0.16, y: underlineY - 5 },
          ], { stroke: 'accent', strokeWidth: 'bold' }),
          ...(typeof inputs.subtitle === 'string'
            ? [boxText('subtitle', inputs.subtitle, 'body', 'label', {
              x: inset + pad, y: subtitleY, width: contentW, height: subtitleH,
            }, { align: 'center', fill: 'muted' })]
            : []),
        ],
        motions: [
          { id: 'frame-in', preset: 'fade-in', target: 'frame' },
          ...(typeof inputs.eyebrow === 'string' ? [{ id: 'eyebrow-in', preset: 'fade-in', target: 'eyebrow' }] : []),
          { id: 'title-in', preset: 'pop-in', target: ['title', 'title-underline'] },
          ...(typeof inputs.subtitle === 'string' ? [{ id: 'subtitle-in', preset: 'slide-in', target: 'subtitle' }] : []),
        ],
        timeline: timelineFor(90),
      });
    },
  };
}

export function sectionTitleDefinition(): NodeDefinition {
  return {
    name: 'section-title',
    version: '3',
    measurementFeedback: true,
    description: 'Hand-drawn section heading with a kicker, ink tick and underline.',
    accepts: { elements: ['path', 'text'], relations: [], motions: ['fade-in', 'slide-in'], instances: false },
    inputs: {
      properties: {
        title: { type: 'string', required: true },
        kicker: { type: 'string' },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport, measurements }) => {
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const inset = Math.round(Math.min(width, height) * 0.07);
      const pad = Math.round(Math.min(width, height) * 0.04);
      // A purely proportional kicker band (8% of 96px = 8px) glyph-clipped the
      // caption line (25.2px) whenever a parent allocated a short section
      // header. Keep the proportional band but never below the caption box or
      // the measured line height.
      const kickerH = typeof inputs.kicker === 'string'
        ? Math.max(
          TEXT_BOX.caption.box,
          Math.round(height * 0.08),
          Math.ceil(measurements?.kicker?.height ?? 0),
        )
        : 0;
      const titleY = inset + pad + (kickerH > 0 ? kickerH + 8 : 0);
      const contentW = Math.max(1, width - inset * 2 - pad);
      // The feedback pass supplies the measured block height; the estimate is
      // only the first-pass placeholder.
      const titleTextH = Math.ceil(
        measurements?.title?.height
          ?? estimatedTextHeight(String(inputs.title), contentW - pad, 34, 1.3),
      );
      const proportionalTitleH = Math.max(Math.round(height * 0.24), titleTextH + 8);
      // Clamp the title frame to the remaining viewport so a short header does
      // not publish a frame that runs past its own bottom edge.
      const titleH = Math.max(titleTextH + 2, Math.min(proportionalTitleH, height - titleY - 2));
      const underlineY = titleY + titleTextH + 4;
      return n({
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('tick', [
            { x: inset, y: titleY + 2 },
            { x: inset - 3, y: titleY + titleH - 4 },
          ], { stroke: 'accent', strokeWidth: 'bold' }),
          ...(typeof inputs.kicker === 'string'
            ? [boxText('kicker', inputs.kicker, 'caption', 'label', {
              x: inset + pad, y: inset + pad - 2, width: contentW - pad, height: kickerH,
            }, { fill: 'accent' })]
            : []),
          boxText('title', String(inputs.title), 'title', 'title', {
            x: inset + pad, y: titleY, width: contentW - pad, height: titleH,
          }),
          path('title-underline', [
            { x: inset + pad, y: underlineY },
            { x: inset + pad + Math.round(contentW * 0.24), y: underlineY - 4 },
          ], { stroke: 'accent', strokeWidth: 'hairline' }),
        ],
        motions: [
          { id: 'tick-in', preset: 'fade-in', target: 'tick' },
          ...(typeof inputs.kicker === 'string' ? [{ id: 'kicker-in', preset: 'fade-in', target: 'kicker' }] : []),
          { id: 'title-in', preset: 'slide-in', target: ['title', 'title-underline'] },
        ],
        timeline: timelineFor(60),
      });
    },
  };
}

export function keyMessageDefinition(): NodeDefinition {
  return {
    name: 'key-message',
    version: '4',
    measurementFeedback: true,
    description: 'Hand-drawn key message banner with an ink rail and optional supporting line.',
    accepts: {
      elements: ['path', 'text'],
      relations: [],
      motions: ['pop-in', 'fade-in', 'stagger-in'],
      instances: false,
      groups: true,
    },
    inputs: {
      properties: {
        message: { type: 'string', required: true },
        detail: { type: 'string' },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport, measurements }) => {
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const inset = Math.max(14, Math.round(Math.min(width, height) * 0.08));
      const depth = Math.max(4, Math.round(height * 0.045));
      const panel = {
        x: inset,
        y: inset,
        width: Math.max(1, width - inset * 2 - depth),
        height: Math.max(1, height - inset * 2 - depth),
      };
      const pad = Math.max(8, Math.round(Math.min(width, height) * 0.05));
      const barW = Math.max(4, Math.round(width * 0.007));
      const contentX = panel.x + pad + barW + 14;
      const contentW = Math.max(1, panel.x + panel.width - contentX - pad);
      const hasDetail = typeof inputs.detail === 'string';
      const messageText = String(inputs.message);
      const detailText = hasDetail ? String(inputs.detail) : '';
      const blockOf = (style: FittedTextStyle, value: string, id: 'message' | 'detail'): number => {
        const measured = measurements?.[id];
        if (measured !== undefined && measured.fontSize === TEXT_BOX[style].fontSize) {
          return Math.ceil(measured.height);
        }
        return estimatedLines(value, contentW, TEXT_BOX[style].fontSize) * TEXT_BOX[style].box;
      };
      // Authored layout: message dominant at 54% of the panel, supporting line
      // at 62..90%. It is used whenever the full-size copy fits. Short banners
      // (e.g. a 120px composite slot) fall back to a stacked layout with the
      // largest role pair that fits, so no glyph is clipped and the message
      // stays larger than its supporting line.
      const authoredMessageY = panel.y + Math.max(4, Math.round(panel.height * 0.08));
      const authoredMessageH = Math.max(1, Math.round(panel.height * (hasDetail ? 0.54 : 0.76)));
      const authoredDetailY = panel.y + Math.round(panel.height * 0.62);
      const authoredDetailH = Math.max(1, Math.round(panel.height * 0.28));
      const authoredFits = blockOf('title', messageText, 'message') <= authoredMessageH
        && (!hasDetail || blockOf('body', detailText, 'detail') <= authoredDetailH);

      let messageStyle: FittedTextStyle = 'title';
      let detailStyle: FittedTextStyle = 'body';
      let messageY = authoredMessageY;
      let messageH = authoredMessageH;
      let detailY = authoredDetailY;
      let detailH = authoredDetailH;
      let showDetail = hasDetail;

      if (!authoredFits) {
        const gap = Math.max(4, Math.round(panel.height * 0.04));
        const bottomLimit = panel.y + panel.height - Math.max(4, Math.round(panel.height * 0.05));
        const available = Math.max(1, bottomLimit - authoredMessageY);
        const pairs: ReadonlyArray<readonly [FittedTextStyle, FittedTextStyle]> = hasDetail
          ? [['title', 'body'], ['title', 'caption'], ['label', 'caption'], ['caption', 'caption']]
          : [['title', 'body'], ['label', 'body'], ['caption', 'body']];
        let chosen: readonly [FittedTextStyle, FittedTextStyle] | undefined;
        for (const pair of pairs) {
          const messageBlock = blockOf(pair[0], messageText, 'message');
          const detailBlock = hasDetail
            ? gap + blockOf(pair[1], detailText, 'detail')
            : 0;
          if (messageBlock + detailBlock <= available) {
            chosen = pair;
            break;
          }
        }
        if (chosen === undefined) {
          // Even the smallest pair cannot hold both lines: keep the primary
          // message rather than clipping both.
          const messageOnly = blockOf('caption', messageText, 'message');
          if (hasDetail && messageOnly <= available) showDetail = false;
          chosen = ['caption', 'caption'];
        }
        const [nextMessageStyle, nextDetailStyle] = chosen;
        messageStyle = nextMessageStyle;
        detailStyle = nextDetailStyle;
        const messageBlock = blockOf(messageStyle, messageText, 'message');
        const detailBlock = showDetail ? blockOf(detailStyle, detailText, 'detail') : 0;
        messageY = authoredMessageY;
        if (showDetail) {
          messageH = Math.max(messageBlock, available - gap - detailBlock);
          detailY = messageY + messageH + gap;
          detailH = detailBlock;
        } else {
          messageH = Math.max(messageBlock, available);
        }
      }

      return n({
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('plate', rectPoints(panel.x + depth, panel.y + depth, panel.width, panel.height), {
            fill: 'muted', closed: true,
          }),
          path('panel', rectPoints(panel.x, panel.y, panel.width, panel.height), {
            fill: 'surface', stroke: 'accent', strokeWidth: 'regular', closed: true,
          }),
          path('bar', [
            { x: panel.x + pad, y: panel.y + pad },
            { x: panel.x + pad - 2, y: panel.y + panel.height - pad },
          ], { stroke: 'accent', strokeWidth: 'bold' }),
          boxText('message', messageText, messageStyle, 'title', {
            x: contentX,
            y: messageY,
            width: contentW,
            height: Math.max(1, messageH),
          }),
          ...(showDetail
            ? [boxText('detail', detailText, detailStyle, 'label', {
              x: contentX,
              y: detailY,
              width: contentW,
              height: Math.max(1, detailH),
            }, { fill: 'muted' })]
            : []),
        ],
        motions: [
          { id: 'plate-in', preset: 'fade-in', target: 'plate' },
          { id: 'panel-in', preset: 'pop-in', target: ['panel', 'bar'] },
          { id: 'message-in', preset: 'fade-in', target: 'message' },
        ],
        timeline: timelineFor(75),
      });
    },
  };
}

export function summaryDefinition(): NodeDefinition {
  return {
    name: 'summary',
    version: '3',
    measurementFeedback: true,
    description: 'Hand-drawn closing note with a title and one to five takeaway rows.',
    accepts: { elements: ['path', 'text'], relations: [], motions: ['fade-in', 'stagger-in', 'pop-in'], instances: false },
    inputs: {
      properties: {
        title: { type: 'string', required: true },
        points: { type: 'array', required: true, items: { type: 'string', maxLength: 40 }, minItems: 1, maxItems: 5 },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport, measurements }) => {
      const points = stringArray(inputs.points);
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const depth = Math.max(6, Math.round(height * 0.016));
      const panelWidth = Math.round(width * 0.84);
      const panelHeight = Math.round(height * 0.78);
      const panel = {
        x: Math.round((width - panelWidth - depth) / 2),
        y: Math.round((height - panelHeight - depth) / 2),
        width: panelWidth,
        height: panelHeight,
      };
      const pad = Math.round(Math.min(width, height) * 0.055);
      const titleH = Math.max(
        Math.round(panel.height * 0.16),
        Math.ceil(measurements?.title?.height ?? 0),
      );
      const rowsTop = panel.y + pad + titleH + 14;
      const rowsH = Math.max(1, panel.y + panel.height - pad - rowsTop);
      const measuredRows = points.map((_, index) => Math.ceil(measurements?.[`point-${index + 1}`]?.height ?? 0));
      const rowH = Math.max(
        1,
        Math.floor(rowsH / Math.max(1, points.length)),
        ...measuredRows.map((height) => height + 4),
      );
      const rows: ChildIntent[] = [];
      points.forEach((point, index) => {
        const y = rowsTop + index * rowH;
        rows.push(path(`mark-${index + 1}`, [
          { x: panel.x + pad, y: y + Math.round(rowH * 0.52) },
          { x: panel.x + pad + 14, y: y + Math.round(rowH * 0.52) },
        ], { stroke: 'accent', strokeWidth: 'bold' }));
        rows.push(boxText(`point-${index + 1}`, point, 'body', 'data', {
          x: panel.x + pad + 26,
          y,
          width: Math.max(1, panel.x + panel.width - pad - (panel.x + pad + 26)),
          height: Math.max(12, Math.min(rowH, Math.round(rowH * 0.72), measuredRows[index] ?? 0)),
        }));
      });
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
          boxText('title', String(inputs.title), 'title', 'title', {
            x: panel.x + pad, y: panel.y + pad, width: Math.max(1, panel.width - pad * 2), height: titleH,
          }),
          path('title-underline', [
            { x: panel.x + pad, y: panel.y + pad + titleH + 4 },
            { x: panel.x + pad + Math.round(panel.width * 0.26), y: panel.y + pad + titleH },
          ], { stroke: 'accent', strokeWidth: 'hairline' }),
          ...rows,
        ],
        motions: [
          { id: 'plate-in', preset: 'fade-in', target: 'plate' },
          { id: 'panel-in', preset: 'pop-in', target: 'panel' },
          { id: 'title-in', preset: 'pop-in', target: 'title' },
          { id: 'points-in', preset: 'stagger-in', target: points.map((_, index) => `point-${index + 1}`) },
        ],
        timeline: timelineFor(120),
      });
    },
  };
}

export function lowerThirdDefinition(): NodeDefinition {
  return {
    name: 'lower-third',
    version: '2',
    description: 'Hand-drawn name/role lower-third note with an ink rail.',
    accepts: { elements: ['path', 'text'], relations: [], motions: ['slide-in', 'fade-in'], instances: false },
    inputs: {
      properties: {
        name: { type: 'string', required: true },
        role: { type: 'string' },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const pad = Math.round(Math.min(width, height) * 0.06);
      const depth = Math.max(5, Math.round(height * 0.025));
      const panelW = Math.round(width * 0.44);
      const panelH = Math.round(height * 0.18);
      const panel = { x: pad, y: height - pad - panelH, width: panelW, height: panelH };
      const railX = panel.x + 14;
      const nameH = Math.round(panel.height * 0.48);
      return n({
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children: [
          path('plate', rectPoints(panel.x + depth, panel.y + depth, panel.width, panel.height), {
            fill: 'muted', closed: true,
          }),
          path('panel', rectPoints(panel.x, panel.y, panel.width, panel.height), {
            fill: 'surface', stroke: 'accent', strokeWidth: 'regular', closed: true,
          }),
          path('rail', [
            { x: railX, y: panel.y + 10 },
            { x: railX - 2, y: panel.y + panel.height - 10 },
          ], { stroke: 'accent', strokeWidth: 'bold' }),
          boxText('name', String(inputs.name), 'title', 'title', {
            x: railX + 14, y: panel.y + 8, width: Math.max(1, panel.width - (railX - panel.x) - 28), height: nameH,
          }),
          ...(typeof inputs.role === 'string'
            ? [boxText('role', inputs.role, 'caption', 'label', {
              x: railX + 14, y: panel.y + 8 + nameH + 2, width: Math.max(1, panel.width - (railX - panel.x) - 28), height: Math.round(panel.height * 0.34),
            }, { fill: 'muted' })]
            : []),
        ],
        motions: [
          { id: 'plate-in', preset: 'fade-in', target: ['plate', 'panel', 'rail'] },
          { id: 'name-in', preset: 'fade-in', target: 'name' },
        ],
        timeline: timelineFor(60),
      });
    },
  };
}

export function bulletListDefinition(): NodeDefinition {
  return {
    name: 'bullet-list',
    version: '2',
    description: 'Hand-drawn bullet note with one ink dash per line.',
    accepts: { elements: ['path', 'text'], relations: [], motions: ['stagger-in', 'fade-in', 'pop-in'], instances: false },
    inputs: {
      properties: {
        items: { type: 'array', required: true, items: { type: 'string', maxLength: 48 }, minItems: 1, maxItems: 8 },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const items = stringArray(inputs.items);
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const depth = Math.max(5, Math.round(height * 0.025));
      const panelWidth = Math.round(width * 0.84);
      const panelHeight = Math.round(height * 0.80);
      const panel = {
        x: Math.round((width - panelWidth - depth) / 2),
        y: Math.round((height - panelHeight - depth) / 2),
        width: panelWidth,
        height: panelHeight,
      };
      const pad = Math.round(Math.min(width, height) * 0.055);
      const rowsTop = panel.y + pad + 20;
      const rowsH = Math.max(1, panel.y + panel.height - pad - rowsTop);
      const rowH = Math.max(1, Math.floor(rowsH / Math.max(1, items.length)));
      const rows: ChildIntent[] = [];
      items.forEach((item, index) => {
        const y = rowsTop + index * rowH;
        rows.push(path(`dash-${index + 1}`, [
          { x: panel.x + pad, y: y + Math.round(rowH * 0.5) },
          { x: panel.x + pad + 14, y: y + Math.round(rowH * 0.5) - 1 },
        ], { stroke: 'accent', strokeWidth: 'bold' }));
        rows.push(boxText(`item-${index + 1}`, item, 'body', 'data', {
          x: panel.x + pad + 26,
          y,
          width: Math.max(1, panel.x + panel.width - pad - (panel.x + pad + 26)),
          height: Math.max(12, Math.round(rowH * 0.72)),
        }));
      });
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
          path('top-rule', [
            { x: panel.x + pad, y: panel.y + pad - 4 },
            { x: panel.x + pad + Math.round(panel.width * 0.26), y: panel.y + pad - 8 },
          ], { stroke: 'accent', strokeWidth: 'bold' }),
          ...rows,
        ],
        motions: [
          { id: 'plate-in', preset: 'fade-in', target: 'plate' },
          { id: 'panel-in', preset: 'pop-in', target: 'panel' },
          { id: 'items-in', preset: 'stagger-in', target: items.map((_, index) => `item-${index + 1}`) },
        ],
        timeline: timelineFor(90),
      });
    },
  };
}

export function numberedStepsDefinition(): NodeDefinition {
  return {
    name: 'numbered-steps',
    version: '2',
    description: 'Hand-drawn numbered step cards with named step events.',
    accepts: { elements: ['path', 'text'], relations: [], motions: ['fade-in', 'stagger-in', 'slide-in'], instances: false },
    inputs: {
      properties: {
        steps: { type: 'array', required: true, items: { type: 'string', maxLength: 32 }, minItems: 2, maxItems: 5 },
      },
      additionalProperties: false,
    },
    boundary: { anchors: BOUNDARY.anchors, events: STEP_EVENTS, eventPatterns: ['step.*'] },
    template: ({ instanceId, inputs, viewport }) => {
      const steps = stringArray(inputs.steps);
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const stepFrames = 30;
      const total = Math.max(60, steps.length * stepFrames);
      const windows = steps.map((_, index) => ({
        id: `step.${['one', 'two', 'three', 'four', 'five'][index]}`,
        from: index * stepFrames,
        until: (index + 1) * stepFrames,
      }));
      const landscape = width >= height;
      const pad = Math.round(Math.min(width, height) * 0.06);
      const gap = Math.round(Math.min(width, height) * 0.035);
      const cardW = landscape
        ? Math.round((width - pad * 2 - gap * (steps.length - 1)) / steps.length)
        : Math.round(width * 0.80);
      const cardH = landscape
        ? Math.round(height * 0.42)
        : Math.round((height - pad * 2 - gap * (steps.length - 1)) / steps.length);
      const children: ChildIntent[] = [];
      steps.forEach((step, index) => {
        const x = landscape
          ? pad + index * (cardW + gap)
          : Math.round((width - cardW) / 2);
        const y = landscape
          ? Math.round((height - cardH) / 2)
          : pad + index * (cardH + gap);
        children.push(path(`step-${index + 1}-card`, rectPoints(x, y, cardW, cardH), {
          fill: 'surface', stroke: 'accent', strokeWidth: 'regular', closed: true,
        }));
        children.push(path(`step-${index + 1}-mark`, [
          { x: x + 14, y: y + 14 },
          { x: x + 14, y: y + Math.min(50, cardH - 14) },
        ], { stroke: 'accent', strokeWidth: 'bold' }));
        children.push(boxText(`step-${index + 1}-label`, `${index + 1}  ${step}`, 'label', 'data', {
          x: x + 26,
          y: y + 12,
          width: Math.max(1, cardW - 38),
          height: Math.max(20, cardH - 24),
        }));
      });
      return n({
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free', padding: 0 },
        children,
        motions: steps.flatMap((_, index) => [
          { id: `step-${index + 1}-card-in`, preset: 'fade-in' as const, target: `step-${index + 1}-card`, window: windows[index]?.id as string },
          { id: `step-${index + 1}-label-in`, preset: 'fade-in' as const, target: `step-${index + 1}-label`, window: windows[index]?.id as string },
        ]),
        timeline: timelineFor(total, windows),
      });
    },
  };
}

export function codeBlockDefinition(): NodeDefinition {
  return {
    name: 'code-block',
    version: '2',
    description: 'Hand-drawn read-only code note; no code execution.',
    accepts: { elements: ['path', 'text'], relations: [], motions: ['fade-in', 'slide-in', 'pop-in'], instances: false },
    inputs: {
      properties: {
        code: { type: 'string', required: true },
        language: { type: 'string' },
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const depth = Math.max(5, Math.round(height * 0.025));
      const panelWidth = Math.round(width * 0.86);
      const panelHeight = Math.round(height * 0.78);
      const panel = {
        x: Math.round((width - panelWidth - depth) / 2),
        y: Math.round((height - panelHeight - depth) / 2),
        width: panelWidth,
        height: panelHeight,
      };
      const pad = Math.round(Math.min(width, height) * 0.05);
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
          path('code-rule', [
            { x: panel.x + pad, y: panel.y + pad + 22 },
            { x: panel.x + pad + Math.round(panel.width * 0.24), y: panel.y + pad + 18 },
          ], { stroke: 'accent', strokeWidth: 'hairline' }),
          ...(typeof inputs.language === 'string'
            ? [boxText('language', inputs.language, 'caption', 'label', {
              x: panel.x + pad, y: panel.y + pad - 2, width: Math.max(1, panel.width - pad * 2), height: Math.round(panel.height * 0.10),
            }, { fill: 'accent' })]
            : []),
          boxText('code', String(inputs.code), 'caption', 'data', {
            x: panel.x + pad,
            y: panel.y + pad + Math.max(34, Math.round(panel.height * 0.10)) + 8,
            width: Math.max(1, panel.width - pad * 2),
            height: Math.max(1, panel.height - pad * 2 - Math.max(34, Math.round(panel.height * 0.10)) - 8),
          }),
        ],
        motions: [
          { id: 'plate-in', preset: 'fade-in', target: 'plate' },
          { id: 'panel-in', preset: 'pop-in', target: 'panel' },
          { id: 'code-in', preset: 'fade-in', target: 'code' },
        ],
        timeline: timelineFor(90),
      });
    },
  };
}
