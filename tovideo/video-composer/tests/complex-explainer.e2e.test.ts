import { describe, expect, it } from 'vitest';

import { validateArtifact } from 'semantic-node-compiler/artifacts';
import {
  ARTIFACT_PROTOCOL_VERSION,
  INTENT_SPEC_VERSION,
} from 'semantic-node-compiler';

import {
  compileComplexExplainer,
  complexExplainerContext,
  verticalExplainerContext,
} from '../examples/complex-explainer.js';
import {
  parseVideoArtifact,
  serializeVideoArtifact,
  validateVideoArtifact,
} from '../src/index.js';

describe('complex explainer sample', () => {
  it('compiles six scenes with narration, captions, transitions and audio', async () => {
    const video = await compileComplexExplainer(complexExplainerContext);
    expect(video.scenes.map((scene) => scene.id)).toEqual([
      'hook', 'problem', 'mechanism', 'evidence', 'demo', 'summary',
    ]);
    expect(video.viewport).toEqual({ width: 960, height: 540 });
    expect(video.frameCount).toBe(1290);
    expect(video.captions.length).toBeGreaterThanOrEqual(12);
    expect(video.captions.every((cue) => cue.window.start < cue.window.end)).toBe(true);
    expect(video.audio.some((clip) => clip.role === 'music')).toBe(true);
    expect(video.audio.some((clip) => clip.role === 'narration')).toBe(true);
    expect(video.transitions).toHaveLength(5);
    expect(validateVideoArtifact(JSON.parse(JSON.stringify(video)))).toEqual([]);
    const restored = parseVideoArtifact(serializeVideoArtifact(video));
    expect(restored.scenes.map((scene) => scene.id)).toEqual(video.scenes.map((scene) => scene.id));
  });

  it('recompiles for 9:16 instead of stretching the 16:9 artifact', async () => {
    const horizontal = await compileComplexExplainer(complexExplainerContext);
    const vertical = await compileComplexExplainer(verticalExplainerContext);
    expect(vertical.viewport).toEqual({ width: 540, height: 960 });
    expect(vertical.frameCount).toBe(horizontal.frameCount);
    expect(vertical.scenes.map((scene) => scene.id)).toEqual(horizontal.scenes.map((scene) => scene.id));
    const verticalElementIds = vertical.scenes[0]?.bundle.artifact.scene.elements.map((element) => element.id);
    const horizontalElementIds = horizontal.scenes[0]?.bundle.artifact.scene.elements.map((element) => element.id);
    expect(verticalElementIds).toEqual(horizontalElementIds);
    expect(validateVideoArtifact(JSON.parse(JSON.stringify(vertical)))).toEqual([]);
  });

  it('publishes Intent 5 and Artifact 9, and rejects the previous versions', async () => {
    expect(INTENT_SPEC_VERSION).toBe('5');
    expect(ARTIFACT_PROTOCOL_VERSION).toBe('9');
    const video = await compileComplexExplainer(complexExplainerContext);
    expect(video.scenes[0]?.bundle.artifact.protocolVersion).toBe('9');
    expect(video.scenes[0]?.bundle.artifact.provenance.intentSpecVersion).toBe('5');

    const oldIntent = {
      specVersion: '4',
      videoId: 'old',
      scenes: [{
        id: 's',
        node: { specVersion: '4', nodeId: 's', children: [], timeline: { end: 10 } },
      }],
    };
    const { createTestVideoCompiler, createVideoTestContext } = await import('../src/testing.js');
    const rejected = await createTestVideoCompiler().compile(
      oldIntent as unknown as import('../src/index.js').VideoIntent,
      createVideoTestContext(),
    );
    expect(rejected.ok).toBe(false);
    if (!rejected.ok) {
      expect(rejected.errors.map((item) => item.code)).toContain('VIDEO_INTENT_VERSION_UNSUPPORTED');
    }

    const oldArtifact = JSON.parse(JSON.stringify(video.scenes[0]?.bundle.artifact));
    oldArtifact.protocolVersion = '6';
    expect(validateArtifact(oldArtifact).map((item) => item.code)).toContain('ARTIFACT_UNSUPPORTED_VERSION');
  });
});
