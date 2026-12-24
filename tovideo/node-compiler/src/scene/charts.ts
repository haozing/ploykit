import type { ChildIntent, NodeIntent, PathIntent } from '../contract/intent.js';
import type { JsonValue } from '../contract/json.js';
import type { SpatialPoint } from '../contract/spatial.js';
import type { Paint, TextStyleName, TextStyleRole } from '../contract/style.js';
import { COLOR_TOKENS } from '../contract/vocabulary.js';
import { INTENT_SPEC_VERSION } from '../contract/version.js';
import type { NodeDefinition } from './definitions.js';

/** Shared chart padding; every chart keeps this much room on all four sides. */
const CHART_PADDING = 8;
/**
 * Band reserved above the plot for value labels and below it for category
 * labels: one line of the REFERENCE caption (18px, the hand-drawn styles). A
 * larger caption takes a taller band — see `captionMetrics`.
 */
const LABEL_BAND = 24;
/** The caption em the label band and the per-character reservation were tuned for. */
const REFERENCE_CAPTION_EM = 18;
/** Chart entrance animations always finish on this frame. */
const CHART_END_FRAME = 24;

/** Domain error carrying a stable diagnostic code; the compiler preserves it. */
function chartError(code: string, message: string): Error {
  return Object.assign(new Error(message), { code });
}

function numberArray(value: JsonValue | undefined): number[] {
  return Array.isArray(value) ? (value as number[]) : [];
}

function stringArray(value: JsonValue | undefined): string[] | undefined {
  return Array.isArray(value) ? (value as string[]) : undefined;
}

type TemplateTextStyles = Readonly<Record<TextStyleName, TextStyleRole>>;

/**
 * The caption the chart labels with, as the style resolves it. The bands and
 * the per-character reservation were tuned for an 18px caption (the hand-drawn
 * styles): that is the REFERENCE, kept for every caption up to it so nothing
 * compiled before changes. A larger caption — the style's own roles, or the
 * host's type scale on a 1080p canvas — takes a band that holds its whole line
 * box and reserves its own em per character; a caption left at the old numbers
 * is clipped by the band and wraps inside the bar.
 */
function captionMetrics(textStyles: TemplateTextStyles | undefined): { em: number; band: number } {
  const caption = textStyles?.caption;
  if (caption === undefined || caption.fontSize <= REFERENCE_CAPTION_EM) {
    return { em: REFERENCE_CAPTION_EM, band: LABEL_BAND };
  }
  return { em: caption.fontSize, band: Math.ceil(caption.fontSize * caption.lineHeight) };
}

/**
 * Category labels get exactly one line in the label band. A wide bar does
 * not make a long label safe: a second line would be clipped by the band
 * regardless of bar width. Reserve one caption em per character and ellipsize
 * before wrapping can happen.
 */
function fitCategoryLabel(label: string, barWidth: number, em: number): string {
  const maxChars = Math.max(1, Math.floor(barWidth / em));
  const chars = [...label];
  if (chars.length <= maxChars) return label;
  if (maxChars === 1) return '…';
  return `${chars.slice(0, maxChars - 1).join('')}…`;
}

/**
 * `bar-chart@2`: a black-box bar chart drawn inside the parent-allocated
 * viewport. Bars are plain rects so every backend that already supports the
 * primitive vocabulary can render it; labels are caption texts. The template
 * is a pure function of inputs plus viewport, never of the clock or randomness.
 */
