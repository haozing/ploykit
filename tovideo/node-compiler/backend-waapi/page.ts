/**
 * Browser-side WAAPI backend floor plan.
 *
 * This module runs inside msedge (headless). It mounts a Node Artifact /
 * ArtifactBundle into DOM + SVG and expresses *all* motion with the Web
 * Animations API:
 *
 *   - one Animation per artifact motion track, `fill: "both"`, paused;
 *   - seeking a frame is `animation.currentTime = frame / fps * 1000`;
 *   - relation `progress` is a `stroke-dashoffset` animation (dasharray =
 *     rendered polyline length), so the draw-on effect is real stroke
 *     geometry, not a re-layout;
 *   - recursive bundles become absolutely positioned wrapper nodes whose
 *     opacity is animated on the group, and whose child animations are seeked
 *     with the parent-local frame (`parentFrame - frameOffset`, clamped to the
 *     child's last frame).
 *
 * No layout is recomputed per frame and no setTimeout simulates motion.
 */

import type { ArtifactBundle, NodeArtifact } from '../dist/artifacts.js';
import { composeLocalMotionTransform, MOTION_TRANSFORM_PROPERTIES } from '../dist/contract/motion.js';
import {
  RELATION_DASH_PATTERN,
  relationArrowPolygon,
  relationRevealOffset,
} from '../dist/contract/relation-render.js';
import type {
  MotionTrack,
  ResolvedElement,
  ResolvedRelation,
  ResolvedRelationLabel,
  SceneInstance,
  SpatialFrame,
} from '../dist/index.js';
import { transformKeyframes } from './motion.js';
import type {
  Inspection,
  InspectedElement,
  InspectedInstance,
  InspectedNode,
  InspectedRelation,
  InspectedTransform,
  PageApi,
  RectLike,
} from './types.js';

const SVG_NS = 'http://www.w3.org/2000/svg';

interface NodeRuntime {
  path: string;
  artifact: NodeArtifact;
  root: HTMLDivElement;
  fps: number;
  animations: Animation[];
  elements: ElementRuntime[];
  relations: RelationRuntime[];
  instances: InstanceRuntime[];
  lastLocalFrame: number;
  hidden: boolean;
}

interface ElementRuntime {
  element: ResolvedElement;
  wrapper: HTMLElement;
}

interface RelationRuntime {
  relation: ResolvedRelation;
  /** Visible stroke; keeps the dash pattern for dashed relations. */
  stroke: SVGPolylineElement;
  /** Element whose dash offset encodes draw progress (mask for dashed). */
  progressElement: SVGPolylineElement;
  length: number;
  /** Dash-array length used to encode progress (1 for a zero-length relation). */
  progressLength: number;
  hasProgressTrack: boolean;
  /** Arrow head in node coordinates; null when markerEnd is none. */
  arrow: SVGPolygonElement | null;
  /** Positioned wrapper holding the label SVG; null when the relation has no label. */
  labelWrapper: HTMLDivElement | null;
  /** Last sampled reveal state (see `labelVisible`). */
  labelVisible: boolean;
  /** Region, extra path and text parts; hidden at progress 0 like the SVG backend. */
  partElements: Array<SVGElement | HTMLElement>;
}

interface InstanceRuntime {
  instance: SceneInstance;
  wrapper: HTMLDivElement;
  child: NodeRuntime;
  /** parent-local frame minus frameOffset; negative before entry. */
  lastLocalFrame: number;
}

interface App {
  root: NodeRuntime;
  frameCount: number;
  fps: number;
  lastFrame: number;
  animationCount: number;
}

let app: App | null = null;
let maskSequence = 0;

function px(value: number): string {
  return `${value}px`;
}

function copyFrame(frame: SpatialFrame): RectLike {
  return { x: frame.x, y: frame.y, width: frame.width, height: frame.height };
}

function relRect(rect: DOMRect, origin: DOMRect): RectLike {
  return {
    x: rect.x - origin.x,
    y: rect.y - origin.y,
    width: rect.width,
    height: rect.height,
  };
}

function elementsOfKind(element: ResolvedElement): string {
  return element.kind;
}

function fpsOf(artifact: NodeArtifact): number {
  const rate = artifact.temporal.frameRate;
  return rate.numerator / rate.denominator;
}

function createSvg(width: number, height: number, viewBox: string): SVGSVGElement {
  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('width', String(width));
  svg.setAttribute('height', String(height));
  svg.setAttribute('viewBox', viewBox);
  svg.setAttribute('xmlns', SVG_NS);
  svg.style.display = 'block';
  return svg;
}

function setFrameBox(element: HTMLElement, frame: SpatialFrame): void {
  element.style.position = 'absolute';
  element.style.left = px(frame.x);
  element.style.top = px(frame.y);
  element.style.width = px(frame.width);
  element.style.height = px(frame.height);
}

/**
 * Applies the artifact's resolved stroke to an absolutely positioned div.
 *
 * SVG paints `stroke-width` centred on the rectangle/ellipse edge, so the
 * stroke spans `edge - width/2 .. edge + width/2`. A plain CSS border or a
 * negative-offset outline is snapped *inside* the border box by Chromium and
 * shifts the edge by up to a whole pixel. Instead we mount a ring child that
 * is expanded by `width/2` and carries a `width`-thick border: the border
 * band then straddles the artifact frame edge exactly, and the wrapper's own
 * border box still measures the artifact frame for semantic inspection.
 */
