import type { ArtifactBundle, NodeArtifact } from 'semantic-node-compiler/artifacts';
import {
  RELATION_DASH_PATTERN,
  relationArrowPolygon,
  type RelationPart,
  type ResolvedElement,
  type ResolvedRelation,
} from 'semantic-node-compiler';

import { attribute, cssId, escapeHtml, num, safePaint } from './html.js';

export interface SceneRenderInput {
  videoId: string;
  sceneId: string;
  bundle: ArtifactBundle;
  frameCount: number;
  fps: number;
  assets: Record<string, string>;
  /** Scene-local DOM ids that carry `data-layout-allow-overlap` (plan Task 7). */
  allowOverlapIds?: ReadonlySet<string>;
  /** The whole composition's stillness is deliberate → scene root gets `data-hold` (plan Task 8). */
  sceneHold?: boolean;
  /** Scene-local element DOM ids that carry `data-hold` (plan Task 8). */
  holdIds?: ReadonlySet<string>;
}

function styleDeclarations(fill: string | undefined, stroke: string | undefined, strokeWidth: number | undefined): string {
  const parts: string[] = [];
  if (fill !== undefined) parts.push(`background:${safePaint(fill, 'transparent')}`);
  if (stroke !== undefined && (strokeWidth ?? 0) > 0) {
    parts.push(`border:${num(strokeWidth ?? 1)}px solid ${safePaint(stroke, 'transparent')}`);
  }
  return parts.join(';');
}

function textElement(element: ResolvedElement): string {
  const content = element.content;
  if (content?.type !== 'text') return '';
  const align = content.align === 'center' ? 'center' : content.align === 'right' ? 'right' : 'left';
  const fill = safePaint(element.style.fill, '#1f2933');
  const lineHeight = content.fontSize * content.lineHeight;
  const lines = content.lines.map((line) => (
    `<div style="height:${num(lineHeight)}px;line-height:${num(lineHeight)}px;white-space:pre">${escapeHtml(line.text)}</div>`
  )).join('');
  return `<div style="width:100%;color:${attribute(fill)};font-family:${attribute(content.fontFamily)};font-size:${num(content.fontSize)}px;text-align:${align}">${lines}</div>`;
}

function pathSvg(
  element: ResolvedElement,
  prefix: string,
): string {
  const content = element.content;
  if (content?.type !== 'path' && content?.type !== 'shape') return '';
  const frame = element.frame;
  const stroke = safePaint(element.style.stroke, '#333333');
  const strokeWidth = element.style.strokeWidth ?? 1;
  const fill = safePaint(element.style.fill, 'none');
  const pieces = content.type === 'path'
    ? [{ points: content.points, closed: content.closed }]
    : content.paths;
  const shapes = pieces.map((piece) => {
    const points = piece.points
      .map((point) => `${num(point.x - frame.x)},${num(point.y - frame.y)}`)
      .join(' ');
    if (piece.closed) {
      return `<polygon points="${points}" fill="${attribute(fill)}" stroke="${attribute(stroke)}" stroke-width="${num(strokeWidth)}" stroke-linejoin="round"/>`;
    }
    return `<polyline points="${points}" fill="none" stroke="${attribute(stroke)}" stroke-width="${num(strokeWidth)}" stroke-linecap="round" stroke-linejoin="round"/>`;
  }).join('');
  return `<svg style="position:absolute;left:0;top:0;width:100%;height:100%;overflow:visible" viewBox="0 0 ${num(frame.width)} ${num(frame.height)}" preserveAspectRatio="none" data-node-id="${attribute(prefix)}">${shapes}</svg>`;
}

