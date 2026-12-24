import type { ChildIntent, NodeIntent } from 'semantic-node-compiler';
import type { NodeDefinition } from 'semantic-node-compiler/algorithms';

import { blockHeight, type TemplateTextStyles, type TextStyle } from './fit.js';
import { path, rectPoints } from './sketch.js';
import { readTone, TONE_STROKE, toneInputProperty } from './tone.js';

const BOUNDARY = {
  anchors: ['left', 'right', 'top', 'bottom', 'center'],
  events: ['enter', 'complete'],
};

function n(intent: unknown): NodeIntent {
  return intent as NodeIntent;
}

function required(inputs: Record<string, unknown>, key: string, code: string): string {
  const value = inputs[key];
  if (typeof value !== 'string' || value.trim().length === 0) {
    throw Object.assign(new Error(`knowledge component requires "${key}".`), { code });
  }
  return value;
}

function optional(inputs: Record<string, unknown>, key: string): string | undefined {
  const value = inputs[key];
  return typeof value === 'string' && value.trim().length > 0 ? value : undefined;
}

function stringArray(value: unknown): string[] {
  return Array.isArray(value) ? value.filter((item): item is string => typeof item === 'string') : [];
}

function text(
  id: string,
  value: string,
  textStyle: 'display' | 'title' | 'body' | 'label' | 'caption',
  role: 'title' | 'label' | 'data',
  frame: { x: number; y: number; width: number; height: number },
  align: 'left' | 'center' = 'left',
  fill?: 'muted' | 'accent' | 'text',
): ChildIntent {
  return {
    id,
    type: 'text',
    text: value,
    textStyle,
    role,
    align,
    frame,
    ...(fill !== undefined ? { fill } : {}),
  };
}