function appendStrokeRing(
  wrapper: HTMLElement,
  frame: SpatialFrame,
  stroke: string | undefined,
  strokeWidth: number | undefined,
  radius: number | undefined,
  ellipse: boolean,
): void {
  if (stroke === undefined) return;
  const width = strokeWidth ?? 1;
  if (!(width > 0)) return;
  const ring = document.createElement('div');
  ring.style.position = 'absolute';
  ring.style.left = px(-width / 2);
  ring.style.top = px(-width / 2);
  ring.style.width = px(frame.width + width);
  ring.style.height = px(frame.height + width);
  ring.style.boxSizing = 'border-box';
  ring.style.border = `${width}px solid ${stroke}`;
  ring.style.borderRadius = ellipse
    ? '50%'
    : radius !== undefined && radius > 0
      ? px(radius + width / 2)
      : '0px';
  ring.style.backgroundColor = 'transparent';
  wrapper.appendChild(ring);
}

function renderRect(element: ResolvedElement, host: HTMLElement): HTMLElement {
  const div = document.createElement('div');
  setFrameBox(div, element.frame);
  div.style.backgroundColor = element.style.fill ?? 'transparent';
  const radius = element.style.radius;
  div.style.borderRadius = radius !== undefined && radius > 0 ? px(radius) : '0px';
  appendStrokeRing(div, element.frame, element.style.stroke, element.style.strokeWidth, radius, false);
  host.appendChild(div);
  return div;
}

function renderEllipse(element: ResolvedElement, host: HTMLElement): HTMLElement {
  const div = document.createElement('div');
  setFrameBox(div, element.frame);
  div.style.backgroundColor = element.style.fill ?? 'transparent';
  div.style.borderRadius = '50%';
  appendStrokeRing(div, element.frame, element.style.stroke, element.style.strokeWidth, undefined, true);
  host.appendChild(div);
  return div;
}

function renderText(element: ResolvedElement, host: HTMLElement): HTMLElement {
  const content = element.content;
  if (content?.type !== 'text') {
    throw new Error(`Element ${element.id} is kind "text" but has no text content`);
  }
  const frame = element.frame;
  const wrapper = document.createElement('div');
  setFrameBox(wrapper, frame);
  wrapper.style.overflow = 'visible';

  // The wrapper's border box is the artifact frame, so getBoundingClientRect
  // measures exactly the declared geometry. Text itself is placed with the
  // same baseline formula the reference SVG backend uses:
  //   baseline_y = frame.y + fontSize * 0.8 + lineIndex * fontSize * lineHeight
  const svg = createSvg(frame.width, frame.height, `0 0 ${frame.width} ${frame.height}`);
  svg.style.width = '100%';
  svg.style.height = '100%';
  svg.style.overflow = 'visible';

  const anchor = content.align === 'center' ? 'middle' : content.align === 'right' ? 'end' : 'start';
  const x = content.align === 'center' ? frame.width / 2 : content.align === 'right' ? frame.width : 0;
  const lineHeight = content.fontSize * content.lineHeight;
  const fill = element.style.fill ?? '#1f2933';

  content.lines.forEach((line, index) => {
    const text = document.createElementNS(SVG_NS, 'text');
    text.setAttribute('x', String(x));
    text.setAttribute('y', String(content.fontSize * 0.8 + index * lineHeight));
    text.setAttribute('font-family', content.fontFamily);
    text.setAttribute('font-size', String(content.fontSize));
    text.setAttribute('fill', fill);
    text.setAttribute('text-anchor', anchor);
    text.setAttribute('xml:space', 'preserve');
    text.style.whiteSpace = 'pre';
    text.textContent = line.text;
    svg.appendChild(text);
  });

  wrapper.appendChild(svg);
  host.appendChild(wrapper);
  return wrapper;
}

function renderPath(element: ResolvedElement, host: HTMLElement, viewport: { width: number; height: number }): HTMLElement {
  const content = element.content;
  if (content?.type !== 'path') {
    throw new Error(`Element ${element.id} is kind "path" but has no path content`);
  }
  const frame = element.frame;
  const wrapper = document.createElement('div');
  setFrameBox(wrapper, frame);
  wrapper.style.overflow = 'visible';

  // The path points are expressed in node coordinates. The wrapper carries
  // the artifact's element frame (for geometry inspection), while the SVG is
  // shifted back so its viewBox maps 1:1 onto node coordinates.
  const svg = createSvg(viewport.width, viewport.height, `0 0 ${viewport.width} ${viewport.height}`);
  svg.style.position = 'absolute';
  svg.style.left = px(-frame.x);
  svg.style.top = px(-frame.y);
  svg.style.overflow = 'visible';

  const points = content.points.map((point) => `${point.x},${point.y}`).join(' ');
  const shape = document.createElementNS(SVG_NS, content.closed ? 'polygon' : 'polyline') as SVGPolygonElement;
  shape.setAttribute('points', points);
  if (content.closed) {
    shape.setAttribute('fill', element.style.fill ?? 'none');
    if (element.style.stroke !== undefined) {
      shape.setAttribute('stroke', element.style.stroke);
      shape.setAttribute('stroke-width', String(element.style.strokeWidth ?? 1));
    }
  } else {
    shape.setAttribute('fill', 'none');
    shape.setAttribute('stroke', element.style.stroke ?? '#333333');
    shape.setAttribute('stroke-width', String(element.style.strokeWidth ?? 1));
    shape.setAttribute('stroke-linecap', 'round');
    shape.setAttribute('stroke-linejoin', 'round');
  }

  svg.appendChild(shape);
  wrapper.appendChild(svg);
  host.appendChild(wrapper);
  return wrapper;
}

