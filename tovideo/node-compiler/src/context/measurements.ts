import type { NodeContext } from '../contract/context.js';
import type { Diagnostic, Outcome } from '../contract/diagnostics.js';
import { diagnostic } from '../contract/diagnostics.js';
import type { SizeAxisIntent, SizeIntent } from '../contract/intent.js';
import { sizeAxisIntent } from '../contract/intent.js';
import type {
  MeasurementProviderIdentity,
  MeasurementRequest,
  MeasurementSnapshot,
  TextAlign,
  TextMeasureRequest,
} from '../contract/measurements.js';
import { measurementContextKey } from '../contract/measurements.js';
import type { SpecElement, SpecGroup, NodeSpec } from '../contract/node.js';
import { SIZE_SCALES } from '../contract/vocabulary.js';
import { array, number, object, record, string, validateWith, type Schema } from '../contract/schema.js';
import type { ExpandedStyle } from '../contract/style.js';
import { lookupSpacing } from '../contract/style.js';
import type { MeasurementProvider } from '../spi/measurements.js';
import { labelTextRequests } from './label-requests.js';
import { readProviderOutcome } from './provider-outcome.js';

const measuredTextSchema = object({
  text: string(),
  width: number({ min: 0 }),
  height: number({ min: 0 }),
  lines: array(object({ text: string(), width: number({ min: 0 }) })),
  fontSize: number({ positive: true }),
  fontFamily: string({ nonEmpty: true }),
  lineHeight: number({ positive: true }),
  // Optional so snapshots persisted before the natural-width contract still
  // validate; the solver never reads them, only template feedback does.
  naturalWidth: number({ min: 0 }),
  wrapSlack: number({ min: 0 }),
  widestCharWidth: number({ min: 0 }),
}, { optional: ['naturalWidth', 'wrapSlack', 'widestCharWidth'] });

const measurementIdentitySchema = object({
  id: string({ nonEmpty: true }),
  version: string({ nonEmpty: true }),
  fontFingerprint: string({ nonEmpty: true }),
}) as unknown as Schema<MeasurementProviderIdentity>;

const measurementSnapshotSchema = object({
  hash: string({ nonEmpty: true }),
  contextHash: string({ nonEmpty: true }),
  viewport: object({ width: number({ positive: true }), height: number({ positive: true }) }),
  texts: record(measuredTextSchema),
  provider: measurementIdentitySchema,
}) as unknown as Schema<MeasurementSnapshot>;

/**
 * Reads the provider's declared identity defensively: a throwing or malformed
 * identity is a provider error, never a TypeError escaping compile().
 */
export function readMeasurementIdentity(provider: MeasurementProvider): Outcome<MeasurementProviderIdentity> {
  let raw: unknown;
  try {
    raw = provider.identity();
  } catch (error) {
    const failure = diagnostic({
      code: 'MEASUREMENT_PROVIDER_INVALID',
      phase: 'context',
      path: '$.measurements.provider',
      message: 'Measurement provider identity() failed.',
      detail: error instanceof Error ? error.message : String(error),
    });
    return { ok: false, errors: [failure], diagnostics: [failure] };
  }
  const parsed = validateWith(measurementIdentitySchema, raw, {
    phase: 'context',
    code: 'MEASUREMENT_PROVIDER_INVALID',
  });
  if (parsed.value === undefined) {
    return { ok: false, errors: parsed.diagnostics, diagnostics: parsed.diagnostics };
  }
  return { ok: true, value: parsed.value, diagnostics: [] };
}

export interface EffectiveTextStyle {
  fontSize: number;
  fontFamily: string;
  lineHeight: number;
  align: TextAlign;
}

/** Semantic typography role resolved by the style profile. */
export function effectiveTextStyle(element: SpecElement, style: ExpandedStyle): EffectiveTextStyle {
  const role = style.tokens.textStyles[element.style.textStyle ?? 'body'];
  return {
    fontSize: role.fontSize,
    fontFamily: style.tokens.fonts[role.font],
    lineHeight: role.lineHeight,
    align: element.style.align ?? 'left',
  };
}

function explicitAxis(size: SizeIntent, axis: 'width' | 'height'): number | undefined {
  if (typeof size === 'number') return size;
  if (typeof size !== 'object') return undefined;
  const value: SizeAxisIntent | undefined = size[axis];
  return typeof value === 'number' ? value : undefined;
}