export function barChartDefinition(): NodeDefinition {
  return {
    name: 'bar-chart',
    version: '2',
    description: 'Vertical bar chart with optional value and category labels; narrow bars truncate category labels.',
    accepts: {
      elements: ['rect', 'text'],
      relations: [],
      motions: ['fade-in'],
      instances: false,
      groups: false,
    },
    inputs: {
      properties: {
        values: {
          type: 'array',
          required: true,
          items: { type: 'number', minimum: 0 },
          minItems: 1,
          maxItems: 24,
          description: 'Bar magnitudes in draw order.',
        },
        labels: {
          type: 'array',
          items: { type: 'string', maxLength: 16 },
          maxItems: 24,
          description: 'Optional category label per value, in the same order.',
        },
        accent: {
          type: 'string',
          enum: [...COLOR_TOKENS],
          description: 'Paint token for the bars; defaults to "accent".',
        },
        showValues: {
          type: 'boolean',
          description: 'Draw the numeric value above each bar.',
        },
      },
      additionalProperties: false,
    },
    boundary: {
      anchors: ['left', 'right', 'top', 'bottom', 'center'],
      events: ['enter'],
    },
    template: ({ instanceId, inputs, viewport, textStyles }) => {
      const values = numberArray(inputs.values);
      const labels = stringArray(inputs.labels);
      const showValues = inputs.showValues === true;
      const accent = (typeof inputs.accent === 'string' ? inputs.accent : 'accent') as Paint;
      // Both label bands hold one caption line: they follow the caption the
      // style resolves, never an em the template assumes.
      const caption = captionMetrics(textStyles);

      if (values.length === 0) {
        throw chartError('DEFINITION_INPUT_ARITY', 'bar-chart requires at least one value.');
      }

      const labelBand = labels !== undefined ? caption.band : 0;
      const valueBand = showValues ? caption.band : 0;
      const plot = {
        x: CHART_PADDING,
        y: CHART_PADDING + valueBand,
        width: viewport.width - CHART_PADDING * 2,
        height: viewport.height - CHART_PADDING * 2 - valueBand - labelBand,
      };
      if (plot.width < values.length || plot.height < 1) {
        throw chartError(
          'DEFINITION_VIEWPORT_TOO_SMALL',
          `bar-chart needs a plot of at least ${values.length}x1 but the instance viewport ${viewport.width}x${viewport.height} leaves ${plot.width}x${plot.height}.`,
        );
      }
      if (labels !== undefined && labels.length !== values.length) {
        throw chartError(
          'DEFINITION_INPUT_MISMATCH',
          `bar-chart received ${labels.length} labels for ${values.length} values.`,
        );
      }
      if (labels !== undefined && plot.width / values.length < 18) {
        throw chartError(
          'DEFINITION_VIEWPORT_TOO_SMALL',
          `bar-chart labels need at least 18px per bar but ${values.length} bars leave ${plot.width}px.`,
        );
      }

      const maxValue = Math.max(1, ...values);
      const barWidth = plot.width / values.length;
      const gap = Math.min(4, barWidth * 0.2);
      const bars: ChildIntent[] = [];
      const valueLabels: ChildIntent[] = [];
      const categoryLabels: ChildIntent[] = [];

      for (const [index, value] of values.entries()) {
        const height = Math.max(0.5, (value / maxValue) * plot.height);
        bars.push({
          id: `bar-${index}`,
          type: 'rect',
          frame: {
            x: plot.x + index * barWidth + gap / 2,
            y: plot.y + plot.height - height,
            width: Math.max(0.5, barWidth - gap),
            height,
          },
          fill: accent,
          role: 'data',
        });

        if (showValues) {
          valueLabels.push({
            id: `bar-value-${index}`,
            type: 'text',
            text: String(value),
            frame: {
              x: plot.x + index * barWidth,
              y: CHART_PADDING,
              width: Math.max(1, barWidth),
              height: valueBand,
            },
            textStyle: 'caption',
            align: 'center',
            role: 'label',
          });
        }

        if (labels !== undefined) {
          categoryLabels.push({
            id: `bar-label-${index}`,
            type: 'text',
            text: fitCategoryLabel(labels[index] as string, barWidth, caption.em),
            frame: {
              x: plot.x + index * barWidth,
              y: viewport.height - CHART_PADDING - labelBand,
              width: Math.max(1, barWidth),
              height: labelBand,
            },
            textStyle: 'caption',
            align: 'center',
            role: 'label',
          });
        }
      }

      const children: ChildIntent[] = [...bars, ...valueLabels, ...categoryLabels];
      return {
        specVersion: INTENT_SPEC_VERSION,
        nodeId: instanceId,
        layout: { mode: 'free' },
        children,
        motions: [{ id: 'in', preset: 'fade-in', target: children.map((child) => child.id) }],
        timeline: { end: CHART_END_FRAME },
      };
    },
  };
}

/**
 * `sparkline@1`: one polyline across the allocated viewport. It deliberately
 * exposes no axes, ticks or labels; callers compose a chart from primitives when
 * they need more. Y is inverted so larger values sit higher on screen.
 */
export function sparklineDefinition(): NodeDefinition {
  return {
    name: 'sparkline',
    version: '1',
    description: 'Single polyline trend line inside its instance viewport.',
    accepts: {
      elements: ['path'],
      relations: [],
      motions: ['fade-in'],
      instances: false,
      groups: false,
    },
    inputs: {
      properties: {
        values: {
          type: 'array',
          required: true,
          items: { type: 'number', minimum: -1e6, maximum: 1e6 },
          minItems: 2,
          maxItems: 64,
          description: 'Trend samples in x order.',
        },
        color: {
          type: 'string',
          enum: [...COLOR_TOKENS],
          description: 'Stroke token for the line; defaults to "accent".',
        },
      },
      additionalProperties: false,
    },
    boundary: {
      anchors: ['left', 'right', 'top', 'bottom', 'center'],
      events: ['enter'],
    },
    template: ({ instanceId, inputs, viewport }) => {
      const values = numberArray(inputs.values);
      const color = (typeof inputs.color === 'string' ? inputs.color : 'accent') as Paint;

      if (values.length < 2) {
        throw chartError('DEFINITION_INPUT_ARITY', 'sparkline requires at least two values.');
      }

      const width = viewport.width - CHART_PADDING * 2;
      const height = viewport.height - CHART_PADDING * 2;
      if (width < values.length - 1 || height < 1) {
        throw chartError(
          'DEFINITION_VIEWPORT_TOO_SMALL',
          `sparkline needs a plot of at least ${values.length - 1}x1 but the instance viewport ${viewport.width}x${viewport.height} leaves ${width}x${height}.`,
        );
      }

      const minValue = Math.min(...values);
      const maxValue = Math.max(...values);
      const span = maxValue - minValue;
      const step = width / (values.length - 1);
      const points: SpatialPoint[] = values.map((value, index) => ({
        x: CHART_PADDING + index * step,
        y: span === 0
          ? CHART_PADDING + height / 2
          : CHART_PADDING + height - ((value - minValue) / span) * height,
      }));

      const path: PathIntent = {
        id: 'sparkline',
        type: 'path',
        points,
        closed: false,
        stroke: color,
        strokeWidth: 2,
        role: 'data',
      };

      return {
        specVersion: INTENT_SPEC_VERSION,
        nodeId: instanceId,
        layout: { mode: 'free' },
        children: [path],
        motions: [{ id: 'in', preset: 'fade-in', target: ['sparkline'] }],
        timeline: { end: CHART_END_FRAME },
      } satisfies NodeIntent;
    },
  };
}
