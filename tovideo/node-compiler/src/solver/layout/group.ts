import type { ResolutionContext } from '../../contract/context.js';
import type { Diagnostic, Outcome } from '../../contract/diagnostics.js';
import { diagnostic, hasErrors } from '../../contract/diagnostics.js';
import type { PlacementIntent, SizeIntent } from '../../contract/intent.js';
import { sizeAxisIntent } from '../../contract/intent.js';
import type { MeasuredText } from '../../contract/measurements.js';
import type { LayoutPlan, NodeSpec, SpecElement, SpecGroup, SpecGroupLayout, SpecInstance, SpecLayout, TextSlotSource } from '../../contract/node.js';
import type { SpatialFrame } from '../../contract/spatial.js';
import type { CrossAlign, ElementRole, FlowDirection, MainJustify, SizeScale } from '../../contract/vocabulary.js';
import { SIZE_SCALES } from '../../contract/vocabulary.js';
import { frameFromPoints, frameInside } from '../geometry/frames.js';
import { pathLength } from '../geometry/paths.js';
import { roughPolyline, seedFrom } from '../geometry/rough.js';
import { resolveSpacing } from '../style/tokens.js';
import { resolveBetweenFrame } from './between.js';
import { resolveNearFrame } from './near.js';
import type { LayoutInput } from './solve.js';
import { contentBox, solveLayout } from './solve.js';
import { reportTextOverflow } from './text-overflow.js';

const EPSILON = 1e-9;

/**
 * Layout bounds the group tree independently of semantic validation, which is
 * an intent-level promise. A bypassed/injected spec still cannot recurse
 * without a bound.
 */
export const MAX_GROUP_LAYOUT_DEPTH = 8;

/** Finite stand-in for an unbounded main axis during auto-group measurement. */
const UNBOUNDED_MAIN = 1e9;

/** `small/medium/large` are fractions of one container's content short side. */
export interface ScaleContext {
  ratios: Record<SizeScale, number>;
  shortSide: number;
}

/** A container whose spacing tokens have already been resolved to numbers. */
interface ContainerLayout {
  direction: FlowDirection;
  gap: number;
  padding: number;
  align: CrossAlign;
  justify: MainJustify;
}

export type LayoutItemKind = 'rect' | 'ellipse' | 'text' | 'image' | 'video' | 'shape' | 'instance' | 'group';

/** One child as the container solver sees it: a drawable, an instance or a group. */
export interface LayoutItem {
  id: string;
  kind: LayoutItemKind;
  role: ElementRole;
  size: SizeIntent;
  place?: PlacementIntent;
  frame?: SpatialFrame;
  text?: MeasuredText;
  intrinsic?: { width?: number; height?: number };
  group?: SpecGroup;
}

interface SolveState {
  spec: NodeSpec;
  context: ResolutionContext;
  blockHeight: number;
  ratios: Record<SizeScale, number>;
  viewport: SpatialFrame;
  frames: Record<string, SpatialFrame>;
  paths: LayoutPlan['paths'];
  textSlots: Record<string, TextSlotSource>;
  diagnostics: Diagnostic[];
  elements: Map<string, SpecElement>;
  instances: Map<string, SpecInstance>;
  groups: Map<string, SpecGroup>;
  /** Group id -> layout with spacing tokens resolved once. */
  groupLayouts: Map<string, ContainerLayout>;
  intrinsic: Map<string, { width?: number; height?: number }>;
  emptyReported: Set<string>;
  conflictReported: Set<string>;
  depthReported: Set<string>;
}

interface AxisPlan {
  fixed?: number;
  fill: boolean;
  base?: number;
}

function isScale(value: unknown): value is SizeScale {
  return typeof value === 'string' && (SIZE_SCALES as readonly string[]).includes(value);
}

function intrinsicOf(item: LayoutItem): { width?: number; height?: number } {
  if (item.text !== undefined) return { width: item.text.width, height: item.text.height };
  if (item.intrinsic !== undefined) return item.intrinsic;
  return {};
}

/**
 * Resolves an ordinal size request against the current container. Text keeps
 * its measured height unless the author pinned it: a scale on text constrains
 * the wrap width, not the number of lines.
 */
function scaledSize(
  item: LayoutItem,
  axis: 'width' | 'height',
  scale: ScaleContext,
): { scale: SizeScale; size: number } | undefined {
  const intent = sizeAxisIntent(item.size, axis);
  if (!isScale(intent)) return undefined;
  if (item.kind === 'text' && axis === 'height' && typeof item.size === 'string') return undefined;
  return { scale: intent, size: Math.max(1, scale.shortSide * scale.ratios[intent]) };
}

function planAxis(
  item: LayoutItem,
  axis: 'width' | 'height',
  main: boolean,
  blockHeight: number,
  align: string,
  scale: ScaleContext,
): AxisPlan {
  const intent = sizeAxisIntent(item.size, axis);
  if (typeof intent === 'number') return { fixed: intent, fill: false };
  const scaled = scaledSize(item, axis, scale);
  if (scaled !== undefined) return { fixed: scaled.size, fill: false };
  if (intent === 'fill') return { fill: true };
  const intrinsic = intrinsicOf(item)[axis];
  if (intrinsic !== undefined) return { fill: false, base: Math.max(1, intrinsic) };
  if (main) return { fill: false, base: blockHeight };
  return align === 'stretch' ? { fill: true } : { fill: false, base: blockHeight };
}

