import { describe, expect, it } from 'vitest';

import type { NodeDefinition } from '../src/algorithms.js';
import { createDefaultDefinitionRegistry } from '../src/algorithms.js';
import { hashNodeContext, validateNodeContext } from '../src/context/node-context.js';
import { sha256Json } from '../src/context/hash.js';
import { artifactHash } from '../src/artifacts.js';
import { createNodeCompiler, type CompileResult, type NodeArtifact } from '../src/index.js';
import { seedFrom } from '../src/solver/geometry/rough.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT, isTextOverflow } from './helpers.js';

/**
 * Type scale (visual review 2026-12-05): the host style profile's
 * `typography.scale` reaches the node lane through `NodeContext.typeScale` and
 * multiplies every text role BEFORE measurement — the same relayout contract
 * the native templates honor for `Theme.FontScale`. Text: 7 CJK body glyphs.
 * At the default roles (24px) that is 168px on one line; at scale 2 (48px) it
 * is 336px, so a 200px frame wraps it to two 48px lines.
 */

const TEXT = '字阶翻倍再翻倍';
/** 20 CJK glyphs for the role-sized strip: 2 lines of 64px title in a 928px frame. */
const MESSAGE = '字阶翻倍'.repeat(5);
const TEXT_INTENT = {
  specVersion: '5',
  nodeId: 'scaled-text',
  layout: { mode: 'free' },
  children: [{
    id: 'title',
    type: 'text',
    text: TEXT,
    textStyle: 'body',
    role: 'title',
    frame: { x: 16, y: 16, width: 200, height: 290 },
  }],
} as const;

/** Default roles × 2: display 48→96, title 32→64, body 24→48, label 20→40, caption 16→32. */
const SCALED_ROLES = { display: 96, title: 64, body: 48, label: 40, caption: 32 };

function ok(result: CompileResult): NodeArtifact {
  if (!result.ok) throw new Error(result.errors.map((item) => `${item.code}@${item.path} ${item.message}`).join(', '));
  return result.artifact;
}

function fontSizes(artifact: NodeArtifact): number[] {
  return artifact.scene.elements.flatMap((item) =>
    item.content?.type === 'text' && item.style.fontSize !== undefined ? [item.style.fontSize] : []);
}

function linesOf(artifact: NodeArtifact, id: string): number {
  const element = artifact.scene.elements.find((item) => item.id === id);
  if (element?.content?.type !== 'text') throw new Error(`missing text element ${id}`);
  return element.content.lines.length;
}

describe('type scale: node context', () => {
  it('accepts a finite scale in (0, 4] and rejects everything else with a field diagnostic', () => {
    for (const typeScale of [0.5, 1, 2, 4]) {
      expect(validateNodeContext({ ...BASE_CONTEXT, typeScale })).toEqual([]);
    }
    for (const typeScale of [0, -1, 4.5, Number.NaN, Number.POSITIVE_INFINITY, '2', null]) {
      const diagnostics = validateNodeContext({ ...BASE_CONTEXT, typeScale });
      expect(diagnostics.map((item) => [item.code, item.path])).toEqual([['CONTEXT_INVALID', '$.typeScale']]);
    }
  });

  it('hashes a context that never named a scale exactly as artifacts published before the field did', () => {
    // The literal pre-scale hash shape: every context field, and nothing else.
    const legacy = sha256Json({
      viewport: BASE_CONTEXT.viewport,
      frameRate: BASE_CONTEXT.frameRate,
      styleRef: BASE_CONTEXT.styleRef,
      algorithmSetVersion: BASE_CONTEXT.algorithmSetVersion,
      seed: BASE_CONTEXT.seed,
      assetSnapshotRef: null,
    });
    expect(hashNodeContext(BASE_CONTEXT)).toBe(legacy);
  });

  it('binds the scale into the context hash, and distinguishes scales', () => {
    const plain = hashNodeContext(BASE_CONTEXT);
    const doubled = hashNodeContext({ ...BASE_CONTEXT, typeScale: 2 });
    expect(doubled).not.toBe(plain);
    expect(hashNodeContext({ ...BASE_CONTEXT, typeScale: 1.5 })).not.toBe(doubled);
    expect(hashNodeContext({ ...BASE_CONTEXT, typeScale: 2 })).toBe(doubled);
  });
});

