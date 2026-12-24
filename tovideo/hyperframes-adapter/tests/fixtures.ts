import { mkdir, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';

import type { VideoArtifact, VideoIntent } from 'video-composer';
import { createTestVideoCompiler, createVideoTestContext } from 'video-composer/testing';
import type { AssetRef } from 'semantic-node-compiler';

import type { ProjectAssetResolver } from '../src/index.js';

export async function createTestVideoArtifact(): Promise<VideoArtifact> {
  const intent: VideoIntent = {
    specVersion: '1',
    videoId: 'test-video',
    scenes: [{
      id: 'test-scene',
      node: {
        specVersion: '5',
        nodeId: 'test-scene',
        layout: { mode: 'free' },
        children: [
          {
            id: 'title',
            type: 'text',
            text: '复杂概念也可以被看懂',
            textStyle: 'title',
            frame: { x: 80, y: 60, width: 800, height: 80 },
            role: 'title',
          },
          {
            id: 'card',
            type: 'rect',
            frame: { x: 120, y: 200, width: 300, height: 180 },
            fill: '#dbeafe',
            stroke: '#3e7bfa',
            strokeWidth: 2,
            radius: 16,
            role: 'data',
          },
          {
            id: 'card-b',
            type: 'rect',
            frame: { x: 540, y: 200, width: 300, height: 180 },
            fill: '#dcfce7',
            stroke: '#2f9e44',
            strokeWidth: 2,
            radius: 16,
            role: 'data',
          },
        ],
        relations: [{
          id: 'flow',
          type: 'connect',
          from: { ref: 'card', anchor: 'right' },
          to: { ref: 'card-b', anchor: 'left' },
        }],
        motions: [
          { id: 'title-in', preset: 'fade-in', target: 'title' },
          { id: 'cards-in', preset: 'fade-in', target: ['card', 'card-b'] },
          { id: 'flow-draw', preset: 'draw', target: 'flow', after: ['card.enter.end', 'card-b.enter.end'] },
        ],
        timeline: { end: 90 },
      },
    }],
  };
  const result = await createTestVideoCompiler().compile(intent, createVideoTestContext());
  if (!result.ok) {
    throw new Error(`fixture compile failed: ${result.errors.map((error) => `${error.code}:${error.message}`).join(', ')}`);
  }
  return result.artifact;
}

/** Dashed response-style relation with a tangent arrow and a draw animation. */
export async function createDashedArrowVideoArtifact(): Promise<VideoArtifact> {
  const intent: VideoIntent = {
    specVersion: '1',
    videoId: 'styled-video',
    scenes: [{
      id: 'styled-scene',
      node: {
        specVersion: '5',
        nodeId: 'styled-scene',
        layout: { mode: 'free' },
        children: [
          {
            id: 'card',
            type: 'rect',
            frame: { x: 120, y: 200, width: 300, height: 180 },
            fill: '#dbeafe',
            stroke: '#3e7bfa',
            strokeWidth: 2,
            role: 'decoration',
          },
          {
            id: 'card-b',
            type: 'rect',
            frame: { x: 540, y: 200, width: 300, height: 180 },
            fill: '#dcfce7',
            stroke: '#2f9e44',
            strokeWidth: 2,
            role: 'decoration',
          },
        ],
        relations: [{
          id: 'flow',
          type: 'connect',
          from: { ref: 'card', anchor: 'right' },
          to: { ref: 'card-b', anchor: 'left' },
          render: { strokePattern: 'dashed', markerEnd: 'arrow', crossing: 'allow' },
        }],
        motions: [
          { id: 'flow-draw', preset: 'draw', target: 'flow', window: 'draw-window' },
        ],
        timeline: { windows: [{ id: 'draw-window', from: 0, for: { frames: 24 } }], end: 30 },
      },
    }],
  };
  const result = await createTestVideoCompiler().compile(intent, createVideoTestContext());
  if (!result.ok) {
    throw new Error(`styled fixture compile failed: ${result.errors.map((error) => `${error.code}:${error.message}`).join(', ')}`);
  }
  return result.artifact;
}

export async function createMediaVideoArtifact(): Promise<VideoArtifact> {  const compiler = createTestVideoCompiler({
    assets: {
      'shot.png': {
        mimeType: 'image/png',
        intrinsicSize: { width: 640, height: 360 },
      },
      'clip.mp4': {
        mimeType: 'video/mp4',
        intrinsicSize: { width: 1280, height: 720 },
        media: {
          durationSeconds: { numerator: 5, denominator: 1 },
          sourceFrameRate: { numerator: 30, denominator: 1 },
          hasAudio: false,
        },
      },
    },
  });
  const intent: VideoIntent = {
    specVersion: '1',
    videoId: 'media-video',
    scenes: [{
      id: 'media-scene',
      node: {
        specVersion: '5',
        nodeId: 'media-scene',
        layout: { mode: 'free' },
        children: [
          {
            id: 'shot',
            type: 'image',
            asset: 'shot.png',
            fit: 'cover',
            frame: { x: 40, y: 40, width: 420, height: 240 },
          },
          {
            id: 'clip',
            type: 'video',
            asset: 'clip.mp4',
            fit: 'contain',
            frame: { x: 500, y: 40, width: 420, height: 240 },
          },
        ],
        timeline: { end: 90 },
      },
    }],
    audio: [{
      id: 'bed',
      assetId: 'bed.wav',
      role: 'music',
      window: { start: 0, end: 90 },
      volume: [{ frame: 0, value: 0.2 }],
      mimeType: 'audio/wav',
    }],
  };
  const result = await compiler.compile(intent, createVideoTestContext());
  if (!result.ok) {
    throw new Error(`media fixture compile failed: ${result.errors.map((error) => `${error.code}:${error.message}`).join(', ')}`);
  }
  return result.artifact;
}

function fileName(asset: AssetRef): string {
  const safe = asset.assetId.replace(/[^A-Za-z0-9._-]/gu, '_');
  const extension = asset.mimeType === 'image/png' ? '.png'
    : asset.mimeType === 'video/mp4' ? '.mp4'
      : asset.mimeType.startsWith('audio/') ? '.wav'
        : '.bin';
  return safe.toLowerCase().endsWith(extension) ? safe : `${safe}${extension}`;
}

/** Writes fixed bytes so tests never depend on network media. */
export function createFixtureAssetResolver(): ProjectAssetResolver {
  return {
    async materialize(asset, outDir) {
      const name = fileName(asset);
      await mkdir(join(outDir, 'assets'), { recursive: true });
      const bytes = asset.mimeType.startsWith('audio/')
        ? Buffer.from('RIFF....WAVEfmt ', 'ascii')
        : asset.mimeType.startsWith('video/')
          ? Buffer.from('0000001866747970mp42', 'hex')
          : Buffer.from('89504e470d0a1a0a', 'hex');
      await writeFile(join(outDir, 'assets', name), bytes);
      return { relativePath: `assets/${name}` };
    },
  };
}

export async function emptyTempDir(): Promise<string> {
  const dir = await import('node:fs/promises').then((fs) => fs.mkdtemp(join(tmpdir(), 'hyperframes-adapter-')));
  return dir;
}