function anchorFrame(
  box: SpatialFrame,
  anchor: string,
  inset: number,
  width: number,
  height: number,
): { x: number; y: number } {
  const left = box.x + inset;
  const right = box.x + box.width - inset - width;
  const top = box.y + inset;
  const bottom = box.y + box.height - inset - height;
  const centerX = box.x + (box.width - width) / 2;
  const centerY = box.y + (box.height - height) / 2;
  switch (anchor) {
    case 'top': return { x: centerX, y: top };
    case 'bottom': return { x: centerX, y: bottom };
    case 'left': return { x: left, y: centerY };
    case 'right': return { x: right, y: centerY };
    case 'top-left': return { x: left, y: top };
    case 'top-right': return { x: right, y: top };
    case 'bottom-left': return { x: left, y: bottom };
    case 'bottom-right': return { x: right, y: bottom };
    case 'center':
    default: return { x: centerX, y: centerY };
  }
}

function clampedScale(
  item: LayoutItem,
  axis: 'width' | 'height',
  scale: ScaleContext,
  available: number,
  diagnostics: Diagnostic[],
): number | undefined {
  const scaled = scaledSize(item, axis, scale);
  if (scaled === undefined) return undefined;
  if (scaled.size <= available + EPSILON) return scaled.size;
  diagnostics.push(diagnostic({
    code: 'SIZE_CLAMPED',
    phase: 'layout',
    path: `$.children.${item.id}`,
    message: `Size scale "${scaled.scale}" for "${item.id}" was clamped to its placement box.`,
    detail: `Requested ${scaled.size}px on ${axis}, available ${available}px.`,
    severity: 'warning',
    degraded: true,
    ref: item.id,
  }));
  return available;
}

function textSlotForPlaced(item: LayoutItem, frame: SpatialFrame): TextSlotSource {
  const intent = sizeAxisIntent(item.size, 'width');
  if (typeof intent === 'number' || isScale(intent)) return 'explicit';
  if (intent === 'fill') return 'container';
  const measurement = Math.max(1, item.text?.width ?? 0);
  return Math.abs(frame.width - measurement) <= 1e-6 ? 'measured' : 'container';
}

function textSlotForFlow(item: LayoutItem, frame: SpatialFrame): TextSlotSource {
  return textSlotForPlaced(item, frame);
}

function resolvePlacedFrame(
  item: LayoutItem,
  box: SpatialFrame,
  blockHeight: number,
  scale: ScaleContext,
  diagnostics: Diagnostic[],
): SpatialFrame {
  const place = item.place ?? {};
  const at = place.at ?? 'center';
  const inset = place.inset ?? 0;
  const maxWidth = Math.max(1, box.width - inset * 2);
  const maxHeight = Math.max(1, box.height - inset * 2);
  const intrinsic = intrinsicOf(item);

  const widthIntent = sizeAxisIntent(item.size, 'width');
  const heightIntent = sizeAxisIntent(item.size, 'height');
  const scaledWidth = clampedScale(item, 'width', scale, maxWidth, diagnostics);
  const scaledHeight = clampedScale(item, 'height', scale, maxHeight, diagnostics);

  const width = scaledWidth
    ?? (typeof widthIntent === 'number'
      ? widthIntent
      : widthIntent === 'fill'
        ? maxWidth
        : Math.min(intrinsic.width ?? blockHeight, maxWidth));
  const height = scaledHeight
    ?? (typeof heightIntent === 'number'
      ? heightIntent
      : heightIntent === 'fill'
        ? maxHeight
        : Math.min(intrinsic.height ?? blockHeight, maxHeight));

  const position = anchorFrame(box, at, inset, width, height);
  const offset = place.offset ?? {};
  const frame: SpatialFrame = {
    x: position.x + (offset.x ?? 0),
    y: position.y + (offset.y ?? 0),
    width: Math.max(1, width),
    height: Math.max(1, height),
  };

  reportTextOverflow(item, frame, diagnostics);
  return frame;
}

interface Allocation {
  diagnostics: Diagnostic[];
  sizes: number[];
  offsets: number[];
  failed: boolean;
}

/**
 * Distributes one main axis. The root keeps the historical hard error; group
 * containers degrade to overflow frames and report LAYOUT_CHILD_OUTSIDE_CONTAINER
 * per child, because the group frame is allocated by its parent.
 */