function mediaElement(
  element: ResolvedElement,
  assets: Record<string, string>,
  sceneSeconds: string,
  domId: string,
): string {
  const content = element.content;
  if (content?.type !== 'image' && content?.type !== 'video') return '';
  const source = assets[content.assetId];
  if (source === undefined) {
    return `<div style="width:100%;height:100%;border:1px dashed ${attribute(safePaint(element.style.stroke, '#9aa5b1'))};box-sizing:border-box;display:flex;align-items:center;justify-content:center;font:12px monospace;color:#52606d">asset:${escapeHtml(content.assetId)}</div>`;
  }
  const fit = content.fit === 'cover' ? 'cover' : content.fit === 'fill' ? 'fill' : 'contain';
  if (content.type === 'image') {
    return `<img id="${attribute(`${domId}-media`)}" src="${attribute(source)}" alt="" style="width:100%;height:100%;object-fit:${fit};display:block"/>`;
  }
  return `<video id="${attribute(`${domId}-media`)}" class="clip" src="${attribute(source)}" data-start="0" data-duration="${sceneSeconds}" data-media-start="0" muted playsinline preload="auto" style="width:100%;height:100%;object-fit:${fit};display:block"></video>`;
}

function elementHtml(
  element: ResolvedElement,
  prefix: string,
  assets: Record<string, string>,
  sceneSeconds: string,
  allowOverlapIds?: ReadonlySet<string>,
  holdIds?: ReadonlySet<string>,
): string {
  const id = `${prefix}${cssId(element.id)}`;
  const frame = element.frame;
  // Text always paints above sibling decorations/backgrounds. A rendered
  // card background or panel must never be hit-tested as covering its own
  // labels; the stacking order previously depended on DOM order alone.
  const textZ = element.kind === 'text' ? 'z-index:2;' : '';
  const base = `position:absolute;left:${num(frame.x)}px;top:${num(frame.y)}px;width:${num(frame.width)}px;height:${num(frame.height)}px;transform-origin:50% 50%;${textZ}`;
  // A surface/background is not reading content: HyperFrames must not treat
  // its opaque fill as text occlusion when it is painted underneath a label.
  const layoutIgnore = element.role === 'background' ? ' data-layout-ignore="true"' : '';
  const allowOverlap = allowOverlapIds?.has(id) ? ' data-layout-allow-overlap="true"' : '';
  const hold = holdIds?.has(id) ? ' data-hold="true"' : '';
  const style = styleDeclarations(element.style.fill, element.style.stroke, element.style.strokeWidth);
  let inner = '';
  switch (element.kind) {
    case 'rect':
      inner = `<div style="width:100%;height:100%;box-sizing:border-box;${style}${element.style.radius !== undefined ? `;border-radius:${num(element.style.radius)}px` : ''}"></div>`;
      break;
    case 'ellipse':
      inner = `<div style="width:100%;height:100%;box-sizing:border-box;border-radius:50%;${style}"></div>`;
      break;
    case 'text':
      inner = textElement(element);
      break;
    case 'image':
    case 'video':
      inner = mediaElement(element, assets, sceneSeconds, id);
      break;
    case 'path':
    case 'shape':
      inner = pathSvg(element, id);
      break;
    default:
      inner = '';
  }
  return `<div id="${attribute(id)}" data-artifact-kind="${attribute(element.kind)}"${layoutIgnore}${allowOverlap}${hold} style="${base}">${inner}</div>`;
}

