import type { ResolutionContext } from '../../contract/context.js';
import type { Diagnostic, Outcome } from '../../contract/diagnostics.js';
import { diagnostic, hasErrors } from '../../contract/diagnostics.js';
import type { ResolvedContent, ResolvedElement, ResolvedElementStyle, SceneElement, SceneModel } from '../../contract/node.js';
import type { Paint } from '../../contract/style.js';
import type { ColorToken } from '../../contract/vocabulary.js';
import type { LayoutPlan } from '../../contract/node.js';
import type { ShapeDefinitionRegistry } from '../../scene/shapes.js';
import { validateShapeInputs } from '../../scene/shapes.js';
import { effectiveTextStyle } from '../../context/measurements.js';
import { resolveRadius, resolveStroke } from '../style/tokens.js';

function resolvePaint(paint: Paint | undefined, context: ResolutionContext): string | undefined {
  if (paint === undefined) return undefined;
  if (paint.startsWith('#')) return paint;
  return context.style.tokens.colors[paint as ColorToken];
}

function unresolvedToken(
  kind: 'radius' | 'strokeWidth',
  token: string,
  context: ResolutionContext,
  diagnostics: Diagnostic[],
): void {
  diagnostics.push(diagnostic({
    code: 'STYLE_TOKEN_UNAVAILABLE',
    phase: 'capability',
    path: '$.style',
    message: `Style "${context.style.ref.name}@${context.style.ref.version}" cannot resolve ${kind} token "${token}".`,
    detail: `The element style uses a ${kind} token but the style declares no ${kind} table.`,
  }));
}

function elementStyle(
  element: SceneElement,
  context: ResolutionContext,
  diagnostics: Diagnostic[],
): ResolvedElementStyle {
  const tokens = context.style.tokens;
  const style: ResolvedElementStyle = {};
  const strokeWidth = element.style.strokeWidth;
  const radius = element.style.radius;

  if (element.kind === 'image' || element.kind === 'video') {
    const stroke = resolvePaint(element.style.stroke, context);
    if (stroke !== undefined) style.stroke = stroke;
    if (strokeWidth !== undefined) {
      const resolved = resolveStroke(strokeWidth, context.style);
      if (resolved === undefined) unresolvedToken('strokeWidth', String(strokeWidth), context, diagnostics);
      else style.strokeWidth = resolved;
    }
    return style;
  }

  const fill = resolvePaint(element.style.fill, context)
    ?? (element.kind === 'text' ? tokens.colors.text : tokens.colors.surface);
  style.fill = fill;

  style.stroke = resolvePaint(element.style.stroke, context) ?? tokens.colors.stroke;
  if (strokeWidth === undefined) {
    style.strokeWidth = 1;
  } else {
    const resolved = resolveStroke(strokeWidth, context.style);
    if (resolved === undefined) unresolvedToken('strokeWidth', String(strokeWidth), context, diagnostics);
    else style.strokeWidth = resolved;
  }
  if (radius !== undefined) {
    const resolved = resolveRadius(radius, context.style);
    if (resolved === undefined) unresolvedToken('radius', String(radius), context, diagnostics);
    else style.radius = resolved;
  }

  if (element.content?.type === 'text') {
    const typography = effectiveTextStyle(element, context.style);
    style.fontSize = typography.fontSize;
    style.fontFamily = typography.fontFamily;
    style.lineHeight = typography.lineHeight;
    style.align = typography.align;
  }
  return style;
}

/**
 * Assembles resolved elements from the layout plan. Frames are already final;
 * this stage only attaches content and resolves style tokens to concrete
 * values so a backend never re-interprets the intent.
 */
