import { describe, expect, it } from 'vitest';

import {
  DECLARATION_DIAGNOSTIC_CODES,
  DECLARATION_SPEC_VERSION,
  compileComponentDeclaration,
  declarationHash,
  MAX_DECLARATION_CHILDREN,
  MAX_DECLARATION_INPUT_PROPERTIES,
  MAX_DECLARATION_STRING_LENGTH,
  type ComponentDeclaration,
} from '../src/index.js';
import { createTestPackContext } from '../src/testing.js';

const context = createTestPackContext();
/** The real baseline Algorithm Set; its motion selection is what core validated. */
const ALGORITHM_SET = context.algorithms.getSet('studio-default@4');

/**
 * A quote banner. Deliberately not the prototype's `ai-stat-callout`: a
 * different structure (accent bar + quote + attribution), so these tests do
 * not merely replay the probe.
 */
function quoteBanner(): ComponentDeclaration {
  return {
    specVersion: '1',
    name: 'quote-banner',
    version: '1',
    description: 'A pull quote on an accent bar.',
    component: {
      category: 'narrative',
      variants: { tones: ['default', 'accent'], densities: ['normal'], orientations: ['auto'] },
      constraints: { minViewport: { width: 320, height: 180 }, emptyInput: 'reject', overflow: 'ellipsis' },
    },
    inputs: {
      properties: {
        quote: { type: 'string', required: true, maxLength: 120 },
        attribution: { type: 'string', maxLength: 40 },
      },
      additionalProperties: false,
    },
    template: {
      layout: { mode: 'free', padding: 0 },
      children: [
        {
          id: 'bar',
          type: 'rect',
          frame: { x: 24, y: 'vh-56', width: 6, height: 40 },
          radius: 'pill',
          fill: 'accent',
          role: 'decoration',
        },
        {
          id: 'quote',
          type: 'text',
          text: '$inputs.quote',
          textStyle: 'title',
          frame: { x: 48, y: 32, width: 'vw-80', height: 'vh-112' },
          role: 'title',
        },
        {
          id: 'who',
          type: 'text',
          text: '$inputs.attribution ?? ""',
          textStyle: 'label',
          frame: { x: 48, y: 'vh-48', width: 'vw-96', height: 32 },
          role: 'label',
        },
      ],
      motions: [
        { id: 'bar-in', preset: 'pop-in', target: 'bar' },
        { id: 'text-in', preset: 'fade-in', target: ['quote', 'who'] },
      ],
      timeline: { end: 60 },
    },
  };
}

type Mutable = Record<string, any>;

/**
 * The resolved frame of one expanded child. A path carries no frame, so the
 * union is narrowed by `type` before `.frame` is read.
 */
function frameOf(
  intent: { children?: ReadonlyArray<{ id: string; type: string; frame?: unknown }> },
  id: string,
): unknown {
  const child = (intent.children ?? []).find((item) => item.id === id);
  if (child === undefined) throw new Error(`expanded intent has no child "${id}"`);
  return child.type === 'path' ? undefined : child.frame;
}
/** A deep-cloned, freely mutable copy so one case cannot leak into the next. */
function mutated(mutate: (draft: Mutable) => void): unknown {
  const draft = JSON.parse(JSON.stringify(quoteBanner())) as Mutable;
  mutate(draft);
  return draft;
}

/**
 * The smallest self-consistent declaration: one input, one child that reads
 * it, no motions. Budget tests vary exactly one dimension of this, so a
 * failure can only come from the budget under test and never from a dangling
 * reference left behind by the mutation.
 */
function minimal(): ComponentDeclaration {
  return {
    specVersion: '1',
    name: 'minimal',
    version: '1',
    inputs: {
      properties: { text: { type: 'string', required: true } },
      additionalProperties: false,
    },
    template: {
      children: [
        {
          id: 'label',
          type: 'text',
          text: '$inputs.text',
          frame: { x: 0, y: 0, width: 'vw', height: 'vh' },
        },
      ],
      timeline: { end: 30 },
    },
  };
}