function relationHtml(
  relation: ResolvedRelation,
  prefix: string,
  hasProgress: boolean,
  viewport: { width: number; height: number },
): string {
  const id = `${prefix}rel-${cssId(relation.id)}`;
  const points = relation.path.points.map((point) => `${num(point.x)},${num(point.y)}`).join(' ');
  const relationStroke = attribute(safePaint(relation.style.stroke, '#333333'));
  const regions = (relation.parts ?? []).map((part) => {
    if (part.type !== 'region') return '';
    if (part.shape === 'ellipse') {
      return `<ellipse cx="${num(part.frame.x + part.frame.width / 2)}" cy="${num(part.frame.y + part.frame.height / 2)}" rx="${num(part.frame.width / 2)}" ry="${num(part.frame.height / 2)}" fill="none" stroke="${relationStroke}" stroke-width="${num(relation.style.strokeWidth)}" stroke-dasharray="6 4"/>`;
    }
    return `<rect x="${num(part.frame.x)}" y="${num(part.frame.y)}" width="${num(part.frame.width)}" height="${num(part.frame.height)}" fill="none" stroke="${relationStroke}" stroke-width="${num(relation.style.strokeWidth)}" stroke-dasharray="6 4"/>`;
  }).join('');
  const label = relation.label;
  const labelSvg = label === undefined ? '' : label.lines.map((line, index) => {
    const anchor = label.align === 'center' ? 'middle' : label.align === 'right' ? 'end' : 'start';
    const x = label.align === 'center'
      ? label.frame.x + label.frame.width / 2
      : label.align === 'right' ? label.frame.x + label.frame.width : label.frame.x;
    const y = label.frame.y + label.fontSize * 0.8 + index * label.fontSize * label.lineHeight;
    return `<text x="${num(x)}" y="${num(y)}" font-family="${attribute(label.fontFamily)}" font-size="${num(label.fontSize)}" fill="${attribute(safePaint(label.fill, '#1f2933'))}" text-anchor="${anchor}" xml:space="preserve">${escapeHtml(line.text)}</text>`;
  }).join('');
  const dashed = relation.strokePattern === 'dashed';
  const mask = dashed
    ? [
      `<defs><mask id="${attribute(`${id}-mask`)}" maskUnits="userSpaceOnUse" x="0" y="0" width="${num(viewport.width)}" height="${num(viewport.height)}">`,
      `<polyline id="${attribute(`${id}-mask-line`)}" points="${points}" fill="none" stroke="#ffffff" stroke-width="${num(relation.style.strokeWidth + 2)}" stroke-linecap="butt" stroke-dasharray="${num(relation.length)}" stroke-dashoffset="${num(hasProgress ? relation.length : 0)}"/>`,
      '</mask></defs>',
    ].join('')
    : '';
  const dashAttributes = dashed
    ? `stroke-dasharray="${RELATION_DASH_PATTERN}" mask="url(#${attribute(`${id}-mask`)})"`
    : `stroke-dasharray="${num(relation.length)}" stroke-dashoffset="0"`;
  const triangle = relation.markerEnd === 'arrow'
    ? relationArrowPolygon(relation.path.points, relation.style.strokeWidth)
    : undefined;
  const arrow = triangle === undefined
    ? ''
    : `<polygon id="${attribute(`${id}-arrow`)}" points="${triangle.map((point) => `${num(point.x)},${num(point.y)}`).join(' ')}" fill="${relationStroke}"${hasProgress ? ' opacity="0"' : ''}/>`;
  return `<g id="${attribute(id)}">${regions}${mask}<polyline id="${attribute(`${id}-line`)}" points="${points}" fill="none" stroke="${relationStroke}" stroke-width="${num(relation.style.strokeWidth)}" stroke-linecap="round" stroke-linejoin="round" ${dashAttributes}/>${arrow}${labelSvg}</g>`;
}

function bundleBody(
  bundle: ArtifactBundle,
  prefix: string,
  assets: Record<string, string>,
  sceneSeconds: string,
  allowOverlapIds?: ReadonlySet<string>,
  holdIds?: ReadonlySet<string>,
): string {
  const artifact = bundle.artifact;
  const parts: string[] = [];
  for (const element of artifact.scene.elements) {
    parts.push(elementHtml(element, prefix, assets, sceneSeconds, allowOverlapIds, holdIds));
  }
  // Instances that are deliberately scaled above 1 (a camera push-in, a
  // pop-in overshoot) crop against their container on purpose; the transformed
  // box overflowing the scene root is the effect, not a layout defect.
  const scaledUp = new Set<string>();
  for (const track of artifact.motion.tracks) {
    const match = /^(.+)\.(?:scaleX|scaleY)$/u.exec(track.target);
    if (match?.[1] !== undefined && track.keys.some((key) => key.value > 1)) {
      scaledUp.add(match[1]);
    }
  }
  // Relations live in one SVG layer: `<g>`/`<polyline>` outside an `<svg>` are
  // unknown HTML elements and would never paint in a real browser.
  const relationSvg = artifact.scene.relations.map((relation) => relationHtml(
    relation,
    prefix,
    artifact.motion.tracks.some((track) => track.target === `${relation.id}.progress`),
    artifact.scene.viewport,
  )).join('');
  if (relationSvg.length > 0) {
    parts.push(`<svg style="position:absolute;left:0;top:0;width:100%;height:100%;overflow:visible;pointer-events:none" viewBox="0 0 ${num(artifact.scene.viewport.width)} ${num(artifact.scene.viewport.height)}" preserveAspectRatio="none" data-relations="true">${relationSvg}</svg>`);
  }
  for (const [index, instance] of artifact.scene.instances.entries()) {
    const child = bundle.children[index];
    if (child === undefined) continue;
    const id = `${prefix}instance-${cssId(instance.id)}`;
    const allowOverflow = scaledUp.has(instance.id) ? ' data-layout-allow-overflow="true"' : '';
    parts.push(
      `<div id="${attribute(id)}" data-artifact-kind="instance"${allowOverflow} style="position:absolute;left:${num(instance.frame.x)}px;top:${num(instance.frame.y)}px;width:${num(instance.frame.width)}px;height:${num(instance.frame.height)}px;overflow:visible;transform-origin:50% 50%">${bundleBody(child, `${prefix}${cssId(instance.id)}--`, assets, sceneSeconds, allowOverlapIds, holdIds)}</div>`,
    );
  }
  return parts.join('');
}