describe('type scale: the roles are solve inputs, scaled before measurement', () => {
  it('scales every text role and re-solves the wrap at the scaled metrics', async () => {
    const measurements = createFakeMeasurementProvider();
    const compiler = createNodeCompiler({
      services: { assets: createFakeAssetProvider(), measurements },
    });

    const plain = ok(await compiler.compile(TEXT_INTENT, BASE_CONTEXT));
    const scaled = ok(await compiler.compile(TEXT_INTENT, { ...BASE_CONTEXT, typeScale: 2 }));

    expect(fontSizes(plain)).toEqual([24]);
    expect(linesOf(plain, 'title')).toBe(1);
    expect(fontSizes(scaled)).toEqual([48]);
    expect(linesOf(scaled, 'title')).toBe(2);
    // The measurement request itself carried the scaled size: 2 lines × 48 × 1.4.
    expect(scaled.scene.elements[0]?.frame.height).toBeGreaterThanOrEqual(134.4);
  });

  it('is part of provenance: a scaled compile is a different artifact with a different context hash', async () => {
    const compiler = createNodeCompiler({
      services: { assets: createFakeAssetProvider(), measurements: createFakeMeasurementProvider() },
    });
    const plain = ok(await compiler.compile(TEXT_INTENT, BASE_CONTEXT));
    const scaled = ok(await compiler.compile(TEXT_INTENT, { ...BASE_CONTEXT, typeScale: 2 }));
    expect(artifactHash(scaled)).not.toBe(artifactHash(plain));
    expect(scaled.provenance.contextHash).toBe(hashNodeContext({ ...BASE_CONTEXT, typeScale: 2 }));
    expect(plain.provenance.contextHash).toBe(hashNodeContext(BASE_CONTEXT));
  });

  it('rounds the scaled size to four decimals so no float noise reaches measurements or hashes', async () => {
    const compiler = createNodeCompiler({
      services: { assets: createFakeAssetProvider(), measurements: createFakeMeasurementProvider() },
    });
    // 24 × 1.1 is 26.400000000000002 in binary floating point.
    const scaled = ok(await compiler.compile(TEXT_INTENT, { ...BASE_CONTEXT, typeScale: 1.1 }));
    expect(fontSizes(scaled)).toEqual([26.4]);
  });

  it('refuses a scale outside the host style-profile range before any work', async () => {
    const measurements = createFakeMeasurementProvider();
    const compiler = createNodeCompiler({
      services: { assets: createFakeAssetProvider(), measurements },
    });
    const result = await compiler.compile(TEXT_INTENT, { ...BASE_CONTEXT, typeScale: 4.5 });
    expect(result.ok).toBe(false);
    expect(measurements.calls).toBe(0);
    if (result.ok) return;
    expect(result.errors.map((item) => [item.code, item.path])).toEqual([['CONTEXT_INVALID', '$.typeScale']]);
  });
});

/** A strip whose frame is sized from the role table it is handed on BOTH passes (the key-message ladder shape). */
function roleSizedStrip(seen: Array<Record<string, number> | undefined>): NodeDefinition {
  return {
    name: 'role-sized-strip',
    version: '1',
    measurementFeedback: true,
    description: 'Sizes its frame from the resolved role table, never from assumed sizes.',
    accepts: { elements: ['text'], relations: [], motions: [], instances: false },
    inputs: {
      properties: { message: { type: 'string', required: true } },
      additionalProperties: false,
    },
    boundary: { anchors: ['left', 'right', 'top', 'bottom', 'center'], events: ['enter'] },
    template: ({ instanceId, inputs, viewport, measurements, textStyles }) => {
      seen.push(textStyles === undefined
        ? undefined
        : Object.fromEntries(Object.entries(textStyles).map(([name, role]) => [name, role.fontSize])));
      // The ladder step under test is the TITLE role for a message the first
      // pass emitted as CAPTION: no measurement exists for the title role, so
      // the estimate must come from the table — a table assumed at another
      // scale yields a frame that clips.
      const firstPassRole = measurements === undefined ? 'caption' : 'title';
      const role = textStyles?.[firstPassRole];
      const fontSize = role?.fontSize ?? 16;
      const lineHeight = role?.lineHeight ?? 1.4;
      const width = viewport.width - 32;
      const perLine = Math.max(1, width / fontSize);
      const lines = Math.max(1, Math.ceil(Array.from(String(inputs.message)).length / perLine));
      return {
        specVersion: '5',
        nodeId: instanceId,
        layout: { mode: 'free' },
        children: [{
          id: 'message',
          type: 'text',
          text: String(inputs.message),
          textStyle: firstPassRole,
          role: 'title',
          frame: { x: 16, y: 16, width, height: Math.ceil(lines * fontSize * lineHeight) + 2 },
        }],
      };
    },
  };
}

