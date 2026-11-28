import type {
  DiagnosticPhase,
  DiagnosticSeverity,
  NodeCompiler,
  NodeContext,
  NodeIntent,
} from 'semantic-node-compiler';

/** Mode A is deliberately coarse: three verdicts, nothing finer. */
export type ReviewStatus = 'PASS' | 'WARN' | 'FAIL';

/** Optional viewport-aware safe-zone policy. */
export type SafeZone = 'none' | 'tiktok';

/** Text measurement backend used for the preview compile. */
export type MeasurementMode = 'fake' | 'resvg';

export interface ReviewInput {
  intent: NodeIntent;
  context?: Partial<NodeContext>;
  safeZone?: SafeZone;
  /** Contact-sheet columns. Default 3 (or fewer when there are fewer frames). */
  columns?: number;
  /** Where `contact-sheet.png`, `motion-strip.png` and `review.json` are written. */
  outDir?: string;
  /**
   * Optional preconfigured compiler, e.g. one built from composed extension
   * packs. Defaults to the core default registries.
   */
  compiler?: NodeCompiler;
  /**
   * Measurement backend. Default `resvg`: real ink widths, so overflow checks
   * are trustworthy. `fake` is faster and only for tests.
   */
  measurement?: MeasurementMode;
  /**
   * Optional image resolver: asset id -> data URI or local URL. When omitted,
   * images render as labelled placeholders.
   */
  resolveAsset?: (assetId: string) => string | undefined;
}

export type ReviewCheckId =
  | 'compile'
  | 'overflow'
  | 'text-overlap'
  | 'safe-zone'
  | 'contrast'
  | 'intent-coverage'
  | 'render';

/** A compiler diagnostic, reduced to what an authoring review may reveal. */
export interface ReviewDiagnostic {
  code: string;
  phase: DiagnosticPhase;
  severity: DiagnosticSeverity;
  message: string;
}

export interface ReviewCheck {
  id: ReviewCheckId;
  status: ReviewStatus;
  /** Exactly one sentence; no coordinates and no tuning instructions. */
  message: string;
}

export interface ReviewedFrame {
  label: string;
  frame: number;
}

export interface ReviewImages {
  contactSheet?: string;
  motionStrip?: string;
}

/**
 * Coarse, non-spatial description of the observed Node Artifact. Viewport is a
 * string on purpose: review output must not look like a coordinate dump.
 */
export interface ArtifactSummary {
  nodeId: string;
  viewport: string;
  frameRate: string;
  frameCount: number;
  /** Number of artifacts in the bundle (root + descendants). */
  artifactCount: number;
  /** Elements across the whole bundle. */
  elementCount: number;
  /** Elements in the root artifact only. */
  rootElementCount: number;
  /** Relations across the whole bundle. */
  relationCount: number;
  /** Instances across the whole bundle. */
  instanceCount: number;
  /** Which measurement provider produced the preview metrics. */
  measurement: { id: string; version: string } | null;
  events: string[];
  style: {
    name: string | null;
    version: string | null;
    background: string | null;
  };
  diagnostics: {
    errors: number;
    warnings: number;
    info: number;
  };
}

export interface ReviewResult {
  summary: ReviewStatus;
  diagnostics: ReviewDiagnostic[];
  checks: ReviewCheck[];
  frames: ReviewedFrame[];
  images: ReviewImages;
  artifactSummary: ArtifactSummary;
}