function allocateMain(
  plans: AxisPlan[],
  available: number,
  gap: number,
  justify: string,
  pathPrefix: string,
  degrade: boolean,
): Allocation {
  const diagnostics: Diagnostic[] = [];
  const count = plans.length;
  const availableForItems = available - gap * Math.max(0, count - 1);
  let fixedSum = 0;
  let fillCount = 0;
  for (const plan of plans) {
    if (plan.fixed !== undefined) fixedSum += plan.fixed;
    else if (plan.fill) fillCount += 1;
    else fixedSum += plan.base ?? 0;
  }
  const overflow = availableForItems < 0 || availableForItems - fixedSum < 0;
  const noFillSpace = fillCount > 0 && !overflow && (availableForItems - fixedSum) / fillCount <= EPSILON;
  if (!degrade && (overflow || noFillSpace)) {
    if (overflow) {
      diagnostics.push(diagnostic({
        code: 'LAYOUT_OVERFLOW',
        phase: 'layout',
        path: pathPrefix,
        message: 'Children do not fit inside the layout content box.',
        detail: `Available ${availableForItems}, required ${fixedSum}${fillCount > 0 ? ` plus ${fillCount} fill item(s)` : ''}.`,
      }));
    } else {
      diagnostics.push(diagnostic({
        code: 'LAYOUT_OVERFLOW',
        phase: 'layout',
        path: pathPrefix,
        message: 'Fill items have no space left in the layout content box.',
      }));
    }
    return { diagnostics, sizes: plans.map(() => 0), offsets: plans.map(() => 0), failed: true };
  }
  const fillSize = fillCount > 0 ? Math.max(0, availableForItems - fixedSum) / fillCount : 0;
  const sizes = plans.map((plan) => plan.fixed ?? (plan.fill ? fillSize : plan.base ?? 0));
  const used = sizes.reduce((sum, size) => sum + size, 0) + gap * Math.max(0, count - 1);
  const leftover = Math.max(0, available - used);
  let start = 0;
  let extraGap = 0;
  if (fillCount === 0) {
    if (justify === 'end') start = leftover;
    else if (justify === 'center') start = leftover / 2;
    else if (justify === 'space-between' && count > 1) extraGap = leftover / (count - 1);
  }
  const offsets: number[] = [];
  let cursor = start;
  sizes.forEach((size, index) => {
    offsets.push(cursor);
    cursor += size + gap + (index < count - 1 ? extraGap : 0);
  });
  return { diagnostics, sizes, offsets, failed: false };
}

function buildItems(state: SolveState, ids: readonly string[]): LayoutItem[] {
  const items: LayoutItem[] = [];
  for (const id of ids) {
    const element = state.elements.get(id);
    if (element !== undefined) {
      if (element.kind === 'path') continue;
      const text = element.content?.type === 'text' ? state.context.measurements.texts[id] : undefined;
      const intrinsic = element.content?.type === 'image' || element.content?.type === 'video'
        ? state.context.assets.assets[element.content.asset]?.intrinsicSize
        : undefined;
      items.push({
        id,
        kind: element.kind,
        role: element.role,
        size: element.size,
        ...(element.place !== undefined ? { place: element.place } : {}),
        ...(element.frame !== undefined ? { frame: element.frame } : {}),
        ...(text !== undefined ? { text } : {}),
        ...(intrinsic !== undefined ? { intrinsic: { width: intrinsic.width, height: intrinsic.height } } : {}),
      });
      continue;
    }
    const instance = state.instances.get(id);
    if (instance !== undefined) {
      items.push({
        id,
        kind: 'instance',
        role: 'decoration',
        size: instance.size,
        ...(instance.place !== undefined ? { place: instance.place } : {}),
        ...(instance.frame !== undefined ? { frame: instance.frame } : {}),
      });
      continue;
    }
    const group = state.groups.get(id);
    if (group !== undefined) {
      items.push({
        id,
        kind: 'group',
        role: group.role,
        size: group.size,
        ...(group.place !== undefined ? { place: group.place } : {}),
        ...(group.frame !== undefined ? { frame: group.frame } : {}),
        group,
      });
    }
  }
  return items;
}

function reportEmpty(state: SolveState, group: SpecGroup): void {
  if (group.childIds.length > 0 || state.emptyReported.has(group.id)) return;
  state.emptyReported.add(group.id);
  state.diagnostics.push(diagnostic({
    code: 'GROUP_EMPTY',
    phase: 'layout',
    path: `$.children.${group.id}`,
    message: `Group "${group.id}" has no children; its frame is kept at least 1px.`,
    severity: 'info',
    ref: group.id,
  }));
}

function reportDepthExceeded(state: SolveState, groupId: string): void {
  if (state.depthReported.has(groupId)) return;
  state.depthReported.add(groupId);
  state.diagnostics.push(diagnostic({
    code: 'GROUP_DEPTH_EXCEEDED',
    phase: 'layout',
    path: `$.children.${groupId}`,
    message: `Group nesting exceeds the layout bound of ${MAX_GROUP_LAYOUT_DEPTH}.`,
    ref: groupId,
  }));
}

/** First flow child that would need an unbounded main axis to shrink. */
function fillChildOn(state: SolveState, group: SpecGroup, axis: 'width' | 'height'): string | undefined {
  for (const id of group.childIds) {
    const element = state.elements.get(id);
    if (element !== undefined) {
      if (element.kind === 'path' || element.place !== undefined) continue;
      if (sizeAxisIntent(element.size, axis) === 'fill') return id;
      continue;
    }
    const instance = state.instances.get(id);
    if (instance !== undefined) {
      if (instance.place !== undefined) continue;
      if (sizeAxisIntent(instance.size, axis) === 'fill') return id;
      continue;
    }
    const child = state.groups.get(id);
    if (child !== undefined) {
      if (child.place !== undefined) continue;
      if (sizeAxisIntent(child.size, axis) === 'fill') return id;
    }
  }
  return undefined;
}