/** A small inert rect; N of them only exercise the child-count budget. */
function filler(index: number): ComponentDeclaration['template']['children'][number] {
  return { id: `c${index}`, type: 'rect', frame: { x: 0, y: 0, width: 8, height: 8 } };
}

function codesOf(declaration: unknown): string[] {
  const result = compileComponentDeclaration(declaration, { algorithmSet: ALGORITHM_SET });
  return result.ok ? [] : result.errors.map((error) => error.code);
}

function expectRejected(declaration: unknown, code: string): void {
  const result = compileComponentDeclaration(declaration, { algorithmSet: ALGORITHM_SET });
  expect(result.ok).toBe(false);
  if (result.ok) return;
  expect(result.errors.length).toBeGreaterThan(0);
  expect(result.errors.map((error) => error.code)).toContain(code);
  // Every declaration diagnostic is an error at the definition phase.
  for (const error of result.errors) {
    expect(error.severity).toBe('error');
    expect(error.phase).toBe('definition');
    expect(DECLARATION_DIAGNOSTIC_CODES).toContain(error.code);
  }
  // A rejection never carries a definition.
  expect(result.definition).toBeUndefined();
}

describe('compileComponentDeclaration: positive', () => {
  it('compiles a well-formed declaration into a NodeDefinition', () => {
    const result = compileComponentDeclaration(quoteBanner(), { algorithmSet: ALGORITHM_SET });

    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.diagnostics).toEqual([]);
    expect(result.definition.name).toBe('quote-banner');
    expect(result.definition.version).toBe('1');
    expect(typeof result.definition.template).toBe('function');
    // Accepts are derived from the template, not authored separately.
    expect(result.definition.accepts).toEqual({
      elements: ['rect', 'text'],
      relations: [],
      motions: ['pop-in', 'fade-in'],
      instances: false,
    });
    expect(result.definition.boundary).toEqual({
      anchors: ['left', 'right', 'top', 'bottom', 'center'],
      events: ['enter', 'complete'],
    });
  });

  it('passes the input schema through unchanged', () => {
    const declaration = quoteBanner();
    const result = compileComponentDeclaration(declaration, { algorithmSet: ALGORITHM_SET });
    if (!result.ok) throw new Error('expected a compiled declaration');
    expect(result.definition.inputs).toEqual(declaration.inputs);
  });

  it('expands the template against the viewport it is given', () => {
    const result = compileComponentDeclaration(quoteBanner(), { algorithmSet: ALGORITHM_SET });
    if (!result.ok || result.definition.template === undefined) throw new Error('expected a template');

    const intent = result.definition.template({
      instanceId: 'node-1',
      inputs: { quote: '声明式组件让 Agent 只写数据。', attribution: '—— 阶段 2' },
      viewport: { width: 960, height: 540 },
    });

    expect(intent.specVersion).toBe('5');
    expect(intent.nodeId).toBe('node-1');
    expect(intent.layout).toEqual({ mode: 'free', padding: 0 });
    // `vh-56` -> 540 - 56; `vw-80` -> 960 - 80.
    expect(frameOf(intent, 'bar')).toEqual({ x: 24, y: 484, width: 6, height: 40 });
    expect(frameOf(intent, 'quote')).toEqual({ x: 48, y: 32, width: 880, height: 428 });
    expect(frameOf(intent, 'who')).toEqual({ x: 48, y: 492, width: 864, height: 32 });
  });

  it('resolves text expressions from the call inputs', () => {
    const result = compileComponentDeclaration(quoteBanner(), { algorithmSet: ALGORITHM_SET });
    if (!result.ok || result.definition.template === undefined) throw new Error('expected a template');

    const intent = result.definition.template({
      instanceId: 'n',
      inputs: { quote: '引文', attribution: '署名' },
      viewport: { width: 400, height: 300 },
    });
    const texts = (intent.children ?? [])
      .filter((child) => child.type === 'text')
      .map((child) => (child.type === 'text' ? child.text : ''));
    expect(texts).toEqual(['引文', '署名']);
  });

  it('falls back to an empty string for an omitted optional input', () => {
    const result = compileComponentDeclaration(quoteBanner(), { algorithmSet: ALGORITHM_SET });
    if (!result.ok || result.definition.template === undefined) throw new Error('expected a template');

    const intent = result.definition.template({
      instanceId: 'n',
      inputs: { quote: '引文' },
      viewport: { width: 400, height: 300 },
    });
    const who = (intent.children ?? []).find((child) => child.id === 'who');
    expect(who?.type === 'text' ? who.text : undefined).toBe('');
  });

  it('is responsive: the same declaration resolves to different frames per viewport', () => {
    const result = compileComponentDeclaration(quoteBanner(), { algorithmSet: ALGORITHM_SET });
    if (!result.ok || result.definition.template === undefined) throw new Error('expected a template');
    const inputs = { quote: 'q', attribution: 'a' };

    const wide = result.definition.template({ instanceId: 'n', inputs, viewport: { width: 960, height: 540 } });
    const narrow = result.definition.template({ instanceId: 'n', inputs, viewport: { width: 640, height: 360 } });

    expect(frameOf(wide, 'quote')).toEqual({ x: 48, y: 32, width: 880, height: 428 });
    // Recompiled at the new size (not scaled): x stays 48, width follows vw-80.
    expect(frameOf(narrow, 'quote')).toEqual({ x: 48, y: 32, width: 560, height: 248 });
  });

  it('forwards motion and timeline to the expanded intent', () => {
    const result = compileComponentDeclaration(quoteBanner(), { algorithmSet: ALGORITHM_SET });
    if (!result.ok || result.definition.template === undefined) throw new Error('expected a template');

    const intent = result.definition.template({
      instanceId: 'n',
      inputs: { quote: 'q' },
      viewport: { width: 400, height: 300 },
    });
    expect(intent.motions).toEqual([
      { id: 'bar-in', preset: 'pop-in', target: 'bar' },
      { id: 'text-in', preset: 'fade-in', target: ['quote', 'who'] },
    ]);
    expect(intent.timeline).toEqual({ end: 60 });
  });
});

