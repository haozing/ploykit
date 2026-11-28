import { createHash } from 'node:crypto';

import type { AssetRef, MediaMetadata, PreparedAsset, PreparedAssetSnapshot } from '../contract/assets.js';
import type { Capability, CapabilitySet } from '../contract/capabilities.js';
import { capabilitySet, missingCapabilities } from '../contract/capabilities.js';
import { diagnostic, type Outcome } from '../contract/diagnostics.js';
import { stableStringify } from '../contract/json.js';
import type {
  MeasurementProviderIdentity,
  MeasurementRequest,
  MeasurementSnapshot,
  MeasuredText,
  TextLine,
} from '../contract/measurements.js';
import { measurementContextKey } from '../contract/measurements.js';
import type { MotionTrack } from '../contract/motion.js';
import type { NodeArtifact } from '../contract/artifact.js';
import type { AssetProvider, AssetResolver } from './assets.js';
import type { AnimationBackend, AnimationSession, AnimationSessionInput } from './animation.js';
import type { RenderBackend, RenderInput, RenderResult } from './render.js';
import type { MeasurementProvider } from './measurements.js';

function sha256(value: unknown): string {
  const text = typeof value === 'string' ? value : stableStringify(value);
  return createHash('sha256').update(text, 'utf8').digest('hex');
}

/* ------------------------------------------------------------------ assets */

export interface FakeAssetDefinition {
  mimeType: string;
  intrinsicSize?: { width: number; height: number };
  media?: MediaMetadata;
  fail?: boolean;
}

export interface FakeAssetProviderOptions {
  assets?: Record<string, FakeAssetDefinition>;
}

export interface FakeAssetProvider extends AssetProvider {
  prepare(input: { assetIds: string[]; snapshotRef?: string }): Promise<Outcome<PreparedAssetSnapshot>>;
}

/**
 * Deterministic asset provider for contract tests and the demo. It models the
 * important part of the protocol: remote URLs are never trusted, failed assets
 * are reported rather than silently materialized, and concurrent prepares share
 * one snapshot.
 */
export function createFakeAssetProvider(options: FakeAssetProviderOptions = {}): FakeAssetProvider {
  const definitions = options.assets ?? {};
  const snapshots = new Map<string, PreparedAssetSnapshot>();
  const pending = new Map<string, Promise<Outcome<PreparedAssetSnapshot>>>();

  return {
    prepare(input) {
      const ids = [...new Set(input.assetIds)].sort();
      const cacheKey = `${input.snapshotRef ?? 'live'}:${ids.join(',')}`;
      const cached = snapshots.get(cacheKey);
      if (cached) return Promise.resolve({ ok: true, value: cached, diagnostics: [] });
      const inFlight = pending.get(cacheKey);
      if (inFlight) return inFlight;

      const promise = Promise.resolve().then((): Outcome<PreparedAssetSnapshot> => {
        const prepared: Record<string, PreparedAsset> = {};
        for (const assetId of ids) {
          const definition = definitions[assetId];
          if (!definition) {
            prepared[assetId] = {
              assetId,
              mimeType: 'application/octet-stream',
              hash: sha256({ assetId, missing: true }),
              status: 'failed',
              failureReason: `Unknown asset "${assetId}".`,
            };
            continue;
          }
          const record: PreparedAsset = {
            assetId,
            mimeType: definition.mimeType,
            hash: sha256({
              assetId,
              mimeType: definition.mimeType,
              intrinsicSize: definition.intrinsicSize ?? null,
              media: definition.media ?? null,
            }),
            status: definition.fail ? 'failed' : 'ready',
            ...(definition.intrinsicSize !== undefined ? { intrinsicSize: definition.intrinsicSize } : {}),
            ...(definition.media !== undefined ? { media: definition.media } : {}),
            ...(definition.fail ? { failureReason: `Asset "${assetId}" failed to load.` } : {}),
          };
          prepared[assetId] = record;
        }
        const hash = sha256({ assets: prepared });
        const snapshot: PreparedAssetSnapshot = {
          hash,
          requestedIds: [...ids],
          ...(input.snapshotRef !== undefined ? { snapshotRef: input.snapshotRef } : {}),
          assets: prepared,
        };
        snapshots.set(cacheKey, snapshot);
        return { ok: true, value: snapshot, diagnostics: [] };
      }).finally(() => {
        pending.delete(cacheKey);
      });
      pending.set(cacheKey, promise);
      return promise;
    },
  };
}

/* ------------------------------------------------------------- measurement */

const HAN = /\p{Script=Han}/u;
const EMOJI = /\p{Extended_Pictographic}/u;

function round3(value: number): number {
  return Math.round(value * 1000) / 1000;
}