function notePanel(
  width: number,
  height: number,
  widthRatio: number,
  heightRatio: number,
) {
  const depth = Math.max(6, Math.round(height * 0.016));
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

/**
 * The re-fitted geometry of a note card whose reference bands truncated their
 * text (the compiler's truncation feedback hands back what the first pass
 * measured). A band only grows — to the block its text really needs — and the
 * roles step down (`display → title → body` for the question, `body → caption`
 * for the context) only when the card cannot hold the larger pair. The
 * overflow contract stays `reject`: when not even the smallest pair fits, it
 * is laid out inside the room the card has and the compiler refuses the text
 * that does not fit — as it refused the reference layout.
 */
function fitNote(
  panel: { x: number; y: number; width: number; height: number },
  pad: number,
  contentW: number,
  copy: { kicker?: string; question: string; context?: string },
  measurements: Readonly<Record<string, { fontSize: number; height: number }>>,
  textStyles: TemplateTextStyles | undefined,
  bands: { kicker: number; question: number; context: number },
): { kickerH: number; questionStyle: TextStyle; contextStyle: TextStyle; questionH: number; contextH: number } {
  const innerTop = panel.y + pad;
  const innerBottom = panel.y + panel.height - pad;
  // Room for the underline between the question and the context block.
  const afterQuestion = Math.max(12, Math.round(panel.height * 0.02));
  const heightOf = (style: TextStyle, value: string, id: string): number =>
    blockHeight(textStyles, measurements, style, value, contentW, id);
  const kickerH = copy.kicker !== undefined
    ? Math.max(bands.kicker, heightOf('caption', copy.kicker, 'kicker'))
    : 0;
  const questionY = innerTop + (copy.kicker !== undefined ? kickerH + 8 : 0);

  for (const questionStyle of ['display', 'title', 'body'] as const) {
    const questionH = Math.max(bands.question, heightOf(questionStyle, copy.question, 'question'));
    for (const contextStyle of ['body', 'caption'] as const) {
      const contextH = copy.context !== undefined
        ? Math.max(bands.context, heightOf(contextStyle, copy.context, 'context'))
        : 0;
      const contextTop = copy.context !== undefined ? innerBottom - contextH : innerBottom;
      const clears = questionY + questionH + (copy.context !== undefined ? afterQuestion : 0) <= contextTop;
      if (clears) return { kickerH, questionStyle, contextStyle, questionH, contextH };
    }
  }
  // Not even the smallest pair clears the card. Lay that pair out inside the
  // room the card actually has, so what the compiler reports is the TEXT that
  // does not fit (TEXT_TRUNCATED, the declared reject) — never a frame pushed
  // out of the viewport, which would hide which copy overflowed.
  const contextH = copy.context !== undefined ? bands.context : 0;
  const room = innerBottom - contextH - (copy.context !== undefined ? afterQuestion : 0) - questionY;
  return {
    kickerH,
    questionStyle: 'body',
    contextStyle: 'caption',
    questionH: Math.max(1, Math.min(heightOf('body', copy.question, 'question'), room)),
    contextH,
  };
}

/**
 * `question-hook@2`: hand-drawn opening note. A rough paper card, an ink rail
 * and one display question; the composition stays readable in one glance.
 *
 * The bands are proportional (kicker 10%, question 46%, context 14% of the
 * card). Text that fits them compiles to exactly that layout; text that does
 * not — a longer copy, or the same copy under a larger type scale — is re-fitted
 * from the measured blocks on the truncation retry (`fitNote`).
 */
export function questionHookDefinition(): NodeDefinition {
  return {
    name: 'question-hook',
    version: '2',
    description: 'Opening question on a hand-drawn paper note with an ink rail.',
    component: {
      category: 'narrative',
      variants: { tones: ['default', 'accent'], densities: ['normal', 'comfortable'], orientations: ['auto', 'horizontal', 'vertical'], states: [] },
      constraints: { minViewport: { width: 320, height: 180 }, emptyInput: 'reject', overflow: 'reject' },
    },
    accepts: { elements: ['path', 'text'], relations: [], motions: ['fade-in', 'slide-in', 'pop-in'], instances: false },
    inputs: {
      properties: {
        question: { type: 'string', required: true },
        kicker: { type: 'string' },
        context: { type: 'string' },
        tone: toneInputProperty(),
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport, measurements, textStyles }) => {
      const question = required(inputs, 'question', 'QUESTION_HOOK_EMPTY_QUESTION');
      const kicker = optional(inputs, 'kicker');
      const context = optional(inputs, 'context');
      const tone = readTone(inputs, 'accent');
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const { depth, panel } = notePanel(width, height, 0.84, 0.74);
      const pad = Math.round(Math.min(width, height) * 0.06);
      const railX = panel.x + pad;
      const contentX = railX + Math.round(Math.min(width, height) * 0.05);
      const contentW = Math.max(1, panel.x + panel.width - pad - contentX);
      const kickerBand = Math.round(panel.height * 0.10);
      const questionBand = Math.max(1, Math.round(panel.height * 0.46));
      const contextBand = Math.round(panel.height * 0.14);
      // `measurements` is present only on the retry after the reference bands
      // truncated: that is the one case the card is re-fitted.
      const fitted = measurements === undefined ? undefined : fitNote(
        panel, pad, contentW,
        { ...(kicker !== undefined ? { kicker } : {}), question, ...(context !== undefined ? { context } : {}) },
        measurements, textStyles,
        { kicker: kickerBand, question: questionBand, context: contextBand },
      );
      const kickerH = kicker !== undefined ? (fitted?.kickerH ?? kickerBand) : 0;
      const contextH = context !== undefined ? (fitted?.contextH ?? contextBand) : 0;
      const questionY = panel.y + pad + (kicker !== undefined ? kickerH + 8 : 0);
      const questionH = fitted?.questionH ?? questionBand;
      const underlineY = questionY + questionH + 2;
      const contextY = panel.y + panel.height - pad - contextH;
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
          path('rail', [
            { x: railX, y: panel.y + pad + 6 },
            { x: railX - 3, y: panel.y + panel.height - pad - 8 },
          ], { stroke: TONE_STROKE[tone], strokeWidth: 'bold' }),
          ...(kicker !== undefined
            ? [text('kicker', kicker, 'caption', 'label', {
              x: contentX, y: panel.y + pad - 2, width: contentW, height: kickerH,
            }, 'left', 'accent')]
            : []),
          text('question', question, fitted?.questionStyle ?? 'display', 'title', {
            x: contentX, y: questionY, width: contentW, height: questionH,
          }),
          path('question-underline', [
            { x: contentX, y: underlineY },
            { x: contentX + Math.round(contentW * 0.30), y: underlineY - 4 },
          ], { stroke: TONE_STROKE[tone], strokeWidth: 'hairline' }),
          ...(context !== undefined
            ? [text('context', context, fitted?.contextStyle ?? 'body', 'label', {
              x: contentX, y: contextY, width: contentW, height: contextH,
            }, 'left', 'muted')]
            : []),
        ],
        motions: [
          { id: 'plate-in', preset: 'fade-in', target: 'plate' },
          { id: 'panel-in', preset: 'pop-in', target: ['panel', 'rail'] },
          // The underline rides with the question: an element no motion names
          // is visible from frame 0, i.e. before its own card fades in
          // (caught on the motion strip in the 2026-12-05 type-scale review).
          { id: 'question-in', preset: 'slide-in', target: ['question', 'question-underline', ...(kicker !== undefined ? ['kicker'] : [])] },
          ...(context !== undefined ? [{ id: 'context-in', preset: 'fade-in', target: 'context' }] : []),
        ],
        timeline: { windows: [{ id: 'complete', from: 0, until: 90 }], end: 90 },
      });
    },
  };
}