describe('compileComponentDeclaration: identity and determinism', () => {
  it('gives the same declaration the same hash every time', () => {
    const first = compileComponentDeclaration(quoteBanner(), { algorithmSet: ALGORITHM_SET });
    const second = compileComponentDeclaration(quoteBanner(), { algorithmSet: ALGORITHM_SET });
    expect(first.ok && second.ok).toBe(true);
    if (!first.ok || !second.ok) return;
    expect(first.declarationHash).toBe(second.declarationHash);
    expect(first.declarationHash).toMatch(/^[0-9a-f]{64}$/u);
  });

  it('is independent of object key order', () => {
    expect(declarationHash({ b: 1, a: 2 })).toBe(declarationHash({ a: 2, b: 1 }));
  });

  it('changes the hash when the declaration changes', () => {
    const original = declarationHash(quoteBanner());
    const edited = declarationHash(mutated((draft) => { draft.template.timeline.end = 61; }));
    expect(original).toBeDefined();
    expect(edited).not.toBe(original);
  });

  it('matches the exported declarationHash function', () => {
    const declaration = quoteBanner();
    const result = compileComponentDeclaration(declaration, { algorithmSet: ALGORITHM_SET });
    if (!result.ok) throw new Error('expected a compiled declaration');
    expect(result.declarationHash).toBe(declarationHash(declaration));
  });

  it('publishes the spec version it implements', () => {
    expect(DECLARATION_SPEC_VERSION).toBe('1');
  });

  it('has no hash for a value that is not JSON', () => {
    expect(declarationHash({ x: () => 1 })).toBeUndefined();
    expect(declarationHash(undefined)).toBeUndefined();
  });

  it('does not mutate the declaration it is given', () => {
    const declaration = quoteBanner();
    const before = JSON.stringify(declaration);
    compileComponentDeclaration(declaration, { algorithmSet: ALGORITHM_SET });
    expect(JSON.stringify(declaration)).toBe(before);
  });

  it('is isolated from the caller mutating the declaration afterwards', () => {
    const declaration = mutated(() => undefined) as ComponentDeclaration;
    const result = compileComponentDeclaration(declaration, { algorithmSet: ALGORITHM_SET });
    if (!result.ok) throw new Error('expected a compiled declaration');

    declaration.name = 'renamed';
    declaration.template.children[0]!.id = 'renamed-child';
    declaration.template.timeline.end = 1;

    expect(result.definition.name).toBe('quote-banner');
    const intent = result.definition.template!({ instanceId: 'n', inputs: { quote: 'q' }, viewport: { width: 400, height: 300 } });
    expect((intent.children ?? []).map((child) => child.id)).toEqual(['bar', 'quote', 'who']);
    expect(intent.timeline).toEqual({ end: 60 });
  });
});