export function renderSceneTemplate(input: SceneRenderInput, sceneScript: string): string {
  const artifact: NodeArtifact = input.bundle.artifact;
  const viewport = artifact.scene.viewport;
  const sceneSeconds = num(input.frameCount / input.fps);
  const body = bundleBody(input.bundle, '', input.assets, sceneSeconds, input.allowOverlapIds, input.holdIds);
  const background = attribute(safePaint(artifact.scene.style.background, '#ffffff'));
  const sceneHold = input.sceneHold === true ? ' data-hold="true"' : '';
  return `<!-- generated by @semantic-node-compiler/hyperframes-adapter -->
<template id="${attribute(`${input.sceneId}-template`)}">
  <div data-composition-id="${attribute(input.sceneId)}"${sceneHold} data-width="${num(viewport.width)}" data-height="${num(viewport.height)}" data-duration="${sceneSeconds}" style="position:relative;width:${num(viewport.width)}px;height:${num(viewport.height)}px;overflow:hidden;background:${background};isolation:isolate">
    ${body}
    <script>${sceneScript}</script>
  </div>
</template>`;
}

export function sceneElementIds(bundle: ArtifactBundle, prefix = ''): string[] {
  const artifact = bundle.artifact;
  const ids: string[] = [];
  for (const element of artifact.scene.elements) ids.push(`${prefix}${cssId(element.id)}`);
  for (const relation of artifact.scene.relations) ids.push(`${prefix}rel-${cssId(relation.id)}`);
  for (const [index, instance] of artifact.scene.instances.entries()) {
    const child = bundle.children[index];
    if (child === undefined) continue;
    const id = `${prefix}instance-${cssId(instance.id)}`;
    ids.push(id);
    ids.push(...sceneElementIds(child, `${prefix}${cssId(instance.id)}--`));
  }
  return ids;
}

export interface ViolationMapEntry {
  domId: string;
  kind: 'element' | 'instance' | 'relation';
  ref: string;
  sceneId: string;
}

/**
 * One entry per DOM id that HyperFrames check findings may reference, mirroring
 * `bundleBody`/`sceneElementIds` id rules exactly. Plan Task 2: every check
 * finding must resolve to a semantic reference, or be a scene-level finding
 * (`[data-composition-id]`, e.g. dead stretches) and be handled as such.
 */
export function violationMapEntries(bundle: ArtifactBundle, sceneId: string, prefix = ''): ViolationMapEntry[] {
  const artifact = bundle.artifact;
  const entries: ViolationMapEntry[] = [];
  for (const element of artifact.scene.elements) {
    entries.push({ domId: `${prefix}${cssId(element.id)}`, kind: 'element', ref: element.id, sceneId });
  }
  for (const relation of artifact.scene.relations) {
    entries.push({ domId: `${prefix}rel-${cssId(relation.id)}`, kind: 'relation', ref: relation.id, sceneId });
  }
  for (const [index, instance] of artifact.scene.instances.entries()) {
    const child = bundle.children[index];
    if (child === undefined) continue;
    entries.push({ domId: `${prefix}instance-${cssId(instance.id)}`, kind: 'instance', ref: instance.id, sceneId });
    entries.push(...violationMapEntries(child, sceneId, `${prefix}${cssId(instance.id)}--`));
  }
  return entries;
}

export type { RelationPart };