function advanceOf(character: string, fontSize: number): number {
  if (EMOJI.test(character)) return fontSize * 1.2;
  if (HAN.test(character)) return fontSize;
  if (/\s/u.test(character)) return fontSize * 0.3;
  if (/[il.,'!|]/u.test(character)) return fontSize * 0.35;
  if (/[mwMW]/u.test(character)) return fontSize * 0.85;
  return fontSize * 0.6;
}

function textWidthFor(value: string, fontSize: number): number {
  let width = 0;
  for (const character of Array.from(value)) width += advanceOf(character, fontSize);
  return width;
}

/**
 * Splits into wrap tokens: CJK characters and emoji stand alone, Latin runs are
 * kept together so words are not broken mid-way, whitespace is its own token.
 */
function tokenize(text: string): string[] {
  return text.match(/\p{Script=Han}|\p{Extended_Pictographic}|[^\s\p{Script=Han}\p{Extended_Pictographic}]+|\s+/gu) ?? [];
}

function wrapText(text: string, fontSize: number, maxWidth: number): TextLine[] {
  const lines: TextLine[] = [];
  let current = '';
  let width = 0;

  const flush = (): void => {
    if (current.trim().length === 0) {
      current = '';
      width = 0;
      return;
    }
    lines.push({ text: current.replace(/\s+$/u, ''), width: round3(width) });
    current = '';
    width = 0;
  };

  for (const token of tokenize(text)) {
    if (/^\s+$/u.test(token)) {
      if (current.length > 0) {
        const spaceWidth = textWidthFor(token, fontSize);
        if (width + spaceWidth <= maxWidth) {
          current += token;
          width += spaceWidth;
        }
      }
      continue;
    }

    const tokenWidth = textWidthFor(token, fontSize);
    if (current.length > 0 && width + tokenWidth > maxWidth) flush();

    if (tokenWidth <= maxWidth) {
      current += token;
      width += tokenWidth;
      continue;
    }

    for (const character of Array.from(token)) {
      const characterWidth = advanceOf(character, fontSize);
      if (current.length > 0 && width + characterWidth > maxWidth) flush();
      current += character;
      width += characterWidth;
    }
  }
  flush();
  return lines;
}

export interface FakeMeasurementProviderOptions {
  fail?: boolean;
  /** Override parts of the fake identity (useful for mismatch tests). */
  identity?: Partial<MeasurementProviderIdentity>;
}

export interface FakeMeasurementProvider extends MeasurementProvider {
  readonly calls: number;
}

/** Identity the fake advertises; deliberately marked as non-production. */
export const FAKE_MEASUREMENT_IDENTITY: MeasurementProviderIdentity = Object.freeze({
  id: 'fake-measurement',
  version: '1',
  fontFingerprint: 'fake-font-metrics-v1',
});

/**
 * A deterministic stand-in for a real font-metrics provider. It is explicitly a
 * fake: production integrations must measure with the same rasterizer that
 * eventually draws the text and advertise the real font fingerprint.
 */
export function createFakeMeasurementProvider(options: FakeMeasurementProviderOptions = {}): FakeMeasurementProvider {
  const identity: MeasurementProviderIdentity = Object.freeze({
    ...FAKE_MEASUREMENT_IDENTITY,
    ...options.identity,
  });
  let calls = 0;
  return {
    get calls() {
      return calls;
    },
    identity(): MeasurementProviderIdentity {
      return identity;
    },
    measure(request: MeasurementRequest): Promise<Outcome<MeasurementSnapshot>> {
      calls += 1;
      if (options.fail) {
        return Promise.resolve({
          ok: false,
          errors: [diagnostic({
            code: 'MEASUREMENT_UNAVAILABLE',
            phase: 'context',
            path: '$.measurements',
            message: 'The measurement provider is unavailable.',
            detail: 'FakeMeasurementProvider was constructed with fail: true.',
          })],
          diagnostics: [],
        });
      }
      // The context hash is the shared identity function from the contract, so
      // the fake agrees with the core even as the request shape grows.
      const contextHash = measurementContextKey(request);
      const texts: Record<string, MeasuredText> = {};
      for (const item of request.texts) {
        const normalized = item.text.replace(/\s+$/u, '');
        const maxWidth = Number.isFinite(item.maxWidth) && item.maxWidth > 0 ? item.maxWidth : Number.MAX_SAFE_INTEGER;
        const lines = normalized.length === 0 ? [] : wrapText(normalized, item.fontSize, maxWidth);
        const measured: MeasuredText = {
          text: item.text,
          width: lines.length === 0 ? 0 : Math.max(...lines.map((line) => line.width)),
          height: round3(lines.length * item.fontSize * item.lineHeight),
          lines,
          fontSize: item.fontSize,
          fontFamily: item.fontFamily,
          lineHeight: item.lineHeight,
          // The fake wraps at exactly `maxWidth`, so the natural width is the
          // unwrapped advance sum and no budget is reserved.
          naturalWidth: round3(textWidthFor(normalized, item.fontSize)),
          wrapSlack: 0,
          widestCharWidth: normalized.length === 0
            ? 0
            : round3(Math.max(...Array.from(normalized).map((character) => textWidthFor(character, item.fontSize)))),
        };
        texts[item.elementId] = measured;
      }
      // The provider identity is part of the snapshot hash: changing fonts or
      // the metric algorithm must change the snapshot identity.
      const hash = sha256({ provider: identity, contextHash, texts });
      return Promise.resolve({
        ok: true,
        value: { hash, contextHash, viewport: request.viewport, texts, provider: identity },
        diagnostics: [],
      });
    },
  };
}

/* --------------------------------------------------------------- animation */

function sampleTrack(track: MotionTrack, frame: number): number {
  if (track.easing !== 'linear') {
    throw new Error(`Fake animation backend does not support easing "${track.easing}".`);
  }
  const first = track.keys[0];
  const last = track.keys[track.keys.length - 1];
  if (!first || !last) return 0;
  if (frame <= first.frame) return first.value;
  if (frame >= last.frame) return last.value;
  for (let index = 1; index < track.keys.length; index += 1) {
    const right = track.keys[index];
    const left = track.keys[index - 1];
    if (right === undefined || left === undefined) break;
    if (frame <= right.frame) {
      const span = right.frame - left.frame;
      const progress = span === 0 ? 1 : (frame - left.frame) / span;
      return left.value + (right.value - left.value) * progress;
    }
  }
  return last.value;
}

export interface FakeAnimationSession extends AnimationSession {
  /** Current sampled property values, keyed like the track targets. */
  sample(): Record<string, number>;
  readonly seeks: number[];
}

export interface FakeAnimationBackend extends AnimationBackend {
  readonly sessions: FakeAnimationSession[];
  createSession(input: AnimationSessionInput): FakeAnimationSession;
}

export function createFakeAnimationBackend(supported: readonly Capability[] = []): FakeAnimationBackend {
  const sessions: FakeAnimationSession[] = [];
  return {
    sessions,
    capabilities(): CapabilitySet {
      return capabilitySet(supported);
    },
    createSession(input: AnimationSessionInput): FakeAnimationSession {
      let frame = 0;
      const seeks: number[] = [];
      const session: FakeAnimationSession = {
        frameCount: input.artifact.temporal.frameCount,
        seeks,
        seek(next: number): void {
          if (!Number.isInteger(next) || next < 0 || next > input.artifact.temporal.frameCount) {
            throw new RangeError(`Frame ${next} is outside [0, ${input.artifact.temporal.frameCount}].`);
          }
          frame = next;
          seeks.push(next);
        },
        sample(): Record<string, number> {
          const values: Record<string, number> = {};
          for (const track of input.artifact.motion.tracks) {
            values[track.target] = sampleTrack(track, frame);
          }
          return values;
        },
        destroy(): void {
          /* no host resources in the fake */
        },
      };
      sessions.push(session);
      return session;
    },
  };
}

/* ------------------------------------------------------------------ render */

export interface FakeRenderBackend extends RenderBackend {
  readonly renders: number;
}

export function createFakeRenderBackend(supported: readonly Capability[] = []): FakeRenderBackend {
  let renders = 0;
  const capabilities = capabilitySet(supported);
  return {
    get renders() {
      return renders;
    },
    capabilities(): CapabilitySet {
      return capabilities;
    },
    render(input: RenderInput): Promise<RenderResult> {
      renders += 1;
      const missing = missingCapabilities(input.artifact.requirements, capabilities.required);
      if (missing.length > 0) {
        return Promise.resolve({
          ok: false,
          frameCount: 0,
          error: diagnostic({
            code: 'SPI_UNSUPPORTED_CAPABILITY',
            phase: 'backend',
            path: '$.requirements',
            message: `The render backend cannot provide: ${missing.join(', ')}.`,
            detail: 'The adapter must reject or explicitly degrade; silent partial output is not allowed.',
          }),
        });
      }
      const total = input.artifact.temporal.frameCount;
      const frameCount = input.frames
        ? Math.max(0, Math.min(total, input.frames.end) - Math.max(0, input.frames.start))
        : total;
      return Promise.resolve({ ok: true, frameCount });
    },
  };
}

/** Minimal resolver used by tests and the demo. */
export function createIdentityAssetResolver(): AssetResolver {
  return {
    resolve(asset: AssetRef): unknown {
      return { handle: asset.assetId, hash: asset.hash };
    },
  };
}

export function artifactAssetIds(artifact: NodeArtifact): string[] {
  return artifact.assets.map((asset) => asset.assetId);
}