describe('compileComponentDeclaration: rejected declarations', () => {
  it('rejects a style key outside the declarable whitelist (filter)', () => {
    expectRejected(
      mutated((draft) => { draft.template.children[1].filter = 'blur(4px)'; }),
      'DECLARATION_STYLE_KEY_FORBIDDEN',
    );
  });

  it('rejects a style key outside the declarable whitelist (opacity)', () => {
    expectRejected(
      mutated((draft) => { draft.template.children[1].opacity = 0.5; }),
      'DECLARATION_STYLE_KEY_FORBIDDEN',
    );
  });

  it('rejects a style key outside the declarable whitelist (fontFamily)', () => {
    expectRejected(
      mutated((draft) => { draft.template.children[1].fontFamily = 'Comic Sans MS'; }),
      'DECLARATION_STYLE_KEY_FORBIDDEN',
    );
  });

  it('rejects a style key outside the declarable whitelist (fontSize)', () => {
    expectRejected(
      mutated((draft) => { draft.template.children[1].fontSize = 99; }),
      'DECLARATION_STYLE_KEY_FORBIDDEN',
    );
  });

  it('rejects arithmetic in a frame length', () => {
    const declaration = mutated((draft) => { draft.template.children[0].frame.width = 'vw*2'; });
    expectRejected(declaration, 'DECLARATION_EXPRESSION_INVALID');
  });

  it('rejects code in a text value', () => {
    const declaration = mutated((draft) => { draft.template.children[1].text = '${process.exit(1)}'; });
    expectRejected(declaration, 'DECLARATION_TEXT_EXPRESSION_INVALID');
  });

  it('rejects a motion preset the Algorithm Set does not select', () => {
    const declaration = mutated((draft) => { draft.template.motions[0].preset = 'explode'; });
    expectRejected(declaration, 'DECLARATION_MOTION_PRESET_UNKNOWN');
  });

  it('rejects a motion target that names no child', () => {
    const declaration = mutated((draft) => { draft.template.motions[0].target = 'nope'; });
    expectRejected(declaration, 'DECLARATION_MOTION_TARGET_UNKNOWN');
  });

  it('rejects a text expression that reads an undeclared input', () => {
    const declaration = mutated((draft) => { draft.template.children[1].text = '$inputs.nope'; });
    expectRejected(declaration, 'DECLARATION_INPUT_UNKNOWN');
  });

  it('rejects an unsupported spec version', () => {
    const declaration = mutated((draft) => { draft.specVersion = '2'; });
    expectRejected(declaration, 'DECLARATION_SPEC_VERSION_UNSUPPORTED');
  });

  it('rejects a field that is not part of ComponentDeclaration@1', () => {
    // An attempt to smuggle algorithms in through the declaration.
    const declaration = mutated((draft) => { draft.algorithms = { motion: { 'custom-pulse': 'v9' } }; });
    expectRejected(declaration, 'DECLARATION_UNKNOWN_FIELD');
  });

  it('rejects a name that is not lower-case kebab-case', () => {
    expectRejected(mutated((draft) => { draft.name = 'Bad Name'; }), 'DECLARATION_NAME_INVALID');
    expectRejected(mutated((draft) => { draft.name = 'card@2'; }), 'DECLARATION_NAME_INVALID');
  });

  it('rejects duplicate child ids', () => {
    const declaration = mutated((draft) => {
      draft.template.children.push({ id: 'bar', type: 'rect', frame: { x: 0, y: 0, width: 1, height: 1 } });
    });
    expectRejected(declaration, 'DECLARATION_DUPLICATE_ID');
  });

  it('rejects nesting: no node instances, groups or slots', () => {
    for (const type of ['node-instance', 'group', 'slot', 'script', 'style']) {
      const declaration = mutated((draft) => {
        draft.template.children.push({ id: 'extra', type, frame: { x: 0, y: 0, width: 1, height: 1 } });
      });
      expectRejected(declaration, 'DECLARATION_PRIMITIVE_UNSUPPORTED');
    }
  });

  it('rejects any layout other than free', () => {
    for (const mode of ['flow', 'overlay', 'grid']) {
      expectRejected(mutated((draft) => { draft.template.layout = { mode }; }), 'DECLARATION_FIELD_INVALID');
    }
  });

  it('rejects inputs that are not closed', () => {
    const open = mutated((draft) => { draft.inputs.additionalProperties = true; });
    expectRejected(open, 'DECLARATION_FIELD_INVALID');
  });

  it('rejects a child without an explicit frame', () => {
    const declaration = mutated((draft) => { delete draft.template.children[1].frame; });
    expectRejected(declaration, 'DECLARATION_FIELD_INVALID');
  });

  it('rejects a declaration that is not an object', () => {
    expectRejected(null, 'DECLARATION_INVALID');
    expectRejected('quote-banner', 'DECLARATION_INVALID');
    expectRejected([], 'DECLARATION_INVALID');
  });

  it('reports every declaration diagnostic as phase=definition / severity=error', () => {
    const declaration = mutated((draft) => {
      draft.template.children[0].filter = 'blur(2px)';
      draft.template.motions[0].preset = 'explode';
      draft.specVersion = '9';
    });
    const result = compileComponentDeclaration(declaration, { algorithmSet: ALGORITHM_SET });
    if (result.ok) throw new Error('expected a rejection');
    expect(result.errors.length).toBeGreaterThanOrEqual(3);
    expect(result.diagnostics).toEqual(result.errors);
    for (const error of result.errors) {
      expect(error.phase).toBe('definition');
      expect(error.severity).toBe('error');
    }
  });

  it('reports one problem once, even when two checks see it', () => {
    const declaration = mutated((draft) => { draft.description = 'a'.repeat(MAX_DECLARATION_STRING_LENGTH + 1); });
    const result = compileComponentDeclaration(declaration, { algorithmSet: ALGORITHM_SET });
    if (result.ok) throw new Error('expected a rejection');
    expect(result.errors).toHaveLength(1);
    expect(result.errors[0]?.code).toBe('DECLARATION_BUDGET_EXCEEDED');
    expect(result.errors[0]?.path).toBe('$.description');
  });
});

