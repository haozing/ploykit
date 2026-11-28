import { describe, expect, it } from 'vitest';

import { createNodeCompiler, type NodeIntent } from 'semantic-node-compiler';
import { createFakeAssetProvider, createFakeMeasurementProvider } from 'semantic-node-compiler/testing';
import { createExplainerDefinitionRegistry } from '../src/index.js';
import { BASE_CONTEXT } from './helpers.js';

const ASSETS = {
  'shot.png': { mimeType: 'image/png', intrinsicSize: { width: 1280, height: 720 } },
  'inset.png': { mimeType: 'image/png', intrinsicSize: { width: 640, height: 360 } },
  'poster.png': { mimeType: 'image/png', intrinsicSize: { width: 1280, height: 720 } },
  'clip.mp4': {
    mimeType: 'video/mp4',
    intrinsicSize: { width: 1280, height: 720 },
    media: { durationSeconds: { numerator: 5, denominator: 1 }, hasAudio: false },
  },
};

function compiler() {
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider({ assets: ASSETS }),
      measurements: createFakeMeasurementProvider(),
      definitions: createExplainerDefinitionRegistry(),
    },
  });
}

function component(definition: string, inputs: Record<string, unknown>, nodeId = definition): NodeIntent {
  return { specVersion: '5', nodeId, definition, inputs } as unknown as NodeIntent;
}

describe('explainer media components', () => {
  it('compiles image-with-caption and screenshot with real assets', async () => {
    for (const definition of ['image-with-caption', 'screenshot']) {
      const result = await compiler().compile(component(definition, {
        asset: 'shot.png',
        caption: '真实界面截图',
      }), BASE_CONTEXT);
      expect(result.ok).toBe(true);
      if (!result.ok) continue;
      expect(result.artifact.scene.elements.some((element) => element.kind === 'image')).toBe(true);
      expect(result.artifact.assets[0]?.assetId).toBe('shot.png');
    }
  });

  it('compiles a video clip with media metadata and both video capabilities', async () => {
    const result = await compiler().compile(component('video-clip', { asset: 'clip.mp4' }), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.requirements).toEqual(expect.arrayContaining([
      'video-frame-sampling', 'video-playback',
    ]));
    expect(result.artifact.scene.elements.find((element) => element.id === 'video')?.content?.type).toBe('video');
  });

  it('compiles poster mode as a still image without video content', async () => {
    const result = await compiler().compile(component('video-clip', {
      asset: 'clip.mp4',
      mode: 'poster',
      poster: 'poster.png',
      fit: 'cover',
    }), BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const poster = result.artifact.scene.elements.find((element) => element.id === 'poster');
    expect(poster?.kind).toBe('image');
    expect(poster?.content).toMatchObject({ type: 'image', assetId: 'poster.png', fit: 'cover' });
    expect(result.artifact.scene.elements.some((element) => element.kind === 'video')).toBe(false);
    expect(result.artifact.scene.elements.some((element) => element.content?.type === 'video')).toBe(false);
    expect(result.artifact.requirements).not.toContain('video-frame-sampling');
    expect(result.artifact.requirements).not.toContain('video-playback');
    expect(result.artifact.assets.map((asset) => asset.assetId)).toEqual(['poster.png']);
  });

  it('rejects poster mode without a poster asset', async () => {
    const result = await compiler().compile({
      specVersion: '5',
      nodeId: 'video-clip-poster-parent',
      definition: 'freeform',
      layout: { mode: 'free' },
      children: [{
        id: 'clip',
        type: 'node-instance',
        definition: 'video-clip',
        inputs: { asset: 'clip.mp4', mode: 'poster' },
        frame: { x: 0, y: 0, width: 960, height: 540 },
      }],
    } as unknown as NodeIntent, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((error) => error.code)).toContain('VIDEO_CLIP_POSTER_MISSING');
  });

  it('compiles device-frame, picture-in-picture and camera-rig', async () => {
    const device = await compiler().compile(component('device-frame', { asset: 'shot.png' }), BASE_CONTEXT);
    expect(device.ok).toBe(true);
    if (device.ok) expect(device.artifact.scene.elements.map((element) => element.id)).toEqual(
      expect.arrayContaining(['bezel', 'screen']),
    );

    const pip = await compiler().compile(component('picture-in-picture', {
      mainAsset: 'shot.png',
      insetAsset: 'inset.png',
    }), BASE_CONTEXT);
    expect(pip.ok).toBe(true);
    if (pip.ok) expect(pip.artifact.scene.elements.filter((element) => element.kind === 'image')).toHaveLength(2);

    const rig = await compiler().compile(component('camera-rig', {
      asset: 'shot.png',
      kind: 'image',
      framing: 'close',
    }), BASE_CONTEXT);
    expect(rig.ok).toBe(true);
    if (rig.ok) expect(rig.artifact.scene.elements.some((element) => element.id === 'focus')).toBe(true);
  });

  it('rejects a missing media asset', async () => {
    const result = await compiler().compile(component('video-clip', { asset: 'missing.mp4' }), BASE_CONTEXT);
    expect(result.ok).toBe(false);
  });
});