export function assembleElements(
  scene: SceneModel,
  context: ResolutionContext,
  layout: LayoutPlan,
  shapes: ShapeDefinitionRegistry,
): Outcome<{ elements: ResolvedElement[]; shapeVersions: Record<string, string> }> {
  const elements: ResolvedElement[] = [];
  const shapeVersions: Record<string, string> = {};
  const diagnostics: Diagnostic[] = [];

  for (const element of scene.elements) {
    let content: ResolvedContent | undefined;

    if (element.content?.type === 'shape') {
      const frame = layout.frames[element.id];
      if (frame === undefined) {
        diagnostics.push(diagnostic({
          code: 'SHAPE_FRAME_MISSING',
          phase: 'spatial',
          path: `$.children.${element.id}`,
          message: `Shape element "${element.id}" has no allocated frame.`,
          ref: element.id,
        }));
        continue;
      }
      let definition;
      try {
        definition = shapes.get(element.content.shape);
      } catch (error) {
        diagnostics.push(diagnostic({
          code: 'SHAPE_NOT_FOUND',
          phase: 'spatial',
          path: `$.children.${element.id}.shape`,
          message: `Shape "${element.content.shape}" is not registered.`,
          ref: element.id,
          detail: error instanceof Error ? error.message : String(error),
        }));
        continue;
      }
      const inputIssue = validateShapeInputs(definition, element.content.inputs);
      if (inputIssue !== undefined) {
        diagnostics.push(diagnostic({
          code: 'SHAPE_INPUT_INVALID',
          phase: 'spatial',
          path: `$.children.${element.id}.inputs`,
          message: inputIssue,
          ref: element.id,
        }));
        continue;
      }
      let resolved: ReturnType<typeof definition.resolveGeometry>;
      try {
        resolved = definition.resolveGeometry({
          frame,
          inputs: element.content.inputs,
          seed: context.seed,
        });
      } catch (error) {
        diagnostics.push(diagnostic({
          code: error !== null && typeof error === 'object' && 'code' in error
            && typeof (error as { code?: unknown }).code === 'string'
            ? (error as { code: string }).code
            : 'SHAPE_GEOMETRY_FAILED',
          phase: 'spatial',
          path: `$.children.${element.id}`,
          ref: element.id,
          message: `Shape "${definition.name}" geometry failed.`,
          detail: error instanceof Error ? error.message : String(error),
        }));
        continue;
      }
      if (resolved === null || typeof resolved !== 'object' || typeof resolved.ok !== 'boolean') {
        diagnostics.push(diagnostic({
          code: 'SHAPE_GEOMETRY_FAILED',
          phase: 'spatial',
          path: `$.children.${element.id}`,
          ref: element.id,
          message: `Shape "${definition.name}" returned a malformed geometry outcome.`,
        }));
        continue;
      }
      const shapeDiagnostics = Array.isArray(resolved.diagnostics) ? resolved.diagnostics : [];
      diagnostics.push(...shapeDiagnostics);
      if (!resolved.ok) {
        const shapeErrors = Array.isArray(resolved.errors) ? resolved.errors : [];
        diagnostics.push(...shapeErrors);
        if (shapeErrors.length === 0) {
          diagnostics.push(diagnostic({
            code: 'SHAPE_GEOMETRY_FAILED',
            phase: 'spatial',
            path: `$.children.${element.id}`,
            ref: element.id,
            message: `Shape "${definition.name}" reported failure without a diagnostic.`,
          }));
        }
        continue;
      }
      const geometry = resolved.value;
      const geometryValid = geometry !== null && typeof geometry === 'object'
        && Array.isArray(geometry.paths) && geometry.paths.length > 0
        && geometry.paths.every((path) => path !== null && typeof path === 'object'
          && Array.isArray(path.points) && path.points.length >= 2
          && path.points.every((point) => point !== null && typeof point === 'object'
            && Number.isFinite(point.x) && Number.isFinite(point.y)))
        && geometry.anchors !== null && typeof geometry.anchors === 'object'
        && Object.values(geometry.anchors).every((point) => point !== null && typeof point === 'object'
          && Number.isFinite(point.x) && Number.isFinite(point.y));
      if (!geometryValid) {
        diagnostics.push(diagnostic({
          code: 'SHAPE_GEOMETRY_FAILED',
          phase: 'spatial',
          path: `$.children.${element.id}`,
          ref: element.id,
          message: `Shape "${definition.name}" returned geometry with missing paths or non-finite points.`,
        }));
        continue;
      }
      content = {
        type: 'shape',
        shape: definition.name,
        version: definition.version,
        paths: geometry.paths.map((path) => ({
          points: path.points.map((point) => ({ x: point.x, y: point.y })),
          closed: path.closed === true,
        })),
        anchors: Object.fromEntries(
          Object.entries(geometry.anchors).map(([name, point]) => [
            name,
            { x: point.x, y: point.y },
          ]),
        ),
      };
      shapeVersions[definition.name] = definition.version;
      elements.push({
        id: element.id,
        kind: element.kind,
        role: element.role,
        frame: { ...frame },
        style: elementStyle(element, context, diagnostics),
        content,
      });
      continue;
    }

    if (element.content?.type === 'text') {
      const measured = context.measurements.texts[element.id];
      if (!measured) {
        diagnostics.push(diagnostic({
          code: 'MEASUREMENT_MISSING',
          phase: 'spatial',
          path: `$.children.${element.id}`,
          message: `Text element "${element.id}" has no measurement snapshot.`,
          ref: element.id,
        }));
        continue;
      }
      content = {
        type: 'text',
        text: measured.text,
        lines: measured.lines.map((line) => ({ text: line.text, width: line.width })),
        fontSize: measured.fontSize,
        fontFamily: measured.fontFamily,
        lineHeight: measured.lineHeight,
        align: element.style.align ?? 'left',
      };
    } else if (element.content?.type === 'image') {
      const assetId = element.content.asset;
      const prepared = context.assets.assets[assetId];
      const intrinsic = prepared?.intrinsicSize;
      if (!prepared || !intrinsic) {
        diagnostics.push(diagnostic({
          code: 'IMAGE_INTRINSIC_MISSING',
          phase: 'spatial',
          path: `$.children.${element.id}`,
          message: `Image element "${element.id}" has no intrinsic size in the asset snapshot.`,
          ref: element.id,
        }));
        continue;
      }
      if (prepared.media !== undefined) {
        diagnostics.push(diagnostic({
          code: 'IMAGE_MEDIA_UNEXPECTED',
          phase: 'spatial',
          path: `$.children.${element.id}`,
          message: `Image element "${element.id}" points at an asset with video media metadata.`,
          ref: element.id,
        }));
        continue;
      }
      content = {
        type: 'image',
        assetId,
        fit: element.content.fit,
        intrinsic: { ...intrinsic },
      };
    } else if (element.content?.type === 'video') {
      const assetId = element.content.asset;
      const prepared = context.assets.assets[assetId];
      const intrinsic = prepared?.intrinsicSize;
      if (!prepared || !intrinsic) {
        diagnostics.push(diagnostic({
          code: 'VIDEO_INTRINSIC_MISSING',
          phase: 'spatial',
          path: `$.children.${element.id}`,
          message: `Video element "${element.id}" has no intrinsic size in the asset snapshot.`,
          ref: element.id,
        }));
        continue;
      }
      if (prepared.media === undefined) {
        diagnostics.push(diagnostic({
          code: 'ASSET_MEDIA_METADATA_MISSING',
          phase: 'context',
          path: `$.assets.${assetId}`,
          message: `Video asset "${assetId}" has no media metadata; duration is unknown.`,
          ref: assetId,
        }));
        continue;
      }
      if (!/^video\//u.test(prepared.mimeType)) {
        diagnostics.push(diagnostic({
          code: 'ASSET_MEDIA_MIME_UNSUPPORTED',
          phase: 'context',
          path: `$.assets.${assetId}`,
          message: `Video asset "${assetId}" has unsupported MIME type "${prepared.mimeType}".`,
          ref: assetId,
        }));
        continue;
      }
      content = {
        type: 'video',
        assetId,
        fit: element.content.fit,
        intrinsic: { ...intrinsic },
        media: {
          durationSeconds: { ...prepared.media.durationSeconds },
          hasAudio: prepared.media.hasAudio,
          ...(prepared.media.sourceFrameRate !== undefined
            ? { sourceFrameRate: { ...prepared.media.sourceFrameRate } }
            : {}),
        },
      };
    } else if (element.content?.type === 'path') {
      const arranged = layout.paths[element.id];
      if (arranged === undefined) {
        diagnostics.push(diagnostic({
          code: 'PATH_TOO_SHORT',
          phase: 'spatial',
          path: `$.children.${element.id}.points`,
          message: `Path "${element.id}" has no resolved geometry.`,
          ref: element.id,
        }));
        continue;
      }
      content = {
        type: 'path',
        points: arranged.points.map((point) => ({ x: point.x, y: point.y })),
        closed: arranged.closed,
        length: arranged.length,
      };
    }

    elements.push({
      id: element.id,
      kind: element.kind,
      role: element.role,
      frame: { ...element.frame },
      style: elementStyle(element, context, diagnostics),
      ...(content !== undefined ? { content } : {}),
    });
  }

  if (hasErrors(diagnostics)) {
    return { ok: false, errors: diagnostics.filter((item) => item.severity === 'error'), diagnostics };
  }
  return { ok: true, value: { elements, shapeVersions }, diagnostics };
}