function axisExtent(intent: string | number, scale: ScaleContext, available: number): number {
  if (typeof intent === 'number') return Math.max(1, intent);
  if (isScale(intent)) return Math.max(1, scale.shortSide * scale.ratios[intent]);
  if (intent === 'fill') return Math.max(1, available);
  return Math.max(1, available);
}

/**
 * Measures a group subtree before its parent allocates the final frame. The
 * main axis is unbounded so auto groups grow with content; the cross axis is
 * the parent's available cross so wrapped text is measured realistically.
 */
function measureFlowExtent(
  state: SolveState,
  items: readonly LayoutItem[],
  box: SpatialFrame,
  layout: { direction: FlowDirection; gap: number; align: string; justify: string },
  scale: ScaleContext,
  childDepth: number,
  unboundedMain: boolean,
): { main: number; cross: number } {
  const flowing = items.filter((item) => item.place === undefined);
  if (flowing.length === 0) return { main: 0, cross: 0 };

  for (const item of flowing) {
    if (item.group !== undefined) ensureGroupIntrinsic(state, item, box, scale, childDepth);
  }

  const row = layout.direction === 'row';
  const mainAxis: 'width' | 'height' = row ? 'width' : 'height';
  const crossAxis: 'width' | 'height' = row ? 'height' : 'width';
  const availableCross = row ? box.height : box.width;
  const availableMain = unboundedMain ? UNBOUNDED_MAIN : (row ? box.width : box.height);

  const plans = flowing.map((item) => planAxis(item, mainAxis, true, state.blockHeight, layout.align, scale));
  const allocation = allocateMain(plans, availableMain, layout.gap, 'start', '$.children', true);
  let main = 0;
  let cross = 0;
  flowing.forEach((item, index) => {
    const mainSize = allocation.sizes[index] ?? 0;
    const crossPlan = planAxis(item, crossAxis, false, state.blockHeight, layout.align, scale);
    const crossSize = crossPlan.fixed
      ?? (crossPlan.fill ? availableCross : crossPlan.base ?? state.blockHeight);
    main = Math.max(main, (allocation.offsets[index] ?? 0) + mainSize);
    cross = Math.max(cross, crossSize);
  });
  return { main, cross };
}

function ensureGroupIntrinsic(
  state: SolveState,
  item: LayoutItem,
  parentBox: SpatialFrame,
  scale: ScaleContext,
  depth: number,
): void {
  const group = item.group;
  if (group === undefined) return;
  if (state.intrinsic.has(group.id)) {
    const cached = state.intrinsic.get(group.id) as { width?: number; height?: number };
    item.intrinsic = cached;
    return;
  }
  state.intrinsic.set(group.id, {});
  reportEmpty(state, group);

  if (depth > MAX_GROUP_LAYOUT_DEPTH) {
    reportDepthExceeded(state, group.id);
    return;
  }

  const layout = state.groupLayouts.get(group.id);
  if (layout === undefined) return;
  const row = layout.direction === 'row';
  const mainAxis: 'width' | 'height' = row ? 'width' : 'height';
  const crossAxis: 'width' | 'height' = row ? 'height' : 'width';
  const mainIntent = sizeAxisIntent(group.size, mainAxis);
  const crossIntent = sizeAxisIntent(group.size, crossAxis);
  const mainAuto = mainIntent === 'auto';
  const crossAuto = crossIntent === 'auto';
  const padding = layout.padding;

  const parentMain = row ? parentBox.width : parentBox.height;
  const parentCross = row ? parentBox.height : parentBox.width;
  const resolvedMain = axisExtent(mainIntent, scale, parentMain);
  const resolvedCross = axisExtent(crossIntent, scale, parentCross);

  const rowIntrinsic = (mainSize: number, crossSize: number): { width?: number; height?: number } => (
    row ? { width: mainSize, height: crossSize } : { width: crossSize, height: mainSize }
  );

  if (!mainAuto && !crossAuto) {
    const intrinsic = rowIntrinsic(resolvedMain, resolvedCross);
    state.intrinsic.set(group.id, intrinsic);
    item.intrinsic = intrinsic;
    return;
  }

  if (mainAuto) {
    const conflict = fillChildOn(state, group, mainAxis);
    if (conflict !== undefined && !state.conflictReported.has(group.id)) {
      state.conflictReported.add(group.id);
      state.diagnostics.push(diagnostic({
        code: 'GROUP_AUTO_FILL_CONFLICT',
        phase: 'layout',
        path: `$.children.${group.id}`,
        message: `Auto-sized group "${group.id}" contains a fill child on its main axis.`,
        detail: `Child "${conflict}" uses fill on ${mainAxis}; the group's ${mainAxis} is derived from its content, so both cannot be satisfied.`,
        ref: group.id,
      }));
    }
    if (conflict !== undefined) return;
  }

  const bodyMain = Math.max(1, (mainAuto ? parentMain : resolvedMain) - padding * 2);
  const bodyCross = Math.max(1, (crossAuto ? parentCross : resolvedCross) - padding * 2);
  const bodyBox: SpatialFrame = row
    ? { x: 0, y: 0, width: bodyMain, height: bodyCross }
    : { x: 0, y: 0, width: bodyCross, height: bodyMain };
  const bodyScale: ScaleContext = {
    ratios: scale.ratios,
    shortSide: Math.min(bodyBox.width, bodyBox.height),
  };

  const childItems = buildItems(state, group.childIds);
  const extent = measureFlowExtent(state, childItems, bodyBox, layout, bodyScale, depth + 1, mainAuto);
  const intrinsicMain = mainAuto ? extent.main + padding * 2 : resolvedMain;
  const intrinsicCross = crossAuto ? extent.cross + padding * 2 : resolvedCross;
  const intrinsic = rowIntrinsic(intrinsicMain, intrinsicCross);
  state.intrinsic.set(group.id, intrinsic);
  item.intrinsic = intrinsic;
}

