import { describe, expect, it } from 'vitest';

import {
  ArtifactError,
  parseArtifact,
  serializeArtifact,
  validateArtifact,
  type NodeArtifact,
} from '../src/artifacts.js';
import {
  canonicalizeJson,
  deepCloneJson,
  isPlainObject,
  JsonSafetyError,
  stableStringify,
} from '../src/index.js';
import { cloneAndFreeze } from '../src/contract/freeze.js';
import type { JsonObject } from '../src/contract/json.js';
import { defineOwn } from '../src/contract/json.js';
import {
  discriminatedUnion,
  literal,
  number,
  object,
  record,
  string,
  validateWith,
} from '../src/contract/schema.js';
import { lookupSpacing } from '../src/contract/style.js';
import type { ExpandedStyle, SpacingScale } from '../src/contract/style.js';
import type { NodeDefinition } from '../src/scene/definitions.js';
import { cardDefinition, NodeDefinitionRegistry } from '../src/scene/definitions.js';
import { validateDefinitionInputs } from '../src/semantic/definition-inputs.js';
import type { NodeIntent } from '../src/contract/intent.js';
import { indexTree } from '../src/semantic/tree.js';
import { validateIntent } from '../src/semantic/validate.js';
import { buildScene } from '../src/scene/build.js';
import { mapInstanceBoundary } from '../src/scene/instances.js';
import { arrowShapeDefinition } from '../src/scene/shape-library.js';
import { validateShapeInputs } from '../src/scene/shapes.js';
import type { PublicNodeBoundary } from '../src/contract/boundary.js';
import { BASE_CONTEXT, DEMO_INTENT, makeCompiler } from './helpers.js';

const PROTOTYPE_KEYS = ['toString', 'constructor', '__proto__', 'valueOf', 'hasOwnProperty'] as const;

function parsedJson(text: string): unknown {
  return JSON.parse(text) as unknown;
}

describe('contract schema: untrusted keys', () => {
  it('strict objects report unknown prototype-named fields', () => {
    const schema = object({ a: string() });
    for (const key of PROTOTYPE_KEYS) {
      const value = parsedJson(`{"a":"ok","${key}":"extra"}`);
      const result = validateWith(schema, value);
      expect(result.value, key).toBeUndefined();
      expect(result.diagnostics.map((item) => item.code), key).toContain('SCHEMA_INVALID');
      expect(result.diagnostics.map((item) => item.path), key).toContain(`$.${key}`);
    }
  });

  it('objects require own fields instead of reading Object.prototype members', () => {
    const schema = object({ constructor: string() }, { strict: false });
    const result = validateWith(schema, {});
    expect(result.value).toBeUndefined();
    expect(result.diagnostics.map((item) => item.message)).toContain('Missing required field "constructor".');
  });

  it('discriminated unions reject prototype-named tags with diagnostics instead of throwing', () => {
    const schema = discriminatedUnion('type', {
      a: object({ type: literal('a') }),
    });
    for (const tag of PROTOTYPE_KEYS) {
      const result = validateWith(schema, { type: tag });
      expect(result.value, tag).toBeUndefined();
      expect(result.diagnostics.map((item) => item.code), tag).toContain('SCHEMA_INVALID');
      expect(result.diagnostics.map((item) => item.path), tag).toContain('$.type');
    }
  });

  it('records preserve an own __proto__ key without mutating the result prototype', () => {
    const schema = record(object({ x: number() }));
    const result = validateWith(schema, parsedJson('{"__proto__":{"x":1},"a":{"x":2}}'));
    expect(result.diagnostics).toEqual([]);
    const value = result.value;
    expect(value).toBeDefined();
    if (value === undefined) return;
    expect(Object.hasOwn(value, '__proto__')).toBe(true);
    expect(Object.getPrototypeOf(value)).toBe(Object.prototype);
    expect(Object.keys(value).sort()).toEqual(['__proto__', 'a']);
    expect((value as Record<string, unknown>)['__proto__']).toEqual({ x: 1 });
  });

  it('canonicalizeJson is idempotent and keeps own __proto__ keys', () => {
    const input = parsedJson('{"__proto__":{"a":1},"b":2}');
    const once = canonicalizeJson(input);
    expect(Object.hasOwn(once as object, '__proto__')).toBe(true);
    expect(Object.getPrototypeOf(once)).toBe(Object.prototype);
    expect(JSON.stringify(once)).toBe('{"__proto__":{"a":1},"b":2}');
    expect(() => canonicalizeJson(once)).not.toThrow();
    expect(JSON.stringify(canonicalizeJson(once))).toBe('{"__proto__":{"a":1},"b":2}');
    expect(stableStringify(once)).toBe('{"__proto__":{"a":1},"b":2}');
    expect(JSON.stringify(deepCloneJson(once))).toBe('{"__proto__":{"a":1},"b":2}');
  });

  it('cloneAndFreeze preserves own __proto__ keys and null prototypes', () => {
    const frozen = cloneAndFreeze(parsedJson('{"__proto__":{"a":1},"b":2}'));
    expect(Object.hasOwn(frozen as object, '__proto__')).toBe(true);
    expect(Object.getPrototypeOf(frozen)).toBe(Object.prototype);
    expect(JSON.stringify(frozen)).toBe('{"__proto__":{"a":1},"b":2}');
    expect(Object.isFrozen(frozen)).toBe(true);

    const nullRecord = Object.create(null) as Record<string, unknown>;
    nullRecord.a = 1;
    const cloned = cloneAndFreeze(nullRecord);
    expect(Object.getPrototypeOf(cloned)).toBeNull();
    expect(cloned.a).toBe(1);
  });
});