function renderShape(
  element: ResolvedElement,
  host: HTMLElement,
  viewport: { width: number; height: number },
): HTMLElement {
  const content = element.content;
  if (content?.type !== 'shape') {
    throw new Error(`Element ${element.id} is kind "shape" but has no shape content`);
  }
  const frame = element.frame;
  const wrapper = document.createElement('div');
  setFrameBox(wrapper, frame);
  wrapper.style.overflow = 'visible';
  const svg = createSvg(viewport.width, viewport.height, `0 0 ${viewport.width} ${viewport.height}`);
  svg.style.position = 'absolute';
  svg.style.left = px(-frame.x);
  svg.style.top = px(-frame.y);
  svg.style.overflow = 'visible';
  for (const path of content.paths) {
    const shape = document.createElementNS(SVG_NS, path.closed ? 'polygon' : 'polyline');
    shape.setAttribute('points', path.points.map((point) => `${point.x},${point.y}`).join(' '));
    shape.setAttribute('fill', path.closed ? (element.style.fill ?? 'none') : 'none');
    const stroke = element.style.stroke ?? (path.closed ? undefined : '#333333');
    if (stroke !== undefined) {
      shape.setAttribute('stroke', stroke);
      shape.setAttribute('stroke-width', String(element.style.strokeWidth ?? 1));
      shape.setAttribute('stroke-linecap', 'round');
      shape.setAttribute('stroke-linejoin', 'round');
    }
    svg.appendChild(shape);
  }
  wrapper.appendChild(svg);
  host.appendChild(wrapper);
  return wrapper;
}

function renderElement(
  element: ResolvedElement,
  host: HTMLElement,
  viewport: { width: number; height: number },
): HTMLElement {
  switch (element.kind) {
    case 'rect':
      return renderRect(element, host);
    case 'ellipse':
      return renderEllipse(element, host);
    case 'text':
      return renderText(element, host);
    case 'path':
      return renderPath(element, host, viewport);
    case 'shape':
      return renderShape(element, host, viewport);
    case 'image':
      throw new Error(`Element ${element.id}: image elements are not supported by the WAAPI backend`);
    case 'video':
      throw new Error(`Element ${element.id}: video elements are not supported by the WAAPI backend`);
    default:
      throw new Error(`Element ${element.id}: unsupported element kind "${String(element.kind)}"`);
  }
}

/**
 * Materialises a motion track as WAAPI keyframes over the whole node timeline.
 * Protocol hold semantics are made explicit:
 *   - an offset-0 key copies the first key's value when the first key is late;
 *   - an offset-1 key copies the last key's value when the last key is early;
 *   - `fill: "both"` extends the terminal values outside the animation range.
 * Offsets are `key.frame / frameCount`, so `currentTime = frame/fps*1000`
 * lands exactly on the protocol's interpolated value.
 */
function keyframeEntries(track: MotionTrack, frameCount: number): Array<[number, number]> {
  if (track.keys.length === 0) return [];
  const first = track.keys[0];
  const last = track.keys[track.keys.length - 1];
  if (first === undefined || last === undefined) return [];

  const byOffset = new Map<number, number>();
  const clamp01 = (value: number): number => (value < 0 ? 0 : value > 1 ? 1 : value);
  if (first.frame > 0) byOffset.set(0, first.value);
  for (const key of track.keys) {
    byOffset.set(clamp01(key.frame / frameCount), key.value);
  }
  if (last.frame < frameCount) byOffset.set(1, last.value);
  return [...byOffset.entries()].sort((left, right) => left[0] - right[0]);
}

function animateTrack(
  target: Element,
  track: MotionTrack,
  frameCount: number,
  fps: number,
  property: string,
  mapValue: (value: number) => number,
): Animation | null {
  if (track.easing !== 'linear') {
    throw new Error(`WAAPI backend does not support MotionTrack easing "${track.easing}" for "${track.target}".`);
  }
  const entries = keyframeEntries(track, frameCount);
  if (entries.length === 0) return null;
  const keyframes = entries.map(([offset, value]) => ({
    offset,
    [property]: mapValue(value),
  })) as Keyframe[];
  const animation = target.animate(keyframes, {
    duration: (frameCount / fps) * 1000,
    fill: 'both',
    easing: 'linear',
  });
  animation.pause();
  return animation;
}

function frameCenter(frame: SpatialFrame): { x: number; y: number } {
  return { x: frame.x + frame.width / 2, y: frame.y + frame.height / 2 };
}