describe('compileComponentDeclaration: budgets', () => {
  it('documents the three budgets', () => {
    expect(MAX_DECLARATION_CHILDREN).toBe(64);
    expect(MAX_DECLARATION_STRING_LENGTH).toBe(2000);
    expect(MAX_DECLARATION_INPUT_PROPERTIES).toBe(32);
  });

  describe('children', () => {
    function withChildren(count: number): unknown {
      const declaration = minimal();
      // The text child stays (it reads the input); fillers only add count.
      declaration.template.children.push(
        ...Array.from({ length: count - 1 }, (_, index) => filler(index)),
      );
      return declaration;
    }

    it('allows exactly MAX_DECLARATION_CHILDREN children', () => {
      expect(codesOf(withChildren(MAX_DECLARATION_CHILDREN))).toEqual([]);
    });

    it(`rejects ${MAX_DECLARATION_CHILDREN + 1} children`, () => {
      expectRejected(withChildren(MAX_DECLARATION_CHILDREN + 1), 'DECLARATION_BUDGET_EXCEEDED');
    });

    it('reports the budget at the children path only', () => {
      const result = compileComponentDeclaration(withChildren(MAX_DECLARATION_CHILDREN + 1), {
        algorithmSet: ALGORITHM_SET,
      });
      if (result.ok) throw new Error('expected a rejection');
      expect(result.errors).toHaveLength(1);
      expect(result.errors[0]?.path).toBe('$.template.children');
      expect(result.errors[0]?.message).toContain(String(MAX_DECLARATION_CHILDREN + 1));
    });
  });

  describe('string length', () => {
    it('allows a string of exactly MAX_DECLARATION_STRING_LENGTH characters', () => {
      const declaration = minimal();
      declaration.description = 'a'.repeat(MAX_DECLARATION_STRING_LENGTH);
      expect(codesOf(declaration)).toEqual([]);
    });

    it('rejects a string one character over the budget', () => {
      const declaration = minimal();
      declaration.description = 'a'.repeat(MAX_DECLARATION_STRING_LENGTH + 1);
      expectRejected(declaration, 'DECLARATION_BUDGET_EXCEEDED');
    });

    it('bounds literal text inside the template too', () => {
      const declaration = minimal();
      const label = declaration.template.children[0];
      if (label?.type !== 'text') throw new Error('minimal() must start with a text child');
      label.text = 'b'.repeat(MAX_DECLARATION_STRING_LENGTH + 1);
      expectRejected(declaration, 'DECLARATION_BUDGET_EXCEEDED');
    });

    it('bounds an input key that is itself too long', () => {
      const declaration = minimal();
      declaration.inputs = {
        properties: { ['k'.repeat(MAX_DECLARATION_STRING_LENGTH + 1)]: { type: 'string' } },
        additionalProperties: false,
      };
      expectRejected(declaration, 'DECLARATION_BUDGET_EXCEEDED');
    });
  });

  describe('input properties', () => {
    function withInputs(count: number): unknown {
      const declaration = minimal();
      const properties: Record<string, { type: 'string'; required?: boolean }> = {
        text: { type: 'string', required: true },
      };
      // `text` (which the template reads) is one of the `count` properties.
      for (let index = 0; index < count - 1; index += 1) properties[`k${index}`] = { type: 'string' };
      declaration.inputs.properties = properties;
      return declaration;
    }

    it('allows exactly MAX_DECLARATION_INPUT_PROPERTIES inputs', () => {
      const declaration = withInputs(MAX_DECLARATION_INPUT_PROPERTIES);
      expect(Object.keys((declaration as ComponentDeclaration).inputs.properties)).toHaveLength(MAX_DECLARATION_INPUT_PROPERTIES);
      expect(codesOf(declaration)).toEqual([]);
    });

    it(`rejects ${MAX_DECLARATION_INPUT_PROPERTIES + 1} inputs`, () => {
      expectRejected(withInputs(MAX_DECLARATION_INPUT_PROPERTIES + 1), 'DECLARATION_BUDGET_EXCEEDED');
    });
  });
});

