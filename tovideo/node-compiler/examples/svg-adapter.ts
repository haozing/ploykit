import type {
  AssetRef,
  NodeArtifact,
  RelationPart,
  ResolvedElement,
  ResolvedRelation,
  SpatialFrame,
  SpatialPoint,
} from '../src/index.js';
import { boilPolyline, seedFrom } from '../src/algorithms.js';
import type { ArtifactBundle } from '../src/artifacts.js';

/**
 * Reference external adapter. It consumes only Node Artifact public protocol:
 * scene, temporal, motion, boundary and the recursive ArtifactBundle. It is
 * deliberately NOT part of the core package and demonstrates that the compiler
 * needs no backend.
 */

export interface SvgAdapterOptions {
  /** Optional map from artifact asset refs to real image hrefs. */
  resolveAsset?: (asset: AssetRef) => string | undefined;
  /** Paint a paper background for textured styles. */
  background?: boolean;
}

function n(value: number): string {
  return String(Math.round(value * 100) / 100);
}

function escape(value: string): string {
  return value
    .replace(/&/gu, '&amp;')
    .replace(/</gu, '&lt;')
    .replace(/>/gu, '&gt;')
    .replace(/"/gu, '&quot;');
}

function sampleTrack(track: NodeArtifact['motion']['tracks'][number], frame: number): number {
  const first = track.keys[0];
  const last = track.keys[track.keys.length - 1];
  if (!first || !last) return 0;
  if (frame <= first.frame) return first.value;
  if (frame >= last.frame) return last.value;
  for (let index = 1; index < track.keys.length; index += 1) {
    const right = track.keys[index];
    const left = track.keys[index - 1];
    if (!left || !right) break;
    if (frame <= right.frame) {
      const span = right.frame - left.frame;
      const progress = span === 0 ? 1 : (frame - left.frame) / span;
      return left.value + (right.value - left.value) * progress;
    }
  }
  return last.value;
}

function trackValues(artifact: NodeArtifact, frame: number): Map<string, number> {
  const values = new Map<string, number>();
  for (const track of artifact.motion.tracks) values.set(track.target, sampleTrack(track, frame));
  return values;
}

function polylineLength(points: readonly SpatialPoint[]): number {
  let total = 0;
  for (let index = 1; index < points.length; index += 1) {
    const previous = points[index - 1];
    const current = points[index];
    if (!previous || !current) continue;
    total += Math.hypot(current.x - previous.x, current.y - previous.y);
  }
  return total;
}

function partialPolyline(points: readonly SpatialPoint[], progress: number): SpatialPoint[] {
  if (progress >= 1) return points.map((point) => ({ ...point }));
  if (points.length === 0) return [];
  if (progress <= 0) return [{ ...(points[0] as SpatialPoint) }];
  const total = polylineLength(points);
  const target = total * progress;
  const output: SpatialPoint[] = [{ ...(points[0] as SpatialPoint) }];
  let accumulated = 0;
  for (let index = 1; index < points.length; index += 1) {
    const previous = points[index - 1];
    const current = points[index];
    if (!previous || !current) continue;
    const segment = Math.hypot(current.x - previous.x, current.y - previous.y);
    if (accumulated + segment >= target) {
      const ratio = segment === 0 ? 0 : (target - accumulated) / segment;
      output.push({ x: previous.x + (current.x - previous.x) * ratio, y: previous.y + (current.y - previous.y) * ratio });
      return output;
    }
    output.push({ ...current });
    accumulated += segment;
  }
  return output;
}

function viewportFrame(artifact: NodeArtifact): SpatialFrame {
  return { x: 0, y: 0, width: artifact.scene.viewport.width, height: artifact.scene.viewport.height };
}

function withBoil(artifact: NodeArtifact, points: readonly SpatialPoint[], frame: number, key: string): SpatialPoint[] {
  const boil = artifact.scene.style.lineBoil;
  if (!boil) return points.map((point) => ({ ...point }));
  return boilPolyline(points, frame, {
    seed: seedFrom(artifact.scene.style.seed, key),
    cadence: boil.cadence,
    amplitude: boil.amplitude,
    bounds: viewportFrame(artifact),
  });
}

function renderText(
  element: ResolvedElement,
  opacity: string,
): string {
  const content = element.content;
  if (content?.type !== 'text') return '';
  const anchor = content.align === 'center' ? 'middle' : content.align === 'right' ? 'end' : 'start';
  const x = content.align === 'center'
    ? element.frame.x + element.frame.width / 2
    : content.align === 'right'
      ? element.frame.x + element.frame.width
      : element.frame.x;
  const lineHeightPx = content.fontSize * content.lineHeight;
  const lines = content.lines.map((line, index) => {
    const baseline = element.frame.y + content.fontSize * 0.8 + index * lineHeightPx;
    return `<text x="${n(x)}" y="${n(baseline)}" font-family="${escape(content.fontFamily)}" font-size="${n(content.fontSize)}" fill="${escape(element.style.fill ?? '#1f2933')}" text-anchor="${anchor}" opacity="${opacity}">${escape(line.text)}</text>`;
  });
  return lines.join('');
}

function renderImage(element: ResolvedElement, opacity: string, options: SvgAdapterOptions, artifact: NodeArtifact): string {
  const content = element.content;
  if (content?.type !== 'image') return '';
  const asset = artifact.assets.find((item) => item.assetId === content.assetId);
  const href = asset ? options.resolveAsset?.(asset) : undefined;
  if (href) {
    return `<image x="${n(element.frame.x)}" y="${n(element.frame.y)}" width="${n(element.frame.width)}" height="${n(element.frame.height)}" href="${escape(href)}" opacity="${opacity}" preserveAspectRatio="xMidYMid meet"/>`;
  }
  return [
    `<rect x="${n(element.frame.x)}" y="${n(element.frame.y)}" width="${n(element.frame.width)}" height="${n(element.frame.height)}" fill="#e9edf2" stroke="#9aa5b1" stroke-dasharray="4 4" opacity="${opacity}"/>`,
    `<text x="${n(element.frame.x + 8)}" y="${n(element.frame.y + 20)}" font-family="monospace" font-size="12" fill="#52606d" opacity="${opacity}">asset:${escape(content.assetId)}</text>`,
  ].join('');
}

function renderElement(
  artifact: NodeArtifact,
  element: ResolvedElement,
  values: Map<string, number>,
  frame: number,
  options: SvgAdapterOptions,
): string {
  const opacity = n(values.get(`${element.id}.opacity`) ?? 1);
  if (Number(opacity) <= 0) return '';
  const style = element.style;
  const common = `fill="${escape(style.fill ?? 'none')}" stroke="${escape(style.stroke ?? 'none')}" stroke-width="${n(style.strokeWidth ?? 0)}" opacity="${opacity}"`;
  const frame_ = element.frame;

  switch (element.kind) {
    case 'rect':
      return `<rect x="${n(frame_.x)}" y="${n(frame_.y)}" width="${n(frame_.width)}" height="${n(frame_.height)}"${style.radius !== undefined ? ` rx="${n(style.radius)}"` : ''} ${common}/>`;
    case 'ellipse':
      return `<ellipse cx="${n(frame_.x + frame_.width / 2)}" cy="${n(frame_.y + frame_.height / 2)}" rx="${n(frame_.width / 2)}" ry="${n(frame_.height / 2)}" ${common}/>`;
    case 'text':
      return renderText(element, opacity);
    case 'image':
      return renderImage(element, opacity, options, artifact);
    case 'path': {
      const content = element.content;
      if (content?.type !== 'path') return '';
      const points = withBoil(artifact, content.points, frame, element.id);
      const attributes = points.map((point) => `${n(point.x)},${n(point.y)}`).join(' ');
      return content.closed
        ? `<polygon points="${attributes}" ${common}/>`
        : `<polyline points="${attributes}" fill="none" stroke="${escape(style.stroke ?? '#333333')}" stroke-width="${n(style.strokeWidth ?? 1)}" opacity="${opacity}"/>`;
    }
    default:
      return '';
  }
}

function renderRelationTextPart(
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
    return `<text x="${n(x)}" y="${n(baseline)}" font-family="${escape(fontFamily)}" font-size="${n(fontSize)}" fill="${escape(fill)}" text-anchor="${anchor}" xml:space="preserve">${escape(line.text)}</text>`;
  }).join('');
}

