import type { ResolutionContext } from '../../contract/context.js';
import type { Diagnostic, Outcome } from '../../contract/diagnostics.js';
import { diagnostic, hasErrors } from '../../contract/diagnostics.js';
import type { PlacementIntent, SizeIntent } from '../../contract/intent.js';
import { sizeAxisIntent } from '../../contract/intent.js';
import type { MeasuredText } from '../../contract/measurements.js';
import type { LayoutPlan, NodeSpec, SpecElement, SpecInstance } from '../../contract/node.js';
import type { ExpandedStyle } from '../../contract/style.js';
import type { SpatialFrame } from '../../contract/spatial.js';
import type { ElementRole, GridSpan, SizeScale } from '../../contract/vocabulary.js';
import { SIZE_SCALES } from '../../contract/vocabulary.js';
import { frameFromPoints, frameInside } from '../geometry/frames.js';
import { pathLength } from '../geometry/paths.js';
import { roughPolyline, seedFrom } from '../geometry/rough.js';
import { resolveSpacing } from '../style/tokens.js';
import { reportTextOverflow } from './text-overflow.js';

const EPSILON = 1e-9;

export interface LayoutInput {
  spec: NodeSpec;
  context: ResolutionContext;
  style: ExpandedStyle;
}

interface FlowItem {
  id: string;
  kind: 'rect' | 'ellipse' | 'text' | 'image' | 'video' | 'shape' | 'path' | 'instance';
  role: ElementRole;
  size: SizeIntent;
  place?: PlacementIntent;
  frame?: SpatialFrame;
  text?: MeasuredText;
  intrinsic?: { width: number; height: number };
  span?: GridSpan;
}

function viewportFrame(context: ResolutionContext): SpatialFrame {
  return { x: 0, y: 0, width: context.viewport.width, height: context.viewport.height };
}

export function contentBox(_spec: NodeSpec, context: ResolutionContext, padding: number): SpatialFrame {
  return {
    x: padding,
    y: padding,
    width: context.viewport.width - padding * 2,
    height: context.viewport.height - padding * 2,
  };
}

function measuredFor(element: SpecElement, context: ResolutionContext): MeasuredText | undefined {
  if (element.content?.type !== 'text') return undefined;
  return context.measurements.texts[element.id];
}

function imageIntrinsic(element: SpecElement, context: ResolutionContext): { width: number; height: number } | undefined {
  if (element.content?.type !== 'image' && element.content?.type !== 'video') return undefined;
  return context.assets.assets[element.content.asset]?.intrinsicSize;
}

function toFlowItem(element: SpecElement, context: ResolutionContext): FlowItem {
  const text = measuredFor(element, context);
  const intrinsic = imageIntrinsic(element, context);
  return {
    id: element.id,
    kind: element.kind,
    role: element.role,
    size: element.size,
    ...(element.place !== undefined ? { place: element.place } : {}),
    ...(element.frame !== undefined ? { frame: element.frame } : {}),
    ...(text !== undefined ? { text } : {}),
    ...(intrinsic !== undefined ? { intrinsic } : {}),
    ...(element.span !== undefined ? { span: element.span } : {}),
  };
}

function toInstanceItem(instance: SpecInstance): FlowItem {
  return {
    id: instance.id,
    kind: 'instance',
    role: 'decoration',
    size: instance.size,
    ...(instance.place !== undefined ? { place: instance.place } : {}),
    ...(instance.frame !== undefined ? { frame: instance.frame } : {}),
    ...(instance.span !== undefined ? { span: instance.span } : {}),
  };
}

function intrinsicOf(item: FlowItem): { width?: number; height?: number } {
  if (item.text !== undefined) return { width: item.text.width, height: item.text.height };
  if (item.intrinsic !== undefined) return { width: item.intrinsic.width, height: item.intrinsic.height };
  return {};
}

interface AxisPlan {
  fixed?: number;
  fill: boolean;
  base?: number;
}

interface ScaleContext {
  ratios: Record<SizeScale, number>;
  /** `small/medium/large` are fractions of the content box's short side. */
  shortSide: number;
}

function isScale(value: unknown): value is SizeScale {
  return typeof value === 'string' && (SIZE_SCALES as readonly string[]).includes(value);
}

/**
 * Resolves an ordinal size request against the current content box. Text keeps
 * its measured height unless the author pinned it: a scale on text constrains
 * the wrap width, not the number of lines.
 */
