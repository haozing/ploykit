import { buildMeasurementRequest, buildTextRequests, measureTexts, verifyMeasurementSnapshot } from '../context/measurements.js';
import type { NodeContext, ResolutionContext } from '../contract/context.js';
import type { Diagnostic, Outcome } from '../contract/diagnostics.js';
import { diagnostic, hasErrors } from '../contract/diagnostics.js';
import { sizeAxisIntent } from '../contract/intent.js';
import { SIZE_SCALES } from '../contract/vocabulary.js';
import type { MeasuredText, MeasurementSnapshot } from '../contract/measurements.js';
import type { LayoutPlan, NodeSpec, SpecElement } from '../contract/node.js';
import type { SpatialFrame } from '../contract/spatial.js';
import type { ExpandedStyle } from '../contract/style.js';
import type { LayoutResolver } from '../registry/contracts.js';
import type { MeasurementProvider } from '../spi/measurements.js';

/**
 * Layout may only refine a measurement twice. The first pass measures against
 * an anticipated container; the second pass measures against the frame layout
 * actually produced. A third is allowed for flow that changed shape, then the
 * loop stops and reports that it did not converge instead of iterating without
 * a bound.
 */
export const MAX_MEASUREMENT_REFINEMENTS = 2;

const WIDTH_EPSILON = 1e-6;

export interface RefinedLayout {
  /** Context carrying the measurement snapshot the final layout was solved from. */
  context: ResolutionContext;
  layout: LayoutPlan;
  layoutPasses: number;
  measurementRefinements: number;
  /** False when the bounded loop stopped while a text slot still disagreed. */
  converged: boolean;
}

export interface SolveLayoutWithRefinementInput {
  spec: NodeSpec;
  /** Context with the first-pass measurement snapshot. */
  context: ResolutionContext;
  style: ExpandedStyle;
  /** Versioned layout algorithm selected by the Algorithm Set. */
  resolver: LayoutResolver;
  /** Replayed node context; measurement requests are rebuilt from it. */
  nodeContext: NodeContext;
  measurements: MeasurementProvider;
  /**
   * Observes the snapshot every later stage will read: called after each
   * successful re-measure (once `effectiveContext` is updated) and once before
   * returning a failure, so a caller that retries template expansion always
   * sees the last metrics the pipeline actually used.
   */
  onMeasurements?: (snapshot: MeasurementSnapshot) => void;
}

function explicitWidth(element: SpecElement): number | undefined {
  if (typeof element.size === 'number') return element.size;
  if (typeof element.size !== 'object') return undefined;
  return typeof element.size.width === 'number' ? element.size.width : undefined;
}

/**
 * The wrap width a text will actually be drawn at, once frames exist.
 *
 * The layout resolver classifies every text slot:
 *   - `explicit`: the author pinned a numeric width, a free frame or a scale;
 *   - `measured`: the slot is the measurement itself, so re-measuring would
 *     only echo it back;
 *   - `container`: a container assigned a width different from the measurement
 *     (fill, stretch, place box, group content clamp), so re-measure there.
 *
 * Resolvers that predate `LayoutPlan.textSlots` (e.g. `flow-overlay@v1`) fall
 * back to the historical width derivation below.
 */
function finalMaxWidth(
  element: SpecElement,
  spec: NodeSpec,
  layout: LayoutPlan,
  content: SpatialFrame,
): number | undefined {
  const slot = layout.textSlots?.[element.id];
  if (slot === 'explicit' || slot === 'measured') return undefined;
  if (slot === 'container') {
    const frame = layout.frames[element.id];
    return frame === undefined ? undefined : Math.max(1, frame.width);
  }
  return legacyFinalMaxWidth(element, spec, layout, content);
}

/** Width derivation for layout resolvers that publish no `textSlots`. */
function legacyFinalMaxWidth(
  element: SpecElement,
  spec: NodeSpec,
  layout: LayoutPlan,
  content: SpatialFrame,
): number | undefined {
  if (explicitWidth(element) !== undefined || element.frame !== undefined) return undefined;
  const widthIntent = sizeAxisIntent(element.size, 'width');
  // A scale is an author-requested width, just like a number. Layout may clamp
  // it (SIZE_CLAMPED) but refinement must not widen it back to the container.
  if (typeof widthIntent === 'string' && (SIZE_SCALES as readonly string[]).includes(widthIntent)) return undefined;

  const place = element.place;
  if (place !== undefined) {
    const box = place.within !== undefined ? layout.frames[place.within] : content;
    // A missing target is already a PLACEMENT_REF_UNKNOWN diagnostic.
    if (box === undefined) return undefined;
    return Math.max(1, box.width - (place.inset ?? 0) * 2);
  }

  if (spec.layout.mode !== 'flow') return undefined;
  if (widthIntent !== 'fill') return undefined;
  const frame = layout.frames[element.id];
  return frame === undefined ? undefined : Math.max(1, frame.width);
}

