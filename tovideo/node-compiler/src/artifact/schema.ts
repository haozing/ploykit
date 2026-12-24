import {
  ALIGNS,
  CAPABILITIES,
  CROSSING_POLICIES,
  DIAGNOSTIC_PHASES,
  DIAGNOSTIC_SEVERITIES,
  ELEMENT_KINDS,
  ELEMENT_ROLES,
  FITS,
  LINE_BOIL_ALGORITHMS,
  MARKER_MODES,
  MOTION_TEXTURES,
  MOTION_TRACK_EASINGS,
  STROKE_PATTERNS,
  STROKE_STYLES,
  TEXTURE_STYLES,
  TEXT_STYLES,
} from '../contract/vocabulary.js';
import type { DiagnosticPhase } from '../contract/diagnostics.js';
import {
  array,
  boolean,
  discriminatedUnion,
  literal,
  number,
  object,
  record,
  string,
  validateWith,
  type Schema,
} from '../contract/schema.js';
import type { NodeArtifact } from '../contract/artifact.js';
const nonNegative = (): Schema<number> => number({ min: 0 });
const positive = (): Schema<number> => number({ positive: true });
const safeNonNegative = (): Schema<number> => number({ safeInteger: true, min: 0 });

const pointSchema = object({ x: number(), y: number() });
const frameSchema = object({ x: number(), y: number(), width: positive(), height: positive() });
const looseFrameSchema = object({ x: number(), y: number(), width: nonNegative(), height: nonNegative() });
const windowSchema = object({ start: safeNonNegative(), end: safeNonNegative() });
const rationalSchema = object({ numerator: number({ safeInteger: true, positive: true }), denominator: number({ safeInteger: true, positive: true }) });

const capabilitySchema = string({ values: CAPABILITIES });
const capabilitySetSchema = object({
  required: array(capabilitySchema),
  optional: array(capabilitySchema),
});

const diagnosticSchema = object({
  code: string({ nonEmpty: true }),
  phase: string({ values: DIAGNOSTIC_PHASES }),
  severity: string({ values: DIAGNOSTIC_SEVERITIES }),
  path: string({ nonEmpty: true }),
  ref: string({ nonEmpty: true }),
  message: string(),
  detail: string(),
  degraded: boolean(),
}, { optional: ['ref', 'detail', 'degraded'] });

const elementStyleSchema = object({
  fill: string(),
  stroke: string(),
  strokeWidth: number({ positive: true }),
  radius: number({ min: 0 }),
  fontSize: number({ positive: true }),
  fontFamily: string(),
  lineHeight: number({ positive: true }),
  align: string({ values: ALIGNS }),
}, { optional: ['fill', 'stroke', 'strokeWidth', 'radius', 'fontSize', 'fontFamily', 'lineHeight', 'align'] });

const mediaMetadataSchema = object({
  durationSeconds: rationalSchema,
  sourceFrameRate: rationalSchema,
  hasAudio: boolean(),
}, { optional: ['sourceFrameRate'] });

const resolvedContentSchema = discriminatedUnion('type', {
  text: object({
    type: literal('text'),
    text: string(),
    lines: array(object({ text: string(), width: nonNegative() })),
    fontSize: positive(),
    fontFamily: string({ nonEmpty: true }),
    lineHeight: positive(),
    align: string({ values: ALIGNS }),
  }),
  image: object({
    type: literal('image'),
    assetId: string({ nonEmpty: true }),
    fit: string({ values: FITS }),
    intrinsic: object({ width: positive(), height: positive() }),
  }),
  video: object({
    type: literal('video'),
    assetId: string({ nonEmpty: true }),
    fit: string({ values: FITS }),
    intrinsic: object({ width: positive(), height: positive() }),
    media: mediaMetadataSchema,
  }),
  shape: object({
    type: literal('shape'),
    shape: string({ nonEmpty: true }),
    version: string({ nonEmpty: true }),
    paths: array(object({
      points: array(pointSchema, { minLength: 2 }),
      closed: boolean(),
    }), { minLength: 1 }),
    anchors: record(pointSchema),
  }),
  path: object({
    type: literal('path'),
    points: array(pointSchema, { minLength: 2 }),
    closed: boolean(),
    length: nonNegative(),
  }),
});

