import type { ArtifactBundle } from '../contract/artifact.js';
import type { NodeContext } from '../contract/context.js';
import type { Diagnostic, Outcome } from '../contract/diagnostics.js';
import { diagnostic, hasErrors } from '../contract/diagnostics.js';
import type { NodeIntent } from '../contract/intent.js';
import type { MeasurementSnapshot, MeasuredText } from '../contract/measurements.js';
import type { SpecInstance } from '../contract/node.js';
import type { StyleRef } from '../contract/style.js';
import type { DefinitionTemplate } from '../scene/definitions.js';
import { seedFrom } from '../solver/geometry/rough.js';
import { templateTextStyles, type TemplateTextStyles } from './template-roles.js';
import type { ChildCompileInput } from './types.js';

/** Guards against definition cycles that slip past the template stack check. */
export const MAX_NODE_DEPTH = 8;

function prefixPath(path: string, prefix: string): string {
  if (path === '$') return prefix;
  return path.startsWith('$') ? `${prefix}${path.slice(1)}` : `${prefix}.${path}`;
}

function prefixDiagnostic(item: Diagnostic, index: number): Diagnostic {
  return { ...item, path: prefixPath(item.path, `$.children[${index}]`) };
}

function resolveChildStyle(instanceStyleName: string | undefined, input: ChildCompileInput): StyleRef | undefined {
  const name = instanceStyleName ?? input.parentStyle.name;
  const version = Object.hasOwn(input.styleVersions, name) ? input.styleVersions[name] : undefined;
  if (version === undefined) return undefined;
  return { name, version };
}

type TemplateExpansion =
  | { ok: true; intent: NodeIntent }
  | { ok: false; failure: Diagnostic };

/** A child inherits the host's type scale; an unset one stays unset, so its context hash is unchanged. */
function inheritedTypeScale(parentContext: NodeContext): { typeScale?: number } {
  return parentContext.typeScale !== undefined ? { typeScale: parentContext.typeScale } : {};
}

/** The roles a child template's text will be laid out with, at the inherited scale. */
function childTemplateTextStyles(input: ChildCompileInput, styleRef: StyleRef): TemplateTextStyles | undefined {
  try {
    const algorithmSet = input.services.algorithms.getSet(input.parentContext.algorithmSetVersion);
    return templateTextStyles(
      input.services.algorithms,
      algorithmSet,
      styleRef,
      input.parentContext.typeScale,
      input.defaults.motionMood,
    );
  } catch {
    return undefined;
  }
}

/**
 * A template may reject its inputs or viewport with a domain-specific error
 * carrying a stable `code`; that code is part of the diagnostic contract and
 * must not be flattened into a generic template failure.
 */
function expandChildTemplate(
  template: DefinitionTemplate,
  definitionKey: string,
  instance: SpecInstance,
  viewport: { width: number; height: number },
  path: string,
  textStyles: TemplateTextStyles | undefined,
  measurements?: Readonly<Record<string, MeasuredText>>,
): TemplateExpansion {
  try {
    return {
      ok: true,
      intent: template({
        instanceId: instance.id,
        inputs: instance.inputs,
        viewport,
        // The roles the template's text will be laid out with, on every pass.
        ...(textStyles !== undefined ? { textStyles } : {}),
        ...(measurements !== undefined ? { measurements } : {}),
      }),
    };
  } catch (error) {
    const templateCode = error !== null && typeof error === 'object' && 'code' in error
      && typeof (error as { code?: unknown }).code === 'string'
      ? (error as { code: string }).code
      : 'DEFINITION_TEMPLATE_FAILED';
    return {
      ok: false,
      failure: diagnostic({
        code: templateCode,
        phase: 'definition',
        path,
        ref: instance.id,
        message: `Template for ${definitionKey} failed.`,
        detail: error instanceof Error ? error.message : String(error),
      }),
    };
  }
}

/** True when a failed compile is retryable feedback for the child template. */
function hasTextTruncation(errors: readonly Diagnostic[]): boolean {
  return errors.some((item) => item.code === 'TEXT_TRUNCATED');
}

/**
 * Compiles each black-box child independently at its layout-allocated viewport.
 * The child publishes its own recursive bundle; the parent only maps the
 * child's public boundary into parent coordinates (done by the node compiler,
 * which also hashes it into `SceneInstance.boundaryHash`).
 *
 * A different frame size means a fresh child compile, never a visual stretch.
 */
