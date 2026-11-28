/**
 * End to end: a declaration becomes a definition, the definition is
 * registered with core, and core compiles it like any other component.
 *
 * These tests are the proof that the declarative entry does not bypass any
 * core gate: the definition is an ordinary `NodeDefinition`, so core's own
 * validation (closed vocabulary, input schema, references, layout, strict
 * totality) runs on the expanded intent.
 */

import { describe, expect, it } from 'vitest';

import { createNodeCompiler } from 'semantic-node-compiler';
import {
  createDefaultAlgorithmRegistrySet,
  createDefaultDefinitionRegistry,
  createDefaultShapeRegistry,
} from 'semantic-node-compiler/algorithms';
import { createFakeAssetProvider, createFakeMeasurementProvider } from 'semantic-node-compiler/testing';

import {
  compileComponentDeclaration,
  declarationHash,
  type ComponentDeclaration,
} from '../src/index.js';

const BASE_CONTEXT = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: 'studio-default@4',
  seed: 42,
} as const;

/** A stat pill: one big number and one caption. Not the probe's declaration. */
function statPill(): ComponentDeclaration {
  return {
    specVersion: '1',
    name: 'stat-pill',
    version: '1',
    description: 'A single metric with a caption inside a rounded pill.',
    component: {
      category: 'data',
      variants: { tones: ['default', 'accent', 'success'], densities: ['compact', 'normal'], orientations: ['auto'] },
      constraints: { minViewport: { width: 240, height: 96 }, emptyInput: 'reject', overflow: 'reject' },
    },
    inputs: {
      properties: {
        value: { type: 'string', required: true, maxLength: 10 },
        caption: { type: 'string', maxLength: 24 },
      },
      additionalProperties: false,
    },
    template: {
      layout: { mode: 'free', padding: 0 },
      children: [
        {
          id: 'pill',
          type: 'rect',
          frame: { x: 0, y: 0, width: 'vw', height: 'vh' },
          radius: 'pill',
          fill: 'surface',
          role: 'background',
        },
        {
          id: 'value',
          type: 'text',
          text: '$inputs.value',
          textStyle: 'display',
          align: 'center',
          frame: { x: 16, y: 12, width: 'vw-32', height: 'vh-44' },
          role: 'data',
        },
        {
          id: 'caption',
          type: 'text',
          text: '$inputs.caption ?? ""',
          textStyle: 'caption',
          align: 'center',
          frame: { x: 16, y: 'vh-32', width: 'vw-32', height: 28 },
          role: 'label',
        },
      ],
      // `pop-in` overshoots in proportion to the element's size, so a text box
      // that spans `vw-32` clips its motion envelope on a large viewport and
      // core's strict totality withholds the artifact. `fade-in` has no spatial
      // envelope, so this declaration compiles at every viewport it declares.
      // The envelope gate itself is asserted in its own test below.
      motions: [
        { id: 'pill-in', preset: 'fade-in', target: 'pill' },
        { id: 'text-in', preset: 'fade-in', target: ['value', 'caption'] },
      ],
      timeline: { end: 45 },
    },
  };
}

/**
 * The mutable frame of a named child in the stat pill. The pill has no paths,
 * but `DeclarationChild` is a union, so the frame is reached only after
 * narrowing away the path variant.
 */
function frameSlot(declaration: ComponentDeclaration, id: string): { x: number | string; y: number | string; width: number | string; height: number | string } {
  const child = declaration.template.children.find((item) => item.id === id);
  if (child === undefined || child.type === 'path') throw new Error(`stat pill has no framed child "${id}"`);
  return child.frame;
}

interface World {
  compile: ReturnType<typeof createNodeCompiler>['compile'];
}

/** One fresh world per test: a sealed compiler cannot register anything later. */
function world(declaration: unknown = statPill(), options: { strict?: boolean } = {}): World | string[] {
  const algorithms = createDefaultAlgorithmRegistrySet();
  const compiled = compileComponentDeclaration(declaration, {
    algorithmSet: algorithms.getSet('studio-default@4'),
  });
  if (!compiled.ok) return compiled.errors.map((error) => error.code);

  const definitions = createDefaultDefinitionRegistry();
  definitions.register(compiled.definition);
  const compiler = createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
      algorithms,
      definitions,
      shapes: createDefaultShapeRegistry(),
    },
    ...(options.strict === false ? {} : { defaults: { strictTotality: true } }),
  });
  return { compile: compiler.compile };
}

const INPUTS = { value: '98%', caption: '达标率' };

