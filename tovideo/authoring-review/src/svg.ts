import type {
  ArtifactBundle,
  NodeArtifact,
  ResolvedElement,
  ResolvedRelation,
  SpatialFrame,
  SpatialPoint,
} from 'semantic-node-compiler';
import {
  RELATION_DASH_PATTERN,
  composeMotionTransform,
  relationArrowPolygon,
  sampleMotionPlan,
  sampleMotionTrack,
} from 'semantic-node-compiler';

/**
 * Dependency-free SVG preview backend for Mode A observation. It consumes only
 * public Node Artifact fields and deliberately omits decorations an authoring
 * review does not judge (arrow heads, relation labels, line boil).
 */

function n(value: number): string {
  if (!Number.isFinite(value)) throw new Error(`Non-finite geometry value: ${String(value)}`);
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

function frameCenter(frame: SpatialFrame): { x: number; y: number } {
  return { x: frame.x + frame.width / 2, y: frame.y + frame.height / 2 };
}

function valuesOf(artifact: NodeArtifact, frame: number): Map<string, number> {
  const values = new Map<string, number>();
  for (const track of artifact.motion.tracks) values.set(track.target, sampleMotionTrack(track, frame));
  return values;
}

function partialPolyline(points: readonly SpatialPoint[], progress: number): SpatialPoint[] {
  if (points.length < 2 || progress <= 0) return [];
  if (progress >= 1) return points.map((point) => ({ ...point }));
  let total = 0;
  for (let index = 1; index < points.length; index += 1) {
    const a = points[index - 1];
    const b = points[index];
    if (a !== undefined && b !== undefined) total += Math.hypot(b.x - a.x, b.y - a.y);
  }
  const target = total * progress;
  const output: SpatialPoint[] = [{ ...(points[0] as SpatialPoint) }];
  let travelled = 0;
  for (let index = 1; index < points.length; index += 1) {
    const a = points[index - 1];
    const b = points[index];
    if (a === undefined || b === undefined) continue;
    const segment = Math.hypot(b.x - a.x, b.y - a.y);
    if (travelled + segment >= target) {
      const ratio = segment === 0 ? 0 : (target - travelled) / segment;
      output.push({ x: a.x + (b.x - a.x) * ratio, y: a.y + (b.y - a.y) * ratio });
      return output;
    }
    travelled += segment;
    output.push({ ...b });
  }
  return output;
}

function strokeAttributes(element: ResolvedElement, fallback?: string): string {
  const stroke = element.style.stroke ?? fallback;
  if (stroke === undefined) return '';
  const width = element.style.strokeWidth ?? 1;
  return `stroke="${escapeXml(stroke)}" stroke-width="${n(width)}"`;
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
  const fill = element.style.fill ?? '#111111';
  return content.lines.map((line, index) => {
    const baseline = element.frame.y + content.fontSize * 0.8 + index * lineHeight;
    return `<text x="${n(x)}" y="${n(baseline)}" font-family="${escapeXml(content.fontFamily)}" font-size="${n(content.fontSize)}" fill="${escapeXml(fill)}" text-anchor="${anchor}" opacity="${n(opacity)}" xml:space="preserve">${escapeXml(line.text)}</text>`;
  }).join('');
}

function renderPathLike(
  points: readonly SpatialPoint[],
  closed: boolean,
  fill: string,
  strokeAttributesText: string,
  opacity: number,
): string {
  if (points.length < 2) return '';
  const common = `fill="${escapeXml(fill)}" ${strokeAttributesText} opacity="${n(opacity)}"`;
  return closed
    ? `<polygon points="${pointsAttribute(points)}" ${common}/>`
    : `<polyline points="${pointsAttribute(points)}" stroke-linecap="round" stroke-linejoin="round" ${common}/>`;
}

export type AssetResolverFn = (assetId: string) => string | undefined;

function renderElement(
  element: ResolvedElement,
  opacity: number,
  resolveAsset?: AssetResolverFn,
): string {
  const box = element.frame;
  switch (element.kind) {
    case 'rect': {
      const radius = element.style.radius !== undefined ? ` rx="${n(element.style.radius)}"` : '';
      const fill = element.style.fill ?? 'none';
      return `<rect x="${n(box.x)}" y="${n(box.y)}" width="${n(box.width)}" height="${n(box.height)}"${radius} fill="${escapeXml(fill)}" ${strokeAttributes(element)} opacity="${n(opacity)}"/>`;
    }
    case 'ellipse': {
      const fill = element.style.fill ?? 'none';
      return `<ellipse cx="${n(box.x + box.width / 2)}" cy="${n(box.y + box.height / 2)}" rx="${n(box.width / 2)}" ry="${n(box.height / 2)}" fill="${escapeXml(fill)}" ${strokeAttributes(element)} opacity="${n(opacity)}"/>`;
    }
    case 'text':
      return renderText(element, opacity);
    case 'path': {
      const content = element.content;
      if (content?.type !== 'path') return '';
      const fill = content.closed ? element.style.fill ?? 'none' : 'none';
      return renderPathLike(content.points, content.closed, fill, strokeAttributes(element, '#333333'), opacity);
    }
    case 'shape': {
      const content = element.content;
      if (content?.type !== 'shape') return '';
      return content.paths.map((path) => renderPathLike(
        path.points,
        path.closed,
        'none',
        strokeAttributes(element, '#333333'),
        opacity,
      )).join('');
    }
    case 'image': {
      const content = element.content;
      const href = content?.type === 'image' ? resolveAsset?.(content.assetId) : undefined;
      if (content?.type === 'image' && href !== undefined) {
        const fit = content.fit === 'cover'
          ? 'xMidYMid slice'
          : content.fit === 'fill'
            ? 'none'
            : 'xMidYMid meet';
        return `<image x="${n(box.x)}" y="${n(box.y)}" width="${n(box.width)}" height="${n(box.height)}" href="${escapeXml(href)}" preserveAspectRatio="${fit}" opacity="${n(opacity)}"/>`;
      }
      return `<rect x="${n(box.x)}" y="${n(box.y)}" width="${n(box.width)}" height="${n(box.height)}" fill="#eef1f5" stroke="#9aa5b1" stroke-width="1" stroke-dasharray="6 4" opacity="${n(opacity)}"/><text x="${n(box.x + 8)}" y="${n(box.y + 18)}" font-family="monospace" font-size="12" fill="#52606d">image</text>`;
    }
    case 'video':
      return `<rect x="${n(box.x)}" y="${n(box.y)}" width="${n(box.width)}" height="${n(box.height)}" fill="#eef1f5" stroke="#9aa5b1" stroke-width="1" stroke-dasharray="6 4" opacity="${n(opacity)}"/><text x="${n(box.x + 8)}" y="${n(box.y + 18)}" font-family="monospace" font-size="12" fill="#52606d">video</text>`;
    default:
      return '';
  }
}

function renderRelationLabel(relation: ResolvedRelation): string {
  const label = relation.label;
  if (label === undefined) return '';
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

function renderArrow(relation: ResolvedRelation): string {
  if (relation.markerEnd !== 'arrow') return '';
  const polygon = relationArrowPolygon(relation.path.points, relation.style.strokeWidth);
  if (polygon === undefined) return '';
  return `<polygon points="${pointsAttribute(polygon)}" fill="${escapeXml(relation.style.stroke)}" stroke="none"/>`;
}

function renderRelation(relation: ResolvedRelation, progress: number): string {
  const label = relation.label;
  const labelVisible = label !== undefined
    && progress * relation.length + 1e-9 >= label.anchorLength;
  const labelBody = labelVisible ? renderRelationLabel(relation) : '';
  if (progress <= 0 || relation.path.points.length < 2) return labelBody;

  const parts: string[] = [];
  const stroke = `fill="none" stroke="${escapeXml(relation.style.stroke)}" stroke-width="${n(relation.style.strokeWidth)}" stroke-linecap="round" stroke-linejoin="round"`;
  if (relation.strokePattern === 'dashed') {
    parts.push(`<polyline points="${pointsAttribute(relation.path.points)}" ${stroke} stroke-dasharray="${RELATION_DASH_PATTERN}" stroke-dashoffset="${n(relation.length * (1 - progress))}"/>`);
  } else {
    const points = partialPolyline(relation.path.points, progress);
    if (points.length >= 2) parts.push(`<polyline points="${pointsAttribute(points)}" ${stroke}/>`);
  }

  // The head only makes sense once the connector actually reaches the tip.
  if (progress >= 1 - 1e-9) parts.push(renderArrow(relation));
  parts.push(labelBody);
  return parts.join('');
}

function renderBundle(
  bundle: ArtifactBundle,
  frame: number,
  resolveAsset?: AssetResolverFn,
): string {
  const artifact = bundle.artifact;
  const lastFrame = Math.max(0, artifact.temporal.frameCount - 1);
  const local = Math.max(0, Math.min(lastFrame, Math.round(frame)));
  const values = valuesOf(artifact, local);
  const parts: string[] = [];

  for (const element of artifact.scene.elements) {
    const opacity = values.get(`${element.id}.opacity`) ?? 1;
    if (opacity <= 0) continue;
    const body = renderElement(element, opacity, resolveAsset);
    if (body === '') continue;
    const transform = composeMotionTransform(
      sampleMotionPlan(artifact.motion, element.id, local),
      frameCenter(element.frame),
      'svg',
    );
    parts.push(transform === '' ? body : `<g transform="${transform}">${body}</g>`);
  }

  for (const relation of artifact.scene.relations) {
    parts.push(renderRelation(relation, values.get(`${relation.id}.progress`) ?? 1));
  }

  for (const [index, instance] of artifact.scene.instances.entries()) {
    const child = bundle.children[index];
    if (child === undefined) continue;
    const childFrame = local - instance.frameOffset;
    if (childFrame < 0) continue;
    const opacity = values.get(`${instance.id}.opacity`) ?? 1;
    if (opacity <= 0) continue;
    const inner = `<g transform="translate(${n(instance.frame.x)} ${n(instance.frame.y)})" opacity="${n(opacity)}">${renderBundle(child, childFrame, resolveAsset)}</g>`;
    const transform = composeMotionTransform(
      sampleMotionPlan(artifact.motion, instance.id, local),
      frameCenter(instance.frame),
      'svg',
    );
    parts.push(transform === '' ? inner : `<g transform="${transform}">${inner}</g>`);
  }

  return parts.join('');
}

/** Inner drawable content of one frame, without the outer SVG document. */
export function renderFrameContent(
  bundle: ArtifactBundle,
  frame: number,
  resolveAsset?: AssetResolverFn,
): string {
  return renderBundle(bundle, frame, resolveAsset);
}

/** One frame as a standalone SVG document. */
export function renderFrameSvg(
  bundle: ArtifactBundle,
  frame: number,
  resolveAsset?: AssetResolverFn,
): string {
  const artifact = bundle.artifact;
  const viewport = artifact.scene.viewport;
  const lastFrame = Math.max(0, artifact.temporal.frameCount - 1);
  const local = Math.max(0, Math.min(lastFrame, Math.round(frame)));
  const background = artifact.scene.style.background;
  return [
    `<svg xmlns="http://www.w3.org/2000/svg" width="${n(viewport.width)}" height="${n(viewport.height)}" viewBox="0 0 ${n(viewport.width)} ${n(viewport.height)}">`,
    `<rect x="0" y="0" width="${n(viewport.width)}" height="${n(viewport.height)}" fill="${escapeXml(background)}"/>`,
    renderBundle(bundle, local, resolveAsset),
    '</svg>',
  ].join('');
}

export interface SheetCell {
  label: string;
  frame: number;
  content: string;
}

export interface SheetOptions {
  title: string;
  subtitle: string;
  cells: readonly SheetCell[];
  viewport: { width: number; height: number };
  background: string;
  columns?: number;
  panelWidth?: number;
}

/**
 * Contact sheet: each frame is embedded as a nested SVG panel, then captioned
 * with its label and frame index only. No bounds, anchors or pixel comparisons
 * are drawn.
 */
export function buildSheetSvg(options: SheetOptions): string {
  const cells = options.cells;
  const viewport = options.viewport;
  const safePositive = (value: number, fallback: number): number => (
    Number.isFinite(value) && value > 0 ? value : fallback
  );
  const viewportWidth = safePositive(viewport.width, 960);
  const viewportHeight = safePositive(viewport.height, 540);
  let panelWidth = safePositive(options.panelWidth ?? 480, 480);
  let panelHeight = panelWidth * (viewportHeight / viewportWidth);
  const MAX_PANEL_HEIGHT = 2048;
  if (panelHeight > MAX_PANEL_HEIGHT) {
    const scale = MAX_PANEL_HEIGHT / panelHeight;
    panelWidth = Math.max(1, panelWidth * scale);
    panelHeight = MAX_PANEL_HEIGHT;
  }
  const fallbackColumns = Math.max(1, Math.min(5, Math.max(1, cells.length)));
  const requestedColumns = options.columns !== undefined && Number.isFinite(options.columns)
    ? Math.floor(options.columns)
    : fallbackColumns;
  const columns = Math.max(1, Math.min(requestedColumns, Math.max(1, cells.length)));
  const rows = Math.max(1, Math.ceil(cells.length / columns));
  const padding = 32;
  const gap = 20;
  const headerHeight = 64;
  const captionHeight = 26;
  // Keep the raster bounded: scale the whole sheet down if its pixel area
  // would exceed the review budget.
  const MAX_SHEET_PIXELS = 16_000_000;
  let sheetWidth = padding * 2 + columns * panelWidth + (columns - 1) * gap;
  let sheetHeight = padding * 2 + headerHeight + rows * (panelHeight + captionHeight) + (rows - 1) * gap;
  if (sheetWidth * sheetHeight > MAX_SHEET_PIXELS) {
    const scale = Math.sqrt(MAX_SHEET_PIXELS / (sheetWidth * sheetHeight));
    panelWidth = Math.max(1, panelWidth * scale);
    panelHeight = Math.max(1, panelHeight * scale);
    sheetWidth = padding * 2 + columns * panelWidth + (columns - 1) * gap;
    sheetHeight = padding * 2 + headerHeight + rows * (panelHeight + captionHeight) + (rows - 1) * gap;
  }

  const parts: string[] = [
    `<svg xmlns="http://www.w3.org/2000/svg" width="${n(sheetWidth)}" height="${n(sheetHeight)}" viewBox="0 0 ${n(sheetWidth)} ${n(sheetHeight)}">`,
    `<rect x="0" y="0" width="${n(sheetWidth)}" height="${n(sheetHeight)}" fill="#f4f5f7"/>`,
    `<text x="${n(padding)}" y="${n(padding + 22)}" font-family="sans-serif" font-size="20" fill="#1f2933">${escapeXml(options.title)}</text>`,
    `<text x="${n(padding)}" y="${n(padding + 46)}" font-family="sans-serif" font-size="13" fill="#52606d">${escapeXml(options.subtitle)}</text>`,
  ];

  for (const [index, cell] of cells.entries()) {
    const column = index % columns;
    const row = Math.floor(index / columns);
    const x = padding + column * (panelWidth + gap);
    const y = padding + headerHeight + row * (panelHeight + captionHeight + gap);
    parts.push(
      `<rect x="${n(x)}" y="${n(y)}" width="${n(panelWidth)}" height="${n(panelHeight)}" fill="${escapeXml(options.background)}" stroke="#d9dee5" stroke-width="1"/>`,
      `<svg x="${n(x)}" y="${n(y)}" width="${n(panelWidth)}" height="${n(panelHeight)}" viewBox="0 0 ${n(viewportWidth)} ${n(viewportHeight)}" preserveAspectRatio="xMidYMid meet">`,
      `<rect x="0" y="0" width="${n(viewportWidth)}" height="${n(viewportHeight)}" fill="${escapeXml(options.background)}"/>`,
      cell.content,
      '</svg>',
      `<text x="${n(x)}" y="${n(y + panelHeight + 18)}" font-family="sans-serif" font-size="13" fill="#52606d">${escapeXml(cell.label)} · f${cell.frame}</text>`,
    );
  }

  parts.push('</svg>');
  return parts.join('');
}
