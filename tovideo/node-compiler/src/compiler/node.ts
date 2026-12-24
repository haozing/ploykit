import type { ArtifactBundle, CompileResult } from '../contract/artifact.js';
import type { Capability } from '../contract/capabilities.js';
import type { NodeContext } from '../contract/context.js';
import type { Diagnostic, DiagnosticPhase } from '../contract/diagnostics.js';
import { diagnostic, hasErrors } from '../contract/diagnostics.js';
import type { NodeSpec, LayoutPlan } from '../contract/node.js';
import type { SpatialFrame, SpatialPoint } from '../contract/spatial.js';
import { boundaryDeclaresAnchor, matchesEventPattern } from '../contract/boundary.js';
import { frameAnchors } from '../artifact/boundary.js';
import { isPlainObject, type JsonObject } from '../contract/json.js';
import type { ExpandedStyle } from '../contract/style.js';
import { LAYOUT_ALGORITHM } from '../contract/vocabulary.js';
import { SUPPORTED_INTENT_SPEC_VERSIONS } from '../contract/version.js';
import { buildArtifact } from '../artifact/build.js';
import { boundaryHash } from '../artifact/snapshot.js';
import { validateNodeContext } from '../context/node-context.js';
import { prepareResolutionContext } from '../context/resolution.js';
import { scaleTextStyle } from '../context/type-scale.js';
import { buildScene, type InstanceBinding } from '../scene/build.js';
import { expand } from '../scene/expand.js';
import { mapInstanceBoundary } from '../scene/instances.js';
import { compileIntent } from '../semantic/compile-intent.js';
import { validateDefinitionInputs } from '../semantic/definition-inputs.js';
import { runPipeline } from '../solver/pipeline/run.js';
import { solveLayoutWithRefinement } from './layout-refinement.js';
import { STRICT_TOTALITY_BLOCKERS } from './defaults.js';
import type { AlgorithmSet } from '../registry/algorithm-set.js';
import { compileChildren } from './children.js';
import { checkStyleTokens } from './token-check.js';
import { templateTextStyles } from './template-roles.js';
import type { NodeCompileInput } from './types.js';
function toDiagnostic(error: unknown, phase: DiagnosticPhase, path: string): Diagnostic {
  const code = error !== null && typeof error === 'object' && 'code' in error && typeof error.code === 'string'
    ? error.code
    : 'COMPILER_INTERNAL';
  return diagnostic({
    code,
    phase,
    path,
    message: error instanceof Error ? error.message : String(error),
  });
}

function mergeDiagnostics(...groups: Diagnostic[][]): Diagnostic[] {
  const seen = new Set<string>();
  const merged: Diagnostic[] = [];
  for (const group of groups) {
    for (const item of group) {
      // Severity (and phase) are part of identity: a warning must never shadow
      // an error with the same code/path/message, or the failure loses its
      // only actionable diagnostic.
      const key = `${item.severity}|${item.phase}|${item.code}|${item.path}|${item.message}`;
      if (seen.has(key)) continue;
      seen.add(key);
      merged.push(item);
    }
  }
  return merged;
}

function fail(diagnostics: Diagnostic[], errors: Diagnostic[] = []): CompileResult {
  const merged = mergeDiagnostics(diagnostics, errors);
  return {
    ok: false,
    errors: merged.filter((item) => item.severity === 'error'),
    diagnostics: merged,
  };
}

/**
 * Translate a solved layout plan (frames, roughened paths, content box) by
 * `(dx, dy)`. Used by the canvas inset policy to move an inset-relative plan
 * into full-canvas coordinates. Text slots carry no geometry.
 */
function translateLayoutPlan(plan: LayoutPlan, dx: number, dy: number): void {
  for (const frame of Object.values(plan.frames)) {
    frame.x += dx;
    frame.y += dy;
  }
  for (const path of Object.values(plan.paths)) {
    for (const point of path.points) {
      point.x += dx;
      point.y += dy;
    }
  }
  plan.contentBox.x += dx;
  plan.contentBox.y += dy;
}