function scaledSize(
  item: FlowItem,
  axis: 'width' | 'height',
  context: ScaleContext,
): { scale: SizeScale; size: number } | undefined {
  const intent = sizeAxisIntent(item.size, axis);
  if (!isScale(intent)) return undefined;
  if (item.kind === 'text' && axis === 'height' && typeof item.size === 'string') return undefined;
  return { scale: intent, size: Math.max(1, context.shortSide * context.ratios[intent]) };
}

function planAxis(
  item: FlowItem,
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

interface Allocation {
  diagnostics: Diagnostic[];
  sizes: number[];
  offsets: number[];
}

/**
 * Distributes one main axis: fixed sizes first, then `fill` items share the
 * remaining space equally, then `justify` distributes the leftover. Overflow is
 * a hard error so layout never silently clips content.
 */
function allocateMain(
  plans: AxisPlan[],
  available: number,
  gap: number,
  justify: string,
  pathPrefix: string,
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
  if (availableForItems < 0 || availableForItems - fixedSum < 0) {
    diagnostics.push(diagnostic({
      code: 'LAYOUT_OVERFLOW',
      phase: 'layout',
      path: pathPrefix,
      message: 'Children do not fit inside the layout content box.',
      detail: `Available ${availableForItems}, required ${fixedSum}${fillCount > 0 ? ` plus ${fillCount} fill item(s)` : ''}.`,
    }));
    return { diagnostics, sizes: plans.map(() => 0), offsets: plans.map(() => 0) };
  }
  const fillSize = fillCount > 0 ? (availableForItems - fixedSum) / fillCount : 0;
  if (fillCount > 0 && fillSize <= EPSILON) {
    diagnostics.push(diagnostic({
      code: 'LAYOUT_OVERFLOW',
      phase: 'layout',
      path: pathPrefix,
      message: 'Fill items have no space left in the layout content box.',
    }));
    return { diagnostics, sizes: plans.map(() => 0), offsets: plans.map(() => 0) };
  }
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
  return { diagnostics, sizes, offsets };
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
  item: FlowItem,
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

function resolvePlacedFrame(
  item: FlowItem,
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

function overlaps(left: SpatialFrame, right: SpatialFrame): number {
  const width = Math.min(left.x + left.width, right.x + right.width) - Math.max(left.x, right.x);
  const height = Math.min(left.y + left.height, right.y + right.height) - Math.max(left.y, right.y);
  return width > 0 && height > 0 ? width * height : 0;
}

function solveGrid(
  ordered: FlowItem[],
  content: SpatialFrame,
  gap: number,
  blockHeight: number,
  scale: ScaleContext,
  frames: Record<string, SpatialFrame>,
  diagnostics: Diagnostic[],
): void {
  const flowing = ordered.filter((item) => item.place === undefined);
  const placed = ordered.filter((item) => item.place !== undefined);
  const unitsOf = (item: FlowItem): number => item.span === 'full' ? 3 : item.span === 'double' ? 2 : 1;
  const rows: FlowItem[][] = [];
  let row: FlowItem[] = [];
  let used = 0;
  for (const item of flowing) {
    const units = unitsOf(item);
    if (units === 3) {
      if (row.length > 0) rows.push(row);
      rows.push([item]);
      row = [];
      used = 0;
      continue;
    }
    if (used + units > 3) {
      rows.push(row);
      row = [];
      used = 0;
    }
    row.push(item);
    used += units;
  }
  if (row.length > 0) rows.push(row);

  const columnWidth = (content.width - gap * 2) / 3;
  if (columnWidth <= 0) {
    diagnostics.push(diagnostic({
      code: 'LAYOUT_OVERFLOW',
      phase: 'layout',
      path: '$.layout',
      message: 'Grid columns have no space left after spacing.',
    }));
    return;
  }

  let cursorY = content.y;
  for (const gridRow of rows) {
    const heights = gridRow.map((item) => {
      const plan = planAxis(item, 'height', false, blockHeight, 'stretch', scale);
      return Math.max(1, plan.fixed ?? plan.base ?? blockHeight);
    });
    const rowHeight = Math.max(...heights);
    let cursorX = content.x;
    gridRow.forEach((item, index) => {
      const units = unitsOf(item);
      const width = columnWidth * units + gap * (units - 1);
      const frame: SpatialFrame = {
        x: cursorX,
        y: cursorY,
        width: Math.max(1, width),
        height: Math.max(1, rowHeight),
      };
      frames[item.id] = frame;
      reportTextOverflow(item, frame, diagnostics);
      if (!frameInside(frame, content)) {
        diagnostics.push(diagnostic({
          code: 'SPATIAL_ELEMENT_OUTSIDE',
          phase: 'layout',
          path: `$.children.${item.id}`,
          message: `Grid item "${item.id}" extends outside the content box.`,
          ref: item.id,
        }));
      }
      cursorX += width + (index < gridRow.length - 1 ? gap : 0);
    });
    cursorY += rowHeight + gap;
  }
  if (cursorY - gap > content.y + content.height + EPSILON) {
    diagnostics.push(diagnostic({
      code: 'LAYOUT_OVERFLOW',
      phase: 'layout',
      path: '$.children',
      message: 'Grid rows do not fit inside the layout content box.',
      detail: `Required height ${cursorY - gap - content.y}, available ${content.height}.`,
    }));
  }

  for (const item of placed) {
    const frame = resolveNearOrPlacedFrame(item, content, frames, blockHeight, scale, diagnostics);
    if (frame === undefined) continue;
    frames[item.id] = frame;
    reportTextOverflow(item, frame, diagnostics);
  }
}

function resolveNearOrPlacedFrame(
  item: FlowItem,
  content: SpatialFrame,
  frames: Record<string, SpatialFrame>,
  blockHeight: number,
  scale: ScaleContext,
  diagnostics: Diagnostic[],
): SpatialFrame | undefined {
  const near = item.place?.near;
  if (near === undefined) {
    const box = item.place?.within !== undefined ? frames[item.place.within] : content;
    if (box === undefined) {
      diagnostics.push(diagnostic({
        code: 'PLACEMENT_REF_UNKNOWN',
        phase: 'layout',
        path: `$.children.${item.id}.place.within`,
        message: `Placement target "${item.place?.within ?? ''}" has no resolved frame.`,
        ref: item.id,
      }));
      return undefined;
    }
    return resolvePlacedFrame(item, box, blockHeight, scale, diagnostics);
  }
  const target = frames[near];
  if (target === undefined) {
    diagnostics.push(diagnostic({
      code: 'PLACEMENT_REF_UNKNOWN',
      phase: 'layout',
      path: `$.children.${item.id}.place.near`,
      message: `Near target "${near}" has no resolved frame.`,
      ref: item.id,
    }));
    return undefined;
  }
  const probe = resolvePlacedFrame(item, content, blockHeight, scale, []);
  const gap = item.place?.inset ?? 12;
  const side = item.place?.side ?? 'auto';
  const candidates: Array<{ side: 'above' | 'below' | 'left' | 'right'; frame: SpatialFrame }> = [
    { side: 'above', frame: { x: target.x + (target.width - probe.width) / 2, y: target.y - probe.height - gap, width: probe.width, height: probe.height } },
    { side: 'below', frame: { x: target.x + (target.width - probe.width) / 2, y: target.y + target.height + gap, width: probe.width, height: probe.height } },
    { side: 'left', frame: { x: target.x - probe.width - gap, y: target.y + (target.height - probe.height) / 2, width: probe.width, height: probe.height } },
    { side: 'right', frame: { x: target.x + target.width + gap, y: target.y + (target.height - probe.height) / 2, width: probe.width, height: probe.height } },
  ];
  const order = side === 'auto'
    ? candidates
    : [...candidates.filter((candidate) => candidate.side === side), ...candidates.filter((candidate) => candidate.side !== side)];
  const occupied = Object.values(frames);
  const fitting = order.find((candidate) => frameInside(candidate.frame, content)
    && occupied.every((frame) => overlaps(candidate.frame, frame) === 0));
  if (fitting !== undefined) return fitting.frame;
  const best = [...order].sort((left, right) => {
    const leftOverlap = occupied.reduce((sum, frame) => sum + overlaps(left.frame, frame), 0);
    const rightOverlap = occupied.reduce((sum, frame) => sum + overlaps(right.frame, frame), 0);
    return leftOverlap - rightOverlap;
  })[0];
  if (best === undefined) return undefined;
  diagnostics.push(diagnostic({
    code: 'PLACEMENT_DEGRADED',
    phase: 'layout',
    path: `$.children.${item.id}.place.near`,
    message: `No overlap-free ${side} candidate for "${item.id}"; used the least-overlapping candidate.`,
    severity: 'warning',
    degraded: true,
    ref: item.id,
  }));
  const clamped: SpatialFrame = {
    x: Math.min(Math.max(best.frame.x, content.x), content.x + content.width - best.frame.width),
    y: Math.min(Math.max(best.frame.y, content.y), content.y + content.height - best.frame.height),
    width: best.frame.width,
    height: best.frame.height,
  };
  return clamped;
}

/**
 * Deterministic layout: content measurement first, then flow/overlay/free.
 * It owns every frame; no later stage guesses or repairs geometry.
 */
export function solveLayout(input: LayoutInput): Outcome<LayoutPlan> {
  const { spec, context, style } = input;
  const diagnostics: Diagnostic[] = [];
  const frames: Record<string, SpatialFrame> = {};
  const paths: LayoutPlan['paths'] = {};
  const viewport = viewportFrame(context);

  // Spacing tokens are container-level requests: resolve them once, then every
  // arithmetic site below reads a number.
  const padding = resolveSpacing(spec.layout.padding, style);
  const gap = resolveSpacing(spec.layout.gap, style);
  if (padding === undefined || gap === undefined) {
    const field = padding === undefined ? 'padding' : 'gap';
    const token = padding === undefined ? spec.layout.padding : spec.layout.gap;
    diagnostics.push(diagnostic({
      code: 'STYLE_TOKEN_UNAVAILABLE',
      phase: 'capability',
      path: '$.style',
      message: `Style "${style.ref.name}@${style.ref.version}" cannot resolve spacing token "${String(token)}".`,
      detail: `layout.${field} is a token but the style declares no spacing table.`,
    }));
    return { ok: false, errors: diagnostics, diagnostics };
  }

  const content = contentBox(spec, context, padding);
  const blockHeight = style.tokens.layout.blockHeight;
  const scale: ScaleContext = {
    ratios: style.tokens.layout.sizeScale,
    shortSide: Math.min(content.width, content.height),
  };

  if (content.width <= 0 || content.height <= 0) {
    diagnostics.push(diagnostic({
      code: 'LAYOUT_OVERFLOW',
      phase: 'layout',
      path: '$.layout.padding',
      message: 'Padding leaves no content box.',
    }));
    return { ok: false, errors: diagnostics, diagnostics };
  }

  const elementsById = new Map(spec.elements.map((element) => [element.id, element]));
  const instancesById = new Map(spec.instances.map((instance) => [instance.id, instance]));

  // Paths are self-positioned geometry: rough them, collect their bbox, and
  // keep their points node-local. They never enter flow.
  for (const element of spec.elements) {
    if (element.content?.type !== 'path') continue;
    const basePoints = element.content.points;
    const effects = style.effects.roughPath;
    const points = effects
      ? roughPolyline(basePoints, {
        seed: seedFrom(context.seed, element.id),
        amplitude: effects.amplitude,
        segments: effects.segments,
        bounds: viewport,
      })
      : basePoints;
    const bounds = frameFromPoints(points);
    const frame: SpatialFrame = {
      x: bounds.x,
      y: bounds.y,
      width: Math.max(1, bounds.width),
      height: Math.max(1, bounds.height),
    };
    frames[element.id] = frame;
    paths[element.id] = {
      points: points.map((point) => ({ x: point.x, y: point.y })),
      closed: element.content.closed,
      length: pathLength(points),
    };
    contains(frame, viewport, element.id, diagnostics);
  }

  // Build the ordered child list, excluding paths (already handled).
  const ordered: FlowItem[] = [];
  for (const id of spec.childOrder) {
    const element = elementsById.get(id);
    if (element !== undefined) {
      if (element.kind === 'path') continue;
      ordered.push(toFlowItem(element, context));
      continue;
    }
    const instance = instancesById.get(id);
    if (instance !== undefined) ordered.push(toInstanceItem(instance));
  }

  if (spec.layout.mode === 'grid') {
    solveGrid(ordered, content, gap, blockHeight, scale, frames, diagnostics);
  } else if (spec.layout.mode === 'free') {
    for (const item of ordered) {
      if (item.frame === undefined) {
        diagnostics.push(diagnostic({
          code: 'LAYOUT_FRAME_REQUIRED',
          phase: 'layout',
          path: `$.children.${item.id}.frame`,
          message: `free layout requires an explicit frame for "${item.id}".`,
          ref: item.id,
        }));
        continue;
      }
      frames[item.id] = { ...item.frame };
      reportTextOverflow(item, item.frame, diagnostics);
      contains(item.frame, viewport, item.id, diagnostics);
    }
  } else if (spec.layout.mode === 'overlay') {
    for (const item of ordered) {
      const box = item.place?.within !== undefined ? frames[item.place.within] : content;
      if (box === undefined) {
        diagnostics.push(diagnostic({
          code: 'PLACEMENT_REF_UNKNOWN',
          phase: 'layout',
          path: `$.children.${item.id}.place.within`,
          message: `Placement target "${item.place?.within ?? ''}" has no resolved frame.`,
          ref: item.id,
        }));
        continue;
      }
      const frame = item.place?.near !== undefined
        ? resolveNearOrPlacedFrame(item, content, frames, blockHeight, scale, diagnostics)
        : resolvePlacedFrame(item, box, blockHeight, scale, diagnostics);
      if (frame === undefined) continue;
      frames[item.id] = frame;
      contains(frame, viewport, item.id, diagnostics);
    }
  } else {
    // flow
    const flowing = ordered.filter((item) => item.place === undefined);
    const placed = ordered.filter((item) => item.place !== undefined);
    const row = (spec.layout.direction ?? 'column') === 'row';
    const mainAxis: 'width' | 'height' = row ? 'width' : 'height';
    const crossAxis: 'width' | 'height' = row ? 'height' : 'width';
    const availableMain = row ? content.width : content.height;
    const availableCross = row ? content.height : content.width;
    const align = spec.layout.align ?? 'start';
    const justify = spec.layout.justify ?? 'start';

    const mainPlans = flowing.map((item) => planAxis(item, mainAxis, true, blockHeight, align, scale));
    const allocation = allocateMain(mainPlans, availableMain, gap, justify, '$.children');
    diagnostics.push(...allocation.diagnostics);
    if (!hasErrors(allocation.diagnostics)) {
      flowing.forEach((item, index) => {
        const crossPlan = planAxis(item, crossAxis, false, blockHeight, align, scale);
        const crossSize = crossPlan.fixed
          ?? (crossPlan.fill ? availableCross : crossPlan.base ?? blockHeight);
        const mainSize = allocation.sizes[index] as number;
        const mainOffset = allocation.offsets[index] as number;
        let crossOffset = 0;
        if (!crossPlan.fill && align === 'center') crossOffset = (availableCross - crossSize) / 2;
        else if (!crossPlan.fill && align === 'end') crossOffset = availableCross - crossSize;
        const frame: SpatialFrame = row
          ? {
            x: content.x + mainOffset,
            y: content.y + crossOffset,
            width: Math.max(1, mainSize),
            height: Math.max(1, crossSize),
          }
          : {
            x: content.x + crossOffset,
            y: content.y + mainOffset,
            width: Math.max(1, crossSize),
            height: Math.max(1, mainSize),
          };
        frames[item.id] = frame;
        reportTextOverflow(item, frame, diagnostics);
        contains(frame, viewport, item.id, diagnostics);
      });
    }

    for (const item of placed) {
      const box = item.place?.within !== undefined ? frames[item.place.within] : content;
      if (box === undefined) {
        diagnostics.push(diagnostic({
          code: 'PLACEMENT_REF_UNKNOWN',
          phase: 'layout',
          path: `$.children.${item.id}.place.within`,
          message: `Placement target "${item.place?.within ?? ''}" has no resolved frame.`,
          ref: item.id,
        }));
        continue;
      }
      const frame = item.place?.near !== undefined
        ? resolveNearOrPlacedFrame(item, content, frames, blockHeight, scale, diagnostics)
        : resolvePlacedFrame(item, box, blockHeight, scale, diagnostics);
      if (frame === undefined) continue;
      frames[item.id] = frame;
      contains(frame, viewport, item.id, diagnostics);
    }
  }

  if (hasErrors(diagnostics)) {
    return { ok: false, errors: diagnostics.filter((item) => item.severity === 'error'), diagnostics };
  }
  return { ok: true, value: { contentBox: { ...content }, frames, paths }, diagnostics };
}