/**
 * One WAAPI animation for the target's transform tracks. Wrapper elements are
 * positioned at the artifact frame and use the CSS default transform origin
 * (`50% 50%`), so the local centre-origin composition is geometrically
 * equivalent to the SVG backend's node-coordinate composition.
 */
function animateTransform(
  target: Element,
  artifact: NodeArtifact,
  targetId: string,
  frameCount: number,
  fps: number,
  center: { x: number; y: number },
): Animation | null {
  const keyframes = transformKeyframes(artifact.motion, targetId, frameCount, center);
  if (keyframes === null) return null;
  const cssKeyframes = keyframes.map((keyframe) => ({
    offset: keyframe.offset,
    transform: composeLocalMotionTransform(keyframe.sample),
  }));
  const animation = target.animate(cssKeyframes, {
    duration: (frameCount / fps) * 1000,
    fill: 'both',
    easing: 'linear',
  });
  animation.pause();
  return animation;
}

function takeTransformTracks(pending: Map<string, MotionTrack>, targetId: string): void {
  for (const property of MOTION_TRANSFORM_PROPERTIES) {
    pending.delete(`${targetId}.${property}`);
  }
}

function renderRelations(
  artifact: NodeArtifact,
  host: HTMLElement,
  animations: Animation[],
  takeTrack: (target: string) => MotionTrack | undefined,
  fps: number,
  frameCount: number,
): RelationRuntime[] {
  const viewport = artifact.scene.viewport;
  const svg = createSvg(viewport.width, viewport.height, `0 0 ${viewport.width} ${viewport.height}`);
  svg.style.position = 'absolute';
  svg.style.left = '0px';
  svg.style.top = '0px';
  svg.style.overflow = 'visible';
  svg.style.pointerEvents = 'none';
  host.appendChild(svg);
  const defs = document.createElementNS(SVG_NS, 'defs');
  svg.appendChild(defs);

  const relations: RelationRuntime[] = [];
  for (const relation of artifact.scene.relations) {
    if (relation.kind !== 'connector') {
      throw new Error(`Relation ${relation.id}: unsupported kind "${String(relation.kind)}"`);
    }
    const parts = relation.parts ?? [];
    const pathParts = parts.filter((part): part is Extract<typeof part, { type: 'path' }> => part.type === 'path');
    const primaryPoints = pathParts[0]?.path.points ?? relation.path.points;
    const pointsAttribute = primaryPoints.map((point) => `${point.x},${point.y}`).join(' ');
    const partElements: Array<SVGElement | HTMLElement> = [];
    for (const part of parts) {
      if (part.type === 'region') {
        const region = part.shape === 'ellipse'
          ? document.createElementNS(SVG_NS, 'ellipse')
          : document.createElementNS(SVG_NS, 'rect');
        if (part.shape === 'ellipse') {
          region.setAttribute('cx', String(part.frame.x + part.frame.width / 2));
          region.setAttribute('cy', String(part.frame.y + part.frame.height / 2));
          region.setAttribute('rx', String(part.frame.width / 2));
          region.setAttribute('ry', String(part.frame.height / 2));
        } else {
          region.setAttribute('x', String(part.frame.x));
          region.setAttribute('y', String(part.frame.y));
          region.setAttribute('width', String(part.frame.width));
          region.setAttribute('height', String(part.frame.height));
        }
        region.setAttribute('fill', 'none');
        region.setAttribute('stroke', relation.style.stroke);
        region.setAttribute('stroke-width', String(relation.style.strokeWidth));
        region.setAttribute('stroke-dasharray', RELATION_DASH_PATTERN);
        svg.appendChild(region);
        partElements.push(region);
      } else if (part.type === 'text') {
        const wrapper = renderRelationTextPart(host, relation, part);
        partElements.push(wrapper);
      }
    }
    for (const [index, part] of pathParts.entries()) {
      if (index === 0) continue;
      const extra = document.createElementNS(SVG_NS, 'polyline') as SVGPolylineElement;
      extra.setAttribute('points', part.path.points.map((point) => `${point.x},${point.y}`).join(' '));
      extra.setAttribute('fill', 'none');
      extra.setAttribute('stroke', relation.style.stroke);
      extra.setAttribute('stroke-width', String(relation.style.strokeWidth));
      extra.setAttribute('stroke-linecap', 'round');
      extra.setAttribute('stroke-linejoin', 'round');
      if (relation.strokePattern === 'dashed') extra.setAttribute('stroke-dasharray', RELATION_DASH_PATTERN);
      svg.appendChild(extra);
      partElements.push(extra);
    }
    const stroke = document.createElementNS(SVG_NS, 'polyline') as SVGPolylineElement;
    stroke.setAttribute('points', pointsAttribute);
    stroke.setAttribute('fill', 'none');
    stroke.setAttribute('stroke', relation.style.stroke);
    stroke.setAttribute('stroke-width', String(relation.style.strokeWidth));
    stroke.setAttribute('stroke-linecap', 'round');
    stroke.setAttribute('stroke-linejoin', 'round');
    if (relation.strokePattern === 'dashed') stroke.setAttribute('stroke-dasharray', RELATION_DASH_PATTERN);
    svg.appendChild(stroke);

    const length = stroke.getTotalLength();
    let progressElement = stroke;
    if (relation.strokePattern === 'dashed' && length > 0) {
      // Reveal a dashed relation through a mask whose solid white stroke uses
      // the dash-offset progress encoding. The visible dash pattern never
      // changes, so draw animation and dashes cannot fight over dasharray.
      const mask = document.createElementNS(SVG_NS, 'mask');
      maskSequence += 1;
      mask.setAttribute('id', `rel-mask-${maskSequence}`);
      mask.setAttribute('maskUnits', 'userSpaceOnUse');
      mask.setAttribute('x', '0');
      mask.setAttribute('y', '0');
      mask.setAttribute('width', String(viewport.width));
      mask.setAttribute('height', String(viewport.height));
      const maskLine = document.createElementNS(SVG_NS, 'polyline') as SVGPolylineElement;
      maskLine.setAttribute('points', pointsAttribute);
      maskLine.setAttribute('fill', 'none');
      maskLine.setAttribute('stroke', '#ffffff');
      maskLine.setAttribute('stroke-width', String(relation.style.strokeWidth + 2));
      maskLine.setAttribute('stroke-linecap', 'butt');
      mask.appendChild(maskLine);
      defs.appendChild(mask);
      stroke.setAttribute('mask', `url(#${mask.getAttribute('id') ?? ''})`);
      progressElement = maskLine;
    }

    let hasProgressTrack = false;
    const track = takeTrack(`${relation.id}.progress`);
    // Region-only relations have zero rendered path length, but a draw track
    // can still drive their 0→1 reveal; encode it on a unit dash so the
    // relation's visibility follows the track instead of throwing.
    const progressLength = length > 0 ? length : (track !== undefined ? 1 : 0);
    if (track !== undefined && progressLength > 0) {
      progressElement.style.strokeDasharray = String(progressLength);
      progressElement.style.strokeDashoffset = String(relationRevealOffset(progressLength, 0));
      const animation = animateTrack(
        progressElement,
        track,
        frameCount,
        fps,
        'strokeDashoffset',
        (value) => relationRevealOffset(progressLength, value),
      );
      if (animation !== null) {
        animations.push(animation);
        hasProgressTrack = true;
      }
    }
    if (!(length > 0)) {
      // Region-only relations have no drawable path; never leave a zero-length
      // round-cap dot or throw away the whole scene for a consumed track.
      stroke.style.strokeOpacity = '0';
    }

    let arrow: SVGPolygonElement | null = null;
    if (relation.markerEnd === 'arrow') {
      const triangle = relationArrowPolygon(primaryPoints, relation.style.strokeWidth);
      if (triangle !== undefined) {
        arrow = document.createElementNS(SVG_NS, 'polygon') as SVGPolygonElement;
        arrow.setAttribute('points', triangle.map((point) => `${point.x},${point.y}`).join(' '));
        arrow.setAttribute('fill', relation.style.stroke);
        arrow.setAttribute('stroke', 'none');
        arrow.style.visibility = 'hidden';
        svg.appendChild(arrow);
      }
    }

    const hasTextPart = parts.some((part) => part.type === 'text');
    const labelWrapper = relation.label === undefined || hasTextPart
      ? null
      : renderRelationLabel(host, relation.id, relation.label);
    relations.push({
      relation,
      stroke,
      progressElement,
      length,
      progressLength,
      hasProgressTrack,
      arrow,
      labelWrapper,
      labelVisible: false,
      partElements,
    });
  }
  return relations;
}