describe('semantic tree: prototype-named ids', () => {
  it('indexes groups whose ids collide with Object.prototype names', () => {
    for (const id of ['constructor', '__proto__', 'toString']) {
      const intent = {
        specVersion: '5',
        nodeId: 'tree-proto',
        layout: { mode: 'flow' },
        children: [
          {
            id,
            type: 'group',
            children: [{ id: 'leaf', type: 'rect' }],
          },
        ],
      } as unknown as NodeIntent;
      let index: ReturnType<typeof indexTree> | undefined;
      expect(() => {
        index = indexTree(intent);
      }, id).not.toThrow();
      expect(Object.hasOwn(index!.parentOf, id), id).toBe(true);
      expect(index!.parentOf[id], id).toBeNull();
      expect(index!.childOrderOf[id], id).toEqual(['leaf']);
      expect(Object.getPrototypeOf(index!.parentOf), id).toBeNull();
      expect(Object.getPrototypeOf(index!.childOrderOf), id).toBeNull();
    }
  });
});

describe('semantic validation: unsafe ids and fields', () => {
  it('rejects prototype-named child ids without throwing', () => {
    for (const id of ['constructor', '__proto__', 'toString', 'prototype']) {
      const intent = {
        specVersion: '5',
        nodeId: 'id-proto',
        layout: { mode: 'flow' },
        children: [{ id, type: 'rect' }],
      };
      let diagnostics: ReturnType<typeof validateIntent> | undefined;
      expect(() => {
        diagnostics = validateIntent(intent);
      }, id).not.toThrow();
      expect(diagnostics!.some((item) => item.code === 'INTENT_ID_RESERVED' && item.path === '$.children[0].id'), id)
        .toBe(true);
    }
  });

  it('rejects prototype-named group ids and keeps compile diagnostics internal-error free', async () => {
    const intent = {
      specVersion: '5',
      nodeId: 'group-proto',
      layout: { mode: 'flow' },
      children: [{ id: 'constructor', type: 'group', children: [] }],
    };
    const diagnostics = validateIntent(intent);
    expect(diagnostics.some((item) => item.code === 'INTENT_ID_RESERVED')).toBe(true);

    const result = await makeCompiler().compile(intent, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    const codes = result.errors.map((item) => item.code);
    expect(codes).toContain('INTENT_ID_RESERVED');
    expect(codes).not.toContain('COMPILER_INTERNAL');
    expect(result.errors.some((item) => /childOrderOf/.test(item.detail ?? ''))).toBe(false);
  });

  it('rejects prototype-named timeline window/instant/extent ids', () => {
    for (const id of ['__proto__', 'constructor', 'toString']) {
      const windows = validateIntent({
        specVersion: '5',
        nodeId: 'timeline-proto',
        timeline: { windows: [{ id, from: 0, for: { frames: 10 } }] },
      });
      expect(windows.some((item) => item.code === 'INTENT_ID_RESERVED'
        && item.path === '$.timeline.windows[0].id'), `window:${id}`).toBe(true);

      const instants = validateIntent({
        specVersion: '5',
        nodeId: 'timeline-proto',
        timeline: { instants: [{ id, at: 0 }] },
      });
      expect(instants.some((item) => item.code === 'INTENT_ID_RESERVED'
        && item.path === '$.timeline.instants[0].id'), `instant:${id}`).toBe(true);

      const extents = validateIntent({
        specVersion: '5',
        nodeId: 'timeline-proto',
        timeline: {
          extents: [{ id, frameRate: { numerator: 30, denominator: 1 }, frameCount: 10 }],
        },
      });
      expect(extents.some((item) => item.code === 'INTENT_ID_RESERVED'
        && item.path === '$.timeline.extents[0].id'), `extent:${id}`).toBe(true);
    }
  });

  it('rejects prototype-named nodeId and motion ids', () => {
    const node = validateIntent({ specVersion: '5', nodeId: '__proto__' });
    expect(node.some((item) => item.code === 'INTENT_ID_RESERVED' && item.path === '$.nodeId')).toBe(true);

    const motion = validateIntent({
      specVersion: '5',
      nodeId: 'motion-proto',
      layout: { mode: 'flow' },
      children: [{ id: 'a', type: 'rect' }],
      motions: [{ id: 'constructor', preset: 'fade-in', target: ['a'] }],
    });
    expect(motion.some((item) => item.code === 'INTENT_ID_RESERVED' && item.path === '$.motions[0].id')).toBe(true);
  });

  it('reports an unsupported child type instead of reading Object.prototype', () => {
    for (const type of ['constructor', 'toString', '__proto__', 'valueOf']) {
      let diagnostics: ReturnType<typeof validateIntent> | undefined;
      expect(() => {
        diagnostics = validateIntent({
          specVersion: '5',
          nodeId: 'child-type-proto',
          layout: { mode: 'flow' },
          children: [{ id: 'a', type }],
        });
      }, type).not.toThrow();
      expect(diagnostics!.some((item) => item.code === 'UNSUPPORTED_CHILD_KIND'
        && item.path === '$.children[0].type'), type).toBe(true);
    }
  });

  it('rejects an unknown prototype-named style cleanly', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'style-proto',
      style: 'constructor',
      children: [{ id: 'a', type: 'rect', size: { height: 40 } }],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('STYLE_NOT_REGISTERED');
    expect(result.errors.some((item) => /function/i.test(item.message) || /function/i.test(item.detail ?? ''))).toBe(false);
  });
});