function renderRelation(
  artifact: NodeArtifact,
  relation: ResolvedRelation,
  values: Map<string, number>,
  frame: number,
): string {
  const progress = values.get(`${relation.id}.progress`) ?? 1;
  if (progress <= 0) return '';
  const parts = relation.parts ?? [];
  const textParts = parts.filter(
    (part): part is Extract<RelationPart, { type: 'text' }> => part.type === 'text',
  );
  const rendered: string[] = [];
  if (parts.length === 0) {
    const boiled = withBoil(artifact, relation.path.points, frame, relation.id);
    const points = partialPolyline(boiled, progress);
    if (points.length >= 2) {
      const attributes = points.map((point) => `${n(point.x)},${n(point.y)}`).join(' ');
      rendered.push(`<polyline points="${attributes}" fill="none" stroke="${escape(relation.style.stroke)}" stroke-width="${n(relation.style.strokeWidth)}" stroke-linecap="round" stroke-linejoin="round"/>`);
    }
  } else {
    let pathIndex = 0;
    for (const part of parts) {
      if (part.type === 'region') {
        rendered.push(part.shape === 'ellipse'
          ? `<ellipse cx="${n(part.frame.x + part.frame.width / 2)}" cy="${n(part.frame.y + part.frame.height / 2)}" rx="${n(part.frame.width / 2)}" ry="${n(part.frame.height / 2)}" fill="none" stroke="${escape(relation.style.stroke)}" stroke-width="${n(relation.style.strokeWidth)}" stroke-dasharray="6 4"/>`
          : `<rect x="${n(part.frame.x)}" y="${n(part.frame.y)}" width="${n(part.frame.width)}" height="${n(part.frame.height)}" fill="none" stroke="${escape(relation.style.stroke)}" stroke-width="${n(relation.style.strokeWidth)}" stroke-dasharray="6 4"/>`);
      } else if (part.type === 'path') {
        const primary = pathIndex === 0;
        const points = withBoil(artifact, part.path.points, frame, primary ? relation.id : `${relation.id}:${part.id}`);
        if (polylineLength(points) > 0) {
          if (part.path.closed === true && (!primary || progress >= 1)) {
            const attributes = points.map((point) => `${n(point.x)},${n(point.y)}`).join(' ');
            rendered.push(`<polygon points="${attributes}" fill="none" stroke="${escape(relation.style.stroke)}" stroke-width="${n(relation.style.strokeWidth)}" stroke-linejoin="round"/>`);
          } else {
            const partial = primary ? partialPolyline(points, progress) : points;
            if (partial.length >= 2) {
              const attributes = partial.map((point) => `${n(point.x)},${n(point.y)}`).join(' ');
              rendered.push(`<polyline points="${attributes}" fill="none" stroke="${escape(relation.style.stroke)}" stroke-width="${n(relation.style.strokeWidth)}" stroke-linecap="round" stroke-linejoin="round"/>`);
            }
          }
        }
        pathIndex += 1;
      } else if (part.type === 'text') {
        if (relation.label === undefined || progress * relation.length >= relation.label.anchorLength - 1e-9) {
          rendered.push(renderRelationTextPart(relation, part));
        }
      }
    }
  }
  const label = relation.label;
  const labelSvg = textParts.length === 0
    && label !== undefined
    && progress * relation.length >= label.anchorLength - 1e-9
    ? renderRelationLabel(label)
    : '';
  return rendered.join('') + labelSvg;
}

