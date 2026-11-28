import { describe, expect, it } from 'vitest';

import type { NodeDefinition } from '../src/algorithms.js';
import { createDefaultDefinitionRegistry } from '../src/algorithms.js';
import { artifactHash } from '../src/artifacts.js';
import type { MeasuredText } from '../src/contract/measurements.js';
import { createNodeCompiler, type CompileResult, type NodeArtifact } from '../src/index.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT } from './helpers.js';

/**
 * Template measurement feedback (stage 1.1): a fixed-frame component can only
 * learn the real text metrics by compiling once. When that attempt fails on
 * `TEXT_TRUNCATED`, the compiler re-expands the same definition template with
 * the measured snapshot and compiles one more time — bounded to a single retry.
 *
 * Text: 6 CJK body glyphs (24px each) → 144px natural width on one line. The
 * first expansion gives it a 36x34 frame, so the fake wraps one glyph per line
 * (6 line boxes = 201.6px) and the frame clips the glyph box → `TEXT_TRUNCATED`.
 * The second expansion uses `naturalWidth + wrapSlack` and the measured block
 * height, which fits.
 */

const TITLE = '测量反馈模板';
const NATURAL_WIDTH = 144;
const WIDE_FRAME = { x: 16, y: 16, width: 36, height: 34 } as const;

interface TemplateCall {
  hasMeasurements: boolean;
  naturalWidth?: number;
  wrapSlack?: number;
}

interface FeedbackDefinitionOptions {
  /** Ignore the measurements and keep truncating (bounded-retry probe). */
  stubborn?: boolean;
  /** Start with a frame large enough that the first pass does not truncate. */
  roomy?: boolean;
}

function feedbackDefinition(
  name: string,
  calls: TemplateCall[],
  options: FeedbackDefinitionOptions = {},
): NodeDefinition {
  return {
    name,
    version: '1',
    description: 'Fixed-frame strip whose frame can be sized from measured text.',
    accepts: { elements: ['text'], relations: [], motions: [], instances: false },
    inputs: {
      properties: { title: { type: 'string', required: true } },
      additionalProperties: false,
    },
    boundary: {
      anchors: ['left', 'right', 'top', 'bottom', 'center'],
      events: ['enter'],
    },
    template: ({ instanceId, inputs, viewport, measurements }) => {
      const title = typeof inputs.title === 'string' ? inputs.title : '';
      const measured = measurements?.title;
      calls.push({
        hasMeasurements: measurements !== undefined,
        ...(measured?.naturalWidth !== undefined ? { naturalWidth: measured.naturalWidth } : {}),
        ...(measured?.wrapSlack !== undefined ? { wrapSlack: measured.wrapSlack } : {}),
      });
      const baseFrame = options.roomy === true
        ? { x: 16, y: 16, width: 200, height: 100 }
        : { ...WIDE_FRAME };
      const frame = measured === undefined || options.stubborn === true
        ? baseFrame
        : {
            x: 16,
            y: 16,
            // The provider reserves `wrapSlack` inside maxWidth, so this is the
            // single-line frame width — `width` alone is already wrapped.
            width: Math.min(
              viewport.width - 32,
              Math.ceil((measured.naturalWidth ?? measured.width) + (measured.wrapSlack ?? 0)),
            ),
            height: Math.min(viewport.height - 32, Math.ceil(measured.height)),
          };
      return {
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free' },
        children: [{ id: 'title', type: 'text', text: title, textStyle: 'body', role: 'title', frame }],
      };
    },
  };
}

function ok(result: CompileResult): NodeArtifact {
  if (!result.ok) throw new Error(result.errors.map((item) => `${item.code}@${item.path}`).join(', '));
  return result.artifact;
}

function compilerWith(definition: NodeDefinition) {
  const measurements = createFakeMeasurementProvider();
  const definitions = createDefaultDefinitionRegistry();
  definitions.register(definition);
  return {
    measurements,
    compiler: createNodeCompiler({
      services: { assets: createFakeAssetProvider(), measurements, definitions },
    }),
  };
}

const ROOT_INTENT = {
  specVersion: '5',
  nodeId: 'feedback-root',
  definition: 'measured-strip',
  inputs: { title: TITLE },
} as const;