/**
 * One positioned wrapper per relation text part. The typography comes from the
 * relation label when it describes the same text, so a resolver-provided text
 * part is drawn at its own frame rather than at an independently placed label.
 */
function renderRelationTextPart(
  host: HTMLElement,
  relation: ResolvedRelation,
  part: { frame: SpatialFrame; text: string },
): HTMLDivElement {
  const label = relation.label;
  const fontSize = label?.fontSize ?? 16;
  const fontFamily = label?.fontFamily ?? 'sans-serif';
  const lineHeight = label?.lineHeight ?? 1.4;
  const fill = label?.fill ?? '#1f2933';
  const align = label?.align ?? 'left';
  const lines = label !== undefined && label.text === part.text
    ? label.lines
    : [{ text: part.text, width: part.frame.width }];
  const frame = part.frame;
  const wrapper = document.createElement('div');
  wrapper.dataset.labelFor = relation.id;
  setFrameBox(wrapper, frame);
  wrapper.style.overflow = 'visible';
  wrapper.style.visibility = 'hidden';

  const svg = createSvg(frame.width, frame.height, `0 0 ${frame.width} ${frame.height}`);
  svg.style.width = '100%';
  svg.style.height = '100%';
  svg.style.overflow = 'visible';

  const anchor = align === 'center' ? 'middle' : align === 'right' ? 'end' : 'start';
  const x = align === 'center' ? frame.width / 2 : align === 'right' ? frame.width : 0;
  const lineHeightPx = fontSize * lineHeight;
  lines.forEach((line, index) => {
    const text = document.createElementNS(SVG_NS, 'text');
    text.setAttribute('x', String(x));
    text.setAttribute('y', String(fontSize * 0.8 + index * lineHeightPx));
    text.setAttribute('font-family', fontFamily);
    text.setAttribute('font-size', String(fontSize));
    text.setAttribute('fill', fill);
    text.setAttribute('text-anchor', anchor);
    text.setAttribute('xml:space', 'preserve');
    text.style.whiteSpace = 'pre';
    text.textContent = line.text;
    svg.appendChild(text);
  });
  wrapper.appendChild(svg);
  host.appendChild(wrapper);
  return wrapper;
}