describe('type scale: definition templates receive the resolved role table', () => {
  function compilerWith(definition: NodeDefinition) {
    const definitions = createDefaultDefinitionRegistry();
    definitions.register(definition);
    const compiler = createNodeCompiler({
      services: { assets: createFakeAssetProvider(), measurements: createFakeMeasurementProvider(), definitions },
    });
    return compiler;
  }

  const STRIP_INTENT = {
    specVersion: '5',
    nodeId: 'strip-root',
    definition: 'role-sized-strip',
    inputs: { message: MESSAGE },
  } as const;

  it('hands the scaled roles to a root template on every pass, and the ladder step fits', async () => {
    const seen: Array<Record<string, number> | undefined> = [];
    const result = await compilerWith(roleSizedStrip(seen)).compile(STRIP_INTENT, { ...BASE_CONTEXT, typeScale: 2 });
    const artifact = ok(result);

    expect(seen).toHaveLength(2);
    expect(seen[0]).toEqual(SCALED_ROLES);
    expect(seen[1]).toEqual(SCALED_ROLES);
    expect(fontSizes(artifact)).toEqual([64]);
    // Sized from the scaled table: ceil(2 lines x 64 x 1.3) + 2. An estimate
    // made from a table assumed at another scale (16px -> a 25px frame) clips
    // this text and fails the compile with TEXT_TRUNCATED.
    expect(linesOf(artifact, 'message')).toBe(2);
    expect(artifact.scene.elements[0]?.frame.height).toBe(169);
    expect(result.diagnostics.filter((item) => isTextOverflow(item.code))).toEqual([]);
  });

  it('hands the unscaled roles when the context names no scale', async () => {
    const seen: Array<Record<string, number> | undefined> = [];
    await compilerWith(roleSizedStrip(seen)).compile(STRIP_INTENT, BASE_CONTEXT);
    expect(seen).toEqual([
      { display: 48, title: 32, body: 24, label: 20, caption: 16 },
      { display: 48, title: 32, body: 24, label: 20, caption: 16 },
    ]);
  });

  it('a child inherits the scale and its template sees the scaled roles', async () => {
    const seen: Array<Record<string, number> | undefined> = [];
    const measurements = createFakeMeasurementProvider();
    const definitions = createDefaultDefinitionRegistry();
    definitions.register(roleSizedStrip(seen));
    const compiler = createNodeCompiler({
      services: { assets: createFakeAssetProvider(), measurements, definitions },
    });

    const result = await compiler.compile({
      specVersion: '5',
      nodeId: 'strip-parent',
      layout: { mode: 'free' },
      children: [{
        id: 'strip',
        type: 'node-instance',
        definition: 'role-sized-strip',
        inputs: { message: MESSAGE },
        frame: { x: 40, y: 40, width: 600, height: 300 },
      }],
    }, { ...BASE_CONTEXT, typeScale: 2 });
    ok(result);

    // The child's template was expanded twice too (measurementFeedback).
    expect(seen.slice(-2)).toEqual([SCALED_ROLES, SCALED_ROLES]);
    const child = result.ok ? result.children[0]?.artifact : undefined;
    if (child === undefined) throw new Error('missing child artifact');
    expect(fontSizes(child)).toEqual([64]);
    // 568px of width at 64px holds 8 glyphs: 3 lines, frame ceil(249.6) + 2.
    expect(linesOf(child, 'message')).toBe(3);
    expect(child.scene.elements[0]?.frame.height).toBe(252);
    // The inherited scale is part of the child's own context identity.
    expect(child.provenance.contextHash).toBe(hashNodeContext({
      viewport: { width: 600, height: 300 },
      frameRate: BASE_CONTEXT.frameRate,
      styleRef: BASE_CONTEXT.styleRef,
      algorithmSetVersion: BASE_CONTEXT.algorithmSetVersion,
      seed: seedFrom(BASE_CONTEXT.seed, 'strip'),
      typeScale: 2,
    }));
  });

  it('a child of an unscaled context keeps the legacy child context (no scale key)', async () => {
    const seen: Array<Record<string, number> | undefined> = [];
    const definitions = createDefaultDefinitionRegistry();
    definitions.register(roleSizedStrip(seen));
    const compiler = createNodeCompiler({
      services: { assets: createFakeAssetProvider(), measurements: createFakeMeasurementProvider(), definitions },
    });
    const result = await compiler.compile({
      specVersion: '5',
      nodeId: 'strip-parent',
      layout: { mode: 'free' },
      children: [{
        id: 'strip',
        type: 'node-instance',
        definition: 'role-sized-strip',
        inputs: { message: MESSAGE },
        frame: { x: 40, y: 40, width: 600, height: 300 },
      }],
    }, BASE_CONTEXT);
    ok(result);
    expect(seen.slice(-2)).toEqual([
      { display: 48, title: 32, body: 24, label: 20, caption: 16 },
      { display: 48, title: 32, body: 24, label: 20, caption: 16 },
    ]);
  });
});
