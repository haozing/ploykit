import { describe, expect, it } from 'vitest';

import {
  arrowShapeDefinition,
  badgeShapeDefinition,
  bracketShapeDefinition,
  createDefaultShapeRegistry,
  createNodeCompiler,
} from '../src/index.js';
import { validateArtifact } from '../src/artifacts.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT, makeCompiler } from './helpers.js';

function shapeIntent(shape: string, inputs: Record<string, unknown> = {}) {
  return {
    specVersion: '5' as const,
    nodeId: 'shape-node',
    layout: { mode: 'free' as const },
    children: [{
      id: 'mark',
      type: 'shape' as const,
      shape,
      inputs,
      frame: { x: 20, y: 30, width: 240, height: 90 },
      role: 'decoration' as const,
    }],
  };
}

describe('shape definitions: geometry', () => {
  it('resolves arrow, bracket and badge to finite node-local paths with anchors', () => {
    const frame = { x: 10, y: 20, width: 200, height: 80 };
    for (const definition of [arrowShapeDefinition(), bracketShapeDefinition(), badgeShapeDefinition()]) {
      const resolved = definition.resolveGeometry({ frame, inputs: {}, seed: 42 });
      expect(resolved.ok).toBe(true);
      if (!resolved.ok) continue;
      expect(resolved.value.paths.length).toBeGreaterThan(0);
      expect(resolved.value.paths.flatMap((path) => path.points)
        .every((point) => Number.isFinite(point.x) && Number.isFinite(point.y))).toBe(true);
      for (const anchor of definition.anchors) {
        expect(resolved.value.anchors[anchor]).toBeDefined();
      }
    }
  });

  it('stays finite for extremely narrow and extremely wide frames', () => {
    for (const frame of [
      { x: 0, y: 0, width: 1, height: 400 },
      { x: 0, y: 0, width: 400, height: 1 },
    ]) {
      for (const definition of [arrowShapeDefinition(), bracketShapeDefinition(), badgeShapeDefinition()]) {
        const resolved = definition.resolveGeometry({ frame, inputs: {}, seed: 1 });
        expect(resolved.ok).toBe(true);
        if (!resolved.ok) continue;
        expect(resolved.value.paths.flatMap((path) => path.points)
          .every((point) => Number.isFinite(point.x) && Number.isFinite(point.y))).toBe(true);
      }
    }
  });

  it('rejects unknown inputs and unknown shapes at compile time', async () => {
    const badInputs = await makeCompiler().compile(shapeIntent('arrow', { size: 3 }), BASE_CONTEXT);
    expect(badInputs.ok).toBe(false);
    if (!badInputs.ok) {
      expect(badInputs.errors.map((item) => item.code)).toContain('SHAPE_INPUT_INVALID');
    }
    const unknown = await makeCompiler().compile(shapeIntent('star'), BASE_CONTEXT);
    expect(unknown.ok).toBe(false);
    if (!unknown.ok) {
      expect(unknown.errors.map((item) => item.code)).toContain('SHAPE_NOT_FOUND');
    }
  });
});

describe('shape registry: versions, seal and catalog', () => {
  it('publishes shape semantics through the capability catalog', () => {
    const compiler = makeCompiler();
    const catalog = compiler.describeCapabilities('studio-default@4');
    expect(catalog.entries).toContainEqual(expect.objectContaining({
      family: 'shape',
      name: 'arrow',
      implementation: { name: 'arrow', version: 'v1' },
    }));
  });

  it('seals registrations with the compiler', () => {
    const shapes = createDefaultShapeRegistry();
    createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
        shapes,
      },
    });
    expect(() => shapes.register(arrowShapeDefinition())).toThrow(/sealed/u);
  });

  it('rejects duplicate shape versions and missing definitions', () => {
    const shapes = createDefaultShapeRegistry();
    expect(() => shapes.register(arrowShapeDefinition())).toThrow(/already registered/u);
    expect(() => shapes.get('missing')).toThrow(/not registered/u);
  });
});

describe('shape artifact', () => {
  it('compiles a shape to an svg-path requirement and records its version', async () => {
    const result = await makeCompiler().compile(shapeIntent('badge'), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const element = result.artifact.scene.elements[0];
    expect(element?.kind).toBe('shape');
    expect(element?.content?.type).toBe('shape');
    if (element?.content?.type === 'shape') {
      expect(element.content.shape).toBe('badge');
      expect(element.content.version).toBe('v1');
      expect(element.content.paths.length).toBeGreaterThan(0);
    }
    expect(result.artifact.provenance.shapeDefinitionVersions).toEqual({ badge: 'v1' });
    expect(result.artifact.requirements).toContain('svg-path');
    expect(validateArtifact(JSON.parse(JSON.stringify(result.artifact)))).toEqual([]);
  });

  it('renders shape paths through the existing polyline/polygon capability', async () => {
    const result = await makeCompiler().compile(shapeIntent('arrow'), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const { renderArtifactToSvg } = await import('../renderer/svg.js');
    const svg = renderArtifactToSvg(result.artifact, 0);
    expect(svg).toMatch(/<(polyline|polygon)/u);
  });

  it('keeps an open four-point bracket open instead of closing it by point count', async () => {
    const result = await makeCompiler().compile(shapeIntent('bracket'), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const content = result.artifact.scene.elements[0]?.content;
    if (content?.type !== 'shape') throw new Error('expected shape content');
    expect(content.paths[0]?.closed).toBe(false);
    const { renderArtifactToSvg } = await import('../renderer/svg.js');
    const svg = renderArtifactToSvg(result.artifact, 0);
    expect(svg).toContain('<polyline');
    expect(svg).not.toContain('<polygon');

    const arrow = await makeCompiler().compile(shapeIntent('arrow'), BASE_CONTEXT);
    expect(arrow.ok).toBe(true);
    if (!arrow.ok) return;
    const arrowContent = arrow.artifact.scene.elements[0]?.content;
    if (arrowContent?.type !== 'shape') throw new Error('expected arrow shape content');
    expect(arrowContent.paths.map((path) => path.closed)).toEqual([false, true]);
  });

  it('accepts a layout-allocated frame in flow mode', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'flow-shape',
      children: [{ id: 'mark', type: 'shape', shape: 'bracket', size: 'medium', place: { at: 'center' } }],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.scene.elements[0]?.frame.width).toBeGreaterThan(0);
  });
});
