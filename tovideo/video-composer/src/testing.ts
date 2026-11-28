import type { NodeCompiler, NodeIntent } from 'semantic-node-compiler';
import { createNodeCompiler } from 'semantic-node-compiler';
import type { FakeAssetDefinition } from 'semantic-node-compiler/testing';
import {
  createFakeAssetProvider,
  createFakeMeasurementProvider,
} from 'semantic-node-compiler/testing';

import type { VideoContext, VideoIntent } from './contract/video.js';
import type { VideoCompiler } from './compiler/create-video-compiler.js';
import { createVideoCompiler } from './compiler/create-video-compiler.js';
import type { NarrationProvider } from './providers/narration.js';
import type { CaptionProvider } from './providers/captions.js';
import {
  createFakeCaptionProvider,
  createFakeNarrationProvider,
  FAKE_NARRATION_CUES,
  FAKE_NARRATION_FRAME_COUNT,
} from './providers/fakes.js';

export {
  createFakeCaptionProvider,
  createFakeNarrationProvider,
  FAKE_NARRATION_CUES,
  FAKE_NARRATION_FRAME_COUNT,
};

export interface CreateTestVideoCompilerOptions {
  /** Optional deterministic fake asset table for image/video-bearing scenes. */
  assets?: Record<string, FakeAssetDefinition>;
  /** Supply an already created public NodeCompiler instead of the fake-backed one. */
  node?: NodeCompiler;
  /** Omit to use the deterministic 96-frame fake; null to inject none. */
  narration?: NarrationProvider | null;
  /** Omit to use identity segmentation; null to inject none. */
  captions?: CaptionProvider | null;
}

/**
 * Wraps the real public Node Compiler with the official deterministic SPI
 * fakes. Tests still exercise the production compiler pipeline; only asset and
 * measurement providers are substituted.
 */
export function createTestNodeCompiler(
  options: CreateTestVideoCompilerOptions = {},
): NodeCompiler {
  return options.node ?? createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(
        options.assets !== undefined ? { assets: options.assets } : {},
      ),
      measurements: createFakeMeasurementProvider(),
    },
  });
}

export function createTestVideoCompiler(
  options: CreateTestVideoCompilerOptions = {},
): VideoCompiler {
  const narration = options.narration === null
    ? undefined
    : options.narration ?? createFakeNarrationProvider();
  const captions = options.captions === null
    ? undefined
    : options.captions ?? createFakeCaptionProvider();
  return createVideoCompiler({
    services: {
      node: createTestNodeCompiler(options),
      ...(narration !== undefined ? { narration } : {}),
      ...(captions !== undefined ? { captions } : {}),
    },
  });
}

/** Minimal deterministic scene node used across video-composer tests. */
export function createSequentialSceneNode(nodeId: string, end: number): NodeIntent {
  return {
    specVersion: '5',
    nodeId,
    children: [
      { id: 'title', type: 'text', text: nodeId, textStyle: 'title' },
    ],
    timeline: { end },
  };
}

/** Scene node with one image per asset id, useful for asset publication tests. */
export function createImageSceneNode(
  nodeId: string,
  end: number,
  assetIds: readonly string[],
): NodeIntent {
  return {
    specVersion: '5',
    nodeId,
    children: assetIds.map((asset, index) => ({
      id: `image-${index}`,
      type: 'image',
      asset,
      fit: 'contain',
      size: 'medium',
    })),
    timeline: { end },
  };
}

/** The deterministic 30 + 45 frame fixture from the Task 12 plan. */
export function twoSceneVideoIntent(videoId = 'two-scenes'): VideoIntent {
  return {
    specVersion: '1',
    videoId,
    scenes: [
      { id: 'first', node: createSequentialSceneNode('first', 30) },
      { id: 'second', node: createSequentialSceneNode('second', 45) },
    ],
  };
}

/** The frozen baseline context used by every video test. */
export function createVideoTestContext(overrides: Partial<VideoContext> = {}): VideoContext {
  return {
    viewport: overrides.viewport ?? { width: 960, height: 540 },
    frameRate: overrides.frameRate ?? { numerator: 30, denominator: 1 },
    styleRef: overrides.styleRef ?? { name: 'default', version: '1' },
    algorithmSetVersion: overrides.algorithmSetVersion ?? 'studio-default@4',
    seed: overrides.seed ?? 42,
  };
}
