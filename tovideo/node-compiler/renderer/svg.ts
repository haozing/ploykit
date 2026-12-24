/**
 * Artifact -> SVG reference renderer.
 *
 * This module consumes ONLY the published Node Artifact protocol:
 *   - ../dist/artifacts.js  (ArtifactBundle / NodeArtifact types)
 *   - ../dist/index.js      (ResolvedScene / ResolvedElement / ... types)
 *   - ../dist/algorithms.js (boilPolyline / seedFrom)
 *
 * It intentionally does not import `src/**` or `examples/svg-adapter.ts`.
 * The rules implemented here are the ones a real backend must follow:
 *   - motion tracks are sampled with `before: 'hold'` / `after: 'hold'`;
 *   - relation `progress` cuts a polyline by arc length;
 *   - `scene.style.lineBoil` names the algorithm it was compiled for; this
 *     renderer implements `boil-polyline@v1` and rejects any other id;
 *   - a bundle recurses into `artifact.scene.instances[i]` with
 *     `children[i]`, translated by the instance frame, and a parent
 *     `instance.opacity` track applies to the whole child group;
 *   - rough paths are already baked into element/relation points by the
 *     compiler, so the renderer never re-roughens geometry.
 */

import { boilPolyline, LINE_BOIL_ALGORITHM, seedFrom } from '../dist/algorithms.js';
import type { ArtifactBundle, NodeArtifact } from '../dist/artifacts.js';
import {
  composeMotionTransform,
  RELATION_DASH_PATTERN,
  relationArrowPolygon,
  relationRevealOffset,
  sampleMotionPlan,
} from '../dist/index.js';
import type {
  AssetRef,
  MotionTrack,
  RelationPart,
  ResolvedElement,
  ResolvedRelation,
  ResolvedRelationLabel,
  SpatialFrame,
  SpatialPoint,
} from '../dist/index.js';

export interface SvgRenderOptions {
  /**
   * Optional map from an artifact asset ref to an actual image href. The
   * renderer never invents URLs; without a resolver every image is drawn as a
   * labelled placeholder.
   */
  resolveAsset?: (asset: AssetRef) => string | undefined;
  /** Paint the artifact scene background. Default: true. */
  background?: boolean;
}

/** Deterministic, locale-independent number formatting. */
function n(value: number): string {
  if (!Number.isFinite(value)) throw new Error(`Non-finite number in artifact geometry: ${value}`);
  const rounded = Math.round(value * 1000) / 1000;
  return Object.is(rounded, -0) ? '0' : String(rounded);
}

