import { describe, expect, it } from 'vitest';

import type { NodeCompiler, NodeIntent } from 'semantic-node-compiler';

import {
  createVideoCompiler,
  serializeVideoArtifact,
  type VideoIntent,
  type VideoScene,
} from '../src/index.js';
import {
  createImageSceneNode,
  createSequentialSceneNode,
  createTestNodeCompiler,
  createTestVideoCompiler,
  createVideoTestContext,
  twoSceneVideoIntent,
} from '../src/testing.js';

function requireSuccess<T extends { ok: boolean }>(
  result: T,
): asserts result is T & { ok: true; artifact: import('../src/index.js').VideoArtifact } {
  if (!result.ok) {
    throw new Error(`expected success, got: ${JSON.stringify((result as { errors?: unknown }).errors)}`);
  }
}

describe('video composer: sequential scenes', () => {
  it('maps two local scene frame counts into contiguous global windows', async () => {
    const compiler = createTestVideoCompiler();
    const result = await compiler.compile(twoSceneVideoIntent(), createVideoTestContext());
    expect(result.ok).toBe(true);
    requireSuccess(result);

    expect(result.artifact.scenes.map((scene) => scene.window)).toEqual([
      { start: 0, end: 30 },
      { start: 30, end: 75 },
    ]);
    expect(result.artifact.frameCount).toBe(75);
    expect(result.artifact.scenes.map((scene) => scene.bundle.artifact.nodeId)).toEqual([
      'first',
      'second',
    ]);
    expect(result.artifact.captions).toEqual([]);
    expect(result.artifact.transitions).toEqual([]);
    expect(result.artifact.audio).toEqual([]);
  });

  it('rejects an empty scene list', async () => {
    const compiler = createTestVideoCompiler();
    const result = await compiler.compile(
      { specVersion: '1', videoId: 'empty', scenes: [] },
      createVideoTestContext(),
    );
    expect(result.ok).toBe(false);
    expect(result.ok ? [] : result.errors.map((error) => error.code)).toContain('VIDEO_SCENES_EMPTY');
  });

  it('rejects duplicate scene ids before compiling any node', async () => {
    const compiler = createTestVideoCompiler();
    const intent: VideoIntent = {
      specVersion: '1',
      videoId: 'duplicates',
      scenes: [
        { id: 'same', node: createSequentialSceneNode('first-node', 10) },
        { id: 'same', node: createSequentialSceneNode('second-node', 20) },
      ],
    };
    const result = await compiler.compile(intent, createVideoTestContext());
    expect(result.ok).toBe(false);
    expect(result.ok ? [] : result.errors.map((error) => error.code)).toContain(
      'VIDEO_SCENE_ID_DUPLICATE',
    );
    expect(result.ok ? [] : result.errors.map((error) => error.path)).toContain('$.scenes[1].id');
  });

  it('rejects a scene id that collides with a node id from another scene', async () => {
    const compiler = createTestVideoCompiler();
    const intent: VideoIntent = {
      specVersion: '1',
      videoId: 'collision',
      scenes: [
        { id: 'shared', node: createSequentialSceneNode('node-one', 10) },
        { id: 'second', node: createSequentialSceneNode('shared', 20) },
      ],
    };
    const result = await compiler.compile(intent, createVideoTestContext());
    expect(result.ok).toBe(false);
    expect(result.ok ? [] : result.errors.map((error) => error.code)).toContain(
      'VIDEO_SCENE_ID_CONFLICT',
    );
    expect(result.ok ? [] : result.errors.map((error) => error.path)).toContain('$.scenes[0].id');
  });

  it('propagates child compile failures with scene-prefixed structured diagnostics', async () => {
    const compiler = createTestVideoCompiler();
    const brokenNode = {
      specVersion: '5',
      nodeId: 'broken',
      children: [{ id: 'x', type: 'nonsense' }],
    } as unknown as NodeIntent;
    const intent: VideoIntent = {
      specVersion: '1',
      videoId: 'failure',
      scenes: [
        { id: 'good-scene', node: createSequentialSceneNode('good', 10) },
        { id: 'broken-scene', node: brokenNode },
      ],
    };
    const result = await compiler.compile(intent, createVideoTestContext());
    expect(result.ok).toBe(false);
    if (result.ok) throw new Error('unreachable');
    expect(result.errors).toContainEqual(
      expect.objectContaining({
        code: 'UNSUPPORTED_CHILD_KIND',
        phase: 'intent',
        severity: 'error',
        path: '$.scenes[1].node.children[0].type',
        ref: 'broken-scene',
      }),
    );
  });

  it('produces contiguous, non-overlapping windows for more than two scenes', async () => {
    const compiler = createTestVideoCompiler();
    const intent: VideoIntent = {
      specVersion: '1',
      videoId: 'three-scenes',
      scenes: [
        { id: 'a', node: createSequentialSceneNode('node-a', 10) },
        { id: 'b', node: createSequentialSceneNode('node-b', 20) },
        { id: 'c', node: createSequentialSceneNode('node-c', 30) },
      ],
    };
    const result = await compiler.compile(intent, createVideoTestContext());
    requireSuccess(result);

    const windows = result.artifact.scenes.map((scene) => scene.window);
    expect(windows).toEqual([
      { start: 0, end: 10 },
      { start: 10, end: 30 },
      { start: 30, end: 60 },
    ]);
    expect(result.artifact.frameCount).toBe(60);
    for (const [index, window] of windows.entries()) {
      expect(window.start).toBe(index === 0 ? 0 : windows[index - 1]?.end);
      expect(window.start).toBeLessThan(window.end);
    }
    for (const [leftIndex, left] of windows.entries()) {
      for (const [rightIndex, right] of windows.entries()) {
        if (rightIndex <= leftIndex) continue;
        expect(left.end).toBeLessThanOrEqual(right.start);
      }
    }
  });

  it('sorts and de-duplicates assets across scene bundles', async () => {
    const compiler = createTestVideoCompiler({
      assets: {
        zebra: { mimeType: 'image/png', intrinsicSize: { width: 100, height: 60 } },
        alpha: { mimeType: 'image/png', intrinsicSize: { width: 50, height: 50 } },
      },
    });
    const intent: VideoIntent = {
      specVersion: '1',
      videoId: 'asset-order',
      scenes: [
        { id: 'first', node: createImageSceneNode('first-image', 10, ['zebra']) },
        { id: 'second', node: createImageSceneNode('second-image', 20, ['zebra', 'alpha']) },
      ],
    };
    const result = await compiler.compile(intent, createVideoTestContext());
    requireSuccess(result);

    expect(result.artifact.assets.map((asset) => asset.assetId)).toEqual(['alpha', 'zebra']);
    expect(result.artifact.assets).toHaveLength(2);
  });

  it('is byte-identical for identical input across fresh compilers', async () => {
    const first = await createTestVideoCompiler().compile(
      twoSceneVideoIntent(),
      createVideoTestContext(),
    );
    const second = await createTestVideoCompiler().compile(
      twoSceneVideoIntent(),
      createVideoTestContext(),
    );
    requireSuccess(first);
    requireSuccess(second);
    expect(serializeVideoArtifact(first.artifact)).toBe(serializeVideoArtifact(second.artifact));
  });

  it('only consumes the public NodeCompiler API and publishes no private scene state', async () => {
    const delegate = createTestNodeCompiler();
    const calls: Array<{ intent: unknown; context: unknown }> = [];
    const trapped: NodeCompiler = new Proxy(delegate, {
      get(target, property) {
        if (property === 'compile') {
          return (intent: unknown, context: unknown) => {
            calls.push({ intent, context });
            return target.compile(intent, context);
          };
        }
        throw new Error(`Video composer accessed non-public NodeCompiler member ${String(property)}`);
      },
    });

    const compiler = createVideoCompiler({ services: { node: trapped } });
    const result = await compiler.compile(twoSceneVideoIntent(), createVideoTestContext());
    requireSuccess(result);

    expect(calls).toHaveLength(2);
    expect((calls[0]?.intent as NodeIntent).nodeId).toBe('first');
    expect((calls[1]?.intent as NodeIntent).nodeId).toBe('second');
    const scene: VideoScene = result.artifact.scenes[0] as VideoScene;
    expect(Object.keys(scene)).toEqual(['id', 'window', 'bundle']);
    expect(Object.keys(scene.bundle)).toEqual(['artifact', 'children']);
  });
});