/**
 * One positioned wrapper per relation label, with one SVG `<text>` per measured
 * line. The wrapper's border box is the label frame, so inspection can compare
 * declared and rendered geometry. Visibility is driven by seek(), never by a
 * timer.
 */
function renderRelationLabel(
  host: HTMLElement,
  relationId: string,
  label: ResolvedRelationLabel,
): HTMLDivElement {
  const frame = label.frame;
  const wrapper = document.createElement('div');
  wrapper.dataset.labelFor = relationId;
  setFrameBox(wrapper, frame);
  wrapper.style.overflow = 'visible';
  // Hidden until the first seek decides whether the connector has reached it.
  wrapper.style.visibility = 'hidden';

  const svg = createSvg(frame.width, frame.height, `0 0 ${frame.width} ${frame.height}`);
  svg.style.width = '100%';
  svg.style.height = '100%';
  svg.style.overflow = 'visible';

  const anchor = label.align === 'center' ? 'middle' : label.align === 'right' ? 'end' : 'start';
  const x = label.align === 'center' ? frame.width / 2 : label.align === 'right' ? frame.width : 0;
  const lineHeight = label.fontSize * label.lineHeight;

  label.lines.forEach((line, index) => {
    const text = document.createElementNS(SVG_NS, 'text');
    text.setAttribute('x', String(x));
    text.setAttribute('y', String(label.fontSize * 0.8 + index * lineHeight));
    text.setAttribute('font-family', label.fontFamily);
    text.setAttribute('font-size', String(label.fontSize));
    text.setAttribute('fill', label.fill);
    text.setAttribute('text-anchor', anchor);
    text.setAttribute('xml:space', 'preserve');
    text.style.whiteSpace = 'pre';
    text.textContent = line.text;
    svg.appendChild(text);
  });

  wrapper.appendChild(svg);
  host.appendChild(wrapper);
  return wrapper;
}

/**
 * Reveal rule shared with the reference SVG backends: the label appears only
 * once the drawn part of the connector has reached its anchor arc length.
 */
function relationLabelVisible(relation: ResolvedRelation, progress: number): boolean {
  const label = relation.label;
  if (label === undefined) return false;
  return progress * relation.length >= label.anchorLength - 1e-9;
}

function renderNode(
  bundle: ArtifactBundle,
  path: string,
  host: HTMLElement,
  isRoot: boolean,
): NodeRuntime {
  const artifact = bundle.artifact;
  const viewport = artifact.scene.viewport;
  const fps = fpsOf(artifact);
  const frameCount = artifact.temporal.frameCount;

  const nodeRoot = document.createElement('div');
  nodeRoot.dataset.nodePath = path;
  nodeRoot.dataset.nodeId = artifact.nodeId;
  nodeRoot.style.position = isRoot ? 'relative' : 'absolute';
  nodeRoot.style.left = '0px';
  nodeRoot.style.top = '0px';
  nodeRoot.style.width = px(viewport.width);
  nodeRoot.style.height = px(viewport.height);
  nodeRoot.style.overflow = isRoot ? 'hidden' : 'visible';
  if (isRoot) nodeRoot.style.backgroundColor = artifact.scene.style.background;
  host.appendChild(nodeRoot);

  const pendingTracks = new Map<string, MotionTrack>(
    artifact.motion.tracks.map((track) => [track.target, track]),
  );
  const takeTrack = (target: string): MotionTrack | undefined => {
    const track = pendingTracks.get(target);
    if (track !== undefined) pendingTracks.delete(target);
    return track;
  };

  const animations: Animation[] = [];
  const elements: ElementRuntime[] = [];
  for (const element of artifact.scene.elements) {
    const wrapper = renderElement(element, nodeRoot, viewport);
    elements.push({ element, wrapper });
    const track = takeTrack(`${element.id}.opacity`);
    if (track !== undefined) {
      const animation = animateTrack(wrapper, track, frameCount, fps, 'opacity', (value) => value);
      if (animation !== null) animations.push(animation);
    }
    const transform = animateTransform(
      wrapper, artifact, element.id, frameCount, fps, frameCenter(element.frame),
    );
    if (transform !== null) animations.push(transform);
    takeTransformTracks(pendingTracks, element.id);
  }

  const relations = renderRelations(artifact, nodeRoot, animations, takeTrack, fps, frameCount);

  const instances: InstanceRuntime[] = [];
  for (const [index, instance] of artifact.scene.instances.entries()) {
    const child = bundle.children[index];
    if (child === undefined) {
      throw new Error(`Instance ${instance.id} has no matching child bundle at index ${index}`);
    }
    const wrapper = document.createElement('div');
    wrapper.dataset.instanceId = instance.id;
    setFrameBox(wrapper, instance.frame);
    wrapper.style.overflow = 'visible';
    nodeRoot.appendChild(wrapper);

    const track = takeTrack(`${instance.id}.opacity`);
    if (track !== undefined) {
      const animation = animateTrack(wrapper, track, frameCount, fps, 'opacity', (value) => value);
      if (animation !== null) animations.push(animation);
    }
    const transform = animateTransform(
      wrapper, artifact, instance.id, frameCount, fps, frameCenter(instance.frame),
    );
    if (transform !== null) animations.push(transform);
    takeTransformTracks(pendingTracks, instance.id);

    const childRuntime = renderNode(child, `${path}/${instance.id}`, wrapper, false);
    instances.push({ instance, wrapper, child: childRuntime, lastLocalFrame: -1 });
  }

  if (pendingTracks.size > 0) {
    throw new Error(
      `Artifact ${artifact.nodeId} has motion tracks that target no element, relation or instance: `
      + [...pendingTracks.keys()].join(', '),
    );
  }

  return {
    path,
    artifact,
    root: nodeRoot,
    fps,
    animations,
    elements,
    relations,
    instances,
    lastLocalFrame: 0,
    hidden: false,
  };
}