function groupContentBox(layout: ContainerLayout, frame: SpatialFrame): SpatialFrame {
  const padding = layout.padding;
  return {
    x: frame.x + padding,
    y: frame.y + padding,
    width: frame.width - padding * 2,
    height: frame.height - padding * 2,
  };
}

function layoutGroupChildren(state: SolveState, group: SpecGroup, frame: SpatialFrame, depth: number): void {
  if (depth > MAX_GROUP_LAYOUT_DEPTH) {
    reportDepthExceeded(state, group.id);
    return;
  }
  reportEmpty(state, group);

  // An empty group has no content to solve, so padding consuming its frame is
  // not an overflow; only the frame positivity promise applies.
  if (group.childIds.length === 0) return;

  const layout = state.groupLayouts.get(group.id);
  if (layout === undefined) return;

  const content = groupContentBox(layout, frame);
  if (content.width <= 0 || content.height <= 0) {
    state.diagnostics.push(diagnostic({
      code: 'LAYOUT_OVERFLOW',
      phase: 'layout',
      path: `$.children.${group.id}.layout.padding`,
      message: `Group "${group.id}" is too small for its padding.`,
      ref: group.id,
    }));
    return;
  }

  const items = buildItems(state, group.childIds);
  solveFlowContainer(state, items, content, layout, {
    depth,
    isRoot: false,
    checkViewport: false,
  });

  for (const id of group.childIds) {
    const childFrame = state.frames[id];
    if (childFrame === undefined) continue;
    if (frameInside(childFrame, content)) continue;
    state.diagnostics.push(diagnostic({
      code: 'LAYOUT_CHILD_OUTSIDE_CONTAINER',
      phase: 'layout',
      path: `$.children.${id}`,
      message: `Child "${id}" extends outside the content box of group "${group.id}".`,
      detail: `Frame: x=${childFrame.x}, y=${childFrame.y}, width=${childFrame.width}, height=${childFrame.height}.`,
      severity: 'warning',
      degraded: true,
      ref: id,
    }));
  }
}

function contains(frame: SpatialFrame, viewport: SpatialFrame, id: string, diagnostics: Diagnostic[]): void {
  if (!frameInside(frame, viewport)) {
    diagnostics.push(diagnostic({
      code: 'SPATIAL_ELEMENT_OUTSIDE',
      phase: 'layout',
      path: `$.children.${id}`,
      message: `Element "${id}" extends outside the ${viewport.width}x${viewport.height} viewport.`,
      detail: `Frame: x=${frame.x}, y=${frame.y}, width=${frame.width}, height=${frame.height}.`,
      ref: id,
    }));
  }
}

interface ContainerOptions {
  /** Depth of groups inside this container (root: 0). */
  depth: number;
  isRoot: boolean;
  checkViewport: boolean;
}

function ensureContainerIntrinsics(
  state: SolveState,
  items: readonly LayoutItem[],
  box: SpatialFrame,
  scale: ScaleContext,
  childDepth: number,
): void {
  for (const item of items) {
    if (item.group !== undefined) ensureGroupIntrinsic(state, item, box, scale, childDepth);
  }
}

function occupiedFramesFor(state: SolveState, itemId: string): SpatialFrame[] {
  const excluded = new Set<string>([itemId]);
  let parent = state.spec.parentOf[itemId];
  while (parent !== null && parent !== undefined) {
    excluded.add(parent);
    parent = state.spec.parentOf[parent];
  }
  const frames: SpatialFrame[] = [];
  for (const [id, frame] of Object.entries(state.frames)) {
    if (!excluded.has(id)) frames.push(frame);
  }
  return frames;
}

function ownGroupFrame(state: SolveState, id: string | undefined): SpatialFrame | undefined {
  return id !== undefined && Object.hasOwn(state.frames, id) ? state.frames[id] : undefined;
}

function resolveNearPlacedItem(
  state: SolveState,
  item: LayoutItem,
  place: NonNullable<LayoutItem['place']>,
  containerBox: SpatialFrame,
  scale: ScaleContext,
  childDepth: number,
): SpatialFrame | undefined {
  if (item.group !== undefined) ensureGroupIntrinsic(state, item, containerBox, scale, childDepth);
  const probe = resolvePlacedFrame(item, containerBox, state.blockHeight, scale, []);
  const frame = resolveNearFrame({
    itemId: item.id,
    nearTargetId: place.near ?? '',
    nearTarget: ownGroupFrame(state, place.near),
    side: place.side ?? 'auto',
    gap: place.inset ?? 12,
    probe,
    content: containerBox,
    occupied: occupiedFramesFor(state, item.id),
    diagnostics: state.diagnostics,
  });
  if (frame !== undefined) reportTextOverflow(item, frame, state.diagnostics);
  return frame;
}

