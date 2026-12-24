import type { Diagnostic, Outcome, Rational } from 'semantic-node-compiler';

import type { NarrationCue, NarrationSnapshot } from '../contract/timing.js';
import { timingDiagnostic } from '../contract/timing.js';
import type { CaptionProvider } from './captions.js';
import type { NarrationProvider } from './narration.js';

/** The CI narration fixture is always 96 frames at the requested frame rate. */
export const FAKE_NARRATION_FRAME_COUNT = 96;

/** Three contiguous cues: 0-30, 30-64, 64-96. */
export const FAKE_NARRATION_CUES: readonly NarrationCue[] = Object.freeze([
  Object.freeze({ id: 'hook', text: '复杂概念也可以被看懂。', window: Object.freeze({ start: 0, end: 30 }) }),
  Object.freeze({ id: 'detail', text: '先定位问题，再解释机制。', window: Object.freeze({ start: 30, end: 64 }) }),
  Object.freeze({ id: 'close', text: '最后用证据收束结论。', window: Object.freeze({ start: 64, end: 96 }) }),
]);

function deepFreeze<T>(value: T): T {
  if (value !== null && typeof value === 'object' && !Object.isFrozen(value)) {
    Object.freeze(value);
    for (const child of Object.values(value as Record<string, unknown>) as unknown[]) {
      deepFreeze(child);
    }
  }
  return value;
}

export interface FakeNarrationProviderOptions {
  /** Restrict which asset ids exist. Omit to accept every id. */
  assets?: Record<string, { frameCount?: number; cues?: readonly NarrationCue[] }>;
  frameCount?: number;
  cues?: readonly NarrationCue[];
  /** Changes the snapshot hash without changing timing, for hash tests. */
  hashSalt?: string;
  version?: string;
}

function fakeHash(assetId: string, frameCount: number, salt: string): string {
  return `sha256:fake-narration:${assetId}:${frameCount}:${salt}`;
}

/**
 * Deterministic narration provider. It intentionally ignores the frame rate
 * value (the fixture is authored at the requested rate) but records the
 * requested asset id and freezes its snapshot before returning it.
 */
export function createFakeNarrationProvider(
  options: FakeNarrationProviderOptions = {},
): NarrationProvider {
  const version = options.version ?? 'fake-narration@1';
  return {
    version,
    async prepare(input: { assetId: string; frameRate: Rational }): Promise<Outcome<NarrationSnapshot>> {
      void input.frameRate;
      if (options.assets !== undefined && options.assets[input.assetId] === undefined) {
        const diagnostic = timingDiagnostic({
          code: 'VIDEO_NARRATION_ASSET_UNKNOWN',
          phase: 'context',
          path: `$.narration[${JSON.stringify(input.assetId)}]`,
          message: `Narration asset "${input.assetId}" is not available to the provider.`,
        });
        return { ok: false, errors: [diagnostic], diagnostics: [diagnostic] };
      }
      const selected = options.assets?.[input.assetId];
      const frameCount = selected?.frameCount ?? options.frameCount ?? FAKE_NARRATION_FRAME_COUNT;
      const cues = selected?.cues ?? options.cues ?? FAKE_NARRATION_CUES;
      const snapshot = deepFreeze<NarrationSnapshot>({
        assetId: input.assetId,
        hash: fakeHash(input.assetId, frameCount, options.hashSalt ?? '0'),
        frameCount,
        mimeType: 'audio/wav',
        cues: cues.map((cue) => ({
          id: cue.id,
          text: cue.text,
          window: { start: cue.window.start, end: cue.window.end },
        })),
      });
      return { ok: true, value: snapshot, diagnostics: [] };
    },
  };
}

export interface FakeCaptionProviderOptions {
  version?: string;
}

/**
 * Identity segmentation: one caption per narration cue, same id/text/window.
 * CI can therefore assert that the renderer never retranscribes.
 */
export function createFakeCaptionProvider(
  options: FakeCaptionProviderOptions = {},
): CaptionProvider {
  return {
    version: options.version ?? 'fake-captions@1',
    segment(input: { cues: NarrationCue[]; maxLines: number }): Outcome<NarrationCue[]> {
      void input.maxLines;
      return {
        ok: true,
        value: deepFreeze(input.cues.map((cue) => ({
          id: cue.id,
          text: cue.text,
          window: { start: cue.window.start, end: cue.window.end },
        }))),
        diagnostics: [] as Diagnostic[],
      };
    },
  };
}