/** Label reveal: only once the drawn connector reaches `anchorLength`. */
function renderRelationLabel(label: NonNullable<ResolvedRelation['label']>): string {
  const anchor = label.align === 'center' ? 'middle' : label.align === 'right' ? 'end' : 'start';
  const x = label.align === 'center'
    ? label.frame.x + label.frame.width / 2
    : label.align === 'right'
      ? label.frame.x + label.frame.width
      : label.frame.x;
  const lineHeightPx = label.fontSize * label.lineHeight;
  return label.lines.map((line, index) => {
    const baseline = label.frame.y + label.fontSize * 0.8 + index * lineHeightPx;
    return `<text x="${n(x)}" y="${n(baseline)}" font-family="${escape(label.fontFamily)}" font-size="${n(label.fontSize)}" fill="${escape(label.fill)}" text-anchor="${anchor}">${escape(line.text)}</text>`;
  }).join('');
}

function renderNode(bundle: ArtifactBundle, frame: number, options: SvgAdapterOptions): string {
  const artifact = bundle.artifact;
  const values = trackValues(artifact, frame);
  const parts: string[] = [];

  for (const element of artifact.scene.elements) {
    parts.push(renderElement(artifact, element, values, frame, options));
  }
  for (const relation of artifact.scene.relations) {
    parts.push(renderRelation(artifact, relation, values, frame));
  }
  for (const [index, instance] of artifact.scene.instances.entries()) {
    // Children live in the bundle, never inside the artifact itself.
    const child = bundle.children[index];
    if (!child) continue;
    const localFrame = frame - instance.frameOffset;
    if (localFrame < 0) continue;
    const opacity = n(values.get(`${instance.id}.opacity`) ?? 1);
    if (Number(opacity) <= 0) continue;
    const childFrame = Math.min(localFrame, child.artifact.temporal.frameCount);
    parts.push(
      `<g transform="translate(${n(instance.frame.x)} ${n(instance.frame.y)})" opacity="${opacity}">${renderNode(child, childFrame, options)}</g>`,
    );
  }

  return parts.join('');
}

/** Renders a recursive bundle; use this whenever the node has composed children. */
export function renderBundleToSvg(
  bundle: ArtifactBundle,
  frame: number,
  options: SvgAdapterOptions = {},
): string {
  const artifact = bundle.artifact;
  const clamped = Math.max(0, Math.min(artifact.temporal.frameCount, Math.round(frame)));
  const { width, height } = artifact.scene.viewport;
  const paper = options.background !== false && artifact.scene.style.texture !== 'none'
    ? `<rect x="0" y="0" width="${width}" height="${height}" fill="#fffdf5"/>`
    : '';
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}">${paper}${renderNode(bundle, clamped, options)}</svg>`;
}

/**
 * Leaf convenience wrapper for nodes without composed children. A leaf is just
 * a bundle with no children, so no uncomposed caller needs to change.
 */
export function renderArtifactToSvg(
  artifact: NodeArtifact,
  frame: number,
  options: SvgAdapterOptions = {},
): string {
  return renderBundleToSvg({ artifact, children: [] }, frame, options);
}
