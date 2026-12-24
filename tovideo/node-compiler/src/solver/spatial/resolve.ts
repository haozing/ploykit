import type { Capability } from '../../contract/capabilities.js';
import type { PublicNodeBoundary } from '../../contract/boundary.js';
import type { ResolutionContext } from '../../contract/context.js';
import type { Diagnostic, Outcome } from '../../contract/diagnostics.js';
import { diagnostic, hasErrors } from '../../contract/diagnostics.js';
import type { RelationPart, ResolvedRelation, ResolvedScene, ResolvedStyleRecipe, SceneModel, SceneRelation } from '../../contract/node.js';
import type { SpatialFrame, SpatialPath, SpatialPoint } from '../../contract/spatial.js';
import type { Paint } from '../../contract/style.js';
import type { ColorToken } from '../../contract/vocabulary.js';
import type { SpatialPolicy } from '../../contract/style.js';
import type { ConnectorTarget, RelationResolver } from '../../registry/contracts.js';
import type { ShapeDefinitionRegistry } from '../../scene/shapes.js';
import { relationLabelElementId } from '../../context/label-requests.js';
import { frameFromPoints, unionFrames } from '../geometry/frames.js';
import { pathLength } from '../geometry/paths.js';
import { roughPolyline, seedFrom } from '../geometry/rough.js';
import type { LayoutPlan } from '../../contract/node.js';
import { resolveStroke } from '../style/tokens.js';
import { assembleElements } from './assemble.js';
import { anchorsOf } from './connect.js';import { placeRelationLabel } from './label.js';
import { collectObstacles } from './obstacles.js';
import { normalizeRelationResult, primaryRelationPath } from './relation-parts.js';

function boundaryAnchors(boundary: PublicNodeBoundary): Record<string, SpatialPoint> {
  const anchors: Record<string, SpatialPoint> = {};
  for (const [name, value] of Object.entries(boundary.anchors)) {
    anchors[name] = 'width' in value
      ? { x: value.x + value.width / 2, y: value.y + value.height / 2 }
      : { x: value.x, y: value.y };
  }
  return anchors;
}

export interface ResolveSpatialInput {
  scene: SceneModel;
  context: ResolutionContext;
  layout: LayoutPlan;
  /** Optional fallback resolver; required only when relationResolverFor is absent. */
  relationResolver?: RelationResolver;
  /** Optional per-relation resolver; falls back to relationResolver. */
  relationResolverFor?: (relation: SceneRelation) => RelationResolver;
  policy: SpatialPolicy;
  shapes: ShapeDefinitionRegistry;
}

export interface SpatialResolution {
  scene: ResolvedScene;
  /** Capabilities declared by relation resolvers, merged into requirements. */
  capabilities: Capability[];
  /** Shape name -> version exercised by this node. */
  shapeVersions: Record<string, string>;
}

/**
 * Spatial resolution: assemble placed elements, solve every relation, then
 * record the content bounds. The motion envelope is finalized after the motion
 * plan exists, in the pipeline, from actual transform tracks.
 */