function resolvePlacedItem(
  state: SolveState,
  item: LayoutItem,
  containerBox: SpatialFrame,
  layout: { direction: FlowDirection },
  scale: ScaleContext,
  childDepth: number,
): SpatialFrame | undefined {
  const place = item.place;
  if (place === undefined) return undefined;
  if (place.near !== undefined) {
    return resolveNearPlacedItem(state, item, place, containerBox, scale, childDepth);
  }
  if (place.between !== undefined) {
    const first = ownGroupFrame(state, place.between[0]);
    const second = ownGroupFrame(state, place.between[1]);
    if (first === undefined || second === undefined) {
      state.diagnostics.push(diagnostic({
        code: 'PLACEMENT_REF_UNKNOWN',
        phase: 'layout',
        path: `$.children.${item.id}.place.between`,
        message: `Between endpoint has no resolved frame.`,
        ref: item.id,
      }));
      return undefined;
    }
    if (item.group !== undefined) ensureGroupIntrinsic(state, item, containerBox, scale, childDepth);
    return resolveBetweenFrame({
      item,
      endpointFrames: [first, second],
      containerBox,
      direction: layout.direction,
      blockHeight: state.blockHeight,
      scale,
      diagnostics: state.diagnostics,
    });
  }

  const target = place.within;
  if (target !== undefined && ownGroupFrame(state, target) === undefined) {
    state.diagnostics.push(diagnostic({
      code: 'PLACEMENT_REF_UNKNOWN',
      phase: 'layout',
      path: `$.children.${item.id}.place.within`,
      message: `Placement target "${target}" has no resolved frame.`,
      ref: item.id,
    }));
    return undefined;
  }
  const box = target !== undefined ? ownGroupFrame(state, target) as SpatialFrame : containerBox;
  if (item.group !== undefined) ensureGroupIntrinsic(state, item, box, scale, childDepth);
  return resolvePlacedFrame(item, box, state.blockHeight, scale, state.diagnostics);
}

/** Flow container: allocate flow items first, then resolve items in pre-order. */
function solveFlowContainer(
  state: SolveState,
  items: readonly LayoutItem[],
  box: SpatialFrame,
  layout: { direction: FlowDirection; gap: number; align: string; justify: string },
  options: ContainerOptions,
): void {
  const scale: ScaleContext = { ratios: state.ratios, shortSide: Math.min(box.width, box.height) };

  // This container's content box is final. Intrinsics cached while an ancestor
  // measured its subtree used that ancestor's estimate; recompute against the
  // box the children are actually solved in.
  state.intrinsic.clear();
  ensureContainerIntrinsics(
    state,
    items.filter((item) => item.place === undefined),
    box,
    scale,
    options.depth + 1,
  );

  const flowing = items.filter((item) => item.place === undefined);
  const row = layout.direction === 'row';
  const mainAxis: 'width' | 'height' = row ? 'width' : 'height';
  const crossAxis: 'width' | 'height' = row ? 'height' : 'width';
  const availableMain = row ? box.width : box.height;
  const availableCross = row ? box.height : box.width;

  if (flowing.length > 0) {
    const plans = flowing.map((item) => planAxis(item, mainAxis, true, state.blockHeight, layout.align, scale));
    const allocation = allocateMain(plans, availableMain, layout.gap, layout.justify, '$.children', !options.isRoot);
    state.diagnostics.push(...allocation.diagnostics);
    if (allocation.failed) return;

    flowing.forEach((item, index) => {
      const crossPlan = planAxis(item, crossAxis, false, state.blockHeight, layout.align, scale);
      let crossSize = crossPlan.fixed
        ?? (crossPlan.fill ? availableCross : crossPlan.base ?? state.blockHeight);
      // Inside a group the content box is the text's wrap slot. A measurement
      // wider than that slot is clamped here; refinement re-measures it.
      if (!options.isRoot && item.text !== undefined && crossAxis === 'width' && !crossPlan.fill) {
        const widthIntent = sizeAxisIntent(item.size, 'width');
        if (widthIntent === 'auto' && crossSize > availableCross + EPSILON) {
          crossSize = availableCross;
        }
      }
      const mainSize = allocation.sizes[index] as number;
      const mainOffset = allocation.offsets[index] as number;
      let crossOffset = 0;
      if (!crossPlan.fill && layout.align === 'center') crossOffset = (availableCross - crossSize) / 2;
      else if (!crossPlan.fill && layout.align === 'end') crossOffset = availableCross - crossSize;
      const frame: SpatialFrame = row
        ? {
          x: box.x + mainOffset,
          y: box.y + crossOffset,
          width: Math.max(1, mainSize),
          height: Math.max(1, crossSize),
        }
        : {
          x: box.x + crossOffset,
          y: box.y + mainOffset,
          width: Math.max(1, crossSize),
          height: Math.max(1, mainSize),
        };
      state.frames[item.id] = frame;
      if (item.text !== undefined) state.textSlots[item.id] = textSlotForFlow(item, frame);
      reportTextOverflow(item, frame, state.diagnostics);
      if (options.checkViewport) contains(frame, state.viewport, item.id, state.diagnostics);
    });
  }

  // Pre-order: a placed item and the children of a group declared before it are
  // resolved before the next sibling, so `within` can target nested frames.
  for (const item of items) {
    if (item.place !== undefined) {
      const frame = resolvePlacedItem(state, item, box, layout, scale, options.depth + 1);
      if (frame !== undefined) {
        state.frames[item.id] = frame;
        if (item.text !== undefined) state.textSlots[item.id] = textSlotForPlaced(item, frame);
        if (options.checkViewport) contains(frame, state.viewport, item.id, state.diagnostics);
      }
    }
    if (item.group !== undefined) {
      const frame = state.frames[item.id];
      if (frame !== undefined) layoutGroupChildren(state, item.group, frame, options.depth + 1);
    }
  }
}