const elementSchema = object({
  id: string({ nonEmpty: true }),
  kind: string({ values: ELEMENT_KINDS }),
  role: string({ values: ELEMENT_ROLES }),
  frame: frameSchema,
  style: elementStyleSchema,
  content: resolvedContentSchema,
}, { optional: ['content'] });

const relationLabelSchema = object({
  text: string({ nonEmpty: true }),
  lines: array(object({ text: string(), width: nonNegative() })),
  fontSize: positive(),
  fontFamily: string({ nonEmpty: true }),
  lineHeight: positive(),
  align: string({ values: ALIGNS }),
  fill: string({
    pattern: /^#[0-9a-fA-F]{6}$/u,
    patternMessage: 'label fill must be a #rrggbb literal.',
  }),
  frame: frameSchema,
  anchorLength: nonNegative(),
});

const relationPathPartSchema = object({
  type: literal('path'),
  id: string({ nonEmpty: true }),
  role: string({ values: ['connector', 'leader'] }),
  path: object({ points: array(pointSchema, { minLength: 2 }), closed: boolean() }, { optional: ['closed'] }),
});

const relationRegionPartSchema = object({
  type: literal('region'),
  id: string({ nonEmpty: true }),
  frame: frameSchema,
  shape: string({ values: ['rect', 'ellipse'] }),
  role: string({ values: ['highlight', 'bracket'] }),
});

const relationTextPartSchema = object({
  type: literal('text'),
  id: string({ nonEmpty: true }),
  frame: frameSchema,
  text: string({ nonEmpty: true }),
  textStyle: string({ values: TEXT_STYLES }),
});

const relationPartSchema = discriminatedUnion('type', {
  path: relationPathPartSchema,
  region: relationRegionPartSchema,
  text: relationTextPartSchema,
});

const relationSchema = object({
  id: string({ nonEmpty: true }),
  kind: literal('connector'),
  from: object({ ref: string({ nonEmpty: true }), anchor: string({ values: ['left', 'right', 'top', 'bottom', 'auto'] }) }),
  to: object({ ref: string({ nonEmpty: true }), anchor: string({ values: ['left', 'right', 'top', 'bottom', 'auto'] }) }),
  path: object({ points: array(pointSchema, { minLength: 2 }) }),
  parts: array(relationPartSchema, { minLength: 1 }),
  length: nonNegative(),
  bbox: looseFrameSchema,
  style: object({ stroke: string({ nonEmpty: true }), strokeWidth: positive() }),
  strokePattern: string({ values: STROKE_PATTERNS }),
  markerEnd: string({ values: MARKER_MODES }),
  crossing: string({ values: CROSSING_POLICIES }),
  label: relationLabelSchema,
  degraded: boolean(),
}, { optional: ['degraded', 'label', 'parts'] });

const boundarySchema = object({
  bounds: looseFrameSchema,
  frameDomain: object({ frameRate: rationalSchema, frameCount: number({ safeInteger: true, positive: true }) }),
  anchors: record(pointSchema),
  events: record(windowSchema),
  capabilities: capabilitySetSchema,
});

const boundaryHashSchema = string({
  pattern: /^[0-9a-f]{64}$/u,
  patternMessage: 'boundaryHash must be a 64-character lowercase sha256 hex string.',
});

const sceneInstanceSchema = object({
  id: string({ nonEmpty: true }),
  definition: object({ name: string({ nonEmpty: true }), version: string({ nonEmpty: true }) }),
  frame: frameSchema,
  frameOffset: safeNonNegative(),
  boundary: boundarySchema,
  boundaryHash: boundaryHashSchema,
});

