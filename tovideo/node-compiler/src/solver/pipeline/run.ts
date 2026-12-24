import type { Capability } from '../../contract/capabilities.js';
import { capabilitySet } from '../../contract/capabilities.js';
import type { Diagnostic, Outcome } from '../../contract/diagnostics.js';
import { hasErrors } from '../../contract/diagnostics.js';
import type { MotionExtent, MotionPlan, MotionTrack } from '../../contract/motion.js';
import { MOTION_TRANSFORM_PROPERTIES, clampMotionTrack, parseMotionTarget } from '../../contract/motion.js';
import type { ElementKind } from '../../contract/intent.js';
import type { ResolvedScene, SceneModel, NodeSpec, SceneRelation } from '../../contract/node.js';
import type { ResolutionContext } from '../../contract/context.js';
import type { TemporalWindow, ResolvedTemporalPlan } from '../../contract/temporal.js';
import { TIMELINE_DAG_ALGORITHM } from '../../contract/vocabulary.js';
import type { AlgorithmRegistrySet, AlgorithmSet } from '../../registry/algorithm-set.js';
import type { MotionPreset } from '../../registry/contracts.js';
import type { LayoutPlan } from '../../contract/node.js';
import type { ShapeDefinitionRegistry } from '../../scene/shapes.js';
import { resolveSpatial } from '../spatial/resolve.js';
import { computeMotionEnvelope, findMotionEnvelopeOffenders } from '../spatial/envelope.js';
import { validatePlan } from '../constraints/validate.js';
import { validateMotionPlan } from './validate.js';
import { resolveMediaExtents } from '../temporal/timeline-dag.js';

/** Rounded, one-sided overshoot amounts, e.g. `top 4px, bottom 9px`. */
function describeOverflow(overflow: { left: number; top: number; right: number; bottom: number }): string {
  const parts: string[] = [];
  for (const side of ['left', 'top', 'right', 'bottom'] as const) {
    const px = Math.round(overflow[side]);
    if (px > 0) parts.push(`${side} ${px}px`);
  }
  return parts.length > 0 ? parts.join(', ') : 'sub-pixel';
}

const ELEMENT_CAPABILITY: Record<ElementKind, Capability> = {
  rect: 'rect',
  ellipse: 'ellipse',
  text: 'text',
  image: 'image',
  video: 'video-frame-sampling',
  shape: 'svg-path',
  path: 'svg-path',
};

export interface PipelineInput {
  spec: NodeSpec;
  scene: SceneModel;
  context: ResolutionContext;
  layout: LayoutPlan;
  algorithms: AlgorithmRegistrySet;
  algorithmSet: AlgorithmSet;
  shapes: ShapeDefinitionRegistry;
}

export interface PipelineOutput {
  scene: ResolvedScene;
  temporal: ResolvedTemporalPlan;
  motion: MotionPlan;
  events: Record<string, TemporalWindow>;
  /** Span of entrance animations only (used for the public root `enter`). */
  enterWindow: TemporalWindow;
  capabilities: Capability[];
  shapeVersions: Record<string, string>;
  diagnostics: Diagnostic[];
}

/**
 * The only place that knows the full solve order:
 * spatial → motion estimate → temporal → motion compile → validate.
 */