describe('compileComponentDeclaration: frame domain (resolved at template time)', () => {
  function templateFor(mutate: (draft: Mutable) => void) {
    const result = compileComponentDeclaration(mutated(mutate), { algorithmSet: ALGORITHM_SET });
    if (!result.ok || result.definition.template === undefined) {
      throw new Error(`expected a compiled declaration, got ${JSON.stringify(result.ok ? [] : result.errors)}`);
    }
    return result.definition.template;
  }

  const inputs = { quote: 'q' };
  const viewport = { width: 960, height: 540 };

  it('rejects a frame that starts outside the viewport', () => {
    const template = templateFor((draft) => { draft.template.children[0].frame.x = 4000; });
    expect(() => template({ instanceId: 'n', inputs, viewport })).toThrowError(/DECLARATION_FRAME_OUTSIDE|viewport/u);
  });

  it('rejects a frame whose width runs past the viewport', () => {
    const template = templateFor((draft) => { draft.template.children[0].frame.width = 'vw'; });
    expect(() => template({ instanceId: 'n', inputs, viewport })).toThrowError(/viewport/u);
  });

  it('rejects a negative length', () => {
    const template = templateFor((draft) => { draft.template.children[0].frame.width = 'vw-2000'; });
    expect(() => template({ instanceId: 'n', inputs, viewport })).toThrowError(/viewport|positive/u);
  });

  it('rejects a zero-size frame', () => {
    const template = templateFor((draft) => { draft.template.children[0].frame.width = 0; });
    expect(() => template({ instanceId: 'n', inputs, viewport })).toThrowError(/viewport|positive/u);
  });

  it('carries the stable code on the thrown error so core can surface it', () => {
    const template = templateFor((draft) => { draft.template.children[0].frame.x = 4000; });
    let caught: unknown;
    try {
      template({ instanceId: 'n', inputs, viewport });
    } catch (error) {
      caught = error;
    }
    expect(caught).toBeInstanceOf(Error);
    expect((caught as { code?: string }).code).toBe('DECLARATION_FRAME_OUTSIDE');
  });

  it('is viewport-relative: the same frame fits a wide viewport and not a narrow one', () => {
    // bar.frame = { x: 900, width: 6 }. Its right edge is 906, so it fits any
    // viewport at least 906 wide and leaves a smaller one.
    const template = templateFor((draft) => { draft.template.children[0].frame.x = 900; });
    const run = (size: { width: number; height: number }) => () =>
      template({ instanceId: 'n', inputs, viewport: size });

    expect(run({ width: 1280, height: 720 })).not.toThrow();
    expect(run({ width: 960, height: 540 })).not.toThrow();
    expect(run({ width: 906, height: 540 })).not.toThrow();
    expect(run({ width: 905, height: 540 })).toThrowError(/viewport/u);
    expect(run({ width: 480, height: 270 })).toThrowError(/viewport/u);
  });

  it('checks the far edge with the whole frame, not the position alone', () => {
    // A position inside the viewport whose width runs past the far edge.
    const template = templateFor((draft) => {
      draft.template.children[0].frame = { x: 24, y: 0, width: 'vw', height: 40 };
    });
    // 24 + 960 > 960
    expect(() => template({ instanceId: 'n', inputs, viewport })).toThrowError(/viewport/u);
  });

  it('checks every child, not only the first', () => {
    const template = templateFor((draft) => { draft.template.children[2].frame.y = 4000; });
    expect(() => template({ instanceId: 'n', inputs, viewport })).toThrowError(/"who"/u);
  });

  it('still expands other viewports after a rejection (the template is stateless)', () => {
    const template = templateFor((draft) => { draft.template.children[0].frame.x = 900; });
    expect(() => template({ instanceId: 'n', inputs, viewport: { width: 480, height: 270 } })).toThrow();
    const again = template({ instanceId: 'n', inputs, viewport });
    // Every child of this declaration is framed (none is a path).
    expect((again.children ?? []).map((child) => child.id)).toEqual(['bar', 'quote', 'who']);
    expect(frameOf(again, 'bar')).toEqual({ x: 900, y: 484, width: 6, height: 40 });
  });
});