/** Overlay container: every child is placed relative to a frame or the box. */
function solveOverlayContainer(
  state: SolveState,
  items: readonly LayoutItem[],
  box: SpatialFrame,
  options: ContainerOptions,
): void {
  const scale: ScaleContext = { ratios: state.ratios, shortSide: Math.min(box.width, box.height) };

  state.intrinsic.clear();
  for (const item of items) {
    const place = item.place;
    if (place?.between !== undefined) {
      state.diagnostics.push(diagnostic({
        code: 'PLACE_BETWEEN_REQUIRES_FLOW',
        phase: 'layout',
        path: `$.children.${item.id}.place.between`,
        message: 'place.between is only available in flow layout.',
        ref: item.id,
      }));
      continue;
    }
    const target = place?.within;
    if (target !== undefined && ownGroupFrame(state, target) === undefined) {
      state.diagnostics.push(diagnostic({
        code: 'PLACEMENT_REF_UNKNOWN',
        phase: 'layout',
        path: `$.children.${item.id}.place.within`,
        message: `Placement target "${target}" has no resolved frame.`,
        ref: item.id,
      }));
      continue;
    }
    const placementBox = target !== undefined ? ownGroupFrame(state, target) as SpatialFrame : box;
    if (place?.near !== undefined) {
      const frame = resolveNearPlacedItem(state, item, place, box, scale, options.depth + 1);
      if (frame === undefined) continue;
      state.frames[item.id] = frame;
      if (item.text !== undefined) state.textSlots[item.id] = textSlotForPlaced(item, frame);
      if (options.checkViewport) contains(frame, state.viewport, item.id, state.diagnostics);
      if (item.group !== undefined) layoutGroupChildren(state, item.group, frame, options.depth + 1);
      continue;
    }
    if (item.group !== undefined) {
      ensureGroupIntrinsic(state, item, placementBox, scale, options.depth + 1);
    }
    const frame = resolvePlacedFrame(item, placementBox, state.blockHeight, scale, state.diagnostics);
    state.frames[item.id] = frame;
    if (item.text !== undefined) state.textSlots[item.id] = textSlotForPlaced(item, frame);
    if (options.checkViewport) contains(frame, state.viewport, item.id, state.diagnostics);
    if (item.group !== undefined) layoutGroupChildren(state, item.group, frame, options.depth + 1);
  }
}

/** Free escape hatch: every root child carries an explicit frame. */
function solveFreeContainer(state: SolveState, items: readonly LayoutItem[], options: ContainerOptions): void {
  for (const item of items) {
    if (item.frame === undefined) {
      state.diagnostics.push(diagnostic({
        code: 'LAYOUT_FRAME_REQUIRED',
        phase: 'layout',
        path: `$.children.${item.id}.frame`,
        message: `free layout requires an explicit frame for "${item.id}".`,
        ref: item.id,
      }));
      continue;
    }
    state.frames[item.id] = { ...item.frame };
    if (item.text !== undefined) state.textSlots[item.id] = 'explicit';
    reportTextOverflow(item, { ...item.frame }, state.diagnostics);
    if (options.checkViewport) contains(item.frame, state.viewport, item.id, state.diagnostics);
  }
  for (const item of items) {
    if (item.group === undefined) continue;
    const frame = state.frames[item.id];
    if (frame !== undefined) layoutGroupChildren(state, item.group, frame, options.depth + 1);
  }
}

function arrangePaths(state: SolveState, style: LayoutInput['style']): void {
  for (const element of state.spec.elements) {
    if (element.content?.type !== 'path') continue;
    const basePoints = element.content.points;
    const effects = style.effects.roughPath;
    const points = effects
      ? roughPolyline(basePoints, {
        seed: seedFrom(state.context.seed, element.id),
        amplitude: effects.amplitude,
        segments: effects.segments,
        bounds: state.viewport,
      })
      : basePoints;
    const bounds = frameFromPoints(points);
    const frame: SpatialFrame = {
      x: bounds.x,
      y: bounds.y,
      width: Math.max(1, bounds.width),
      height: Math.max(1, bounds.height),
    };
    state.frames[element.id] = frame;
    state.paths[element.id] = {
      points: points.map((point) => ({ x: point.x, y: point.y })),
      closed: element.content.closed,
      length: pathLength(points),
    };
    contains(frame, state.viewport, element.id, state.diagnostics);
  }
}

/**
 * Resolves a container's spacing tokens exactly once. `undefined` means the
 * active style has no table for a token; the compile path rejects that in the
 * style-token preflight before layout ever runs.
 */