function escapeXml(value: string): string {
  return value
    .replace(/&/gu, '&amp;')
    .replace(/</gu, '&lt;')
    .replace(/>/gu, '&gt;')
    .replace(/"/gu, '&quot;')
    .replace(/'/gu, '&apos;');
}

function pointsAttribute(points: readonly SpatialPoint[]): string {
  return points.map((point) => `${n(point.x)},${n(point.y)}`).join(' ');
}

/**
 * Protocol hold semantics: before the first key and after the last key the
 * terminal value holds; between keys values interpolate linearly.
 */
export function sampleTrack(track: MotionTrack, frame: number): number {
  if (track.easing !== 'linear') {
    throw new Error(`Renderer does not support MotionTrack easing "${track.easing}" for "${track.target}".`);
  }
  const keys = track.keys;
  if (keys.length === 0) return 0;
  const first = keys[0];
  const last = keys[keys.length - 1];
  if (first === undefined) return 0;
  if (last === undefined) return first.value;
  if (frame <= first.frame) return first.value;
  if (frame >= last.frame) return last.value;
  for (let index = 1; index < keys.length; index += 1) {
    const right = keys[index];
    const left = keys[index - 1];
    if (left === undefined || right === undefined) break;
    if (frame <= right.frame) {
      const span = right.frame - left.frame;
      const progress = span === 0 ? 1 : (frame - left.frame) / span;
      return left.value + (right.value - left.value) * progress;
    }
  }
  return last.value;
}

/** Samples every motion track once for the given frame. */
export function trackValues(artifact: NodeArtifact, frame: number): Map<string, number> {
  const values = new Map<string, number>();
  for (const track of artifact.motion.tracks) {
    values.set(track.target, sampleTrack(track, frame));
  }
  return values;
}

function polylineLength(points: readonly SpatialPoint[]): number {
  let total = 0;
  for (let index = 1; index < points.length; index += 1) {
    const previous = points[index - 1];
    const current = points[index];
    if (previous === undefined || current === undefined) continue;
    total += Math.hypot(current.x - previous.x, current.y - previous.y);
  }
  return total;
}

/**
 * Cuts a polyline at `progress * length` arc length. Progress takes effect in
 * frame space: the caller samples the `.progress` track first.
 */
export function partialPolyline(points: readonly SpatialPoint[], progress: number): SpatialPoint[] {
  if (points.length === 0) return [];
  const first = points[0];
  if (first === undefined) return [];
  if (progress >= 1) return points.map((point) => ({ x: point.x, y: point.y }));
  if (progress <= 0) return [];
  const total = polylineLength(points);
  const target = total * progress;
  const output: SpatialPoint[] = [{ x: first.x, y: first.y }];
  let accumulated = 0;
  for (let index = 1; index < points.length; index += 1) {
    const previous = points[index - 1];
    const current = points[index];
    if (previous === undefined || current === undefined) continue;
    const segment = Math.hypot(current.x - previous.x, current.y - previous.y);
    if (accumulated + segment >= target) {
      const ratio = segment === 0 ? 0 : (target - accumulated) / segment;
      output.push({
        x: previous.x + (current.x - previous.x) * ratio,
        y: previous.y + (current.y - previous.y) * ratio,
      });
      return output;
    }
    output.push({ x: current.x, y: current.y });
    accumulated += segment;
  }
  return output;
}

function viewportBounds(artifact: NodeArtifact): SpatialFrame {
  return {
    x: 0,
    y: 0,
    width: artifact.scene.viewport.width,
    height: artifact.scene.viewport.height,
  };
}

/**
 * Applies the artifact's declared line-boil parameters for one frame. The
 * compiler bakes roughPath into the points; only the per-frame wobble is a
 * renderer responsibility. Endpoints stay fixed inside `boilPolyline`.
 */
function boiledPoints(
  artifact: NodeArtifact,
  points: readonly SpatialPoint[],
  frame: number,
  key: string,
): SpatialPoint[] {
  const boil = artifact.scene.style.lineBoil;
  if (boil === undefined) return points.map((point) => ({ x: point.x, y: point.y }));
  if (boil.algorithm !== LINE_BOIL_ALGORITHM) {
    throw new Error(
      `Artifact ${artifact.nodeId} declares line-boil algorithm "${boil.algorithm}", but this renderer implements "${LINE_BOIL_ALGORITHM}".`,
    );
  }
  return boilPolyline(points, frame, {
    seed: seedFrom(artifact.scene.style.seed, key),
    cadence: boil.cadence,
    amplitude: boil.amplitude,
    bounds: viewportBounds(artifact),
  });
}

function paintAttributes(fill: string | undefined, stroke: string | undefined, strokeWidth: number | undefined): string {
  const attributes = [`fill="${escapeXml(fill ?? 'none')}"`];
  if (stroke !== undefined) {
    attributes.push(`stroke="${escapeXml(stroke)}"`);
    attributes.push(`stroke-width="${n(strokeWidth ?? 1)}"`);
  }
  return attributes.join(' ');
}

function renderText(element: ResolvedElement, opacity: number): string {
  const content = element.content;
  if (content?.type !== 'text') return '';
  const anchor = content.align === 'center' ? 'middle' : content.align === 'right' ? 'end' : 'start';
  const x = content.align === 'center'
    ? element.frame.x + element.frame.width / 2
    : content.align === 'right'
      ? element.frame.x + element.frame.width
      : element.frame.x;
  const lineHeight = content.fontSize * content.lineHeight;
  const fill = element.style.fill ?? '#1f2933';
  const lines = content.lines.map((line, index) => {
    const baseline = element.frame.y + content.fontSize * 0.8 + index * lineHeight;
    return `<text x="${n(x)}" y="${n(baseline)}" font-family="${escapeXml(content.fontFamily)}" font-size="${n(content.fontSize)}" fill="${escapeXml(fill)}" text-anchor="${anchor}" opacity="${n(opacity)}" xml:space="preserve">${escapeXml(line.text)}</text>`;
  });
  return lines.join('');
}

function preserveAspectRatio(fit: 'contain' | 'cover' | 'fill'): string {
  switch (fit) {
    case 'cover':
      return 'xMidYMid slice';
    case 'fill':
      return 'none';
    case 'contain':
    default:
      return 'xMidYMid meet';
  }
}

function renderImage(
  artifact: NodeArtifact,
  element: ResolvedElement,
  opacity: number,
  options: SvgRenderOptions,
): string {
  const content = element.content;
  if (content?.type !== 'image') return '';
  const asset = artifact.assets.find((item) => item.assetId === content.assetId);
  const href = asset === undefined ? undefined : options.resolveAsset?.(asset);
  if (href !== undefined) {
    return `<image x="${n(element.frame.x)}" y="${n(element.frame.y)}" width="${n(element.frame.width)}" height="${n(element.frame.height)}" href="${escapeXml(href)}" opacity="${n(opacity)}" preserveAspectRatio="${preserveAspectRatio(content.fit)}"/>`;
  }
  const intrinsic = content.intrinsic;
  const label = `asset:${content.assetId} fit=${content.fit} intrinsic=${n(intrinsic.width)}x${n(intrinsic.height)}`;
  return [
    `<g opacity="${n(opacity)}">`,
    `<rect x="${n(element.frame.x)}" y="${n(element.frame.y)}" width="${n(element.frame.width)}" height="${n(element.frame.height)}" fill="#eef1f5" stroke="#9aa5b1" stroke-width="1" stroke-dasharray="6 4"/>`,
    `<text x="${n(element.frame.x + 8)}" y="${n(element.frame.y + 20)}" font-family="monospace" font-size="12" fill="#52606d">${escapeXml(label)}</text>`,
    '</g>',
  ].join('');
}

function frameCenter(frame: SpatialFrame): { x: number; y: number } {
  return { x: frame.x + frame.width / 2, y: frame.y + frame.height / 2 };
}

function wrapTransform(content: string, transform: string): string {
  if (content === '' || transform === '') return content;
  return `<g transform="${transform}">${content}</g>`;
}

function renderElement(
  artifact: NodeArtifact,
  element: ResolvedElement,
  values: Map<string, number>,
  frame: number,
  options: SvgRenderOptions,
): string {
  const opacity = values.get(`${element.id}.opacity`) ?? 1;
  const style = element.style;
  const box = element.frame;
  const common = paintAttributes(style.fill, style.stroke, style.strokeWidth);

  let content: string;
  switch (element.kind) {
    case 'rect': {
      const radius = style.radius !== undefined ? ` rx="${n(style.radius)}"` : '';
      content = `<rect x="${n(box.x)}" y="${n(box.y)}" width="${n(box.width)}" height="${n(box.height)}"${radius} ${common} opacity="${n(opacity)}"/>`;
      break;
    }
    case 'ellipse':
      content = `<ellipse cx="${n(box.x + box.width / 2)}" cy="${n(box.y + box.height / 2)}" rx="${n(box.width / 2)}" ry="${n(box.height / 2)}" ${common} opacity="${n(opacity)}"/>`;
      break;
    case 'text':
      content = renderText(element, opacity);
      break;
    case 'image':
      content = renderImage(artifact, element, opacity, options);
      break;
    case 'video':
      throw new Error(
        `Element "${element.id}" is a video primitive. The SVG/resvg backend does not sample video frames; `
        + 'use a backend that declares video-frame-sampling.',
      );
    case 'shape': {
      const shapeContent = element.content;
      if (shapeContent?.type !== 'shape') {
        content = '';
        break;
      }
      content = shapeContent.paths.map((path, index) => {
        const points = boiledPoints(artifact, path.points, frame, `${element.id}:${index}`);
        if (points.length < 2) return '';
        const attributes = pointsAttribute(points);
        if (path.closed) return `<polygon points="${attributes}" ${common} opacity="${n(opacity)}"/>`;
        return `<polyline points="${attributes}" fill="none" stroke="${escapeXml(style.stroke ?? '#333333')}" stroke-width="${n(style.strokeWidth ?? 1)}" stroke-linecap="round" stroke-linejoin="round" opacity="${n(opacity)}"/>`;
      }).join('');
      break;
    }
    case 'path': {
      const pathContent = element.content;
      if (pathContent?.type !== 'path') {
        content = '';
        break;
      }
      const points = boiledPoints(artifact, pathContent.points, frame, element.id);
      if (points.length < 2) {
        content = '';
        break;
      }
      const attributes = pointsAttribute(points);
      content = pathContent.closed
        ? `<polygon points="${attributes}" ${common} opacity="${n(opacity)}"/>`
        : `<polyline points="${attributes}" fill="none" stroke="${escapeXml(style.stroke ?? '#333333')}" stroke-width="${n(style.strokeWidth ?? 1)}" stroke-linecap="round" stroke-linejoin="round" opacity="${n(opacity)}"/>`;
      break;
    }
    default:
      content = '';
  }

  return wrapTransform(
    content,
    composeMotionTransform(
      sampleMotionPlan(artifact.motion, element.id, frame),
      frameCenter(box),
      'svg',
    ),
  );
}

function renderRelation(
  artifact: NodeArtifact,
  relation: ResolvedRelation,
  values: Map<string, number>,
  frame: number,
  key: string,
): string {
  const progress = values.get(`${relation.id}.progress`) ?? 1;
  if (progress <= 0) return '';
  const parts = relation.parts ?? [];
  const pathParts = parts.filter(
    (part): part is Extract<RelationPart, { type: 'path' }> => part.type === 'path',
  );
  const textParts = parts.filter(
    (part): part is Extract<RelationPart, { type: 'text' }> => part.type === 'text',
  );
  const rendered: string[] = [];
  if (parts.length === 0) {
    rendered.push(renderPathPart(
      artifact,
      relation,
      { type: 'path', id: `${relation.id}.path`, role: 'connector', path: relation.path },
      frame,
      key,
      progress,
    ));
  } else {
    let pathIndex = 0;
    for (const part of parts) {
      if (part.type === 'region') {
        rendered.push(renderRegionPart(relation, part));
      } else if (part.type === 'path') {
        const primary = pathIndex === 0;
        rendered.push(renderPathPart(
          artifact,
          relation,
          part,
          frame,
          primary ? key : `${key}:${part.id}`,
          primary ? progress : 1,
        ));
        pathIndex += 1;
      } else if (part.type === 'text') {
        // A resolver-provided text part is authoritative for its own frame;
        // the separately placed relation label is only the fallback.
        if (relation.label === undefined || relationLabelVisible(relation, progress)) {
          rendered.push(renderTextPart(relation, part));
        }
      }
    }
  }

  const arrowBase = pathParts[0]?.path.points
    ?? (parts.length === 0 ? relation.path.points : []);
  const arrow = relation.markerEnd === 'arrow' && progress >= 1 && arrowBase.length > 0
    ? relationArrowPolygon(boiledPoints(artifact, arrowBase, frame, key), relation.style.strokeWidth)
    : undefined;
  const arrowSvg = arrow === undefined
    ? ''
    : `<polygon points="${pointsAttribute(arrow)}" fill="${escapeXml(relation.style.stroke)}"/>`;
  const label = textParts.length === 0 && relation.label !== undefined && relationLabelVisible(relation, progress)
    ? renderRelationLabel(relation.label)
    : '';
  return rendered.join('') + arrowSvg + label;
}

function renderRegionPart(
  relation: ResolvedRelation,
  part: Extract<RelationPart, { type: 'region' }>,
): string {
  if (part.shape === 'ellipse') {
    return `<ellipse cx="${n(part.frame.x + part.frame.width / 2)}" cy="${n(part.frame.y + part.frame.height / 2)}" rx="${n(part.frame.width / 2)}" ry="${n(part.frame.height / 2)}" fill="none" stroke="${escapeXml(relation.style.stroke)}" stroke-width="${n(relation.style.strokeWidth)}" stroke-dasharray="6 4"/>`;
  }
  return `<rect x="${n(part.frame.x)}" y="${n(part.frame.y)}" width="${n(part.frame.width)}" height="${n(part.frame.height)}" fill="none" stroke="${escapeXml(relation.style.stroke)}" stroke-width="${n(relation.style.strokeWidth)}" stroke-dasharray="6 4"/>`;
}

function renderTextPart(
  relation: ResolvedRelation,
  part: Extract<RelationPart, { type: 'text' }>,
): string {
  const label = relation.label;
  const sameText = label !== undefined && label.text === part.text;
  const fontSize = sameText && label !== undefined ? label.fontSize : 16;
  const fontFamily = sameText && label !== undefined ? label.fontFamily : 'sans-serif';
  const lineHeight = sameText && label !== undefined ? label.lineHeight : 1.4;
  const fill = sameText && label !== undefined ? label.fill : '#1f2933';
  const align = sameText && label !== undefined ? label.align : 'left';
  const lines = sameText && label !== undefined ? label.lines : [{ text: part.text }];
  const frame = part.frame;
  const anchor = align === 'center' ? 'middle' : align === 'right' ? 'end' : 'start';
  const x = align === 'center'
    ? frame.x + frame.width / 2
    : align === 'right'
      ? frame.x + frame.width
      : frame.x;
  const lineHeightPx = fontSize * lineHeight;
  return lines.map((line, index) => {
    const baseline = frame.y + fontSize * 0.8 + index * lineHeightPx;
    return `<text x="${n(x)}" y="${n(baseline)}" font-family="${escapeXml(fontFamily)}" font-size="${n(fontSize)}" fill="${escapeXml(fill)}" text-anchor="${anchor}" xml:space="preserve">${escapeXml(line.text)}</text>`;
  }).join('');
}

function renderPathPart(
  artifact: NodeArtifact,
  relation: ResolvedRelation,
  part: Extract<RelationPart, { type: 'path' }>,
  frame: number,
  key: string,
  progress: number,
): string {
  const boiled = boiledPoints(artifact, part.path.points, frame, key);
  const length = polylineLength(boiled);
  if (boiled.length < 2 || !(length > 0)) return '';
  if (part.path.closed === true && progress >= 1) {
    const dash = relation.strokePattern === 'dashed' ? ` stroke-dasharray="${RELATION_DASH_PATTERN}"` : '';
    return `<polygon points="${pointsAttribute(boiled)}" fill="none" stroke="${escapeXml(relation.style.stroke)}" stroke-width="${n(relation.style.strokeWidth)}" stroke-linecap="round" stroke-linejoin="round"${dash}/>`;
  }
  if (relation.strokePattern === 'dashed') {
    const full = `<polyline points="${pointsAttribute(boiled)}" fill="none" stroke="${escapeXml(relation.style.stroke)}" stroke-width="${n(relation.style.strokeWidth)}" stroke-linecap="round" stroke-linejoin="round" stroke-dasharray="${RELATION_DASH_PATTERN}"/>`;
    if (progress >= 1) return full;
    const maskId = `rel-mask-${seedFrom(0, key).toString(36)}`;
    const mask = [
      `<defs><mask id="${maskId}" maskUnits="userSpaceOnUse" x="0" y="0" width="${n(artifact.scene.viewport.width)}" height="${n(artifact.scene.viewport.height)}">`,
      `<polyline points="${pointsAttribute(boiled)}" fill="none" stroke="#ffffff" stroke-width="${n(relation.style.strokeWidth + 2)}" stroke-linecap="butt" stroke-dasharray="${n(length)}" stroke-dashoffset="${n(relationRevealOffset(length, progress))}"/>`,
      '</mask></defs>',
    ].join('');
    const masked = `<polyline points="${pointsAttribute(boiled)}" fill="none" stroke="${escapeXml(relation.style.stroke)}" stroke-width="${n(relation.style.strokeWidth)}" stroke-linecap="round" stroke-linejoin="round" stroke-dasharray="${RELATION_DASH_PATTERN}" mask="url(#${maskId})"/>`;
    return mask + masked;
  }
  const points = partialPolyline(boiled, progress);
  if (points.length < 2) return '';
  return `<polyline points="${pointsAttribute(points)}" fill="none" stroke="${escapeXml(relation.style.stroke)}" stroke-width="${n(relation.style.strokeWidth)}" stroke-linecap="round" stroke-linejoin="round"/>`;
}

/**
 * The label reveal rule: a label may only appear once the drawn part of the
 * connector has reached its anchor. Progress comes from the `relationId.progress`
 * track (a relation without one is fully drawn, i.e. progress 1).
 */
export function relationLabelVisible(relation: ResolvedRelation, progress: number): boolean {
  const label = relation.label;
  if (label === undefined) return false;
  return progress * relation.length >= label.anchorLength - 1e-9;
}

/** Label lines use the same baseline formula as text elements. */
function renderRelationLabel(label: ResolvedRelationLabel): string {
  const anchor = label.align === 'center' ? 'middle' : label.align === 'right' ? 'end' : 'start';
  const x = label.align === 'center'
    ? label.frame.x + label.frame.width / 2
    : label.align === 'right'
      ? label.frame.x + label.frame.width
      : label.frame.x;
  const lineHeight = label.fontSize * label.lineHeight;
  return label.lines.map((line, index) => {
    const baseline = label.frame.y + label.fontSize * 0.8 + index * lineHeight;
    return `<text x="${n(x)}" y="${n(baseline)}" font-family="${escapeXml(label.fontFamily)}" font-size="${n(label.fontSize)}" fill="${escapeXml(label.fill)}" text-anchor="${anchor}" xml:space="preserve">${escapeXml(line.text)}</text>`;
  }).join('');
}

function renderNode(bundle: ArtifactBundle, frame: number, options: SvgRenderOptions, path: string): string {
  const artifact = bundle.artifact;
  const values = trackValues(artifact, frame);
  const parts: string[] = [];

  for (const element of artifact.scene.elements) {
    parts.push(renderElement(artifact, element, values, frame, options));
  }
  for (const relation of artifact.scene.relations) {
    parts.push(renderRelation(artifact, relation, values, frame, `${path}/${relation.id}`));
  }
  for (const [index, instance] of artifact.scene.instances.entries()) {
    // A parent artifact never embeds child content; it names the child via
    // instances[i] and the recursive bundle carries children[i] in that order.
    const child = bundle.children[index];
    if (child === undefined) continue;
    const localFrame = frame - instance.frameOffset;
    if (localFrame < 0) continue;
    const opacity = values.get(`${instance.id}.opacity`) ?? 1;
    if (opacity <= 0) continue;
    const lastChildFrame = Math.max(0, child.artifact.temporal.frameCount - 1);
    const clamped = Math.min(Math.round(localFrame), lastChildFrame);
    const inner = `<g transform="translate(${n(instance.frame.x)} ${n(instance.frame.y)})" opacity="${n(opacity)}">${renderNode(child, clamped, options, `${path}/${instance.id}`)}</g>`;
    parts.push(wrapTransform(
      inner,
      composeMotionTransform(
        sampleMotionPlan(artifact.motion, instance.id, frame),
        frameCenter(instance.frame),
        'svg',
      ),
    ));
  }

  return parts.join('');
}

/**
 * Renders one frame of a recursive bundle to an SVG document. This is the
 * only entry point a rasterizer needs.
 */
export function renderBundleToSvg(
  bundle: ArtifactBundle,
  frame: number,
  options: SvgRenderOptions = {},
): string {
  const artifact = bundle.artifact;
  const lastFrame = Math.max(0, artifact.temporal.frameCount - 1);
  const clamped = Math.max(0, Math.min(lastFrame, Math.round(frame)));
  const { width, height } = artifact.scene.viewport;
  // The artifact owns the page background; a backend must not invent one.
  // Children never repaint it, so a bundle keeps exactly one background.
  const background = options.background === false ? undefined : artifact.scene.style.background;
  const paper = background !== undefined
    ? `<rect x="0" y="0" width="${n(width)}" height="${n(height)}" fill="${escapeXml(background)}"/>`
    : '';
  const body = renderNode(bundle, clamped, options, '');
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${n(width)}" height="${n(height)}" viewBox="0 0 ${n(width)} ${n(height)}">${paper}${body}</svg>`;
}

/** Leaf convenience wrapper: a leaf is just a bundle without children. */
export function renderArtifactToSvg(
  artifact: NodeArtifact,
  frame: number,
  options: SvgRenderOptions = {},
): string {
  return renderBundleToSvg({ artifact, children: [] }, frame, options);
}