describe('declarative component through the real compiler', () => {
  it('registers as an ordinary definition and compiles', async () => {
    const created = world();
    if (!('compile' in created)) throw new Error(`declaration rejected: ${created.join(', ')}`);

    const result = await created.compile(
      { specVersion: '5', nodeId: 'pill', definition: 'stat-pill', inputs: INPUTS },
      BASE_CONTEXT,
    );

    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.temporal.frameCount).toBe(45);
    expect(result.artifact.scene.elements.map((element) => element.id)).toEqual(['pill', 'value', 'caption']);
    // `vw-32` -> 960 - 32; `vh-44` -> 540 - 44.
    const value = result.artifact.scene.elements.find((element) => element.id === 'value');
    expect(value?.frame).toEqual({ x: 16, y: 12, width: 928, height: 496 });
  });

  it('resolves input expressions into the artifact text', async () => {
    const created = world();
    if (!('compile' in created)) throw new Error(`declaration rejected: ${created.join(', ')}`);

    const result = await created.compile(
      { specVersion: '5', nodeId: 'pill', definition: 'stat-pill', inputs: INPUTS },
      BASE_CONTEXT,
    );
    if (!result.ok) throw new Error(JSON.stringify(result.errors));
    const texts = result.artifact.scene.elements
      .filter((element) => element.content?.type === 'text')
      .map((element) => (element.content?.type === 'text' ? element.content.text : ''));
    expect(texts).toEqual(['98%', '达标率']);
  });

  it('compiles deterministically: the same call gives the same artifact', async () => {
    const created = world();
    if (!('compile' in created)) throw new Error(`declaration rejected: ${created.join(', ')}`);
    const intent = { specVersion: '5', nodeId: 'pill', definition: 'stat-pill', inputs: INPUTS };

    const first = await created.compile(intent, BASE_CONTEXT);
    const second = await created.compile(intent, BASE_CONTEXT);
    if (!first.ok || !second.ok) throw new Error('expected both compiles to succeed');

    expect(JSON.stringify(second.artifact)).toBe(JSON.stringify(first.artifact));
  });

  it('recompiles per viewport instead of stretching', async () => {
    const created = world();
    if (!('compile' in created)) throw new Error(`declaration rejected: ${created.join(', ')}`);
    const intent = { specVersion: '5', nodeId: 'pill', definition: 'stat-pill', inputs: INPUTS };

    const wide = await created.compile(intent, BASE_CONTEXT);
    const narrow = await created.compile(intent, {
      ...BASE_CONTEXT,
      viewport: { width: 480, height: 200 },
    });
    if (!wide.ok || !narrow.ok) throw new Error('expected both compiles to succeed');

    const frameOf = (artifact: typeof wide.artifact, id: string) =>
      artifact.scene.elements.find((element) => element.id === id)?.frame;
    // x stays 16 px; width follows `vw-32`.
    expect(frameOf(wide.artifact, 'value')).toMatchObject({ x: 16, width: 928 });
    expect(frameOf(narrow.artifact, 'value')).toMatchObject({ x: 16, width: 448 });
  });

  it('rejects an unknown input key in the CALL, through core', async () => {
    // This is the case that is easy to test wrongly: the unknown key belongs
    // in what the caller passes, not in the schema the declaration declares.
    const created = world();
    if (!('compile' in created)) throw new Error(`declaration rejected: ${created.join(', ')}`);

    const result = await created.compile(
      { specVersion: '5', nodeId: 'pill', definition: 'stat-pill', inputs: { ...INPUTS, extra: 'nope' } },
      BASE_CONTEXT,
    );

    expect(result.ok).toBe(false);
    if (result.ok) return;
    // Core owns input validation; the declaration adds no check of its own.
    expect(result.errors.map((error) => error.code)).toContain('DEFINITION_UNKNOWN_INPUT');
  });

  it('rejects a missing required input, through core', async () => {
    const created = world();
    if (!('compile' in created)) throw new Error(`declaration rejected: ${created.join(', ')}`);

    const result = await created.compile(
      { specVersion: '5', nodeId: 'pill', definition: 'stat-pill', inputs: { caption: 'x' } },
      BASE_CONTEXT,
    );
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((error) => error.code)).toContain('DEFINITION_MISSING_INPUT');
  });

  it('rejects a frame that leaves the viewport, with the declaration code', async () => {
    const declaration = statPill();
    frameSlot(declaration, 'pill').x = 4000;
    const created = world(declaration);
    if (!('compile' in created)) throw new Error(`declaration rejected: ${created.join(', ')}`);

    const result = await created.compile(
      { specVersion: '5', nodeId: 'pill', definition: 'stat-pill', inputs: INPUTS },
      BASE_CONTEXT,
    );

    expect(result.ok).toBe(false);
    if (result.ok) return;
    // Core keeps the code a template throws, so the stable code survives.
    expect(result.errors.map((error) => error.code)).toContain('DECLARATION_FRAME_OUTSIDE');
    expect(result.errors[0]?.phase).toBe('definition');
  });

  it('rejects a frame that only leaves a smaller viewport', async () => {
    // A literal frame (no `vw`/`vh`) is the same at every viewport, so it fits
    // a wide one and leaves a narrow one. x=1500, width=300: its right edge is
    // 1800, inside 1920 and outside 960.
    const declaration = statPill();
    declaration.template.children = declaration.template.children.map((child) =>
      child.id === 'value' ? { ...child, frame: { x: 1500, y: 12, width: 300, height: 80 } } : child,
    );
    const created = world(declaration);
    if (!('compile' in created)) throw new Error(`declaration rejected: ${created.join(', ')}`);

    const wide = await created.compile(
      { specVersion: '5', nodeId: 'pill', definition: 'stat-pill', inputs: INPUTS },
      { ...BASE_CONTEXT, viewport: { width: 1920, height: 1080 } },
    );
    const narrow = await created.compile(
      { specVersion: '5', nodeId: 'pill', definition: 'stat-pill', inputs: INPUTS },
      { ...BASE_CONTEXT, viewport: { width: 960, height: 540 } },
    );

    expect(wide.ok).toBe(true);
    if (wide.ok) {
      const value = wide.artifact.scene.elements.find((element) => element.id === 'value');
      expect(value?.frame).toMatchObject({ x: 1500, width: 300 });
    }
    expect(narrow.ok).toBe(false);
    if (narrow.ok) return;
    expect(narrow.errors.map((error) => error.code)).toEqual(['DECLARATION_FRAME_OUTSIDE']);
  });

  it('lets core strict totality block a text that does not fit', async () => {
    // The inputs stay inside the declared schema (`value` is 10 characters, its
    // `maxLength`); the pill is simply too small for a display-size line, so
    // core truncates and strict mode withholds the artifact. The code is core's,
    // not the declaration's.
    const created = world();
    if (!('compile' in created)) throw new Error(`declaration rejected: ${created.join(', ')}`);

    const result = await created.compile(
      {
        specVersion: '5',
        nodeId: 'pill',
        definition: 'stat-pill',
        inputs: { value: '0123456789', caption: '' },
      },
      { ...BASE_CONTEXT, viewport: { width: 200, height: 110 } },
    );

    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((error) => error.code)).toContain('TEXT_TRUNCATED');
  });

  it('lets core motion envelope reject an overshooting preset on a large element', async () => {
    // `pop-in` overshoots in proportion to the element's size. On a text box
    // that spans nearly the whole viewport the overshoot leaves the canvas, and
    // core reports it. This is the proof that a declaration cannot opt out of a
    // core gate: the preset is valid and selected, the geometry is in bounds,
    // and the compile still fails closed.
    const declaration = statPill();
    declaration.template.motions = [
      { id: 'pill-in', preset: 'fade-in', target: 'pill' },
      { id: 'text-in', preset: 'pop-in', target: ['value', 'caption'] },
    ];
    const created = world(declaration);
    if (!('compile' in created)) throw new Error(`declaration rejected: ${created.join(', ')}`);

    const strict = await created.compile(
      { specVersion: '5', nodeId: 'pill', definition: 'stat-pill', inputs: INPUTS },
      BASE_CONTEXT,
    );
    const relaxed = world(declaration, { strict: false });
    if (!('compile' in relaxed)) throw new Error(`declaration rejected: ${relaxed.join(', ')}`);
    const lenient = await relaxed.compile(
      { specVersion: '5', nodeId: 'pill', definition: 'stat-pill', inputs: INPUTS },
      BASE_CONTEXT,
    );

    expect(strict.ok).toBe(false);
    if (!strict.ok) {
      expect(strict.errors.map((error) => error.code)).toContain('MOTION_ENVELOPE_CLIPPED');
    }
    // Without strict totality the same compile succeeds with a warning, which
    // is core's documented behaviour for a degraded-but-usable result.
    expect(lenient.ok).toBe(true);
  });
});

describe('declarative identity', () => {
  it('gives the stat pill a 64-hex hash that is stable', () => {
    const hash = declarationHash(statPill());
    expect(hash).toMatch(/^[0-9a-f]{64}$/u);
    expect(hash).toBe(declarationHash(statPill()));
  });

  it('differs from another declaration of the same shape', () => {
    const other = statPill();
    other.name = 'stat-pill-2';
    expect(declarationHash(other)).not.toBe(declarationHash(statPill()));
  });
});