const styleRecipeSchema = object({
  stroke: string({ values: STROKE_STYLES }),
  texture: string({ values: TEXTURE_STYLES }),
  motionTexture: string({ values: MOTION_TEXTURES }),
  seed: number({ safeInteger: true }),
  background: string({
    pattern: /^#[0-9a-fA-F]{6}$/u,
    patternMessage: 'background must be a #rrggbb literal.',
  }),
  roughPath: object({ amplitude: nonNegative(), segments: number({ safeInteger: true, min: 1 }) }),
  lineBoil: object({
    algorithm: string({ values: LINE_BOIL_ALGORITHMS }),
    amplitude: nonNegative(),
    cadence: number({ safeInteger: true, min: 1 }),
  }),
}, { optional: ['roughPath', 'lineBoil'] });

const sceneSchema = object({
  viewport: object({ width: positive(), height: positive() }),
  bounds: looseFrameSchema,
  elements: array(elementSchema),
  relations: array(relationSchema),
  instances: array(sceneInstanceSchema),
  obstacles: array(looseFrameSchema),
  motionEnvelope: looseFrameSchema,
  style: styleRecipeSchema,
});

const temporalSchema = object({
  frameRate: rationalSchema,
  frameCount: number({ safeInteger: true, positive: true }),
  windows: record(windowSchema),
  instants: record(safeNonNegative()),
});

const motionTrackSchema = object({
  target: string({ nonEmpty: true }),
  keys: array(object({ frame: safeNonNegative(), value: number() }), { minLength: 1 }),
  before: literal('hold'),
  after: literal('hold'),
  easing: string({ values: MOTION_TRACK_EASINGS }),
});

const motionSchema = object({
  frameCount: number({ safeInteger: true, positive: true }),
  tracks: array(motionTrackSchema),
});

const assetRefSchema = object({
  assetId: string({ nonEmpty: true }),
  mimeType: string({ nonEmpty: true }),
  hash: string({ nonEmpty: true }),
  intrinsicSize: object({ width: positive(), height: positive() }),
  media: mediaMetadataSchema,
}, { optional: ['intrinsicSize', 'media'] });

const measurementIdentitySchema = object({
  id: string({ nonEmpty: true }),
  version: string({ nonEmpty: true }),
  fontFingerprint: string({ nonEmpty: true }),
});

const provenanceSchema = object({
  intentSpecVersion: string({ nonEmpty: true }),
  nodeDefinitionVersions: record(string({ nonEmpty: true })),
  algorithmSetVersion: string({ nonEmpty: true }),
  layoutVersion: string({ nonEmpty: true }),
  shapeDefinitionVersions: record(string({ nonEmpty: true })),
  styleVersion: string({ nonEmpty: true }),
  contextHash: string({ nonEmpty: true }),
  assetSnapshotHash: string({ nonEmpty: true }),
  measurement: measurementIdentitySchema,
});

/**
 * The complete Node Artifact ABI. Strict at every level: unknown fields are
 * rejected, top-level `children` is unknown here (a leaf never embeds child
 * artifacts), and every numeric domain is explicit.
 */
export const artifactSchema: Schema<NodeArtifact> = object({
  protocolVersion: string({ nonEmpty: true }),
  nodeId: string({ nonEmpty: true }),
  scene: sceneSchema,
  temporal: temporalSchema,
  motion: motionSchema,
  boundary: boundarySchema,
  assets: array(assetRefSchema),
  requirements: array(capabilitySchema),
  diagnostics: array(diagnosticSchema),
  provenance: provenanceSchema,
}) as unknown as Schema<NodeArtifact>;

export interface ArtifactParseResult {
  value?: NodeArtifact;
  diagnostics: ReturnType<typeof validateWith<NodeArtifact>>['diagnostics'];
}

export function parseArtifactValue(value: unknown, phase: DiagnosticPhase = 'boundary'): ArtifactParseResult {
  return validateWith(artifactSchema, value, { phase, code: 'ARTIFACT_INVALID' });
}
