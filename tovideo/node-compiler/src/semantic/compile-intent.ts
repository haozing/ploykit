import type { Outcome, Diagnostic } from '../contract/diagnostics.js';
import { diagnostic, hasErrors } from '../contract/diagnostics.js';
import { boundaryDeclaresAnchor } from '../contract/boundary.js';
import type { NodeIntent } from '../contract/intent.js';
import { canonicalizeJson, JsonSafetyError } from '../contract/json.js';
import type { NodeSpec } from '../contract/node.js';
import type { SemanticCapabilityCatalog } from '../contract/semantics.js';
import type { MotionMood, StyleRef } from '../contract/style.js';
import type { NodeDefinitionRegistry } from '../scene/definitions.js';
import { validateDefinitionInputs } from './definition-inputs.js';
import { normalizeIntent } from './normalize.js';
import { validateReferences } from './references.js';
import { validateIntent } from './validate.js';

export interface SemanticCompileInput {
  intent: unknown;
  definitions: NodeDefinitionRegistry;
  /** Fallback definition name when the intent names none. */
  defaultDefinition: string;
  /** Default style name carried by the node context. */
  defaultStyleName: string;
  /** Resolved style version for every registered style name (from the Set). */
  styleVersions: Readonly<Record<string, string>>;
  defaultMotionMood: MotionMood;
  /**
   * The selected Algorithm Set's capability catalog. When present, semantic
   * values (motion presets, relation kinds, size/placement words) must be
   * published by it; when omitted, the protocol vocabulary is used as fallback.
   */
  semantics?: SemanticCapabilityCatalog;
  /** True only for trusted DefinitionTemplate expansions (slot placeholders). */
  allowSlots?: boolean;
  /** True only for trusted DefinitionTemplate expansions (named publication). */
  allowPublish?: boolean;
  /** Agent-provided slot contents, keyed by placeholder name. */
  slotContents?: Record<string, NodeIntent>;
}

function asNodeIntent(value: unknown): NodeIntent {
  return value as NodeIntent;
}

function unsafeIntent(error: unknown): Outcome<NodeSpec> {
  const failure = error instanceof JsonSafetyError
    ? diagnostic({
      code: 'INTENT_NON_SERIALIZABLE',
      phase: 'intent',
      path: error.path,
      message: error.message,
    })
    : diagnostic({
      code: 'INTENT_NON_SERIALIZABLE',
      phase: 'intent',
      path: '$',
      message: 'Intent is not JSON-safe.',
      detail: error instanceof Error ? error.message : String(error),
    });
  return { ok: false, errors: [failure], diagnostics: [failure] };
}

/**
 * The semantic layer only decides whether the intent can be understood:
 * structure, definition inputs, local references, defaults and naming.
 *
 * The whole intent is canonicalized first: one gate rejects functions,
 * undefined, class instances, cycles and -0 for root inputs and nested child
 * inputs alike.
 */
