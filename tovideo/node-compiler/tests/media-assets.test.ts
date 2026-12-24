import { describe, expect, it } from 'vitest';

import type { NodeIntent } from '../src/index.js';
import { parseArtifact, serializeArtifact, validateArtifact } from '../src/artifacts.js';
import { BASE_CONTEXT, makeCompiler } from './helpers.js';

const VIDEO_ASSET = {
  mimeType: 'video/mp4',
  intrinsicSize: { width: 1920, height: 1080 },
  media: {
    durationSeconds: { numerator: 6, denominator: 1 },
    sourceFrameRate: { numerator: 30, denominator: 1 },
    hasAudio: true,
  },
} as const;

function videoIntent(fit: 'contain' | 'cover' = 'cover'): NodeIntent {
  return {
    specVersion: '5',
    nodeId: 'video-node',
    layout: { mode: 'free' },
    children: [{
      id: 'clip',
      type: 'video',
      asset: 'demo.mp4',
      fit,
      frame: { x: 40, y: 30, width: 480, height: 270 },
      role: 'data',
    }],
  };
}

describe('media assets: video primitive', () => {
  it('compiles a ready video and publishes intrinsic size and media metadata', async () => {
    const result = await makeCompiler({ assets: { 'demo.mp4': VIDEO_ASSET } })
      .compile(videoIntent('cover'), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const element = result.artifact.scene.elements.find((candidate) => candidate.id === 'clip');
    expect(element?.kind).toBe('video');
    expect(element?.content).toMatchObject({
      type: 'video',
      assetId: 'demo.mp4',
      fit: 'cover',
      intrinsic: { width: 1920, height: 1080 },
      media: {
        durationSeconds: { numerator: 6, denominator: 1 },
        sourceFrameRate: { numerator: 30, denominator: 1 },
        hasAudio: true,
      },
    });
    expect(result.artifact.assets[0]?.media).toEqual({
      durationSeconds: { numerator: 6, denominator: 1 },
      sourceFrameRate: { numerator: 30, denominator: 1 },
      hasAudio: true,
    });
    expect(result.artifact.requirements).toContain('video-frame-sampling');
    expect(result.artifact.requirements).toContain('video-playback');
    expect(validateArtifact(result.artifact)).toEqual([]);
    expect(parseArtifact(serializeArtifact(result.artifact))).toEqual(result.artifact);
  });

  it('keeps a silent video explicit', async () => {
    const silent = {
      ...VIDEO_ASSET,
      media: { durationSeconds: { numerator: 3, denominator: 1 }, hasAudio: false },
    };
    const result = await makeCompiler({ assets: { 'demo.mp4': silent } })
      .compile(videoIntent(), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const content = result.artifact.scene.elements[0]?.content;
    expect(content?.type).toBe('video');
    if (content?.type === 'video') expect(content.media.hasAudio).toBe(false);
  });

  it('rejects a video whose duration is unknown', async () => {
    const result = await makeCompiler({
      assets: {
        'demo.mp4': {
          mimeType: 'video/mp4',
          intrinsicSize: { width: 1920, height: 1080 },
        },
      },
    }).compile(videoIntent(), BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.errors.map((item) => item.code)).toContain('ASSET_MEDIA_METADATA_MISSING');
    }
  });

  it('rejects a video without intrinsic size or with a non-video MIME type', async () => {
    const missingSize = await makeCompiler({
      assets: {
        'demo.mp4': {
          mimeType: 'video/mp4',
          media: VIDEO_ASSET.media,
        },
      },
    }).compile(videoIntent(), BASE_CONTEXT);
    expect(missingSize.ok).toBe(false);
    if (!missingSize.ok) {
      expect(missingSize.errors.map((item) => item.code)).toContain('VIDEO_INTRINSIC_MISSING');
    }

    const wrongMime = await makeCompiler({
      assets: {
        'demo.mp4': { ...VIDEO_ASSET, mimeType: 'image/png' },
      },
    }).compile(videoIntent(), BASE_CONTEXT);
    expect(wrongMime.ok).toBe(false);
    if (!wrongMime.ok) {
      expect(wrongMime.errors.map((item) => item.code)).toContain('ASSET_MEDIA_MIME_UNSUPPORTED');
    }
  });

  it('rejects media metadata on an image element', async () => {
    const result = await makeCompiler({ assets: { 'demo.png': { ...VIDEO_ASSET, mimeType: 'image/png' } } }).compile({
      specVersion: '5',
      nodeId: 'image-node',
      layout: { mode: 'free' },
      children: [{
        id: 'photo',
        type: 'image',
        asset: 'demo.png',
        frame: { x: 0, y: 0, width: 100, height: 100 },
      }],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.errors.map((item) => item.code)).toContain('IMAGE_MEDIA_UNEXPECTED');
    }
  });

  it('rejects a negative or zero duration at the snapshot gate', async () => {
    const result = await makeCompiler({
      assets: {
        'demo.mp4': {
          ...VIDEO_ASSET,
          media: { durationSeconds: { numerator: -2, denominator: 1 }, hasAudio: false },
        },
      },
    }).compile(videoIntent(), BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.errors.map((item) => item.code)).toContain('ASSET_SNAPSHOT_INVALID');
    }
  });

  it('changes the asset hash when media metadata changes', async () => {
    const first = await makeCompiler({ assets: { 'demo.mp4': VIDEO_ASSET } })
      .compile(videoIntent(), BASE_CONTEXT);
    const second = await makeCompiler({
      assets: {
        'demo.mp4': {
          ...VIDEO_ASSET,
          media: { ...VIDEO_ASSET.media, durationSeconds: { numerator: 7, denominator: 1 } },
        },
      },
    }).compile(videoIntent(), BASE_CONTEXT);
    expect(first.ok && second.ok).toBe(true);
    if (!first.ok || !second.ok) return;
    expect(first.artifact.assets[0]?.hash).not.toBe(second.artifact.assets[0]?.hash);
    expect(first.artifact.provenance.assetSnapshotHash)
      .not.toBe(second.artifact.provenance.assetSnapshotHash);
  });

  it('is rejected by the SVG backend rather than drawn as an image placeholder', async () => {
    const result = await makeCompiler({ assets: { 'demo.mp4': VIDEO_ASSET } })
      .compile(videoIntent(), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const { renderArtifactToSvg } = await import('../renderer/svg.js');
    expect(() => renderArtifactToSvg(result.artifact, 0)).toThrow(/video/u);
  });
});