export async function compileChildren(input: ChildCompileInput): Promise<Outcome<ArtifactBundle[]>> {
  const compiled: ArtifactBundle[] = [];
  const diagnostics: Diagnostic[] = [];

  for (const [index, instance] of input.instances.entries()) {
    const definitionKey = `${instance.definition.name}@${instance.definition.version}`;
    if (input.definitionStack.includes(definitionKey)) {
      diagnostics.push(diagnostic({
        code: 'DEFINITION_CYCLE',
        phase: 'definition',
        path: `$.children[${index}]`,
        ref: instance.id,
        message: `Definition ${definitionKey} recursively contains itself.`,
        detail: `Stack: ${[...input.definitionStack, definitionKey].join(' -> ')}.`,
      }));
      continue;
    }
    if (input.depth >= MAX_NODE_DEPTH) {
      diagnostics.push(diagnostic({
        code: 'NODE_DEPTH_EXCEEDED',
        phase: 'definition',
        path: `$.children[${index}]`,
        ref: instance.id,
        message: `Node nesting exceeds the maximum depth of ${MAX_NODE_DEPTH}.`,
      }));
      continue;
    }

    const frame = input.frames[instance.id];
    if (frame === undefined) {
      diagnostics.push(diagnostic({
        code: 'INSTANCE_FRAME_MISSING',
        phase: 'layout',
        path: `$.children[${index}].frame`,
        ref: instance.id,
        message: `Instance "${instance.id}" has no layout frame.`,
      }));
      continue;
    }

    const styleRef = resolveChildStyle(instance.style?.name, input);
    if (styleRef === undefined) {
      diagnostics.push(diagnostic({
        code: 'STYLE_NOT_REGISTERED',
        phase: 'capability',
        path: instance.style !== undefined ? `$.children[${index}].style` : '$.styleRef',
        ref: instance.id,
        message: `Style "${instance.style?.name ?? input.parentStyle.name}" is not selected by this Algorithm Set.`,
      }));
      continue;
    }

    if (instance.slot !== undefined) {
      // Trusted template slot: the content is an independent author intent.
      // Compile it at the placeholder frame with the content definition's
      // public boundary; it becomes an ordinary child bundle, never inlined.
      let slotDefinition;
      try {
        slotDefinition = input.services.definitions.get(instance.definition.name, instance.definition.version);
      } catch (error) {
        diagnostics.push(diagnostic({
          code: 'DEFINITION_NOT_FOUND',
          phase: 'definition',
          path: `$.children[${index}]`,
          ref: instance.id,
          message: `Slot "${instance.slot.name}" content definition ${definitionKey} is not registered.`,
          detail: error instanceof Error ? error.message : String(error),
        }));
        continue;
      }
      const styleName = instance.slot.intent.style ?? instance.style?.name;
      const styleRef = resolveChildStyle(styleName, input);
      if (styleRef === undefined) {
        diagnostics.push(diagnostic({
          code: 'STYLE_NOT_REGISTERED',
          phase: 'capability',
          path: `$.children[${index}]`,
          ref: instance.id,
          message: `Style "${styleName ?? input.parentStyle.name}" is not selected by this Algorithm Set.`,
        }));
        continue;
      }
      const viewport = { width: frame.width, height: frame.height };
      const slotContext: NodeContext = {
        viewport,
        frameRate: { ...input.parentContext.frameRate },
        styleRef,
        algorithmSetVersion: input.parentContext.algorithmSetVersion,
        seed: seedFrom(input.parentContext.seed, instance.id),
        ...inheritedTypeScale(input.parentContext),
      };
      const result = await input.compileOne({
        services: input.services,
        defaults: input.defaults,
        intent: { ...instance.slot.intent, nodeId: instance.id },
        context: slotContext,
        boundaryDeclaration: {
          anchors: [...slotDefinition.boundary.anchors],
          ...(slotDefinition.boundary.anchorPatterns !== undefined ? { anchorPatterns: [...slotDefinition.boundary.anchorPatterns] } : {}),
          events: [...slotDefinition.boundary.events],
          ...(slotDefinition.boundary.eventPatterns !== undefined ? { eventPatterns: [...slotDefinition.boundary.eventPatterns] } : {}),
        },
        definitionRef: { name: instance.definition.name, version: instance.definition.version },
        depth: input.depth + 1,
        definitionStack: input.definitionStack,
      });
      diagnostics.push(...result.diagnostics.map((item) => prefixDiagnostic(item, index)));
      if (!result.ok) continue;
      compiled.push({ artifact: result.artifact, children: result.children });
      continue;
    }

    let definition;
    try {
      definition = input.services.definitions.get(instance.definition.name, instance.definition.version);
    } catch (error) {
      diagnostics.push(diagnostic({
        code: 'DEFINITION_NOT_FOUND',
        phase: 'definition',
        path: `$.children[${index}]`,
        ref: instance.id,
        message: `Node definition ${definitionKey} is not registered.`,
        detail: error instanceof Error ? error.message : String(error),
      }));
      continue;
    }
    if (definition.template === undefined) {
      diagnostics.push(diagnostic({
        code: 'DEFINITION_NOT_INSTANTIABLE',
        phase: 'definition',
        path: `$.children[${index}]`,
        ref: instance.id,
        message: `Node definition ${definitionKey} has no template.`,
      }));
      continue;
    }

    const viewport = { width: frame.width, height: frame.height };
    const templatePath = `$.children[${index}]`;
    const template = definition.template;
    const textStyles = childTemplateTextStyles(input, styleRef);
    const expanded = expandChildTemplate(template, definitionKey, instance, viewport, templatePath, textStyles);
    if (!expanded.ok) {
      diagnostics.push(expanded.failure);
      continue;
    }
    const childIntent = expanded.intent;

    const childContext: NodeContext = {
      viewport,
      frameRate: { ...input.parentContext.frameRate },
      styleRef,
      algorithmSetVersion: input.parentContext.algorithmSetVersion,
      seed: seedFrom(input.parentContext.seed, instance.id),
      ...inheritedTypeScale(input.parentContext),
    };

    // Template feedback: a fixed-frame template can only learn the real text
    // metrics by compiling once. When that attempt fails on `TEXT_TRUNCATED`,
    // the snapshot it measured is handed back to the same template (same
    // instanceId/inputs/viewport, same child context and seed) and the child is
    // compiled exactly once more. A second failure is reported as-is.
    let snapshot: MeasurementSnapshot | undefined;
    const childInput = (intent: NodeIntent) => ({
      services: input.services,
      defaults: input.defaults,
      intent,
      context: childContext,
      boundaryDeclaration: {
        anchors: [...definition.boundary.anchors],
        ...(definition.boundary.anchorPatterns !== undefined ? { anchorPatterns: [...definition.boundary.anchorPatterns] } : {}),
        events: [...definition.boundary.events],
        ...(definition.boundary.eventPatterns !== undefined ? { eventPatterns: [...definition.boundary.eventPatterns] } : {}),
      },
      definitionRef: { name: instance.definition.name, version: instance.definition.version },
      allowSlots: true,
      allowPublish: true,
      ...(instance.slots !== undefined ? { slotContents: instance.slots } : {}),
      depth: input.depth + 1,
      definitionStack: [...input.definitionStack, definitionKey],
      onMeasurements: (value: MeasurementSnapshot) => {
        snapshot = value;
      },
    });
    let result = await input.compileOne(childInput(childIntent));
    const feedback = definition.measurementFeedback === true;
    let firstResult: typeof result | undefined;
    if (snapshot !== undefined && (feedback || (!result.ok && hasTextTruncation(result.errors)))) {
      firstResult = result;
      const retried = expandChildTemplate(template, definitionKey, instance, viewport, templatePath, textStyles, snapshot.texts);
      if (!retried.ok) {
        diagnostics.push(retried.failure);
        continue;
      }
      result = await input.compileOne(childInput(retried.intent));
    }
    if (firstResult !== undefined && !result.ok) {
      diagnostics.push(diagnostic({
        code: 'TEXT_MEASURE_RETRY_EXHAUSTED',
        phase: 'definition',
        path: '$.template',
        ref: instance.id,
        message: 'A fixed-frame component template still truncates its text after one measurement-informed retry.',
        detail: [
          `first=${firstResult.ok
            ? 'ok'
            : firstResult.errors.map((item) => `${item.code}@${item.path}`).join(',')}`,
          `retry=${result.errors.map((item) => `${item.code}@${item.path}`).join(',')}`,
        ].join(' '),
        severity: 'warning',
        degraded: true,
      }));
    }
    diagnostics.push(...result.diagnostics.map((item) => prefixDiagnostic(item, index)));
    if (!result.ok) continue;

    // The child's own bundle is reused as-is: the parent never reshapes or
    // inlines descendant artifacts.
    compiled.push({ artifact: result.artifact, children: result.children });
  }

  if (hasErrors(diagnostics)) {
    return { ok: false, errors: diagnostics.filter((item) => item.severity === 'error'), diagnostics };
  }
  return { ok: true, value: compiled, diagnostics };
}
