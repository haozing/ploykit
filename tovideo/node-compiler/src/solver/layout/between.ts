import type { Diagnostic } from '../../contract/diagnostics.js';
import { diagnostic } from '../../contract/diagnostics.js';
import { sizeAxisIntent } from '../../contract/intent.js';
import type { SpatialFrame } from '../../contract/spatial.js';
import type { FlowDirection, SizeScale } from '../../contract/vocabulary.js';
import { SIZE_SCALES } from '../../contract/vocabulary.js';
import type { LayoutItem, ScaleContext } from './group.js';

const EPSILON = 1e-9;

function isScale(value: unknown): value is SizeScale {
  return typeof value === 'string' && (SIZE_SCALES as readonly string[]).includes(value);
}

function intrinsicOf(item: LayoutItem): { width?: number; height?: number } {
  if (item.text !== undefined) return { width: item.text.width, height: item.text.height };
  if (item.intrinsic !== undefined) return item.intrinsic;
  return {};
}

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

function anchorPosition(
  box: SpatialFrame,
  anchor: 'left' | 'right' | 'top' | 'bottom' | 'center',
  width: number,
  height: number,
): { x: number; y: number } {
  switch (anchor) {
    case 'left': return { x: box.x, y: box.y + (box.height - height) / 2 };
    case 'right': return { x: box.x + box.width - width, y: box.y + (box.height - height) / 2 };
    case 'top': return { x: box.x + (box.width - width) / 2, y: box.y };
    case 'bottom': return { x: box.x + (box.width - width) / 2, y: box.y + box.height - height };
    case 'center':
    default: return { x: box.x + (box.width - width) / 2, y: box.y + (box.height - height) / 2 };
  }
}

export interface BetweenFrameInput {
  item: LayoutItem;
  endpointFrames: readonly [SpatialFrame, SpatialFrame];
  /** Content box of the flow container the pair lives in. */
  containerBox: SpatialFrame;
  direction: FlowDirection;
  blockHeight: number;
  scale: ScaleContext;
  diagnostics: Diagnostic[];
}

/**
 * Resolves `place.between: [a, b]` against the allocated flow frames. The gap
 * is taken from the two endpoint frames, never re-derived from gap/justify, so
 * `justify: space-between` widens the placement box automatically.
 */
export function resolveBetweenFrame(input: BetweenFrameInput): SpatialFrame | undefined {
  const { item, endpointFrames, containerBox, direction, blockHeight, scale, diagnostics } = input;
  const row = direction === 'row';
  const mainStart = (frame: SpatialFrame): number => (row ? frame.x : frame.y);
  const mainEnd = (frame: SpatialFrame): number => (row ? frame.x + frame.width : frame.y + frame.height);

  const [rawFirst, rawSecond] = endpointFrames;
  const [first, second] = mainStart(rawFirst) <= mainStart(rawSecond)
    ? [rawFirst, rawSecond]
    : [rawSecond, rawFirst];
  const gapStart = mainEnd(first);
  const gapLength = mainStart(second) - gapStart;
  const inset = item.place?.inset ?? 0;
  const gapMain = gapLength - inset * 2;
  const crossExtent = (row ? containerBox.height : containerBox.width) - inset * 2;
  const path = `$.children.${item.id}.place.between`;

  if (gapLength <= EPSILON || gapMain <= EPSILON || crossExtent <= EPSILON) {
    diagnostics.push(diagnostic({
      code: 'PLACE_BETWEEN_NO_GAP',
      phase: 'layout',
      path,
      message: `No usable gap is available for the between placement of "${item.id}".`,
      detail: `Gap ${gapLength}px, inset ${inset}px.`,
      ref: item.id,
    }));
    return undefined;
  }

  const gapBox: SpatialFrame = row
    ? { x: gapStart + inset, y: containerBox.y + inset, width: gapMain, height: crossExtent }
    : { x: containerBox.x + inset, y: gapStart + inset, width: crossExtent, height: gapMain };

  // Validation restricts between to center/start/end; start/end are not part of
  // the general PlacementAnchor union, so widen the value for this switch.
  const at = (item.place?.at ?? 'center') as string;
  const anchor: 'left' | 'right' | 'top' | 'bottom' | 'center' = row
    ? (at === 'start' ? 'left' : at === 'end' ? 'right' : 'center')
    : (at === 'start' ? 'top' : at === 'end' ? 'bottom' : 'center');

  const widthIntent = sizeAxisIntent(item.size, 'width');
  const heightIntent = sizeAxisIntent(item.size, 'height');
  const mainIntent = row ? widthIntent : heightIntent;
  const crossIntent = row ? heightIntent : widthIntent;
  const mainKey: 'width' | 'height' = row ? 'width' : 'height';
  const crossKey: 'width' | 'height' = row ? 'height' : 'width';
  const intrinsic = intrinsicOf(item);
  const scaledMain = scaledSize(item, mainKey, scale);
  const scaledCross = scaledSize(item, crossKey, scale);
  const maxCross = row ? gapBox.height : gapBox.width;

  let requestedMain: number;
  if (scaledMain !== undefined) requestedMain = scaledMain.size;
  else if (typeof mainIntent === 'number') requestedMain = mainIntent;
  else if (mainIntent === 'fill') requestedMain = gapMain;
  else requestedMain = intrinsic[mainKey] ?? blockHeight;

  if (requestedMain > gapMain + EPSILON) {
    diagnostics.push(diagnostic({
      code: 'PLACE_BETWEEN_OVERFLOW',
      phase: 'layout',
      path,
      message: `"${item.id}" needs ${requestedMain}px on the main axis but the gap is ${gapMain}px.`,
      detail: 'The between placement box is derived from the two endpoint frames.',
      ref: item.id,
    }));
    requestedMain = gapMain;
  }

  let requestedCross: number;
  if (scaledCross !== undefined) {
    requestedCross = Math.min(scaledCross.size, maxCross);
    if (scaledCross.size > maxCross + EPSILON) {
      diagnostics.push(diagnostic({
        code: 'SIZE_CLAMPED',
        phase: 'layout',
        path: `$.children.${item.id}`,
        message: `Size scale "${scaledCross.scale}" for "${item.id}" was clamped to its placement box.`,
        detail: `Requested ${scaledCross.size}px on ${crossKey}, available ${maxCross}px.`,
        severity: 'warning',
        degraded: true,
        ref: item.id,
      }));
    }
  } else if (typeof crossIntent === 'number') requestedCross = crossIntent;
  else if (crossIntent === 'fill') requestedCross = maxCross;
  else requestedCross = Math.min(intrinsic[crossKey] ?? blockHeight, maxCross);

  const main = Math.max(1, requestedMain);
  const cross = Math.max(1, requestedCross);
  const width = row ? main : cross;
  const height = row ? cross : main;
  const position = anchorPosition(gapBox, anchor, width, height);
  const offset = item.place?.offset ?? {};
  return {
    x: position.x + (offset.x ?? 0),
    y: position.y + (offset.y ?? 0),
    width,
    height,
  };
}