describe('definition inputs / shapes / scene: prototype-named keys', () => {
  it('validateDefinitionInputs rejects extra prototype-named inputs', () => {
    const definition = cardDefinition();
    for (const key of PROTOTYPE_KEYS) {
      const inputs = parsedJson(`{"title":"ok","${key}":"extra"}`) as JsonObject;
      const diagnostics = validateDefinitionInputs(inputs, definition);
      expect(diagnostics.some((item) => item.code === 'DEFINITION_UNKNOWN_INPUT'
        && item.path === `$.inputs.${key}`), key).toBe(true);
    }
  });

  it('validateDefinitionInputs rejects extra prototype-named keys in nested objects', () => {
    const definition: NodeDefinition = {
      name: 'nested-keys',
      version: '1',
      accepts: { elements: ['rect'], relations: [], motions: [], instances: false },
      inputs: {
        properties: {
          config: {
            type: 'object',
            properties: { known: { type: 'string' } },
            additionalProperties: false,
          },
        },
        additionalProperties: false,
      },
      boundary: { anchors: ['left', 'right', 'top', 'bottom', 'center'], events: ['enter'] },
    };
    const inputs = parsedJson('{"config":{"known":"ok","toString":"extra"}}') as JsonObject;
    const diagnostics = validateDefinitionInputs(inputs, definition, '$.inputs', { specVersion: '6' });
    expect(diagnostics.some((item) => item.code === 'DEFINITION_UNKNOWN_INPUT'
      && item.path === '$.inputs.config.toString')).toBe(true);
  });

  it('compile rejects extra prototype-named root inputs', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'inputs-proto',
      definition: 'card',
      inputs: parsedJson('{"title":"ok","toString":"extra"}'),
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.some((item) => item.code === 'DEFINITION_UNKNOWN_INPUT'
      && item.path === '$.inputs.toString')).toBe(true);
  });

  it('shape input validation rejects unknown prototype-named inputs', () => {
    const shape = arrowShapeDefinition();
    for (const key of PROTOTYPE_KEYS) {
      const inputs = parsedJson(`{"${key}":"x"}`) as JsonObject;
      expect(validateShapeInputs(shape, inputs), key).toBe(`Unknown input "${key}" for shape "${shape.name}".`);
    }
  });

  it('instance boundary mapping keeps own __proto__ anchor/event names', () => {
    const boundary = {
      bounds: { x: 0, y: 0, width: 10, height: 10 },
      frameDomain: { frameRate: { numerator: 30, denominator: 1 }, frameCount: 10 },
      anchors: parsedJson('{"__proto__":{"x":1,"y":2}}'),
      events: parsedJson('{"__proto__":{"start":0,"end":1}}'),
      capabilities: { required: [], optional: [] },
    } as unknown as PublicNodeBoundary;
    const mapped = mapInstanceBoundary(boundary, {
      scale: { x: 1, y: 1 },
      translate: { x: 0, y: 0 },
    });
    expect(Object.hasOwn(mapped.anchors, '__proto__')).toBe(true);
    expect(Object.getPrototypeOf(mapped.anchors)).toBe(Object.prototype);
    expect((mapped.anchors as Record<string, unknown>)['__proto__']).toEqual({ x: 1, y: 2 });
    expect(Object.hasOwn(mapped.events, '__proto__')).toBe(true);
    expect(Object.getPrototypeOf(mapped.events)).toBe(Object.prototype);
    expect((mapped.events as Record<string, unknown>)['__proto__']).toEqual({ start: 0, end: 1 });
  });

  it('buildScene only resolves own binding/frame entries', () => {
    const expanded = {
      nodeId: 'scene-proto',
      definition: { name: 'freeform', version: '1' },
      elements: [],
      relations: [],
      instances: [{ id: 'toString', definition: { name: 'card', version: '1' }, frameOffset: 0, inputs: {}, size: 'auto' }],
    } as unknown as Parameters<typeof buildScene>[0];
    const layout = { frames: {}, paths: {} } as unknown as Parameters<typeof buildScene>[3];
    expect(() => buildScene(expanded, { width: 100, height: 100 }, {}, layout))
      .toThrow(/has no compiled boundary binding/);

    const elementExpanded = {
      nodeId: 'scene-proto',
      definition: { name: 'freeform', version: '1' },
      elements: [{ id: 'constructor', type: 'rect' }],
      relations: [],
      instances: [],
    } as unknown as Parameters<typeof buildScene>[0];
    expect(() => buildScene(elementExpanded, { width: 100, height: 100 }, {}, layout))
      .toThrow(/has no layout frame/);
  });

  it('style token lookups ignore Object.prototype members', () => {
    const style = { tokens: { spacing: { tight: 4 } } } as unknown as ExpandedStyle;
    expect(lookupSpacing('constructor' as unknown as SpacingScale, style)).toBeUndefined();
    expect(lookupSpacing('toString' as unknown as SpacingScale, style)).toBeUndefined();
  });

  it('definition registration rejects reserved input property names', () => {
    const definition = cardDefinition();
    const inputs = definition.inputs.properties as Record<string, unknown>;
    Object.defineProperty(inputs, '__proto__', {
      value: { type: 'string' },
      enumerable: true,
      configurable: true,
      writable: true,
    });
    expect(() => new NodeDefinitionRegistry().register(definition)).toThrow(/reserved input property name|__proto__/u);
  });
});