function resolveContainerLayout(
  layout: SpecLayout | SpecGroupLayout,
  style: LayoutInput['style'],
): ContainerLayout | undefined {
  const gap = resolveSpacing(layout.gap, style);
  const padding = resolveSpacing(layout.padding, style);
  if (gap === undefined || padding === undefined) return undefined;
  return {
    direction: layout.direction,
    gap,
    padding,
    align: layout.align,
    justify: layout.justify,
  };
}

function styleTokenFailure(style: LayoutInput['style'], token: unknown, field: string): Diagnostic {
  return diagnostic({
    code: 'STYLE_TOKEN_UNAVAILABLE',
    phase: 'capability',
    path: '$.style',
    message: `Style "${style.ref.name}@${style.ref.version}" cannot resolve spacing token "${String(token)}".`,
    detail: `${field} is a token but the style declares no spacing table.`,
  });
}

/**
 * `flow-overlay@v2`: the v1 solver extended with nested group containers and
 * `place.between`. Groups are layout-only: they own a frame, their children are
 * solved in that frame's content box, and they never enter the scene element
 * list. The first-pass frames are identical to v1 for group-free intents.
 */
export function solveLayoutWithGroups(input: LayoutInput): Outcome<LayoutPlan> {
  const { spec, context, style } = input;
  const diagnostics: Diagnostic[] = [];

  // Group-free grid intents use the root grid solver directly; grouped grid
  // containers are explicitly unsupported until they can honour span/group
  // semantics, so they never silently degrade to flow rectangles.
  const hasNear = [...spec.elements, ...spec.instances, ...spec.groups]
    .some((child) => child.place?.near !== undefined);
  if (spec.groups.length === 0 && (spec.layout.mode === 'grid' || hasNear)) {
    return solveLayout(input);
  }
  if (spec.groups.length > 0 && spec.layout.mode === 'grid') {
    diagnostics.push(diagnostic({
      code: 'LAYOUT_FIELD_NOT_APPLICABLE',
      phase: 'layout',
      path: '$.layout.mode',
      message: 'Grid layout does not support group containers.',
      detail: 'Flatten the group or use flow/overlay layout for grouped content.',
      ...(spec.groups[0] !== undefined ? { ref: spec.groups[0].id } : {}),
    }));
    return { ok: false, errors: diagnostics, diagnostics };
  }

  // Spacing tokens are resolved once per container, before any arithmetic.
  const rootLayout = resolveContainerLayout(spec.layout, style);
  if (rootLayout === undefined) {
    const field = resolveSpacing(spec.layout.padding, style) === undefined ? 'padding' : 'gap';
    const token = field === 'padding' ? spec.layout.padding : spec.layout.gap;
    diagnostics.push(styleTokenFailure(style, token, `layout.${field}`));
    return { ok: false, errors: diagnostics, diagnostics };
  }

  const groupLayouts = new Map<string, ContainerLayout>();
  for (const group of spec.groups) {
    const resolved = resolveContainerLayout(group.layout, style);
    if (resolved === undefined) {
      const field = resolveSpacing(group.layout.padding, style) === undefined ? 'padding' : 'gap';
      const token = field === 'padding' ? group.layout.padding : group.layout.gap;
      diagnostics.push(styleTokenFailure(style, token, `${group.id}.layout.${field}`));
      continue;
    }
    groupLayouts.set(group.id, resolved);
  }
  if (hasErrors(diagnostics)) return { ok: false, errors: diagnostics, diagnostics };

  const viewport: SpatialFrame = { x: 0, y: 0, width: context.viewport.width, height: context.viewport.height };
  const content = contentBox(spec, context, rootLayout.padding);

  if (content.width <= 0 || content.height <= 0) {
    diagnostics.push(diagnostic({
      code: 'LAYOUT_OVERFLOW',
      phase: 'layout',
      path: '$.layout.padding',
      message: 'Padding leaves no content box.',
    }));
    return { ok: false, errors: diagnostics, diagnostics };
  }

  const state: SolveState = {
    spec,
    context,
    blockHeight: style.tokens.layout.blockHeight,
    viewport,
    frames: {},
    paths: {},
    textSlots: {},
    diagnostics,
    elements: new Map(spec.elements.map((element) => [element.id, element])),
    instances: new Map(spec.instances.map((instance) => [instance.id, instance])),
    groups: new Map(spec.groups.map((group) => [group.id, group])),
    groupLayouts,
    intrinsic: new Map(),
    emptyReported: new Set(),
    conflictReported: new Set(),
    depthReported: new Set(),
    ratios: style.tokens.layout.sizeScale,
  };

  arrangePaths(state, style);

  const items = buildItems(state, spec.childOrder);
  const options: ContainerOptions = { depth: 0, isRoot: true, checkViewport: true };
  if (spec.layout.mode === 'free') {
    solveFreeContainer(state, items, options);
  } else if (spec.layout.mode === 'overlay') {
    solveOverlayContainer(state, items, content, options);
  } else {
    solveFlowContainer(state, items, content, rootLayout, options);
  }

  if (hasErrors(diagnostics)) {
    return { ok: false, errors: diagnostics.filter((item) => item.severity === 'error'), diagnostics };
  }
  return {
    ok: true,
    value: { contentBox: { ...content }, frames: state.frames, paths: state.paths, textSlots: state.textSlots },
    diagnostics,
  };
}
