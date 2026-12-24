import { describe, expect, it } from 'vitest';

import type { NodeArtifact } from '../src/index.js';
import { validateArtifact } from '../src/artifacts.js';
import { BASE_CONTEXT, makeCompiler } from './helpers.js';

const VIDEO_ASSET = {
  mimeType: 'video/mp4',
  intrinsicSize: { width: 1280, height: 720 },
  media: {
    durationSeconds: { numerator: 4, denominator: 1 },
    hasAudio: true,
  },
} as const;

function compileVideo(child: Record<string, unknown>) {
  return makeCompiler({ assets: { 'clip.mp4': VIDEO_ASSET } }).compile({
    specVersion: '5',
    nodeId: 'video',
    children: [child],
  }, BASE_CONTEXT);
}

describe('video node: intent surface', () => {
  it('accepts asset/fit and defaults fit to contain in semantic layout', async () => {
    const result = await compileVideo({
      id: 'clip',
      type: 'video',
      asset: 'clip.mp4',
      size: 'medium',
    });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const content = result.artifact.scene.elements[0]?.content;
    expect(content?.type).toBe('video');
    if (content?.type === 'video') {
      expect(content.fit).toBe('contain');
      expect(content.intrinsic).toEqual({ width: 1280, height: 720 });
      expect(result.artifact.scene.elements[0]?.frame.width).toBeGreaterThan(0);
    }
  });

  it('does not let the agent author source frames, trims or playback rate', async () => {
    for (const forbidden of [
      { sourceFrame: 12 },
      { trim: { start: 0, end: 30 } },
      { playbackRate: 2 },
    ]) {
      const result = await compileVideo({
        id: 'clip',
        type: 'video',
        asset: 'clip.mp4',
        size: 'medium',
        ...forbidden,
      });
      expect(result.ok).toBe(false);
      if (!result.ok) {
        expect(result.errors.map((item) => item.code)).toContain('INTENT_UNKNOWN_FIELD');
      }
    }
  });

  it('requires a non-empty asset id', async () => {
    const result = await compileVideo({
      id: 'clip',
      type: 'video',
      asset: '',
      size: 'medium',
    });
    expect(result.ok).toBe(false);
  });
});

describe('video node: artifact ABI', () => {
  it('publishes media and requires both video capabilities', async () => {
    const result = await compileVideo({
      id: 'clip',
      type: 'video',
      asset: 'clip.mp4',
      size: 'medium',
    });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.requirements).toEqual(expect.arrayContaining([
      'video-frame-sampling', 'video-playback',
    ]));
    expect(result.artifact.assets[0]).toMatchObject({
      assetId: 'clip.mp4',
      mimeType: 'video/mp4',
      media: { durationSeconds: { numerator: 4, denominator: 1 }, hasAudio: true },
    });
    expect(validateArtifact(JSON.parse(JSON.stringify(result.artifact)))).toEqual([]);
  });

  it('rejects a video resolved content without media metadata', async () => {
    const result = await compileVideo({
      id: 'clip',
      type: 'video',
      asset: 'clip.mp4',
      size: 'medium',
    });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const artifact = JSON.parse(JSON.stringify(result.artifact)) as NodeArtifact;
    const element = artifact.scene.elements[0];
    if (element?.content?.type !== 'video') throw new Error('expected video content');
    delete (element.content as { media?: unknown }).media;
    expect(validateArtifact(artifact).length).toBeGreaterThan(0);
  });
});