export function runPipeline(input: PipelineInput): Outcome<PipelineOutput> {
  const { spec, context, algorithms, algorithmSet } = input;
  const diagnostics: Diagnostic[] = [];

  const relationResolverFor = (relation: SceneRelation) => (
    algorithms.relationResolver(algorithmSet, relation.algorithm)
  );

  // No eager default `connect` resolution: a set may leave the relation family
  // unselected and still compile an intent with zero relations.
  const spatial = resolveSpatial({
    scene: input.scene,
    context,
    layout: input.layout,
    relationResolverFor,
    policy: context.style.spatial,
    shapes: input.shapes,
  });
  diagnostics.push(...spatial.diagnostics);
  if (!spatial.ok || hasErrors(spatial.diagnostics)) {
    return {
      ok: false,
      errors: spatial.ok ? spatial.diagnostics.filter((item) => item.severity === 'error') : spatial.errors,
      diagnostics,
    };
  }
  const resolvedScene = spatial.value.scene;
  // Relation resolvers and the style profile declare their own backend
  // capabilities; dropping either would let a backend accept an artifact it
  // cannot render.
  const required: Capability[] = [
    ...spatial.value.capabilities,
    ...context.style.capabilities,
  ];

  const relationLengths = new Map(resolvedScene.relations.map((relation) => [relation.id, relation.length]));

  // Motion estimates must run after spatial resolution: draw duration depends
  // on the actual path length.
  const motionExtents: Record<string, MotionExtent> = {};
  const motionPresets = new Map<string, MotionPreset>();
  for (const motion of spec.motions) {
    const preset = algorithms.motionPreset(algorithmSet, motion.preset);
    motionPresets.set(motion.id, preset);
    const lengths = motion.targets
      .map((target) => relationLengths.get(target))
      .filter((length): length is number => length !== undefined);
    const pathLength = motion.preset === 'draw' && lengths.length > 0 ? Math.max(...lengths) : undefined;
    motionExtents[motion.id] = preset.estimate({
      target: motion.targets[0] ?? motion.id,
      frameRate: context.frameRate,
      style: context.style,
      ...(pathLength !== undefined ? { pathLength } : {}),
      ...(motion.minFrames !== undefined ? { minFrames: motion.minFrames } : {}),
      ...(motion.maxFrames !== undefined ? { maxFrames: motion.maxFrames } : {}),
    });
  }

  const mediaExtents = resolveMediaExtents(spec.timeline, context.frameRate, diagnostics);
  if (hasErrors(diagnostics)) {
    return { ok: false, errors: diagnostics.filter((item) => item.severity === 'error'), diagnostics };
  }

  const temporalResolver = algorithms.temporalResolver(algorithmSet, TIMELINE_DAG_ALGORITHM);
  let temporal;
  try {
    temporal = temporalResolver({
      spec: spec.timeline,
      frameRate: context.frameRate,
      extents: mediaExtents,
      motions: motionExtents,
    });
  } catch (error) {
    const failure: Diagnostic = {
      code: error !== null && typeof error === 'object' && 'code' in error
        && typeof (error as { code?: unknown }).code === 'string'
        ? (error as { code: string }).code
        : 'TEMPORAL_SOLVER_FAILED',
      phase: 'temporal',
      severity: 'error',
      path: '$.timeline',
      message: error instanceof Error ? error.message : String(error),
    };
    return { ok: false, errors: [failure], diagnostics: [...diagnostics, failure] };
  }
  diagnostics.push(...temporal.diagnostics);
  if (!temporal.ok || hasErrors(temporal.diagnostics)) {
    return {
      ok: false,
      errors: temporal.ok ? temporal.diagnostics.filter((item) => item.severity === 'error') : temporal.errors,
      diagnostics,
    };
  }

  const tracks: MotionTrack[] = [];
  for (const motion of spec.motions) {
    const window = temporal.value.windows[motion.window];
    if (!window) {
      diagnostics.push({
        code: 'TEMPORAL_WINDOW_MISSING',
        phase: 'temporal',
        severity: 'error',
        path: `$.motions.${motion.id}`,
        ref: motion.id,
        message: `Motion "${motion.id}" points at a window that was not resolved.`,
      });
      continue;
    }
    const preset = motionPresets.get(motion.id);
    if (!preset) continue;
    for (const target of motion.targets) {
      const pathLength = relationLengths.get(target);
      const compileInput = {
        target,
        window,
        frameRate: context.frameRate,
        style: context.style,
        ...(pathLength !== undefined ? { pathLength } : {}),
        ...(motion.minFrames !== undefined ? { minFrames: motion.minFrames } : {}),
        ...(motion.maxFrames !== undefined ? { maxFrames: motion.maxFrames } : {}),
      };
      const fragment = preset.compile(compileInput);
      diagnostics.push(...fragment.diagnostics);
      if (!fragment.ok) {
        diagnostics.push(...fragment.errors);
        continue;
      }
      tracks.push(...fragment.value.tracks);
      required.push(...preset.capabilities(compileInput));
    }
  }

  for (const element of resolvedScene.elements) {
    const capability = ELEMENT_CAPABILITY[element.kind];
    if (capability !== undefined) required.push(capability);
    if (element.kind === 'text') required.push('text-metrics');
    if (element.kind === 'video') required.push('video-playback');
  }
  // Relation labels are drawn as measured text even when the node has no text
  // element of its own.
  if (spec.relations.some((relation) => relation.label !== undefined)) {
    required.push('text', 'text-metrics');
  }
  if (resolvedScene.relations.length > 0) required.push('svg-path');
  if (context.style.profile.motion.texture === 'line-boil'
    && (resolvedScene.elements.length > 0 || resolvedScene.relations.length > 0)) {
    required.push('line-boil');
  }

  const events: Record<string, TemporalWindow> = {};
  // Black-box instances publish their own mapped `enter` first; a parent-level
  // fade-in on an instance is only a container opacity track and must not
  // shadow the child's public event.
  for (const instance of resolvedScene.instances) {
    for (const [event, window] of Object.entries(instance.boundary.events)) {
      events[`${instance.id}.${event}`] = { start: window.start, end: window.end };
    }
  }
  for (const motion of spec.motions) {
    const window = temporal.value.windows[motion.window];
    if (!window) continue;
    const eventName = motion.preset === 'draw' ? 'draw' : 'enter';
    for (const target of motion.targets) {
      const key = `${target}.${eventName}`;
      if (events[key] !== undefined) continue;
      events[key] = { start: window.start, end: window.end };
    }
  }
  for (const element of resolvedScene.elements) {
    const key = `${element.id}.enter`;
    if (events[key]) continue;
    const instant = temporal.value.instants[`event.${element.id}.enter`];
    if (instant !== undefined) events[key] = { start: instant, end: instant };
  }

  const motionPlan: MotionPlan = {
    frameCount: temporal.value.frameCount,
    // A preset closes its track on the window end, which may be the scene end.
    // `frameCount` is a count, so only `[0, frameCount - 1]` is renderable:
    // clamp before the envelope and validation see the plan.
    tracks: tracks.map((track) => clampMotionTrack(track, temporal.value.frameCount)),
  };

  // The envelope depends on the compiled transform tracks, not on a fixed
  // style margin: opacity/progress-only scenes keep their content bounds.
  const viewportFrame = {
    x: 0,
    y: 0,
    width: resolvedScene.viewport.width,
    height: resolvedScene.viewport.height,
  };
  const envelope = computeMotionEnvelope(resolvedScene, motionPlan);
  const clippedEnvelope = {
    x: Math.max(envelope.x, viewportFrame.x),
    y: Math.max(envelope.y, viewportFrame.y),
    width: Math.min(envelope.x + envelope.width, viewportFrame.width) - Math.max(envelope.x, viewportFrame.x),
    height: Math.min(envelope.y + envelope.height, viewportFrame.height) - Math.max(envelope.y, viewportFrame.y),
  };
  const motionEnvelope = {
    x: clippedEnvelope.x,
    y: clippedEnvelope.y,
    width: Math.max(0, clippedEnvelope.width),
    height: Math.max(0, clippedEnvelope.height),
  };
  if (motionEnvelope.width < envelope.width || motionEnvelope.height < envelope.height) {
    // Name the culprits. The union alone cannot tell an author what to change;
    // "which element, at which frame, by how many pixels on which side" can.
    const offenders = findMotionEnvelopeOffenders(resolvedScene, motionPlan, viewportFrame);
    const first = offenders[0];
    diagnostics.push({
      code: 'MOTION_ENVELOPE_CLIPPED',
      phase: 'spatial',
      severity: 'warning',
      path: '$.scene.motionEnvelope',
      ...(first !== undefined ? { ref: first.target } : {}),
      message: 'Motion overshoot extends past the viewport and was clipped.',
      ...(offenders.length > 0 ? {
        detail: [
          ...offenders.slice(0, 8).map((item) => `${item.target}@${item.frame}: ${describeOverflow(item.overflow)}`),
          ...(offenders.length > 8 ? [`+${offenders.length - 8} more`] : []),
          'Fix: enlarge the element slot, drop or shorten the overshooting motion preset, or shrink the element.',
        ].join('; '),
      } : {}),
      degraded: true,
    });
  }
  resolvedScene.motionEnvelope = motionEnvelope;

  const motionValidation = validateMotionPlan({
    plan: motionPlan,
    frameCount: temporal.value.frameCount,
    elementIds: resolvedScene.elements.map((element) => element.id),
    instanceIds: resolvedScene.instances.map((instance) => instance.id),
    relationIds: resolvedScene.relations.map((relation) => relation.id),
  });
  diagnostics.push(...motionValidation);
  if (hasErrors(diagnostics)) {
    return { ok: false, errors: diagnostics.filter((item) => item.severity === 'error'), diagnostics };
  }

  // A transform track is a backend capability, not a style token: a backend
  // that cannot compose it must reject the artifact rather than ignore it.
  if (motionPlan.tracks.some((track) => {
    const parsed = parseMotionTarget(track.target);
    return parsed !== undefined
      && (MOTION_TRANSFORM_PROPERTIES as readonly string[]).includes(parsed.property);
  })) {
    required.push('affine-transform');
  }

  const validation = validatePlan({
    scene: resolvedScene,
    temporal: temporal.value,
    motion: motionPlan,
    style: context.style,
  });
  diagnostics.push(...validation);
  if (hasErrors(diagnostics)) {
    return { ok: false, errors: diagnostics.filter((item) => item.severity === 'error'), diagnostics };
  }

  const capabilities = capabilitySet(required).required;

  const enterWindows = Object.entries(events)
    .filter(([name]) => name.endsWith('.enter'))
    .map(([, window]) => window);
  const enterWindow: TemporalWindow = enterWindows.length === 0
    ? { start: 0, end: 0 }
    : {
      start: Math.min(...enterWindows.map((window) => window.start)),
      end: Math.max(...enterWindows.map((window) => window.end)),
    };

  return {
    ok: true,
    value: {
      scene: resolvedScene,
      temporal: temporal.value,
      motion: motionPlan,
      events,
      enterWindow,
      capabilities,
      shapeVersions: spatial.value.shapeVersions,
      diagnostics,
    },
    diagnostics,
  };
}