function readProgress(relation: RelationRuntime): number {
  if (!relation.hasProgressTrack || !(relation.progressLength > 0)) return 1;
  const raw = window.getComputedStyle(relation.progressElement).strokeDashoffset;
  const offset = Number.parseFloat(raw);
  if (!Number.isFinite(offset)) return 1;
  return 1 - offset / relation.progressLength;
}

function seekNode(node: NodeRuntime, localFrame: number, hidden: boolean): void {
  node.lastLocalFrame = localFrame;
  node.hidden = hidden;
  const time = (localFrame / node.fps) * 1000;
  for (const animation of node.animations) {
    animation.currentTime = time;
  }
  for (const relation of node.relations) {
    const progress = readProgress(relation);
    if (relation.hasProgressTrack) {
      // A zero progress must not leave a round-cap dot behind; the reference
      // backend simply omits the relation. Keep the dash animation intact (so
      // inspection still sees the equivalent progress) and hide the stroke.
      relation.stroke.style.strokeOpacity = relation.length > 0 && progress > 0 ? '1' : '0';
    }
    for (const part of relation.partElements) {
      part.style.visibility = progress <= 0 ? 'hidden' : '';
    }
    if (relation.arrow !== null) {
      relation.arrow.style.visibility = progress >= 1 ? '' : 'hidden';
    }
    const visible = relationLabelVisible(relation.relation, progress);
    relation.labelVisible = visible;
    if (relation.labelWrapper !== null) {
      relation.labelWrapper.style.visibility = visible ? '' : 'hidden';
    }
  }
  for (const instance of node.instances) {
    const raw = localFrame - instance.instance.frameOffset;
    instance.lastLocalFrame = raw;
    const childHidden = hidden || raw < 0;
    instance.wrapper.style.visibility = childHidden ? 'hidden' : '';
    if (raw < 0) {
      // The reference backend skips a child before its frameOffset. Seek the
      // child to local frame 0 anyway so every animation has a defined state.
      seekNode(instance.child, 0, true);
    } else {
      const lastChildFrame = Math.max(0, instance.child.artifact.temporal.frameCount - 1);
      const clamped = Math.min(raw, lastChildFrame);
      seekNode(instance.child, clamped, childHidden);
    }
  }
}

function collectAnimations(node: NodeRuntime, into: Animation[]): Animation[] {
  into.push(...node.animations);
  for (const instance of node.instances) collectAnimations(instance.child, into);
  return into;
}

const IDENTITY_TRANSFORM: InspectedTransform = {
  translateX: 0, translateY: 0, scaleX: 1, scaleY: 1, rotation: 0,
};

/**
 * Decomposes the wrapper's computed 2D matrix back into the protocol's
 * transform values. `getComputedStyle().transform` reports the raw transform
 * matrix (the transform-origin is applied separately by the compositor), so
 * the matrix translation components are exactly translateX/translateY and the
 * origin needs no extra compensation here.
 */
function readTransform(wrapper: HTMLElement, _frame: SpatialFrame): InspectedTransform {
  const raw = window.getComputedStyle(wrapper).transform;
  if (raw === '' || raw === 'none') return { ...IDENTITY_TRANSFORM };
  const match = /^matrix(3d)?\(([^)]+)\)$/u.exec(raw);
  if (match === null) return { ...IDENTITY_TRANSFORM };
  const values = (match[2] ?? '').split(',').map((part) => Number.parseFloat(part.trim()));
  if (values.some((value) => !Number.isFinite(value))) return { ...IDENTITY_TRANSFORM };
  let a: number;
  let b: number;
  let c: number;
  let d: number;
  let e: number;
  let f: number;
  if (match[1] === '3d') {
    if (values.length < 16) return { ...IDENTITY_TRANSFORM };
    a = values[0] as number; b = values[1] as number;
    c = values[4] as number; d = values[5] as number;
    e = values[12] as number; f = values[13] as number;
  } else {
    if (values.length < 6) return { ...IDENTITY_TRANSFORM };
    a = values[0] as number; b = values[1] as number;
    c = values[2] as number; d = values[3] as number;
    e = values[4] as number; f = values[5] as number;
  }
  return {
    translateX: e,
    translateY: f,
    scaleX: Math.hypot(a, b),
    scaleY: Math.hypot(c, d),
    rotation: Math.atan2(b, a) * (180 / Math.PI),
  };
}