describe('template measurement feedback: root retry', () => {
  it('re-expands once with naturalWidth/wrapSlack and compiles without TEXT_TRUNCATED', async () => {
    const calls: TemplateCall[] = [];
    const definition = feedbackDefinition('measured-strip', calls);
    const { compiler, measurements } = compilerWith(definition);

    const result = await compiler.compile(ROOT_INTENT, BASE_CONTEXT);
    const artifact = ok(result);

    expect(calls).toHaveLength(2);
    expect(calls[0]?.hasMeasurements).toBe(false);
    expect(calls[1]).toMatchObject({ hasMeasurements: true, naturalWidth: NATURAL_WIDTH, wrapSlack: 0 });
    // One measurement round trip per attempt, and no refinement re-measure:
    // the text slot is explicit, so the retry is the second call.
    expect(measurements.calls).toBe(2);

    const title = artifact.scene.elements.find((item) => item.id === 'title');
    expect(title?.frame.width).toBe(NATURAL_WIDTH);
    expect(title?.frame.height).toBe(202); // ceil(6 * 24 * 1.4), the first attempt's block
    expect(title?.content?.type).toBe('text');
    if (title?.content?.type !== 'text') return;
    expect(title.content.lines).toHaveLength(1);

    expect(result.diagnostics.filter((item) => item.code === 'TEXT_TRUNCATED')).toEqual([]);
  });

  it('produces the same artifact hash for the same input (retry is deterministic)', async () => {
    const first = feedbackDefinition('measured-strip', []);
    const second = feedbackDefinition('measured-strip', []);
    const a = ok(await compilerWith(first).compiler.compile(ROOT_INTENT, BASE_CONTEXT));
    const b = ok(await compilerWith(second).compiler.compile(ROOT_INTENT, BASE_CONTEXT));
    expect(artifactHash(b)).toBe(artifactHash(a));
  });

  it('retries at most once when the template ignores the measurements', async () => {
    const calls: TemplateCall[] = [];
    const definition = feedbackDefinition('measured-strip', calls, { stubborn: true });
    const result = await compilerWith(definition).compiler.compile(ROOT_INTENT, BASE_CONTEXT);

    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(calls).toHaveLength(2);
    expect(calls[1]?.hasMeasurements).toBe(true);
    expect(result.errors.map((item) => item.code)).toContain('TEXT_TRUNCATED');
    // The exhausted note is non-fatal and keeps the original failure visible.
    const exhausted = result.diagnostics.find((item) => item.code === 'TEXT_MEASURE_RETRY_EXHAUSTED');
    expect(exhausted?.severity).toBe('warning');
    expect(exhausted?.detail).toContain('first=TEXT_TRUNCATED');
  });

  it('always supplies measurements when the definition opts into measurementFeedback', async () => {
    const calls: TemplateCall[] = [];
    const definition: NodeDefinition = {
      ...feedbackDefinition('measured-strip', calls, { roomy: true }),
      measurementFeedback: true,
    };
    const result = await compilerWith(definition).compiler.compile(ROOT_INTENT, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    expect(calls).toHaveLength(2);
    expect(calls[0]?.hasMeasurements).toBe(false);
    expect(calls[1]?.hasMeasurements).toBe(true);
    expect(calls[1]?.naturalWidth).toBe(NATURAL_WIDTH);
  });

  it('does not retry a root intent that has no definition', async () => {
    const calls: TemplateCall[] = [];
    const definition = feedbackDefinition('measured-strip', calls);
    const { compiler, measurements } = compilerWith(definition);
    const result = await compiler.compile({
      specVersion: '5',
      nodeId: 'freeform-truncated',
      layout: { mode: 'free' },
      children: [
        { id: 'title', type: 'text', text: TITLE, textStyle: 'body', frame: { ...WIDE_FRAME } },
      ],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    expect(calls).toHaveLength(0);
    expect(measurements.calls).toBe(1);
    expect(result.diagnostics.some((item) => item.code === 'TEXT_MEASURE_RETRY_EXHAUSTED')).toBe(false);
  });
});

describe('template measurement feedback: child retry', () => {
  const parentIntent = (definition: string) => ({
    specVersion: '5',
    nodeId: 'feedback-parent',
    layout: { mode: 'free' },
    children: [{
      id: 'strip',
      type: 'node-instance',
      definition,
      inputs: { title: TITLE },
      frame: { x: 40, y: 40, width: 280, height: 180 },
    }],
  });

  it('re-expands a failing child template with its snapshot and reuses the same context', async () => {
    const calls: TemplateCall[] = [];
    const definition = feedbackDefinition('measured-strip', calls);
    const { compiler, measurements } = compilerWith(definition);

    const result = await compiler.compile(parentIntent('measured-strip'), BASE_CONTEXT);
    ok(result);

    expect(calls).toHaveLength(2);
    expect(calls[0]?.hasMeasurements).toBe(false);
    expect(calls[1]).toMatchObject({ hasMeasurements: true, naturalWidth: NATURAL_WIDTH });
    // Parent (empty) + first child attempt + retried child attempt: the child
    // retry is exactly one extra measurement round trip.
    expect(measurements.calls).toBe(3);

    const child = result.ok ? result.children[0]?.artifact : undefined;
    expect(child?.nodeId).toBe('strip');
    const title = child?.scene.elements.find((item) => item.id === 'title');
    expect(title?.frame.width).toBe(NATURAL_WIDTH);
    expect(title?.frame.height).toBe(148); // clamped to the child viewport (180 - 32)
    if (title?.content?.type !== 'text') throw new Error('missing child text');
    expect(title.content.lines).toHaveLength(1);
    expect(result.diagnostics.filter((item) => item.code === 'TEXT_TRUNCATED')).toEqual([]);
  });

  it('reports the second failure as-is and stops after one child retry', async () => {
    const calls: TemplateCall[] = [];
    const definition = feedbackDefinition('measured-strip', calls, { stubborn: true });
    const result = await compilerWith(definition).compiler.compile(parentIntent('measured-strip'), BASE_CONTEXT);

    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(calls).toHaveLength(2);
    expect(result.errors.map((item) => item.code)).toContain('TEXT_TRUNCATED');
  });

  it('keeps child template errors on the domain diagnostic path', async () => {
    let calls = 0;
    const definition: NodeDefinition = {
      name: 'measured-strip',
      version: '1',
      accepts: { elements: ['text'], relations: [], motions: [], instances: false },
      inputs: {
        properties: { title: { type: 'string', required: true } },
        additionalProperties: false,
      },
      boundary: { anchors: ['left', 'right'], events: ['enter'] },
      template: () => {
        calls += 1;
        throw Object.assign(new Error('no room for this component'), { code: 'DEFINITION_VIEWPORT_TOO_SMALL' });
      },
    };
    const { compiler } = compilerWith(definition);
    const result = await compiler.compile(parentIntent('measured-strip'), BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('DEFINITION_VIEWPORT_TOO_SMALL');
    expect(calls).toBe(1);
  });
});

describe('fake measurement provider: natural width contract', () => {
  it('publishes naturalWidth (unwrapped ink) and wrapSlack 0', async () => {
    const provider = createFakeMeasurementProvider();
    const outcome = await provider.measure({
      viewport: { width: 200, height: 100 },
      frameRate: { numerator: 30, denominator: 1 },
      styleRef: { name: 'default', version: '1' },
      texts: [{
        elementId: 't',
        text: TITLE,
        fontSize: 24,
        fontFamily: 'Inter, system-ui, sans-serif',
        lineHeight: 1.4,
        maxWidth: 36,
        align: 'left',
      }],
    });
    expect(outcome.ok).toBe(true);
    if (!outcome.ok) return;
    const measured = outcome.value.texts.t;
    expect(measured?.lines.length).toBe(6);
    expect(measured?.width).toBeLessThan(NATURAL_WIDTH);
    expect(measured?.naturalWidth).toBe(NATURAL_WIDTH);
    expect(measured?.wrapSlack).toBe(0);
  });

  it('still validates snapshots produced before the new fields existed', async () => {
    const fake = createFakeMeasurementProvider();
    const legacy = {
      identity: () => fake.identity(),
      measure: async (request: Parameters<typeof fake.measure>[0]) => {
        const outcome = await fake.measure(request);
        if (!outcome.ok) return outcome;
        const texts: Record<string, MeasuredText> = {};
        for (const [id, value] of Object.entries(outcome.value.texts)) {
          texts[id] = {
            text: value.text,
            width: value.width,
            height: value.height,
            lines: value.lines,
            fontSize: value.fontSize,
            fontFamily: value.fontFamily,
            lineHeight: value.lineHeight,
          };
        }
        return { ...outcome, value: { ...outcome.value, texts } };
      },
    };
    const compiler = createNodeCompiler({
      services: { assets: createFakeAssetProvider(), measurements: legacy },
    });
    const result = await compiler.compile({
      specVersion: '5',
      nodeId: 'legacy-snapshot',
      layout: { mode: 'free' },
      children: [{ id: 'copy', type: 'text', text: 'hi', textStyle: 'body', frame: { x: 0, y: 0, width: 200, height: 80 } }],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(true);
  });
});