function isScale(value: unknown): value is (typeof SIZE_SCALES)[number] {
  return typeof value === 'string' && (SIZE_SCALES as readonly string[]).includes(value);
}

/** Root padding after token resolution; preflight rejects missing tables. */
function rootPadding(spec: NodeSpec, style: ExpandedStyle): number {
  return lookupSpacing(spec.layout.padding, style) ?? 0;
}

function rootContentWidth(spec: NodeSpec, style: ExpandedStyle, viewport: { width: number }): number {
  return Math.max(1, viewport.width - 2 * rootPadding(spec, style));
}

function rootShortSide(spec: NodeSpec, style: ExpandedStyle, viewport: { width: number; height: number }): number {
  return Math.min(
    viewport.width - 2 * rootPadding(spec, style),
    viewport.height - 2 * rootPadding(spec, style),
  );
}

/** Group ancestors from the outermost container to the given group. */
function groupChain(spec: NodeSpec, groupId: string): SpecGroup[] {
  const ids: string[] = [];
  let current: string | null = groupId;
  // parentOf is acyclic by construction; the bound keeps a corrupt spec from
  // looping during a first-pass estimate.
  for (let guard = 0; current !== null && guard < 64; guard += 1) {
    ids.unshift(current);
    current = spec.parentOf[current] ?? null;
  }
  const groups: SpecGroup[] = [];
  for (const id of ids) {
    const group = spec.groups.find((item) => item.id === id);
    if (group !== undefined) groups.push(group);
  }
  return groups;
}

/**
 * Anticipated content width inside a group: walk `parentOf`, subtract each
 * group's padding and honor explicit widths. This is only the first pass;
 * layout-driven refinement re-measures text whose final slot is narrower.
 */
function groupContentWidth(
  groupId: string,
  spec: NodeSpec,
  style: ExpandedStyle,
  viewport: { width: number; height: number },
): number {
  let width = rootContentWidth(spec, style, viewport);
  const shortSide = rootShortSide(spec, style, viewport);
  for (const group of groupChain(spec, groupId)) {
    const padding = lookupSpacing(group.layout.padding, style) ?? 0;
    // In the free escape hatch a group carries an absolute frame, so its
    // content width is known exactly regardless of its ancestors.
    if (group.frame !== undefined) {
      width = Math.max(1, group.frame.width - padding * 2);
      continue;
    }
    const intent = sizeAxisIntent(group.size, 'width');
    if (typeof intent === 'number') {
      width = intent - padding * 2;
    } else if (isScale(intent)) {
      width = shortSide * style.tokens.layout.sizeScale[intent] - padding * 2;
    } else {
      width -= padding * 2;
    }
    width = Math.max(1, width);
  }
  return Math.max(1, width);
}

function owningGroupId(spec: NodeSpec, childId: string): string | null {
  const parent = spec.parentOf[childId];
  return parent === undefined || parent === null ? null : parent;
}

/**
 * Anticipates the width of a placement container before layout runs. Boxes do
 * not depend on text measurement, so this is exact for rect/ellipse/instance
 * containers and only an estimate for text containers (which are not sensible
 * placement targets). Inside a group, fill/auto containers inherit the group's
 * anticipated content width.
 */
function anticipatedContainerWidth(
  containerId: string,
  spec: NodeSpec,
  style: ExpandedStyle,
  viewport: { width: number; height: number },
): number | undefined {
  const element = spec.elements.find((item) => item.id === containerId);
  const instance = spec.instances.find((item) => item.id === containerId);
  const size = element?.size ?? instance?.size;
  const explicitFrame = element?.frame ?? instance?.frame;
  if (size === undefined) {
    return explicitFrame?.width;
  }
  const contentWidth = rootContentWidth(spec, style, viewport);
  const owner = owningGroupId(spec, containerId);
  const fallbackWidth = owner !== null ? groupContentWidth(owner, spec, style, viewport) : contentWidth;
  const width = sizeAxisIntent(size, 'width');
  if (typeof width === 'number') return width;
  if (isScale(width)) {
    return Math.max(1, rootShortSide(spec, style, viewport) * style.tokens.layout.sizeScale[width]);
  }
  if (width === 'fill') return fallbackWidth;
  if (explicitFrame !== undefined) return explicitFrame.width;
  if (owner !== null) return fallbackWidth;
  if (spec.layout.mode === 'flow'
    && (spec.layout.direction ?? 'column') === 'column'
    && (spec.layout.align ?? 'stretch') === 'stretch') {
    return contentWidth;
  }
  return style.tokens.layout.blockHeight;
}