function inspectNode(node: NodeRuntime, out: InspectedNode[]): void {
  const origin = node.root.getBoundingClientRect();
  const elements: InspectedElement[] = node.elements.map(({ element, wrapper }) => {
    const rect = wrapper.getBoundingClientRect();
    return {
      id: element.id,
      kind: elementsOfKind(element),
      frame: copyFrame(element.frame),
      rect: relRect(rect, origin),
      opacity: Number.parseFloat(window.getComputedStyle(wrapper).opacity),
      transform: readTransform(wrapper, element.frame),
    };
  });
  const relations: InspectedRelation[] = node.relations.map((relation) => {
    const style = window.getComputedStyle(relation.progressElement);
    const dashArray = Number.parseFloat(style.strokeDasharray);
    const dashOffset = Number.parseFloat(style.strokeDashoffset);
    const label = relation.labelWrapper === null || relation.relation.label === undefined
      ? undefined
      : {
        frame: relRect(relation.labelWrapper.getBoundingClientRect(), origin),
        visible: relation.labelVisible,
      };
    return {
      id: relation.relation.id,
      frame: copyFrame(relation.relation.bbox),
      length: relation.length,
      dashArray: Number.isFinite(dashArray) ? dashArray : 0,
      dashOffset: Number.isFinite(dashOffset) ? dashOffset : 0,
      progress: readProgress(relation),
      strokeWidth: relation.relation.style.strokeWidth,
      strokePattern: relation.relation.strokePattern,
      markerEnd: relation.relation.markerEnd,
      crossing: relation.relation.crossing,
      ...(label !== undefined ? { label } : {}),
    };
  });
  const instances: InspectedInstance[] = node.instances.map((instance) => {
    const rect = instance.wrapper.getBoundingClientRect();
    return {
      id: instance.instance.id,
      frame: copyFrame(instance.instance.frame),
      rect: relRect(rect, origin),
      opacity: Number.parseFloat(window.getComputedStyle(instance.wrapper).opacity),
      transform: readTransform(instance.wrapper, instance.instance.frame),
      frameOffset: instance.instance.frameOffset,
      localFrame: instance.lastLocalFrame,
      rendered: instance.lastLocalFrame >= 0,
    };
  });
  out.push({
    path: node.path,
    nodeId: node.artifact.nodeId,
    localFrame: node.lastLocalFrame,
    hidden: node.hidden,
    viewport: { width: node.artifact.scene.viewport.width, height: node.artifact.scene.viewport.height },
    elements,
    relations,
    instances,
  });
  for (const instance of node.instances) {
    if (instance.lastLocalFrame >= 0) inspectNode(instance.child, out);
  }
}

function seek(frame: number): void {
  if (app === null) throw new Error('WAAPI page is not mounted');
  if (!Number.isInteger(frame) || frame < 0 || frame > app.frameCount - 1) {
    throw new Error(`Frame ${String(frame)} is outside 0..${app.frameCount - 1}`);
  }
  app.lastFrame = frame;
  seekNode(app.root, frame, false);
}

function inspect(): Inspection {
  if (app === null) throw new Error('WAAPI page is not mounted');
  const nodes: InspectedNode[] = [];
  inspectNode(app.root, nodes);
  const animations = collectAnimations(app.root, []);
  return {
    frame: app.lastFrame,
    fps: app.fps,
    animations: {
      count: animations.length,
      paused: animations.filter((animation) => animation.playState === 'paused').length,
    },
    nodes,
  };
}

async function bootstrap(): Promise<void> {
  const bundle = window.__ARTIFACT_BUNDLE__ as ArtifactBundle | undefined;
  if (bundle === null || typeof bundle !== 'object') {
    throw new Error('window.__ARTIFACT_BUNDLE__ is missing; the render CLI must inject the artifact first');
  }
  const stage = document.getElementById('stage');
  if (stage === null) throw new Error('#stage is missing from the host document');

  const root = renderNode(bundle, bundle.artifact.nodeId, stage, true);
  const fps = fpsOf(bundle.artifact);
  const frameCount = bundle.artifact.temporal.frameCount;
  app = { root, frameCount, fps, lastFrame: 0, animationCount: 0 };
  seek(0);
  app.animationCount = collectAnimations(root, []).length;

  await document.fonts.ready;
  // Force a style/layout flush so the first screenshot never races mounting.
  void document.body.offsetHeight;

  const api: PageApi = {
    ready: true,
    get animationCount(): number {
      return app === null ? 0 : app.animationCount;
    },
    seek,
    inspect,
  };
  window.__WAAPI__ = api;
  window.__seek = seek;
  window.__inspect = inspect;
}

void bootstrap().catch((cause: unknown) => {
  window.__WAAPI_ERROR__ = cause instanceof Error ? (cause.stack ?? cause.message) : String(cause);
});
