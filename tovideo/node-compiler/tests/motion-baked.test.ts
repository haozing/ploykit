import { describe, expect, it } from 'vitest';

import { createNodeCompiler, type CompileResult, type NodeArtifact } from '../src/index.js';
import { STUDIO_DEFAULT_MOTION_V2_SET_VERSION } from '../src/solver/default-algorithms.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT } from './helpers.js';

/**
 * P0-a: baked-curve motion presets (`fade-in@v2` / `pop-in@v2` / `slide-in@v2`).
 * The Artifact ABI stays linear-between-keys; the curve is baked into densely
 * sampled keys at compile time. Assertions lock the designed motion character:
 * decelerating fades, spring overshoot settling exactly at 1.0, and strictly
 * increasing integer frames.
 */

const V5_CONTEXT = { ...BASE_CONTEXT, algorithmSetVersion: STUDIO_DEFAULT_MOTION_V2_SET_VERSION } as const;

function compiler(): ReturnType<typeof createNodeCompiler> {
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
    },
  });
}

function ok(result: CompileResult): NodeArtifact {
  if (!result.ok) throw new Error(result.errors.map((item) => `${item.code}@${item.path}: ${item.message}`).join(', '));
  return result.artifact;
}

function intentFor(preset: string, id: string) {
  return {
    specVersion: '5',
    nodeId: 'baked-motion',
    layout: { mode: 'free' },
    children: [
      {
        id: 'card',
        type: 'rect',
        frame: { x: 100, y: 100, width: 300, height: 180 },
        fill: '#dbeafe',
        role: 'data',
      },
    ],
    motions: [{ id, preset, target: 'card', duration: { frames: 30 } }] as const,
    timeline: { end: 60 },
  } as const;
}

function trackOf(artifact: NodeArtifact, target: string) {
  const track = artifact.motion.tracks.find((item) => item.target === target);
  if (track === undefined) throw new Error(`missing track ${target}`);
  return track;
}

describe('baked-curve motion presets (P0-a)', () => {
  it('fade-in v2 bakes a decelerating curve into strictly increasing keys', async () => {
    const artifact = ok(await compiler().compile(intentFor('fade-in', 'm'), V5_CONTEXT));
    const track = trackOf(artifact, 'card.opacity');
    expect(track.keys.length).toBeGreaterThanOrEqual(6);
    expect(track.keys[0]).toEqual({ frame: 0, value: 0 });
    expect(track.keys[track.keys.length - 1]).toEqual({ frame: 30, value: 1 });
    for (let i = 1; i < track.keys.length; i += 1) {
      const previous = track.keys[i - 1]!;
      const current = track.keys[i]!;
      expect(current.frame).toBeGreaterThan(previous.frame);
      expect(current.value).toBeGreaterThanOrEqual(previous.value);
    }
    // Early progress beats linear: at 1/3 of the window, cubic-out is at ~70%.
    const third = track.keys.filter((key) => key.frame <= 10).at(-1);
    expect(third?.value).toBeGreaterThan(0.55);
  });

  it('pop-in v2 springs: overshoot above 1.0, settles exactly at 1.0', async () => {
    const artifact = ok(await compiler().compile(intentFor('pop-in', 'm'), V5_CONTEXT));
    const scaleX = trackOf(artifact, 'card.scaleX');
    const values = scaleX.keys.map((key) => key.value);
    expect(scaleX.keys[0]?.value).toBe(0.6);
    expect(values[values.length - 1]).toBe(1);
    expect(Math.max(...values)).toBeGreaterThan(1);
    expect(Math.max(...values)).toBeLessThanOrEqual(1.25);
    for (let i = 1; i < scaleX.keys.length; i += 1) {
      const previous = scaleX.keys[i - 1]!;
      const current = scaleX.keys[i]!;
      expect(current.frame).toBeGreaterThan(previous.frame);
    }
    expect(scaleX.easing).toBe('linear');
  });

  it('slide-in v2 decelerates the travel (quint)', async () => {
    const artifact = ok(await compiler().compile(intentFor('slide-in', 'm'), V5_CONTEXT));
    const translateX = trackOf(artifact, 'card.translateX');
    expect(translateX.keys[0]).toEqual({ frame: 0, value: -48 });
    expect(translateX.keys[translateX.keys.length - 1]).toEqual({ frame: 30, value: 0 });
    // At 1/3 of the window, quint-out has covered ~87% of the distance.
    const third = translateX.keys.filter((key) => key.frame <= 10).at(-1);
    expect(third?.value).toBeGreaterThan(-10);
  });

  it('same input compiles byte-identically (curve is a pure function)', async () => {
    const { artifactHash } = await import('../src/artifacts.js');
    const first = ok(await compiler().compile(intentFor('fade-in', 'm'), V5_CONTEXT));
    const second = ok(await compiler().compile(intentFor('fade-in', 'm'), V5_CONTEXT));
    expect(artifactHash(second)).toBe(artifactHash(first));
  });

  it('the default set still selects v1 (opt-in discipline intact)', async () => {
    const artifact = ok(await compiler().compile(
      {
        specVersion: '5',
        nodeId: 'v1-default',
        layout: { mode: 'free' },
        children: [{ id: 'c', type: 'rect', frame: { x: 0, y: 0, width: 10, height: 10 } }],
        motions: [{ id: 'm', preset: 'fade-in', target: 'c', duration: { frames: 12 } }],
        timeline: { end: 24 },
      },
      BASE_CONTEXT,
    ));
    const track = trackOf(artifact, 'c.opacity');
    expect(track.keys.length).toBe(2);
  });
});