describe('artifact parsing: prototype-named keys', () => {
  async function demoArtifact(): Promise<NodeArtifact> {
    const result = await makeCompiler().compile(DEMO_INTENT, BASE_CONTEXT);
    if (!result.ok) throw new Error(`expected ok, got ${result.errors.map((item) => item.code).join(', ')}`);
    return result.artifact;
  }

  it('reports malicious relation part types without throwing raw TypeErrors', async () => {
    const artifact = await demoArtifact();
    for (const tag of ['toString', 'constructor', '__proto__']) {
      const corrupted = parsedJson(serializeArtifact(artifact)) as {
        scene: { relations: Array<{ parts?: unknown[] }> };
      };
      corrupted.scene.relations[0]!.parts = [{ type: tag, id: 'bad-part' }];
      let diagnostics: ReturnType<typeof validateArtifact> | undefined;
      expect(() => {
        diagnostics = validateArtifact(corrupted);
      }, tag).not.toThrow();
      expect(diagnostics!.map((item) => item.code), tag).toContain('ARTIFACT_INVALID');
      expect(() => parseArtifact(JSON.stringify(corrupted)), tag).toThrow(ArtifactError);
    }
  });

  it('rejects unknown top-level __proto__ fields as schema errors', async () => {
    const artifact = await demoArtifact();
    const corrupted = parsedJson(serializeArtifact(artifact)) as Record<string, unknown>;
    defineOwn(corrupted, '__proto__', { injected: true });
    const diagnostics = validateArtifact(corrupted);
    expect(diagnostics.some((item) => item.code === 'ARTIFACT_INVALID' && item.path === '$.__proto__')).toBe(true);
  });

  it('preserves a temporal window named __proto__ across validate/serialize/parse', async () => {
    const artifact = await demoArtifact();
    const base = parsedJson(serializeArtifact(artifact)) as {
      temporal: { windows: Record<string, unknown> };
    };
    defineOwn(base.temporal.windows, '__proto__', { start: 0, end: 5 });
    expect(validateArtifact(base)).toEqual([]);
    const text = serializeArtifact(base as unknown as NodeArtifact);
    expect(text).toContain('"__proto__"');
    const parsed = parseArtifact(text);
    expect(Object.hasOwn(parsed.temporal.windows, '__proto__')).toBe(true);
    expect((parsed.temporal.windows as Record<string, unknown>)['__proto__']).toEqual({ start: 0, end: 5 });
    expect(serializeArtifact(parsed)).toBe(text);
  });

  it('canonicalizeJson never re-throws JsonSafetyError on its own output', () => {
    const input = parsedJson('{"__proto__":{"a":1}}');
    const once = canonicalizeJson(input);
    expect(isPlainObject(once)).toBe(true);
    expect(() => canonicalizeJson(once)).not.toThrow();
    expect(() => canonicalizeJson(parsedJson(JSON.stringify(once)))).not.toThrow();
    expect(JsonSafetyError).toBeDefined();
  });
});