function scaledWidth(
  element: SpecElement,
  spec: NodeSpec,
  style: ExpandedStyle,
  viewport: { width: number; height: number },
): number | undefined {
  const intent = sizeAxisIntent(element.size, 'width');
  if (!isScale(intent)) return undefined;
  return Math.max(1, rootShortSide(spec, style, viewport) * style.tokens.layout.sizeScale[intent]);
}

function textMaxWidth(
  element: SpecElement,
  spec: NodeSpec,
  style: ExpandedStyle,
  viewport: { width: number; height: number },
): number {
  const explicit = explicitAxis(element.size, 'width');
  if (explicit !== undefined) return explicit;
  if (element.frame !== undefined) return element.frame.width;
  // A scale is a requested wrap width; a narrower placement box still wins
  // later through layout-driven refinement.
  const scaled = scaledWidth(element, spec, style, viewport);
  if (scaled !== undefined) return scaled;

  const inset = element.place?.inset ?? 0;
  const owner = owningGroupId(spec, element.id);
  if (owner !== null) {
    const groupWidth = groupContentWidth(owner, spec, style, viewport);
    const within = element.place?.within;
    if (within !== undefined) {
      const container = anticipatedContainerWidth(within, spec, style, viewport);
      return Math.max(1, (container ?? groupWidth) - inset * 2);
    }
    return Math.max(1, groupWidth - inset * 2);
  }

  const within = element.place?.within;
  if (within !== undefined) {
    const container = anticipatedContainerWidth(within, spec, style, viewport);
    if (container !== undefined) {
      return Math.max(1, container - inset * 2);
    }
  }
  return rootContentWidth(spec, style, viewport);
}

/**
 * Explicit per-element wrap widths. The layout stage uses these on its second
 * pass, once every text has a final container width.
 */
export type TextWidthOverrides = Readonly<Record<string, number>>;

/**
 * Text wraps at an explicit width, otherwise at the root content box. These
 * widths are only the first pass: once layout resolves every frame, text whose
 * final slot is narrower is re-measured at that slot (`solveLayoutWithRefinement`)
 * instead of being drawn over its frame.
 */
export function buildTextRequests(
  spec: NodeSpec,
  style: ExpandedStyle,
  viewport: { width: number; height: number },
  maxWidthOverrides: TextWidthOverrides = {},
): TextMeasureRequest[] {
  const requests: TextMeasureRequest[] = [];
  for (const element of spec.elements) {
    if (element.content?.type !== 'text') continue;
    const effective = effectiveTextStyle(element, style);
    const override = maxWidthOverrides[element.id];
    requests.push({
      elementId: element.id,
      text: element.content.text,
      fontSize: effective.fontSize,
      fontFamily: effective.fontFamily,
      lineHeight: effective.lineHeight,
      maxWidth: override !== undefined
        ? Math.max(1, override)
        : textMaxWidth(element, spec, style, viewport),
      align: effective.align,
    });
  }
  // Relation labels share the element-id measurement namespace via the
  // reserved `@label:<relationId>` keys.
  requests.push(...labelTextRequests(spec, style, viewport));
  return requests;
}

export function buildMeasurementRequest(
  spec: NodeSpec,
  style: ExpandedStyle,
  context: NodeContext,
  maxWidthOverrides: TextWidthOverrides = {},
): MeasurementRequest {
  return {
    viewport: { ...context.viewport },
    frameRate: { ...context.frameRate },
    styleRef: { ...spec.style },
    texts: buildTextRequests(spec, style, context.viewport, maxWidthOverrides),
  };
}