/**
 * `concept-card@2`: a hand-drawn definition note. Term, one paragraph, and an
 * optional example marked by a small ink rule instead of a boxed chip.
 */
export function conceptCardDefinition(): NodeDefinition {
  return {
    name: 'concept-card',
    version: '2',
    description: 'A term and definition on a hand-drawn note, with an optional ink-ruled example.',
    component: {
      category: 'narrative',
      variants: { tones: ['default', 'accent', 'muted'], densities: ['compact', 'normal'], orientations: ['auto', 'horizontal', 'vertical'], states: [] },
      constraints: { minViewport: { width: 320, height: 180 }, emptyInput: 'reject', overflow: 'reject' },
    },
    accepts: { elements: ['path', 'text'], relations: [], motions: ['fade-in', 'pop-in', 'stagger-in'], instances: false },
    inputs: {
      properties: {
        term: { type: 'string', required: true },
        definition: { type: 'string', required: true },
        example: { type: 'string' },
        tone: toneInputProperty(),
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    template: ({ instanceId, inputs, viewport }) => {
      const term = required(inputs, 'term', 'CONCEPT_CARD_EMPTY_TERM');
      const definition = required(inputs, 'definition', 'CONCEPT_CARD_EMPTY_DEFINITION');
      const example = optional(inputs, 'example');
      const tone = readTone(inputs, 'accent');
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const { depth, panel } = notePanel(width, height, 0.84, 0.78);
      const pad = Math.round(Math.min(width, height) * 0.06);
      const termH = Math.round(panel.height * 0.18);
      const exampleH = example !== undefined ? Math.round(panel.height * 0.14) : 0;
      const definitionY = panel.y + pad + termH + 18;
      const definitionH = Math.max(
        1,
        panel.y + panel.height - pad - (example !== undefined ? exampleH + 18 : 0) - definitionY,
      );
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
          path('band', [
            { x: panel.x + pad, y: panel.y + pad + termH + 4 },
            { x: panel.x + pad + Math.round(panel.width * 0.24), y: panel.y + pad + termH },
          ], { stroke: TONE_STROKE[tone], strokeWidth: 'bold' }),
          text('term', term, 'title', 'title', {
            x: panel.x + pad, y: panel.y + pad, width: Math.max(1, panel.width - pad * 2), height: termH,
          }),
          text('definition', definition, 'body', 'label', {
            x: panel.x + pad,
            y: definitionY,
            width: Math.max(1, panel.width - pad * 2),
            height: definitionH,
          }, 'left', 'muted'),
          ...(example !== undefined
            ? [
              path('example-chip', [
                { x: panel.x + pad, y: panel.y + panel.height - pad - exampleH },
                { x: panel.x + pad - 2, y: panel.y + panel.height - pad - 4 },
              ], { stroke: TONE_STROKE[tone], strokeWidth: 'regular' }),
              text('example', example, 'label', 'data', {
                x: panel.x + pad + 14,
                y: panel.y + panel.height - pad - exampleH + Math.round(exampleH * 0.16),
                width: Math.max(1, panel.width - pad * 2 - 16),
                height: Math.round(exampleH * 0.68),
              }, 'left', 'muted'),
            ]
            : []),
        ],
        motions: [
          { id: 'plate-in', preset: 'fade-in', target: 'plate' },
          { id: 'panel-in', preset: 'pop-in', target: ['panel', 'band'] },
          { id: 'term-in', preset: 'fade-in', target: 'term' },
          { id: 'definition-in', preset: 'fade-in', target: 'definition' },
          ...(example !== undefined ? [{ id: 'example-in', preset: 'stagger-in', target: ['example-chip', 'example'] }] : []),
        ],
        timeline: { windows: [{ id: 'complete', from: 0, until: 105 }], end: 105 },
      });
    },
  };
}

