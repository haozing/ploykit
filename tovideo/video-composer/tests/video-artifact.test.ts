import { beforeAll, describe, expect, it } from 'vitest';

import {
  parseVideoArtifact,
  serializeVideoArtifact,
  validateVideoArtifact,
  VideoArtifactError,
  type VideoArtifact,
} from '../src/index.js';
import {
  createTestVideoCompiler,
  createVideoTestContext,
  twoSceneVideoIntent,
} from '../src/testing.js';

function clone(value: VideoArtifact): VideoArtifact {
  return structuredClone(value);
}

function errorCodes(value: unknown): string[] {
  return validateVideoArtifact(value)
    .filter((diagnostic) => diagnostic.severity === 'error')
    .map((diagnostic) => diagnostic.code);
}

describe('video artifact: strict schema and canonical serialization', () => {
  let artifact: VideoArtifact;

  beforeAll(async () => {
    const result = await createTestVideoCompiler().compile(
      twoSceneVideoIntent(),
      createVideoTestContext(),
    );
    if (!result.ok) {
      throw new Error(`fixture compile failed: ${result.errors.map((error) => error.code).join(', ')}`);
    }
    artifact = result.artifact;
  });

  it('validates a compiled artifact and survives a real JSON round trip', () => {
    expect(validateVideoArtifact(artifact)).toEqual([]);
    const parsed = JSON.parse(JSON.stringify(artifact)) as unknown;
    expect(parsed).toEqual(artifact);
    expect(validateVideoArtifact(parsed)).toEqual([]);
  });

  it('parses canonical serialized output back to the same value', () => {
    const text = serializeVideoArtifact(artifact);
    expect(parseVideoArtifact(text)).toEqual(artifact);
    expect(serializeVideoArtifact(parseVideoArtifact(text))).toBe(text);
  });

  it('rejects unknown fields at every video-owned object level', () => {
    const root = JSON.parse(JSON.stringify(artifact)) as Record<string, unknown>;
    root.unexpected = true;
    expect(errorCodes(root)).toContain('VIDEO_ARTIFACT_INVALID');
    expect(validateVideoArtifact(root).map((diagnostic) => diagnostic.path)).toContain('$.unexpected');

    const scene = clone(artifact) as VideoArtifact & {
      scenes: Array<VideoArtifact['scenes'][number] & { extra?: unknown }>;
    };
    scene.scenes[0]!.extra = 'nope';
    expect(errorCodes(scene)).toContain('VIDEO_ARTIFACT_INVALID');

    const bundle = clone(artifact) as VideoArtifact & {
      scenes: Array<{
        bundle: VideoArtifact['scenes'][number]['bundle'] & { extra?: unknown };
      }>;
    };
    bundle.scenes[0]!.bundle.extra = 'nope';
    expect(errorCodes(bundle)).toContain('VIDEO_ARTIFACT_INVALID');
  });

  it('rejects NaN, Infinity and non-integer frame values', () => {
    const infinite = clone(artifact);
    infinite.frameCount = Infinity;
    expect(errorCodes(infinite)).toContain('VIDEO_ARTIFACT_INVALID');
    expect(validateVideoArtifact(infinite).map((diagnostic) => diagnostic.path)).toContain('$.frameCount');

    const nan = clone(artifact);
    nan.scenes[0]!.window.start = Number.NaN;
    expect(errorCodes(nan)).toContain('VIDEO_ARTIFACT_INVALID');
    expect(validateVideoArtifact(nan).map((diagnostic) => diagnostic.path)).toContain(
      '$.scenes[0].window.start',
    );

    const fractional = clone(artifact);
    fractional.scenes[0]!.window.end = 12.5;
    expect(errorCodes(fractional)).toContain('VIDEO_ARTIFACT_INVALID');
  });

  it('serializes canonically regardless of object key insertion order', () => {
    const text = serializeVideoArtifact(artifact);
    expect(serializeVideoArtifact(clone(artifact))).toBe(text);

    const reordered = JSON.parse(JSON.stringify(artifact)) as Record<string, unknown>;
    const reversed = Object.fromEntries(Object.entries(reordered).reverse()) as unknown as VideoArtifact;
    expect(serializeVideoArtifact(reversed)).toBe(text);
  });

  it('rejects tampered frame counts, overlapping windows and duplicate scene ids', () => {
    const frameCount = clone(artifact);
    frameCount.frameCount = 74;
    expect(errorCodes(frameCount)).toContain('VIDEO_ARTIFACT_FRAME_COUNT_MISMATCH');

    const overlap = clone(artifact);
    overlap.scenes[1]!.window.start = 10;
    expect(errorCodes(overlap)).toContain('VIDEO_ARTIFACT_WINDOW_INVALID');

    const duplicate = clone(artifact);
    duplicate.scenes[1]!.id = duplicate.scenes[0]!.id;
    expect(errorCodes(duplicate)).toContain('VIDEO_ARTIFACT_SCENE_DUPLICATE');
  });

  it('rejects tampered provenance and refuses to serialize invalid artifacts', () => {
    const provenance = clone(artifact);
    provenance.provenance.assetSnapshotHash = '0'.repeat(64);
    expect(errorCodes(provenance)).toContain('VIDEO_ARTIFACT_PROVENANCE_MISMATCH');
    expect(() => serializeVideoArtifact(provenance)).toThrow(VideoArtifactError);
  });

  it('rejects malformed JSON and throws the first stable diagnostic code', () => {
    expect(() => parseVideoArtifact('{not json')).toThrow(VideoArtifactError);
    try {
      parseVideoArtifact('{not json');
    } catch (error) {
      expect((error as VideoArtifactError).code).toBe('VIDEO_ARTIFACT_INVALID_JSON');
    }

    const tampered = clone(artifact);
    tampered.frameCount = 74;
    const json = JSON.stringify(tampered);
    try {
      parseVideoArtifact(json);
      throw new Error('expected parseVideoArtifact to reject');
    } catch (error) {
      expect(error).toBeInstanceOf(VideoArtifactError);
      expect((error as VideoArtifactError).code).toBe('VIDEO_ARTIFACT_WINDOW_INVALID');
    }
  });
});