function formatWidth(value: number): string {
  return Number(value.toFixed(3)).toString();
}

interface WidthChange {
  id: string;
  from: number;
  to: number;
}

function pendingChanges(
  spec: NodeSpec,
  style: ExpandedStyle,
  viewport: { width: number; height: number },
  layout: LayoutPlan,
  content: SpatialFrame,
  overrides: Readonly<Record<string, number>>,
  measured: Readonly<Record<string, MeasuredText>>,
): WidthChange[] {
  const requested = new Map(
    buildTextRequests(spec, style, viewport, overrides).map((item) => [item.elementId, item.maxWidth] as const),
  );
  const changes: WidthChange[] = [];
  for (const element of spec.elements) {
    if (element.content?.type !== 'text') continue;
    const target = finalMaxWidth(element, spec, layout, content);
    const current = requested.get(element.id);
    if (target === undefined || current === undefined) continue;
    if (Math.abs(target - current) <= WIDTH_EPSILON) continue;
    // Narrowing only matters when the text is actually wider than its final
    // slot; greedy wrapping at a wider budget already fits. Widening can
    // remove a wrap the first pass introduced, so it is always worth a look.
    const text = measured[element.id];
    if (target < current && text !== undefined && text.width <= target + WIDTH_EPSILON) continue;
    changes.push({ id: element.id, from: current, to: target });
  }
  return changes;
}

/**
 * Solves layout, then closes the measurement/layout loop that the first pass
 * cannot: text placed inside a container is measured before that container has
 * a solved width. Each refinement re-measures at the final slot width and
 * re-solves layout, bounded by `MAX_MEASUREMENT_REFINEMENTS`.
 *
 * Only the diagnostics of the layout pass that survives are kept: a width
 * overflow fixed by refinement must not leave a stale warning in the artifact.
 */