/**
 * `claim-evidence@2`: a hand-drawn claim note with ink check marks and an
 * optional source line. The check marks are paths, not an icon font.
 */
export function claimEvidenceDefinition(): NodeDefinition {
  return {
    name: 'claim-evidence',
    version: '2',
    description: 'A claim and one to four evidence rows with hand-drawn ink checks.',
    component: {
      category: 'narrative',
      variants: { tones: ['default', 'accent'], densities: ['compact', 'normal'], orientations: ['auto', 'horizontal', 'vertical'], states: ['collapsed', 'expanded'] },
      constraints: { minViewport: { width: 320, height: 200 }, maxInputItems: 4, emptyInput: 'reject', overflow: 'reject' },
    },
    accepts: { elements: ['path', 'text'], relations: [], motions: ['fade-in', 'slide-in', 'stagger-in', 'pop-in'], instances: false },
    inputs: {
      properties: {
        claim: { type: 'string', required: true },
        evidence: { type: 'array', required: true, items: { type: 'string', maxLength: 60 }, minItems: 1, maxItems: 4 },
        source: { type: 'string' },
        tone: toneInputProperty(),
      },
      additionalProperties: false,
    },
    boundary: BOUNDARY,
    // The checks are centred on their text blocks, so the template sizes them
    // from the measured blocks of the retry pass.
    measurementFeedback: true,
    template: ({ instanceId, inputs, viewport, measurements, textStyles }) => {
      const claim = required(inputs, 'claim', 'CLAIM_EVIDENCE_EMPTY_CLAIM');
      const evidence = stringArray(inputs.evidence);
      if (evidence.length < 1) {
        throw Object.assign(new Error('claim-evidence requires at least one evidence row.'), { code: 'CLAIM_EVIDENCE_EMPTY' });
      }
      const source = optional(inputs, 'source');
      const tone = readTone(inputs, 'accent');
      const width = Math.max(1, viewport.width);
      const height = Math.max(1, viewport.height);
      const { depth, panel } = notePanel(width, height, 0.84, 0.80);
      const pad = Math.round(Math.min(width, height) * 0.055);
      const claimH = Math.round(panel.height * 0.18);
      const sourceH = source !== undefined ? Math.round(panel.height * 0.10) : 0;
      const rowsTop = panel.y + pad + claimH + 22;
      const rowsH = Math.max(1, panel.y + panel.height - pad - sourceH - rowsTop);
      const rowH = Math.max(1, Math.floor(rowsH / evidence.length));
      const checkX = panel.x + pad;
      const checkW = Math.max(16, Math.round(Math.min(width, height) * 0.04));
      const textX = checkX + checkW + 14;
      const textW = Math.max(1, panel.x + panel.width - pad - textX);
      // The check's height and vertex offsets were tuned as fractions of the
      // row (0.42 of it tall, vertices at 0.54 / 0.70 / 0.28). A row is a tall
      // proportional band, so a row-centred check landed well below a one-line
      // evidence — ~150px under it on a 1080x1920 card (2026-12-05 type-scale
      // review). The check is now centred on the TEXT block and never taller
      // than the block needs; its shape keeps the tuned proportions (k = 1 is
      // the old geometry).
      const rowCheckH = Math.max(1, Math.round(rowH * 0.42));
      const rows: ChildIntent[] = [];
      evidence.forEach((line, index) => {
        const y = rowsTop + index * rowH;
        const blockH = blockHeight(textStyles, measurements, 'body', line, textW, `evidence-${index + 1}`);
        const checkH = Math.min(rowCheckH, Math.max(16, Math.round(blockH * 1.3)));
        const centre = y + blockH / 2;
        rows.push(path(`check-${index + 1}`, [
          { x: checkX, y: Math.round(centre + checkH * 0.119) },
          { x: checkX + Math.round(checkW * 0.42), y: Math.round(centre + checkH * 0.5) },
          { x: checkX + checkW, y: Math.round(centre - checkH * 0.5) },
        ], { stroke: TONE_STROKE[tone], strokeWidth: 'bold' }));
        rows.push(text(`evidence-${index + 1}`, line, 'body', 'data', {
          x: textX,
          y,
          width: textW,
          height: Math.max(12, Math.round(rowH * 0.72)),
        }));
      });
      const sourceY = panel.y + panel.height - pad - sourceH;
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
          text('claim', claim, 'title', 'title', {
            x: panel.x + pad, y: panel.y + pad, width: Math.max(1, panel.width - pad * 2), height: claimH,
          }),
          path('claim-underline', [
            { x: panel.x + pad, y: panel.y + pad + claimH + 4 },
            { x: panel.x + pad + Math.round(panel.width * 0.30), y: panel.y + pad + claimH },
          ], { stroke: TONE_STROKE[tone], strokeWidth: 'hairline' }),
          ...rows,
          ...(source !== undefined
            ? [
              path('source-rule', [
                { x: panel.x + pad, y: sourceY - 10 },
                { x: panel.x + pad + Math.round(panel.width * 0.18), y: sourceY - 12 },
              ], { stroke: 'muted', strokeWidth: 'hairline' }),
              text('source', source, 'caption', 'label', {
                x: panel.x + pad, y: sourceY, width: Math.max(1, panel.width - pad * 2), height: sourceH,
              }, 'left', 'muted'),
            ]
            : []),
        ],
        motions: [
          { id: 'plate-in', preset: 'fade-in', target: 'plate' },
          { id: 'panel-in', preset: 'pop-in', target: 'panel' },
          // The rules ride with the text they underline: an element no motion
          // names is visible from frame 0, ahead of its card (2026-12-05
          // type-scale review, motion strips).
          { id: 'claim-in', preset: 'slide-in', target: ['claim', 'claim-underline'] },
          { id: 'rows-in', preset: 'stagger-in', target: evidence.flatMap((_, index) => [`check-${index + 1}`, `evidence-${index + 1}`]) },
          ...(source !== undefined ? [{ id: 'source-in', preset: 'fade-in', target: ['source', 'source-rule'] }] : []),
        ],
        timeline: { windows: [{ id: 'complete', from: 0, until: 120 }], end: 120 },
      });
    },
  };
}