function setSpecInstant(spec: NodeSpec, id: string, at: number): void {
  const instant = spec.timeline.instants.find((item) => item.id === id);
  if (instant !== undefined) instant.at = at;
}

/**
 * Every descendant requirement must be satisfiable by whoever renders the root
 * bundle, so the whole subtree's requirements are flattened (and deduped by
 * `capabilitySet` in `buildArtifact`).
 */
function collectInheritedRequirements(bundles: readonly ArtifactBundle[]): Capability[] {
  const requirements: Capability[] = [];
  const visit = (list: readonly ArtifactBundle[]): void => {
    for (const bundle of list) {
      requirements.push(...bundle.artifact.requirements);
      visit(bundle.children);
    }
  };
  visit(bundles);
  return requirements;
}

/**
 * Single-node compilation pipeline.
 *
 * Order is deliberate: style → measurement → layout → child compile → solve.
 * Layout needs measurement, and child viewports need layout; the temporal and
 * motion stages then run on final geometry.
 */
export async function compileNode(input: NodeCompileInput): Promise<CompileResult> {
  const diagnostics: Diagnostic[] = [];

  const contextDiagnostics = validateNodeContext(input.context);
  diagnostics.push(...contextDiagnostics);
  if (hasErrors(contextDiagnostics)) return fail(diagnostics);
  const context = input.context as NodeContext;

  // Canvas inset policy: a host-injected safe-band contract. It applies only
  // at the root (depth 0); child instances are laid out inside their own
  // frame, so a second inset would double-apply. The effective authoring
  // canvas becomes the inset content box — measurement, root template
  // expansion and layout all solve inside it — and the solved plan is
  // translated back into full-canvas coordinates exactly once, after layout.
  const depth = input.depth ?? 0;
  const insetPolicy = depth === 0 ? input.services.canvasInsetPolicy : undefined;
  let effectiveContext: NodeContext = context;
  let insetBox: SpatialFrame | undefined;
  if (insetPolicy !== undefined) {
    const width = context.viewport.width - insetPolicy.left - insetPolicy.right;
    const height = context.viewport.height - insetPolicy.top - insetPolicy.bottom;
    if (!(width > 0 && height > 0)) {
      return fail(diagnostics, [diagnostic({
        code: 'CANVAS_INSET_UNSATISFIABLE',
        phase: 'layout',
        path: '$.canvasInset',
        message: `Canvas inset leaves no positive content area (${width}x${height} of ${context.viewport.width}x${context.viewport.height}).`,
        detail: `Policy: top=${insetPolicy.top}, right=${insetPolicy.right}, bottom=${insetPolicy.bottom}, left=${insetPolicy.left}.`,
      })]);
    }
    insetBox = { x: insetPolicy.left, y: insetPolicy.top, width, height };
    effectiveContext = { ...context, viewport: { width, height } };
  }

  let algorithmSet: AlgorithmSet;
  try {
    algorithmSet = input.services.algorithms.getSet(context.algorithmSetVersion);
  } catch (error) {
    return fail(diagnostics, [toDiagnostic(error, 'capability', '$.algorithmSetVersion')]);
  }

  // A style pin must be truthful before it is used: the Algorithm Set is the
  // only source of style versions.
  const pinnedVersion = Object.hasOwn(algorithmSet.selections.style, context.styleRef.name)
    ? algorithmSet.selections.style[context.styleRef.name]
    : undefined;
  if (pinnedVersion === undefined) {
    return fail(diagnostics, [diagnostic({
      code: 'STYLE_NOT_REGISTERED',
      phase: 'capability',
      path: '$.styleRef.name',
      message: `Style "${context.styleRef.name}" is not selected by this Algorithm Set.`,
    })]);
  }
  if (pinnedVersion !== context.styleRef.version) {
    return fail(diagnostics, [diagnostic({
      code: 'STYLE_VERSION_MISMATCH',
      phase: 'capability',
      path: '$.styleRef.version',
      message: `Style "${context.styleRef.name}" is selected at version "${pinnedVersion}", not "${context.styleRef.version}".`,
    })]);
  }

  // Fail before semantic validation when the set has no layout algorithm:
  // there is no catalog vocabulary that could legitimately interpret size or
  // placement words, and ALGORITHM_NOT_SELECTED is the actionable diagnostic.
  const layoutSelection = algorithmSet.selections.layout[LAYOUT_ALGORITHM];
  if (layoutSelection === undefined) {
    return fail(diagnostics, [diagnostic({
      code: 'ALGORITHM_NOT_SELECTED',
      phase: 'capability',
      path: '$.layout',
      message: `Algorithm set ${algorithmSet.version} selects no ${LAYOUT_ALGORITHM} layout resolver.`,
    })]);
  }

  const catalog = input.services.catalogs[context.algorithmSetVersion];
  if (catalog === undefined) {
    return fail(diagnostics, [diagnostic({
      code: 'ALGORITHM_SET_NOT_FOUND',
      phase: 'capability',
      path: '$.algorithmSetVersion',
      message: `Algorithm set ${context.algorithmSetVersion} has no sealed capability catalog.`,
    })]);
  }

  // A root intent that names a component definition with a template is
  // expanded just like a black-box child: the component owns its subtree,
  // while the caller keeps the definition/inputs identity.
  let rootIntent: unknown = input.intent;
  let expandedFromTemplate = false;
  if (input.boundaryDeclaration === undefined && isPlainObject(input.intent)) {
    const raw = input.intent;
    // Agent root intents may not publish named anchors; only the definition
    // template owns publication. Report it even though expansion drops it.
    if ('publish' in raw) {
      const failure = diagnostic({
        code: 'INTENT_UNKNOWN_FIELD',
        phase: 'intent',
        path: '$.publish',
        message: 'Agent root intents cannot publish named anchors; publish belongs to a trusted definition template.',
      });
      return fail([...diagnostics, failure], [failure]);
    }
    const definitionName = typeof raw.definition === 'string' ? raw.definition : input.defaults.definition;
    // Resolve first so a missing definition still flows through semantic
    // compilation and produces DEFINITION_NOT_FOUND. Template execution errors,
    // however, must not be swallowed: without this, an invalid root intent can
    // compile to an empty artifact with ok:true.
    let definition: ReturnType<typeof input.services.definitions.get> | undefined;
    try {
      definition = input.services.definitions.get(definitionName);
    } catch {
      definition = undefined;
    }
    if (definition?.template !== undefined && raw.children === undefined && raw.layout === undefined) {
      const specVersionOk = raw.specVersion === undefined
        || (typeof raw.specVersion === 'string'
          && (SUPPORTED_INTENT_SPEC_VERSIONS as readonly string[]).includes(raw.specVersion));
      if (!specVersionOk) {
        // Leave the invalid specVersion to semantic validation; never run a
        // template against an intent the compiler will reject anyway.
      } else if (raw.inputs !== undefined && !isPlainObject(raw.inputs)) {
        const failure = diagnostic({
          code: 'INTENT_TYPE',
          phase: 'intent',
          path: '$.inputs',
          message: 'Root component inputs must be a JSON object.',
        });
        return fail([...diagnostics, failure], [failure]);
      } else {
        // The template is a trusted definition running on caller inputs: the
        // declared input schema must hold before it executes, otherwise a
        // schema-invalid input becomes a TypeError (COMPILER_INTERNAL) or an
        // unrelated arity error inside the template.
        const inputDiagnostics = validateDefinitionInputs(
          (isPlainObject(raw.inputs) ? raw.inputs : undefined) as JsonObject | undefined,
          definition,
          '$.inputs',
          typeof raw.specVersion === 'string' ? { specVersion: raw.specVersion } : {},
        );
        if (hasErrors(inputDiagnostics)) {
          return fail([...diagnostics, ...inputDiagnostics]);
        }
        try {
          const textStyles = templateTextStyles(
            input.services.algorithms,
            algorithmSet,
            context.styleRef,
            context.typeScale,
            input.defaults.motionMood,
          );
          const expanded = definition.template({
            instanceId: typeof raw.nodeId === 'string' ? raw.nodeId : 'root',
            inputs: (isPlainObject(raw.inputs) ? raw.inputs : {}) as JsonObject,
            viewport: effectiveContext.viewport,
            // The roles the template's text will be laid out with, on every pass.
            ...(textStyles !== undefined ? { textStyles } : {}),
            // Present only on the bounded retry: the template may size fixed
            // frames from the metrics the failed attempt actually measured.
            ...(input.templateMeasurements !== undefined ? { measurements: input.templateMeasurements } : {}),
          });
          rootIntent = {
            ...expanded,
            ...(typeof raw.specVersion === 'string' ? { specVersion: raw.specVersion } : {}),
            nodeId: typeof raw.nodeId === 'string' ? raw.nodeId : expanded.nodeId,
            definition: raw.definition ?? definitionName,
            ...(raw.inputs !== undefined ? { inputs: raw.inputs } : {}),
          };
          expandedFromTemplate = true;
        } catch (error) {
          const coded = error !== null && typeof error === 'object' && 'code' in error
            && typeof (error as { code?: unknown }).code === 'string';
          const failure = diagnostic({
            code: coded ? (error as { code: string }).code : 'DEFINITION_TEMPLATE_FAILED',
            phase: 'definition',
            path: '$.inputs',
            message: coded
              ? (error instanceof Error ? error.message : String(error))
              : `Template for ${definitionName} failed.`,
            ...(!coded
              ? { detail: error instanceof Error ? error.message : String(error) }
              : {}),
          });
          return fail([...diagnostics, failure], [failure]);
        }
      }
    }
  }

  const semantic = compileIntent({
    intent: rootIntent,
    definitions: input.services.definitions,
    defaultDefinition: input.defaults.definition,
    defaultStyleName: context.styleRef.name,
    styleVersions: algorithmSet.selections.style,
    defaultMotionMood: input.defaults.motionMood,
    semantics: catalog,
    allowSlots: input.allowSlots === true,
    allowPublish: input.allowPublish === true || expandedFromTemplate,
    ...(input.slotContents !== undefined ? { slotContents: input.slotContents } : {}),
  });
  diagnostics.push(...semantic.diagnostics);
  if (!semantic.ok) return fail(diagnostics, semantic.errors);
  const spec: NodeSpec = semantic.value;

  // Fail fast on a layout composition that cannot honor the intent. A v1
  // resolver predates nested containers and would silently ignore group
  // frames, so the compile is refused before style or measurement work.
  if (spec.groups.length > 0 && layoutSelection !== 'v2') {
    return fail(diagnostics, [diagnostic({
      code: 'LAYOUT_RESOLVER_UNSUPPORTED',
      phase: 'capability',
      path: '$.layout',
      message: `Intent v4 declares ${spec.groups.length} group(s), but layout resolver ${LAYOUT_ALGORITHM}@${layoutSelection} does not support nested containers.`,
      detail: 'Select a flow-overlay@v2 resolver to compile group layout.',
    })]);
  }

  let style: ExpandedStyle;
  try {
    const expander = input.services.algorithms.styleExpander(algorithmSet, spec.style.name);
    const expanded = expander({ styleRef: spec.style, motionMood: spec.motionMood });
    diagnostics.push(...expanded.diagnostics);
    if (!expanded.ok || hasErrors(expanded.diagnostics)) {
      return fail(diagnostics, expanded.ok ? expanded.diagnostics : expanded.errors);
    }
    // The host's type scale lands on the roles BEFORE measurement: wrapping and
    // layout solve at the scaled metrics, so nothing is re-fitted afterwards.
    style = scaleTextStyle(expanded.value, context.typeScale);
  } catch (error) {
    return fail(diagnostics, [toDiagnostic(error, 'capability', '$.style')]);
  }

  // Style tokens are a capability promise: a token used with a style that has
  // no matching table fails here, before measurement or layout.
  const tokenDiagnostics = checkStyleTokens(spec, style);
  diagnostics.push(...tokenDiagnostics);
  if (hasErrors(tokenDiagnostics)) return fail(diagnostics);

  // Ordinal size scales are a semantic promise: small <= medium <= large.
  // A style that inverts them would make the intent language lie.
  const sizeScale = style.tokens.layout.sizeScale;
  if (!(sizeScale.small > 0 && sizeScale.small <= sizeScale.medium && sizeScale.medium <= sizeScale.large)) {
    return fail(diagnostics, [diagnostic({
      code: 'STYLE_POLICY_INVALID',
      phase: 'capability',
      path: '$.style',
      message: `Style "${style.ref.name}@${style.ref.version}" declares an invalid size scale order.`,
      detail: `Expected 0 < small <= medium <= large, got ${sizeScale.small}/${sizeScale.medium}/${sizeScale.large}.`,
    })]);
  }

  // Style resolves before measurement: typography roles and spatial policy are
  // solve inputs, so the measurement snapshot must be bound to them.
  let prepared;
  try {
    prepared = await prepareResolutionContext({
      nodeContext: effectiveContext,
      spec,
      style,
      assets: input.services.assets,
      measurements: input.services.measurements,
    });
  } catch (error) {
    return fail(diagnostics, [toDiagnostic(error, 'context', '$.context')]);
  }
  diagnostics.push(...prepared.diagnostics);
  if (!prepared.ok || hasErrors(prepared.diagnostics)) {
    return fail(diagnostics, prepared.ok ? prepared.diagnostics : prepared.errors);
  }

  // Feedback for a bounded template retry: the first-pass snapshot is emitted
  // here so a call that never refines still has metrics; refinement emits each
  // re-measured snapshot and the last snapshot on a failure path.
  input.onMeasurements?.(prepared.value.measurements);

  // Layout resolves every frame, then re-measures text whose final slot is
  // narrower than the first-pass request and re-solves, bounded. The refined
  // context is the one every later stage reads text metrics from.
  let layoutResolver;
  try {
    layoutResolver = input.services.algorithms.layoutResolver(algorithmSet, LAYOUT_ALGORITHM);
  } catch (error) {
    return fail(diagnostics, [toDiagnostic(error, 'capability', '$.layout')]);
  }
  const layoutVersion = `${LAYOUT_ALGORITHM}@${layoutSelection}`;
  let layoutOutcome;
  try {
    layoutOutcome = await solveLayoutWithRefinement({
      spec,
      context: prepared.value,
      style,
      resolver: layoutResolver,
      nodeContext: effectiveContext,
      measurements: input.services.measurements,
      ...(input.onMeasurements !== undefined ? { onMeasurements: input.onMeasurements } : {}),
    });
  } catch (error) {
    return fail(diagnostics, [toDiagnostic(error, 'layout', '$.layout')]);
  }
  diagnostics.push(...layoutOutcome.diagnostics);
  if (!layoutOutcome.ok || hasErrors(layoutOutcome.diagnostics)) {
    return fail(diagnostics, layoutOutcome.ok ? layoutOutcome.diagnostics : layoutOutcome.errors);
  }
  const layout = layoutOutcome.value.layout;
  const resolution = layoutOutcome.value.context;

  // The plan was solved inside the inset content box; translate it once into
  // full-canvas coordinates and restore the canvas viewport so every later
  // stage (relations, envelope, scene model) works in canvas coordinates.
  if (insetBox !== undefined) {
    translateLayoutPlan(layout, insetBox.x, insetBox.y);
    resolution.viewport = { ...context.viewport };
    if (insetPolicy !== undefined
      && (insetPolicy.top > 0 || insetPolicy.right > 0 || insetPolicy.bottom > 0 || insetPolicy.left > 0)) {
      diagnostics.push({
        code: 'CANVAS_INSET_APPLIED',
        phase: 'layout',
        severity: 'info',
        path: '$.canvasInset',
        message: 'Canvas inset policy applied: the scene was solved inside the inset content box and translated back into canvas coordinates.',
        detail: `policy=${JSON.stringify(insetPolicy)} box=${JSON.stringify(insetBox)} canvas=${JSON.stringify(context.viewport)}`,
      });
    }
  }

  // Black-box children compile at their final layout frames and publish their
  // own bundles; the parent only keeps each mapped public boundary and hash.
  let childrenOutcome;
  try {
    childrenOutcome = await compileChildren({
      instances: spec.instances,
      frames: layout.frames,
      parentContext: context,
      parentStyle: spec.style,
      styleVersions: algorithmSet.selections.style,
      services: input.services,
      defaults: input.defaults,
      definitionStack: input.definitionStack ?? [],
      depth: input.depth ?? 0,
      compileOne: (childInput) => compileNode(childInput),
    });
  } catch (error) {
    return fail(diagnostics, [toDiagnostic(error, 'definition', '$.children')]);
  }
  diagnostics.push(...childrenOutcome.diagnostics);
  if (!childrenOutcome.ok || hasErrors(childrenOutcome.diagnostics)) {
    return fail(diagnostics, childrenOutcome.ok ? childrenOutcome.diagnostics : childrenOutcome.errors);
  }
  const compiledChildren = childrenOutcome.value;

  // Fill instance `enter` placeholders before the temporal DAG resolves, so
  // `after(child.enter.end)` sees the mapped child window. The same mapped
  // boundary feeds the parent scene and its content hash.
  const bindings: Record<string, InstanceBinding> = {};
  for (const [index, bundle] of compiledChildren.entries()) {
    const instance = spec.instances[index];
    if (instance === undefined) continue;
    const frame = layout.frames[instance.id];
    if (frame === undefined) continue;
    let boundary;
    try {
      boundary = mapInstanceBoundary(
        bundle.artifact.boundary,
        { translate: { x: frame.x, y: frame.y }, scale: { x: 1, y: 1 } },
        instance.frameOffset,
      );
    } catch (error) {
      return fail(diagnostics, [toDiagnostic(error, 'boundary', `$.children[${index}]`)]);
    }
    for (const [event, window] of Object.entries(boundary.events)) {
      setSpecInstant(spec, `instance.${instance.id}.${event}.start`, window.start);
      setSpecInstant(spec, `instance.${instance.id}.${event}.end`, window.end);
    }
    if (boundary.events.enter === undefined) {
      setSpecInstant(spec, `instance.${instance.id}.enter.start`, 0);
      setSpecInstant(spec, `instance.${instance.id}.enter.end`, 0);
    }
    bindings[instance.id] = { boundary, boundaryHash: boundaryHash(boundary) };
  }

  // Resolve instance-event references against the boundary each child actually
  // published: a definition may declare events its template did not emit (e.g.
  // a 2-step numbered-steps declaring step.one..five). A wildcard pattern maps
  // to the span of the matching published events, and anything else left as a
  // 0-frame placeholder must be rejected rather than silently starting at 0.
  const validInstanceEventRefs = new Set<string>();
  for (const instance of spec.instances) {
    const binding = bindings[instance.id];
    if (binding === undefined) continue;
    validInstanceEventRefs.add(`instance.${instance.id}.enter.start`);
    validInstanceEventRefs.add(`instance.${instance.id}.enter.end`);
    for (const event of Object.keys(binding.boundary.events)) {
      validInstanceEventRefs.add(`instance.${instance.id}.${event}.start`);
      validInstanceEventRefs.add(`instance.${instance.id}.${event}.end`);
    }
    let patterns: readonly string[] = [];
    try {
      patterns = input.services.definitions.get(
        instance.definition.name,
        instance.definition.version,
      ).boundary.eventPatterns ?? [];
    } catch {
      patterns = [];
    }
    for (const pattern of patterns) {
      const matching = Object.entries(binding.boundary.events)
        .filter(([event]) => matchesEventPattern(pattern, event));
      if (matching.length === 0) continue;
      const start = Math.min(...matching.map(([, window]) => window.start));
      const end = Math.max(...matching.map(([, window]) => window.end));
      setSpecInstant(spec, `instance.${instance.id}.${pattern}.start`, start);
      setSpecInstant(spec, `instance.${instance.id}.${pattern}.end`, end);
      validInstanceEventRefs.add(`instance.${instance.id}.${pattern}.start`);
      validInstanceEventRefs.add(`instance.${instance.id}.${pattern}.end`);
    }
  }
  const invalidInstanceRefs = new Set<string>();
  for (const instant of spec.timeline.instants) {
    if (instant.id.startsWith('instance.') && !validInstanceEventRefs.has(instant.id)) {
      invalidInstanceRefs.add(instant.id);
    }
  }
  if (invalidInstanceRefs.size > 0) {
    const failures: Diagnostic[] = [];
    const checkRef = (ref: unknown, path: string, depth = 0): void => {
      if (depth > 32 || ref === null || ref === undefined) return;
      if (typeof ref === 'number') return;
      if (typeof ref === 'string') {
        if (invalidInstanceRefs.has(ref)) {
          failures.push(diagnostic({
            code: 'UNKNOWN_REFERENCE',
            phase: 'intent',
            path,
            message: `Instance event reference "${ref}" is not published by the compiled instance boundary.`,
            ref,
          }));
        }
        return;
      }
      if (typeof ref === 'object') {
        const value = ref as Record<string, unknown>;
        if (Array.isArray(value.refs)) {
          value.refs.forEach((item, index) => checkRef(item, `${path}.refs[${index}]`, depth + 1));
          return;
        }
        if ('base' in value) checkRef(value.base, `${path}.base`, depth + 1);
      }
    };
    for (const [index, window] of spec.timeline.windows.entries()) {
      if (window.from !== undefined) checkRef(window.from, `$.timeline.windows[${index}].from`);
      if (window.until !== undefined) checkRef(window.until, `$.timeline.windows[${index}].until`);
    }
    for (const [index, instant] of spec.timeline.instants.entries()) {
      checkRef(instant.at, `$.timeline.instants[${index}].at`);
    }
    if (spec.timeline.end !== undefined && typeof spec.timeline.end === 'object') {
      spec.timeline.end.refs.forEach((ref, index) => checkRef(ref, `$.timeline.end.refs[${index}]`));
    }
    if (failures.length > 0) return fail(diagnostics, failures);
  }

  let expandedScene;
  let scene;
  try {
    expandedScene = expand(spec);
    scene = buildScene(expandedScene, context.viewport, bindings, layout);
  } catch (error) {
    return fail(diagnostics, [toDiagnostic(error, 'boundary', '$.scene')]);
  }

  let pipelineOutcome;
  try {
    pipelineOutcome = runPipeline({
      spec,
      scene,
      context: resolution,
      layout,
      algorithms: input.services.algorithms,
      algorithmSet,
      shapes: input.services.shapes,
    });
  } catch (error) {
    // Registry failures (e.g. a set that does not select a required algorithm)
    // are capability diagnostics, never thrown out of compile().
    return fail(diagnostics, [toDiagnostic(error, 'capability', '$.relations')]);
  }
  diagnostics.push(...pipelineOutcome.diagnostics);
  if (!pipelineOutcome.ok || hasErrors(pipelineOutcome.diagnostics)) {
    return fail(diagnostics, pipelineOutcome.ok ? pipelineOutcome.diagnostics : pipelineOutcome.errors);
  }

  // Closed-surface totality (plan Task 11): in strict mode a computation
  // failure on the closed surface is an error — the artifact is withheld
  // rather than published with a possibly non-compliant geometry. Semantic
  // compromises stay warnings in every mode.
  if (input.defaults.strictTotality) {
    const blockers = mergeDiagnostics(diagnostics).filter(
      (item) => item.severity === 'warning' && STRICT_TOTALITY_BLOCKERS.includes(item.code),
    );
    if (blockers.length > 0) {
      return fail(diagnostics, blockers.map((item) => diagnostic({
        code: item.code,
        phase: item.phase,
        path: item.path,
        message: `[strictTotality] ${item.message}`,
        ...(item.detail !== undefined ? { detail: item.detail } : {}),
        ...(item.ref !== undefined ? { ref: item.ref } : {}),
      })));
    }
  }

  try {
    // The root definition declares which anchors/events may be published; a
    // child compile receives the declaration of the instance definition the
    // parent named (its template output may name no definition at all).
    const declaration = input.boundaryDeclaration
      ?? input.services.definitions.get(spec.definition.name, spec.definition.version).boundary;

    // Trusted templates publish named point anchors. Names must be declared
    // (exactly or by pattern), must not shadow the automatic standard anchors,
    // and refs must resolve to a laid-out internal element/instance/group.
    const standardAnchors = ['left', 'right', 'top', 'bottom', 'center'];
    const namedAnchors: Record<string, SpatialPoint> = {};
    const published = spec.publication?.anchors;
    if (published !== undefined) {
      for (const [name, target] of Object.entries(published)) {
        if (standardAnchors.includes(name)) {
          return fail(diagnostics, [diagnostic({
            code: 'BOUNDARY_ANCHOR_UNDECLARED',
            phase: 'boundary',
            path: `$.publish.anchors.${name}`,
            message: `Public anchor "${name}" collides with an automatic standard anchor.`,
            detail: `Standard anchors are published automatically: ${standardAnchors.join(', ')}.`,
          })]);
        }
        if (!boundaryDeclaresAnchor(declaration, name)) {
          return fail(diagnostics, [diagnostic({
            code: 'BOUNDARY_ANCHOR_UNDECLARED',
            phase: 'boundary',
            path: `$.publish.anchors.${name}`,
            message: `Definition does not declare public anchor "${name}".`,
            detail: `Declared anchors: ${[
              ...declaration.anchors,
              ...(declaration.anchorPatterns ?? []),
            ].join(', ') || '(none)'}.`,
          })]);
        }
        const frame = layout.frames[target.ref];
        if (frame === undefined) {
          return fail(diagnostics, [diagnostic({
            code: 'BOUNDARY_ANCHOR_REF_MISSING',
            phase: 'boundary',
            path: `$.publish.anchors.${name}.ref`,
            message: `Published anchor "${name}" references "${target.ref}", which has no resolved frame.`,
            ref: target.ref,
          })]);
        }
        const point = frameAnchors(frame)[target.at];
        if (point === undefined) {
          return fail(diagnostics, [diagnostic({
            code: 'BOUNDARY_ANCHOR_REF_MISSING',
            phase: 'boundary',
            path: `$.publish.anchors.${name}.at`,
            message: `Published anchor "${name}" uses unsupported point "${target.at}".`,
          })]);
        }
        namedAnchors[name] = point;
      }
    }

    const artifact = buildArtifact({
      spec,
      context: resolution,
      pipeline: pipelineOutcome.value,
      inheritedRequirements: collectInheritedRequirements(compiledChildren),
      boundary: {
        anchors: [...declaration.anchors],
        events: [...declaration.events],
        ...(declaration.eventPatterns !== undefined ? { eventPatterns: [...declaration.eventPatterns] } : {}),
        namedAnchors,
      },
      algorithmSetVersion: context.algorithmSetVersion,
      layoutVersion,
      definitionRef: input.definitionRef ?? spec.definition,
      diagnostics: mergeDiagnostics(diagnostics).filter((item) => item.severity !== 'error'),
    });
    return { ok: true, artifact, children: compiledChildren, diagnostics: artifact.diagnostics };
  } catch (error) {
    return fail(diagnostics, [toDiagnostic(error, 'boundary', '$.artifact')]);
  }
}
