import { describe, expect, it } from 'vitest';

import { createNodeCompiler, type CompileResult, type NodeArtifact } from 'semantic-node-compiler';
import type { NodeDefinition } from 'semantic-node-compiler/algorithms';
import { createDefaultDefinitionRegistry } from 'semantic-node-compiler/algorithms';
import { createFakeAssetProvider } from 'semantic-node-compiler/testing';

import { createResvgMeasurementProvider } from '../src/index.js';

/**
 * End-to-end template measurement feedback with the real resvg provider: the
 * first expansion of a fixed-frame component truncates, the compiler retries
 * with the snapshot, and the template sizes its frame from `naturalWidth`,
 * `wrapSlack` and `height`.
 */

const TITLE = '测量反馈模板';
const CONTEXT = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: 'studio-default@4',
  seed: 42,
} as const;

interface TemplateCall {
  hasMeasurements: boolean;
  naturalWidth?: number;
  wrapSlack?: number;
}

function measuredDefinition(calls: TemplateCall[]): NodeDefinition {
  return {
    name: 'resvg-measured-strip',
    version: '1',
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
      const frame = measured === undefined
        ? { x: 16, y: 16, width: 36, height: 34 }
        : {
            x: 16,
            y: 16,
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

describe('template measurement feedback with resvg', () => {
  it('publishes naturalWidth and a per-text wrapSlack', async () => {
    const provider = createResvgMeasurementProvider();
    const measured = async (maxWidth: number) => {
      const outcome = await provider.measure({
        viewport: { width: 960, height: 540 },
        frameRate: { numerator: 30, denominator: 1 },
        styleRef: { name: 'default', version: '1' },
        texts: [{
          elementId: 'title',
          text: TITLE,
          fontSize: 24,
          fontFamily: 'Inter, system-ui, sans-serif',
          lineHeight: 1.4,
          maxWidth,
          align: 'left',
        }],
      });
      if (!outcome.ok) throw new Error(outcome.errors.map((item) => item.code).join(', '));
      return outcome.value.texts.title;
    };

    const unwrapped = await measured(400);
    expect(unwrapped?.naturalWidth).toBeGreaterThan(0);
    expect(unwrapped?.wrapSlack ?? 0).toBeGreaterThan(0);
    expect(unwrapped?.lines).toHaveLength(1);
    expect(unwrapped?.width).toBeCloseTo(unwrapped?.naturalWidth ?? -1, 6);

    const atNaturalWidth = await measured(
      Math.ceil((unwrapped?.naturalWidth ?? 0) + (unwrapped?.wrapSlack ?? 0)),
    );
    expect(atNaturalWidth?.lines).toHaveLength(1);
    expect(atNaturalWidth?.lines[0]?.width ?? Number.POSITIVE_INFINITY).toBeLessThanOrEqual(
      Math.ceil((unwrapped?.naturalWidth ?? 0) + (unwrapped?.wrapSlack ?? 0)),
    );
  });

  it('compiles a fixed-frame component after one measurement-informed retry', async () => {
    const calls: TemplateCall[] = [];
    const definitions = createDefaultDefinitionRegistry();
    definitions.register(measuredDefinition(calls));
    const compiler = createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createResvgMeasurementProvider(),
        definitions,
      },
    });

    const result = await compiler.compile({
      specVersion: '5',
      nodeId: 'resvg-feedback-root',
      definition: 'resvg-measured-strip',
      inputs: { title: TITLE },
    }, CONTEXT);
    const artifact = ok(result);

    expect(calls).toHaveLength(2);
    expect(calls[0]?.hasMeasurements).toBe(false);
    expect(calls[1]?.hasMeasurements).toBe(true);
    expect(calls[1]?.naturalWidth).toBeGreaterThan(0);
    expect(calls[1]?.wrapSlack ?? 0).toBeGreaterThan(0);
    expect(result.diagnostics.filter((item) => item.code === 'TEXT_TRUNCATED')).toEqual([]);

    const title = artifact.scene.elements.find((item) => item.id === 'title');
    if (title?.content?.type !== 'text') throw new Error('missing measured text');
    expect(title.frame.width).toBeGreaterThanOrEqual(title.content.lines[0]?.width ?? 0);
    expect(title.content.lines.length).toBeGreaterThanOrEqual(1);
    expect(title.content.lines.map((line) => line.text).join('')).toBe(TITLE);
  });
});