export async function solveLayoutWithRefinement(
  input: SolveLayoutWithRefinementInput,
): Promise<Outcome<RefinedLayout>> {
  const { spec, style, measurements, resolver } = input;
  const diagnostics: Diagnostic[] = [];

  // The retry channel must see each snapshot this function produces, and a
  // failure must report the last snapshot the pipeline actually used. The
  // reference check keeps a single produced snapshot from being emitted twice
  // (an update followed by a resolver failure); the caller may additionally
  // emit the initial snapshot right after prepare.
  let lastEmitted: MeasurementSnapshot | undefined;
  const emitSnapshot = (snapshot: MeasurementSnapshot): void => {
    if (input.onMeasurements === undefined || snapshot === lastEmitted) return;
    lastEmitted = snapshot;
    input.onMeasurements(snapshot);
  };

  const resolveLayout = (context: ResolutionContext): Outcome<LayoutPlan> => {
    try {
      return resolver({ spec, context, style });
    } catch (error) {
      const failure = diagnostic({
        code: error !== null && typeof error === 'object' && 'code' in error
          && typeof (error as { code?: unknown }).code === 'string'
          ? (error as { code: string }).code
          : 'LAYOUT_RESOLVER_FAILED',
        phase: 'layout',
        path: '$.layout',
        message: error instanceof Error ? error.message : String(error),
      });
      return { ok: false, errors: [failure], diagnostics: [failure] };
    }
  };

  let layoutOutcome = resolveLayout(input.context);
  if (!layoutOutcome.ok || hasErrors(layoutOutcome.diagnostics)) {
    emitSnapshot(input.context.measurements);
    return {
      ok: false,
      errors: layoutOutcome.ok
        ? layoutOutcome.diagnostics.filter((item) => item.severity === 'error')
        : layoutOutcome.errors,
      diagnostics: layoutOutcome.diagnostics,
    };
  }
  let layout = layoutOutcome.value;
  let content = layout.contentBox;
  let layoutDiagnostics = layoutOutcome.diagnostics;
  let measurementDiagnostics: Diagnostic[] = [];

  let effectiveContext = input.context;
  const overrides: Record<string, number> = {};
  const refined: string[] = [];
  let measurementRefinements = 0;
  let converged = false;

  while (true) {
    const changes = pendingChanges(
      spec,
      style,
      input.context.viewport,
      layout,
      content,
      overrides,
      effectiveContext.measurements.texts,
    );
    if (changes.length === 0) {
      converged = true;
      break;
    }
    if (measurementRefinements >= MAX_MEASUREMENT_REFINEMENTS) {
      diagnostics.push(diagnostic({
        code: 'LAYOUT_MEASUREMENT_UNCONVERGED',
        phase: 'layout',
        path: '$.children',
        message: `Text measurement and layout did not converge after ${MAX_MEASUREMENT_REFINEMENTS} refinements.`,
        detail: changes
          .map((change) => `${change.id}: ${formatWidth(change.from)} -> ${formatWidth(change.to)}`)
          .join('; '),
        severity: 'warning',
        degraded: true,
      }));
      break;
    }

    for (const change of changes) overrides[change.id] = change.to;
    measurementRefinements += 1;
    refined.push(`pass ${measurementRefinements}: ${changes
      .map((change) => `${change.id} ${formatWidth(change.from)} -> ${formatWidth(change.to)}`)
      .join(', ')}`);

    const request = buildMeasurementRequest(spec, style, input.nodeContext, overrides);
    const measured = await measureTexts(measurements, request);
    if (!measured.ok) {
      emitSnapshot(effectiveContext.measurements);
      return { ok: false, errors: measured.errors, diagnostics: [...diagnostics, ...measured.diagnostics] };
    }
    const verification = verifyMeasurementSnapshot(measured.value, request, input.context.measurementIdentity);
    const roundDiagnostics = [...measured.diagnostics, ...verification];
    if (hasErrors(verification)) {
      emitSnapshot(effectiveContext.measurements);
      return {
        ok: false,
        errors: verification.filter((item) => item.severity === 'error'),
        diagnostics: [...diagnostics, ...roundDiagnostics],
      };
    }

    effectiveContext = { ...effectiveContext, measurements: measured.value };
    emitSnapshot(effectiveContext.measurements);
    layoutOutcome = resolveLayout(effectiveContext);
    if (!layoutOutcome.ok || hasErrors(layoutOutcome.diagnostics)) {
      emitSnapshot(effectiveContext.measurements);
      return {
        ok: false,
        errors: layoutOutcome.ok
          ? layoutOutcome.diagnostics.filter((item) => item.severity === 'error')
          : layoutOutcome.errors,
        diagnostics: [...diagnostics, ...roundDiagnostics, ...layoutOutcome.diagnostics],
      };
    }
    measurementDiagnostics = roundDiagnostics;
    layout = layoutOutcome.value;
    content = layout.contentBox;
    layoutDiagnostics = layoutOutcome.diagnostics;
  }

  diagnostics.push(...measurementDiagnostics);
  diagnostics.push(...layoutDiagnostics);
  if (measurementRefinements > 0) {
    diagnostics.push(diagnostic({
      code: 'TEXT_MEASUREMENT_REFINED',
      phase: 'context',
      path: '$.children',
      message: 'Text was re-measured at its final layout width.',
      detail: refined.join('; '),
      severity: 'info',
    }));
  }

  // Text truncation is only decidable after the loop: an earlier pass wraps at
  // an anticipated slot that refinement then corrects. The solver records the
  // finding as a warning so this loop can run; a surviving finding is fatal —
  // the artifact would draw text the frame does not hold. The warning copies in
  // `diagnostics` are replaced by their error form so callers see one severity.
  const escalated = new Map<Diagnostic, Diagnostic>();
  for (const item of layoutDiagnostics) {
    if (item.code !== 'TEXT_TRUNCATED') continue;
    escalated.set(item, diagnostic({
      code: item.code,
      phase: item.phase,
      path: item.path,
      message: item.message,
      ...(item.detail !== undefined ? { detail: item.detail } : {}),
      ...(item.ref !== undefined ? { ref: item.ref } : {}),
    }));
  }
  if (escalated.size > 0) {
    emitSnapshot(effectiveContext.measurements);
    const finalDiagnostics = diagnostics.map((item) => escalated.get(item) ?? item);
    const errors = [...escalated.values()];
    return { ok: false, errors, diagnostics: finalDiagnostics };
  }

  // A resolver that returns ok:true while carrying error diagnostics has
  // failed; never publish an artifact while hiding those errors.
  const remainingErrors = diagnostics.filter((item) => item.severity === 'error');
  if (remainingErrors.length > 0) {
    emitSnapshot(effectiveContext.measurements);
    return { ok: false, errors: remainingErrors, diagnostics };
  }

  return {
    ok: true,
    value: {
      context: effectiveContext,
      layout,
      layoutPasses: measurementRefinements + 1,
      measurementRefinements,
      converged,
    },
    diagnostics,
  };
}