export function resolveSpatial(input: ResolveSpatialInput): Outcome<SpatialResolution> {
  const placement = assembleElements(input.scene, input.context, input.layout, input.shapes);
  const diagnostics: Diagnostic[] = [...placement.diagnostics];
  if (!placement.ok) {
    return { ok: false, errors: placement.errors, diagnostics };
  }
  const placedElements = placement.value.elements;

  const relations: ResolvedRelation[] = [];
  const capabilities: Capability[] = [];
  const viewportFrame: SpatialFrame = { x: 0, y: 0, width: input.scene.viewport.width, height: input.scene.viewport.height };
  const rough = input.context.style.effects.roughPath;
  /** Paths of relations solved so far, used for `crossing: 'avoid'`. */
  const solvedPaths: Array<{ refs: [string, string]; points: SpatialPoint[] }> = [];

  const targets: ConnectorTarget[] = [
    ...placedElements.map((element) => ({
      id: element.id,
      frame: element.frame,
      anchors: anchorsOf(element.frame),
    })),
    ...input.scene.instances.map((instance) => ({
      id: instance.id,
      frame: instance.frame,
      anchors: boundaryAnchors(instance.boundary),
    })),
  ];

  for (const relation of input.scene.relations) {
    let resolver: RelationResolver | undefined;
    try {
      resolver = input.relationResolverFor?.(relation) ?? input.relationResolver;
    } catch (error) {
      return {
        ok: false,
        errors: [diagnostic({
          code: error !== null && typeof error === 'object' && 'code' in error
            && typeof (error as { code?: unknown }).code === 'string'
            ? (error as { code: string }).code
            : 'SPATIAL_RESOLVER_FAILED',
          phase: 'capability',
          path: '$.relations',
          ref: relation.id,
          message: error instanceof Error ? error.message : String(error),
        })],
        diagnostics,
      };
    }
    if (resolver === undefined) {
      diagnostics.push(diagnostic({
        code: 'ALGORITHM_NOT_SELECTED',
        phase: 'capability',
        path: '$.relations',
        ref: relation.id,
        message: `No relation resolver is selected for "${relation.algorithm}".`,
      }));
      continue;
    }
    // Relations incident to the same endpoint may meet at that node; only
    // disjoint already-solved paths are line-to-line obstacles.
    const avoidPaths: SpatialPath[] = relation.render.crossing === 'avoid'
      ? solvedPaths
        .filter((entry) => !entry.refs.some(
          (ref) => ref === relation.from.ref || ref === relation.to.ref,
        ))
        .map((entry) => ({ points: entry.points.map((point) => ({ x: point.x, y: point.y })) }))
      : [];
    let outcome;
    try {
      outcome = resolver({
        relation,
        scene: input.scene,
        elements: placedElements,
        targets,
        ...(avoidPaths.length > 0 ? { avoidPaths } : {}),
        context: input.context,
        policy: input.policy,
      });
    } catch (error) {
      diagnostics.push(diagnostic({
        code: error !== null && typeof error === 'object' && 'code' in error
          && typeof (error as { code?: unknown }).code === 'string'
          ? (error as { code: string }).code
          : 'SPATIAL_RESOLVER_FAILED',
        phase: 'spatial',
        path: `$.relations.${relation.id}`,
        ref: relation.id,
        message: error instanceof Error ? error.message : String(error),
      }));
      continue;
    }
    diagnostics.push(...outcome.diagnostics);
    if (!outcome.ok) {
      const seenKeys = new Set(diagnostics.map((item) => `${item.severity}|${item.phase}|${item.code}|${item.path}|${item.message}`));
      for (const failure of outcome.errors) {
        const key = `${failure.severity}|${failure.phase}|${failure.code}|${failure.path}|${failure.message}`;
        if (seenKeys.has(key)) continue;
        seenKeys.add(key);
        diagnostics.push(failure);
      }
      continue;
    }
    const normalized = normalizeRelationResult(outcome.value, relation.id);
    capabilities.push(...normalized.capabilities);
    const strokeWidth = relation.style.strokeWidth === undefined
      ? 1
      : resolveStroke(relation.style.strokeWidth, input.context.style);
    if (strokeWidth === undefined) {
      diagnostics.push(diagnostic({
        code: 'STYLE_TOKEN_UNAVAILABLE',
        phase: 'capability',
        path: '$.style',
        message: `Style "${input.context.style.ref.name}@${input.context.style.ref.version}" cannot resolve strokeWidth token "${String(relation.style.strokeWidth)}".`,
        detail: 'The relation uses a strokeWidth token but the style declares no strokeWidth table.',
      }));
      continue;
    }
    // Every path part is roughened with a stable per-part seed; the primary
    // connector keeps the relation seed so existing hand-drawn output is
    // unchanged.
    const firstPartId = normalized.parts[0]?.id;
    const parts: RelationPart[] = normalized.parts.map((part) => {
      if (part.type !== 'path') return part;
      const seedKey = part.id === firstPartId ? relation.id : `${relation.id}:${part.id}`;
      const points = rough
        ? roughPolyline(part.path.points, {
          seed: seedFrom(input.context.seed, seedKey),
          amplitude: rough.amplitude,
          segments: rough.segments,
          bounds: viewportFrame,
        })
        : part.path.points;
      return { ...part, path: { ...part.path, points: points.map((point: SpatialPoint) => ({ x: point.x, y: point.y })) } };
    });
    const primaryPart = parts.find(
      (part): part is Extract<RelationPart, { type: 'path' }> => part.type === 'path',
    );
    const primaryPoints = primaryPart !== undefined
      ? primaryPart.path.points
      : primaryRelationPath(normalized).points;
    const length = primaryPart !== undefined
      ? pathLength(primaryPoints)
      : normalized.length;
    const partFrames = parts.flatMap((part): SpatialFrame[] => (
      part.type === 'text' || part.type === 'region' ? [part.frame] : [frameFromPoints(part.path.points)]
    ));
    const partBounds = unionFrames(partFrames) ?? { ...normalized.bbox };
    const resolved: ResolvedRelation = {
      id: relation.id,
      kind: 'connector',
      from: { ref: relation.from.ref, anchor: normalized.fromAnchor ?? 'auto' },
      to: { ref: relation.to.ref, anchor: normalized.toAnchor ?? 'auto' },
      path: { points: primaryPoints.map((point: SpatialPoint) => ({ x: point.x, y: point.y })) },
      parts,
      length,
      bbox: partBounds,
      style: {
        stroke: resolveRelationStroke(relation.style.stroke, input),
        strokeWidth,
      },
      strokePattern: relation.render.strokePattern,
      markerEnd: relation.render.markerEnd,
      crossing: relation.render.crossing,
    };
    // Record the drawn path for later relations. Roughness is already baked
    // in, so the crossing test sees exactly what a backend will draw.
    for (const part of parts) {
      if (part.type !== 'path') continue;
      solvedPaths.push({
        refs: [relation.from.ref, relation.to.ref],
        points: part.path.points.map((point) => ({ x: point.x, y: point.y })),
      });
    }

    // Labels are placed after the final (possibly roughened) path exists, so
    // the anchor length refers to the exact geometry a renderer draws.
    const specLabel = relation.label;
    if (specLabel !== undefined) {
      const measured = input.context.measurements.texts[relationLabelElementId(relation.id)];
      if (measured !== undefined) {
        // `avoid:'none'` lets the connector cross content, but a text label
        // still has to stay legible: label placement always treats important
        // content as an obstacle (minus its own endpoints).
        const labelRelation = relation.avoid.includeImportant
          ? relation
          : { ...relation, avoid: { ...relation.avoid, includeImportant: true } };
        const labelPlacement = placeRelationLabel({
          relationId: relation.id,
          label: specLabel,
          measured,
          points: primaryPoints,
          length,
          viewport: viewportFrame,
          obstacles: collectObstacles(
            placedElements,
            labelRelation,
            input.context.style.spatial.obstaclePadding,
            input.scene.instances,
          ),
          policy: input.policy,
          fill: input.context.style.tokens.colors.text,
        });
        diagnostics.push(...labelPlacement.diagnostics);
        if (labelPlacement.label !== undefined) {
          resolved.label = labelPlacement.label;
          // A label is drawn geometry: its frame is part of the relation's
          // published bbox, not a detached annotation.
          resolved.bbox = unionFrames([resolved.bbox, labelPlacement.label.frame]) ?? resolved.bbox;
        }
        if (labelPlacement.degraded) resolved.degraded = true;
      }
    }
    relations.push(resolved);
  }

  if (hasErrors(diagnostics)) {
    return { ok: false, errors: diagnostics.filter((item) => item.severity === 'error'), diagnostics };
  }

  const contentFrames = [
    ...placedElements.map((element) => element.frame),
    ...input.scene.instances.map((instance) => instance.frame),
    ...relations.map((relation) => relation.bbox),
    // A label is part of the drawn scene; ignoring it would let the motion
    // envelope clip a label that the artifact claims is visible.
    ...relations.flatMap((relation) => (relation.label !== undefined ? [relation.label.frame] : [])),
  ];
  const bounds = unionFrames(contentFrames) ?? { ...viewportFrame };

  const obstacles: SpatialFrame[] = [];
  for (const relation of input.scene.relations) {
    obstacles.push(...collectObstacles(placedElements, relation, input.context.style.spatial.obstaclePadding, input.scene.instances));
  }

  const styleRecipe: ResolvedStyleRecipe = {
    stroke: input.context.style.profile.visual.stroke,
    texture: input.context.style.profile.visual.texture,
    motionTexture: input.context.style.profile.motion.texture,
    seed: input.context.seed,
    background: input.context.style.tokens.colors.background,
    ...(input.context.style.effects.roughPath !== undefined
      ? { roughPath: { ...input.context.style.effects.roughPath } }
      : {}),
    ...(input.context.style.effects.lineBoil !== undefined
      ? { lineBoil: { ...input.context.style.effects.lineBoil } }
      : {}),
  };

  return {
    ok: true,
    value: {
      scene: {
        viewport: { ...input.scene.viewport },
        bounds,
        elements: placedElements,
        relations,
        instances: input.scene.instances.map((instance) => ({ ...instance })),
        obstacles,
        motionEnvelope: bounds,
        style: styleRecipe,
      },
      capabilities,
      shapeVersions: placement.value.shapeVersions,
    },
    diagnostics,
  };
}

function resolveRelationStroke(paint: Paint | undefined, input: ResolveSpatialInput): string {
  if (paint === undefined) return input.context.style.tokens.colors.stroke;
  if (paint.startsWith('#')) return paint;
  return input.context.style.tokens.colors[paint as ColorToken];
}