export async function measureTexts(
  provider: MeasurementProvider,
  request: MeasurementRequest,
): Promise<Outcome<MeasurementSnapshot>> {
  let raw: unknown;
  try {
    raw = await provider.measure(request);
  } catch (error) {
    return {
      ok: false,
      errors: [diagnostic({
        code: 'MEASUREMENT_PROVIDER_FAILED',
        phase: 'context',
        path: '$.measurements',
        message: 'Text measurement failed.',
        detail: error instanceof Error ? error.message : String(error),
      })],
      diagnostics: [],
    };
  }
  return readProviderOutcome(raw, {
    schema: measurementSnapshotSchema,
    invalidCode: 'MEASUREMENT_PROVIDER_FAILED',
    snapshotCode: 'MEASUREMENT_SNAPSHOT_INVALID',
    path: '$.measurements',
  });
}

/**
 * A snapshot is only usable if it was produced for this exact request:
 * viewport, frame rate, style reference, per-element typography and text.
 * Anything else would let the solver read moving (or fabricated) state.
 */
export function verifyMeasurementSnapshot(
  snapshot: MeasurementSnapshot,
  request: MeasurementRequest,
  identity: MeasurementProviderIdentity,
): Diagnostic[] {
  const diagnostics: Diagnostic[] = [];
  if (snapshot.provider.id !== identity.id
    || snapshot.provider.version !== identity.version
    || snapshot.provider.fontFingerprint !== identity.fontFingerprint) {
    diagnostics.push(diagnostic({
      code: 'MEASUREMENT_IDENTITY_MISMATCH',
      phase: 'context',
      path: '$.measurements.provider',
      message: 'Measurement snapshot was produced by a different provider or font set.',
      detail: `Declared: ${identity.id}@${identity.version} (${identity.fontFingerprint}); snapshot: ${snapshot.provider.id}@${snapshot.provider.version} (${snapshot.provider.fontFingerprint}).`,
    }));
  }
  if (snapshot.viewport.width !== request.viewport.width || snapshot.viewport.height !== request.viewport.height) {
    diagnostics.push(diagnostic({
      code: 'MEASUREMENT_CONTEXT_MISMATCH',
      phase: 'context',
      path: '$.measurements.viewport',
      message: 'Measurement snapshot was produced for a different viewport.',
    }));
  }
  const expectedContextHash = measurementContextKey(request);
  if (snapshot.contextHash !== expectedContextHash) {
    diagnostics.push(diagnostic({
      code: 'MEASUREMENT_CONTEXT_MISMATCH',
      phase: 'context',
      path: '$.measurements.contextHash',
      message: 'Measurement snapshot context does not match this request.',
      detail: 'The snapshot was produced for a different viewport, frame rate, style or typography request.',
    }));
  }
  if (snapshot.hash.length === 0 || snapshot.contextHash.length === 0) {
    diagnostics.push(diagnostic({
      code: 'MEASUREMENT_SNAPSHOT_INVALID',
      phase: 'context',
      path: '$.measurements.hash',
      message: 'Measurement snapshot is missing its content or context hash.',
    }));
  }
  for (const item of request.texts) {
    const measured = snapshot.texts[item.elementId];
    if (!measured) {
      diagnostics.push(diagnostic({
        code: 'MEASUREMENT_MISSING',
        phase: 'context',
        path: `$.measurements.texts.${item.elementId}`,
        message: `No measurement was returned for element "${item.elementId}".`,
        ref: item.elementId,
      }));
      continue;
    }
    if (measured.text !== item.text) {
      diagnostics.push(diagnostic({
        code: 'MEASUREMENT_STALE',
        phase: 'context',
        path: `$.measurements.texts.${item.elementId}`,
        message: `Measurement for "${item.elementId}" does not match the requested text.`,
        ref: item.elementId,
      }));
    }
    const mismatched: string[] = [];
    if (measured.text !== item.text) mismatched.push('text');
    if (measured.fontSize !== item.fontSize) mismatched.push('fontSize');
    if (measured.fontFamily !== item.fontFamily) mismatched.push('fontFamily');
    if (measured.lineHeight !== item.lineHeight) mismatched.push('lineHeight');
    if (mismatched.length > 0) {
      diagnostics.push(diagnostic({
        code: 'MEASUREMENT_METRICS_MISMATCH',
        phase: 'context',
        path: `$.measurements.texts.${item.elementId}`,
        message: `Measurement for "${item.elementId}" was produced with different text or font metrics.`,
        detail: `Mismatched fields: ${mismatched.join(', ')}.`,
        ref: item.elementId,
      }));
    }
  }
  return diagnostics;
}