export function compileIntent(input: SemanticCompileInput): Outcome<NodeSpec> {
  let canonical;
  try {
    canonical = canonicalizeJson(input.intent);
  } catch (error) {
    return unsafeIntent(error);
  }

  const structural = validateIntent(canonical, input.semantics, {
    allowSlots: input.allowSlots === true,
    allowPublish: input.allowPublish === true,
  });
  if (hasErrors(structural)) {
    return { ok: false, errors: structural.filter((item) => item.severity === 'error'), diagnostics: structural };
  }
  const intent = asNodeIntent(canonical);

  const definitionName = intent.definition ?? input.defaultDefinition;
  let definition;
  try {
    definition = input.definitions.get(definitionName);
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    const failure = diagnostic({
      code: 'DEFINITION_NOT_FOUND',
      phase: 'definition',
      path: '$.definition',
      message: `Node definition "${definitionName}" is not registered.`,
      detail: message,
    });
    return { ok: false, errors: [failure], diagnostics: [failure] };
  }

  const diagnostics: Diagnostic[] = [
    ...validateDefinitionInputs(intent.inputs, definition, '$.inputs', { specVersion: intent.specVersion }),
  ];
  const references = validateReferences(intent, input.definitions);
  diagnostics.push(...references.diagnostics);

  // Validate every black-box child against the definition it names. Groups are
  // containers in the same child tree, so nested instances are checked too.
  for (const entry of references.index.tree.entries) {
    const child = entry.child;
    if (child.type !== 'node-instance') continue;
    let childDefinition;
    try {
      childDefinition = input.definitions.get(child.definition);
    } catch (error) {
      diagnostics.push(diagnostic({
        code: 'DEFINITION_NOT_FOUND',
        phase: 'definition',
        path: `${entry.path}.definition`,
        message: `Node definition "${child.definition}" is not registered.`,
        detail: error instanceof Error ? error.message : String(error),
      }));
      continue;
    }
    if (childDefinition.template === undefined) {
      diagnostics.push(diagnostic({
        code: 'DEFINITION_NOT_INSTANTIABLE',
        phase: 'definition',
        path: `${entry.path}.definition`,
        message: `Node definition "${child.definition}" cannot be used as a black-box instance.`,
        detail: 'The definition must provide a template. accepts.instances only controls nested instances inside it.',
      }));
      continue;
    }
    diagnostics.push(...validateDefinitionInputs(child.inputs, childDefinition, `${entry.path}.inputs`, { specVersion: intent.specVersion }));
  }

  // Explicit anchors on an instance must be part of its public boundary.
  for (const [index, relation] of (intent.relations ?? []).entries()) {
    for (const side of ['from', 'to', 'target'] as const) {
      const endpoint = relation[side];
      if (endpoint === undefined) continue;
      if (endpoint.anchor === undefined || endpoint.anchor === 'auto') continue;
      const child = references.index.tree.byId.get(endpoint.ref)?.child;
      if (!child) continue;
      if (child.type !== 'node-instance') {
        // Named anchors belong to black-box instances; an element endpoint
        // keeps the closed side vocabulary (Artifact v9 has no named sides).
        if (!['left', 'right', 'top', 'bottom', 'auto'].includes(endpoint.anchor)) {
          diagnostics.push(diagnostic({
            code: 'INTENT_ENUM',
            phase: 'intent',
            path: `$.relations[${index}].${side}.anchor`,
            message: `Element "${child.id}" does not accept anchor "${endpoint.anchor}".`,
            detail: 'Element endpoints accept left/right/top/bottom/auto; named anchors belong to black-box instances.',
          }));
        }
        continue;
      }
      let childDefinition;
      try {
        childDefinition = input.definitions.get(child.definition);
      } catch {
        continue;
      }
      if (!boundaryDeclaresAnchor(childDefinition.boundary, endpoint.anchor)) {
        diagnostics.push(diagnostic({
          code: 'BOUNDARY_ANCHOR_MISSING',
          phase: 'boundary',
          path: `$.relations[${index}].${side}.anchor`,
          message: `Instance "${child.id}" does not expose the anchor "${endpoint.anchor}".`,
          detail: `Public anchors: ${[
            ...childDefinition.boundary.anchors,
            ...(childDefinition.boundary.anchorPatterns ?? []),
          ].join(', ')}.`,
          ref: child.id,
        }));
      }
    }
  }

  // Style version has exactly one source: the Algorithm Set selection. The
  // intent may override the name, never the version.
  const requestedStyle = intent.style;
  const styleName = requestedStyle ?? input.defaultStyleName;
  const styleVersion = Object.hasOwn(input.styleVersions, styleName)
    ? input.styleVersions[styleName]
    : undefined;
  if (styleVersion === undefined) {
    const failure = diagnostic({
      code: 'STYLE_NOT_REGISTERED',
      phase: 'capability',
      path: requestedStyle !== undefined ? '$.style' : '$.styleRef',
      message: `Style "${styleName}" is not selected by this Algorithm Set.`,
      detail: `Selected styles: ${Object.keys(input.styleVersions).join(', ') || '(none)'}.`,
    });
    return { ok: false, errors: [failure], diagnostics: [failure] };
  }
  const style: StyleRef = { name: styleName, version: styleVersion };
  const motionMood: MotionMood = intent.motionMood ?? input.defaultMotionMood;

  if (hasErrors(diagnostics)) {
    return { ok: false, errors: diagnostics.filter((item) => item.severity === 'error'), diagnostics };
  }

  const normalized = normalizeIntent({
    intent,
    index: references.index,
    definition,
    definitions: input.definitions,
    style,
    motionMood,
    defaultDefinition: input.defaultDefinition,
    ...(input.slotContents !== undefined ? { slotContents: input.slotContents } : {}),
  });  diagnostics.push(...normalized.diagnostics);
  if (hasErrors(diagnostics)) {
    return { ok: false, errors: diagnostics.filter((item) => item.severity === 'error'), diagnostics };
  }
  return { ok: true, value: normalized.spec, diagnostics };
}
