import { pathToFileURL } from 'node:url';

import type { VideoArtifact, VideoContext, VideoIntent } from '../src/index.js';
import { createVideoCompiler } from '../src/index.js';
import { createFakeCaptionProvider, createFakeNarrationProvider } from '../src/providers/fakes.js';
import { createExplainerDefinitionRegistry } from 'explainer-pack';
import { createNodeCompiler } from 'semantic-node-compiler';
import {
  createFakeAssetProvider,
  createFakeMeasurementProvider,
} from 'semantic-node-compiler/testing';

export const complexExplainerContext: VideoContext = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: 'studio-default@4',
  seed: 42,
};

export const verticalExplainerContext: VideoContext = {
  ...complexExplainerContext,
  viewport: { width: 540, height: 960 },
};

// Each non-final scene ends its speech 30 frames before the scene boundary:
// that is the transition overlap, so the next scene's first cue (at local 0)
// starts exactly when this scene's voice has finished.
const NARRATION = {
  'voice-hook': {
    frameCount: 210,
    cues: [
      { id: 'hook-1', text: '复杂概念，也可以被看懂。', window: { start: 0, end: 90 } },
      { id: 'hook-2', text: '关键是把它拆成一条清晰的证据链。', window: { start: 90, end: 180 } },
    ],
  },
  'voice-problem': {
    frameCount: 240,
    cues: [
      { id: 'problem-1', text: '先看真实界面，问题往往藏在一个小角落。', window: { start: 0, end: 120 } },
      { id: 'problem-2', text: '把注意力引到那里，观众才跟得上。', window: { start: 120, end: 210 } },
    ],
  },
  'voice-mechanism': {
    frameCount: 270,
    cues: [
      { id: 'mechanism-1', text: '第一步，收集原始信号。', window: { start: 0, end: 80 } },
      { id: 'mechanism-2', text: '第二步，把信号压缩成可比较的结构。', window: { start: 80, end: 180 } },
      { id: 'mechanism-3', text: '第三步，用结论驱动下一步行动。', window: { start: 180, end: 240 } },
    ],
  },
  'voice-evidence': {
    frameCount: 240,
    cues: [
      { id: 'evidence-1', text: '证据要能证明当前论点，而不是堆满屏幕。', window: { start: 0, end: 120 } },
      { id: 'evidence-2', text: '最大的那根柱子，就是结论。', window: { start: 120, end: 210 } },
    ],
  },
  'voice-demo': {
    frameCount: 270,
    cues: [
      { id: 'demo-1', text: '镜头推近产品画面。', window: { start: 0, end: 90 } },
      { id: 'demo-2', text: '让界面自己说明操作路径。', window: { start: 90, end: 180 } },
      { id: 'demo-3', text: '最后停在最终状态。', window: { start: 180, end: 240 } },
    ],
  },
  'voice-summary': {
    frameCount: 210,
    cues: [
      { id: 'summary-1', text: '回顾三点：先定位，再解释，最后证明。', window: { start: 0, end: 110 } },
      { id: 'summary-2', text: '一条复杂的解说视频，就这样成立。', window: { start: 110, end: 210 } },
    ],
  },
} as const;

const SCENE_FRAMES = [210, 240, 270, 240, 270, 210] as const;
const TRANSITION_OVERLAP = 30;
const TOTAL_FRAMES = SCENE_FRAMES.reduce((sum, frames) => sum + frames, 0)
  - TRANSITION_OVERLAP * (SCENE_FRAMES.length - 1);

function narrationTimeline(): { end: { op: 'latest'; refs: string[] } } {
  return { end: { op: 'latest', refs: ['narration.end'] } };
}

export function complexExplainerIntent(): VideoIntent {
  const hook = {
    specVersion: '5' as const,
    nodeId: 'hook',
    layout: { mode: 'overlay' as const },
    children: [
      {
        id: 'hook-title',
        type: 'text' as const,
        text: '复杂概念，也可以被看懂',
        textStyle: 'title' as const,
        role: 'title' as const,
        size: 'large' as const,
        place: { at: 'center' as const, offset: { y: -46 } },
      },
      {
        id: 'hook-sub',
        type: 'text' as const,
        text: '把问题拆成一条可验证的证据链',
        textStyle: 'body' as const,
        role: 'label' as const,
        size: 'medium' as const,
        place: { at: 'center' as const, offset: { y: 52 } },
      },
      {
        id: 'hook-badge',
        type: 'shape' as const,
        shape: 'badge',
        role: 'decoration' as const,
        size: { width: 'small' as const, height: 'small' as const },
        place: { at: 'bottom' as const },
      },
    ],
    motions: [
      { id: 'hook-title-in', preset: 'pop-in' as const, target: 'hook-title' },
      { id: 'hook-sub-in', preset: 'slide-in' as const, target: 'hook-sub' },
      { id: 'hook-badge-in', preset: 'stagger-in' as const, target: 'hook-badge' },
    ],
    timeline: narrationTimeline(),
  };

  const problem = {
    specVersion: '5' as const,
    nodeId: 'problem',
    layout: { mode: 'flow' as const, gap: 'normal' as const },
    children: [
      {
        id: 'problem-title',
        type: 'text' as const,
        text: '问题藏在一个被忽略的角落',
        textStyle: 'title' as const,
        role: 'title' as const,
      },
      {
        id: 'problem-shot',
        type: 'node-instance' as const,
        definition: 'annotated-image',
        inputs: { asset: 'screenshot.png', note: '点击这里开始' },
        size: 'large' as const,
      },
    ],
    motions: [
      { id: 'problem-title-in', preset: 'fade-in' as const, target: 'problem-title' },
      { id: 'problem-shot-in', preset: 'zoom-to' as const, target: 'problem-shot' },
    ],
    timeline: narrationTimeline(),
  };

  const mechanism = {
    specVersion: '5' as const,
    nodeId: 'mechanism',
    layout: { mode: 'overlay' as const },
    children: [
      {
        id: 'mechanism-title',
        type: 'text' as const,
        text: '三步，把噪音变成结构',
        textStyle: 'title' as const,
        role: 'title' as const,
        size: 'medium' as const,
        place: { at: 'top' as const },
      },
      ...(['left', 'center', 'right'] as const).map((anchor, index) => ({
        id: `step-${index + 1}-card`,
        type: 'rect' as const,
        fill: 'surface' as const,
        stroke: 'accent' as const,
        strokeWidth: 2 as const,
        radius: 18,
        role: 'data' as const,
        size: { width: 'small' as const, height: 'medium' as const },
        place: { at: anchor, offset: { y: 60 } },
      })),
      ...(['left', 'center', 'right'] as const).map((anchor, index) => ({
        id: `step-${index + 1}-label`,
        type: 'text' as const,
        text: ['1  收集信号', '2  压缩结构', '3  驱动行动'][index] as string,
        textStyle: 'label' as const,
        role: 'label' as const,
        size: 'small' as const,
        place: { at: anchor, offset: { y: 60 } },
      })),
    ],
    relations: [],
    motions: [
      { id: 'mechanism-title-in', preset: 'fade-in' as const, target: 'mechanism-title' },
      { id: 'step-cards-in', preset: 'stagger-in' as const, target: ['step-1-card', 'step-2-card', 'step-3-card'] },
      { id: 'step-labels-in', preset: 'fade-in' as const, target: ['step-1-label', 'step-2-label', 'step-3-label'] },
    ],
    timeline: narrationTimeline(),
  };

  const evidence = {
    specVersion: '5' as const,
    nodeId: 'evidence',
    layout: { mode: 'flow' as const, gap: 'normal' as const },
    children: [
      {
        id: 'evidence-title',
        type: 'text' as const,
        text: '证据只证明当前论点',
        textStyle: 'title' as const,
        role: 'title' as const,
      },
      {
        id: 'evidence-chart',
        type: 'node-instance' as const,
        definition: 'bar-chart',
        inputs: {
          values: [12, 18, 26, 34, 41],
          labels: ['Q1', 'Q2', 'Q3', 'Q4', 'Now'],
          showValues: true,
          accent: 'accent',
        },
        size: 'large' as const,
      },
    ],
    motions: [
      { id: 'evidence-title-in', preset: 'fade-in' as const, target: 'evidence-title' },
      { id: 'evidence-chart-in', preset: 'pop-in' as const, target: 'evidence-chart' },
    ],
    timeline: narrationTimeline(),
  };

  const demo = {
    specVersion: '5' as const,
    nodeId: 'demo',
    layout: { mode: 'overlay' as const },
    children: [
      {
        id: 'demo-title',
        type: 'text' as const,
        text: '把镜头交给产品界面',
        textStyle: 'title' as const,
        role: 'title' as const,
        size: 'medium' as const,
        place: { at: 'top' as const },
      },
      {
        id: 'demo-rig',
        type: 'node-instance' as const,
        definition: 'camera-rig',
        inputs: { asset: 'demo.mp4', kind: 'video', framing: 'close' },
        size: 'large' as const,
        place: { at: 'center' as const, offset: { y: 36 } },
      },
    ],
    motions: [
      { id: 'demo-title-in', preset: 'fade-in' as const, target: 'demo-title' },
      { id: 'demo-rig-in', preset: 'zoom-to' as const, target: 'demo-rig' },
    ],
    timeline: narrationTimeline(),
  };

  const summary = {
    specVersion: '5' as const,
    nodeId: 'summary',
    layout: { mode: 'overlay' as const },
    children: [{
      id: 'summary-card',
      type: 'node-instance' as const,
      definition: 'summary',
      inputs: {
        title: '一条好解说，只有三步',
        points: [
          '先定位：让问题出现在具体画面里',
          '再解释：把机制拆成有方向的步骤',
          '后证明：用最少的证据支撑结论',
        ],
      },
      size: 'fill' as const,
      place: { at: 'center' as const },
    }],
    motions: [
      { id: 'summary-card-in', preset: 'pop-in' as const, target: 'summary-card' },
    ],
    timeline: narrationTimeline(),
  };

  return {
    specVersion: '1',
    videoId: 'complex-explainer',
    scenes: [
      { id: 'hook', node: hook, narrationAsset: 'voice-hook' },
      { id: 'problem', node: problem, narrationAsset: 'voice-problem' },
      { id: 'mechanism', node: mechanism, narrationAsset: 'voice-mechanism' },
      { id: 'evidence', node: evidence, narrationAsset: 'voice-evidence' },
      { id: 'demo', node: demo, narrationAsset: 'voice-demo' },
      { id: 'summary', node: summary, narrationAsset: 'voice-summary' },
    ],
    transitions: [
      { id: 'hook-problem', from: 'hook', to: 'problem', preset: 'crossfade' },
      { id: 'problem-mechanism', from: 'problem', to: 'mechanism', preset: 'crossfade' },
      { id: 'mechanism-evidence', from: 'mechanism', to: 'evidence', preset: 'crossfade' },
      { id: 'evidence-demo', from: 'evidence', to: 'demo', preset: 'crossfade' },
      { id: 'demo-summary', from: 'demo', to: 'summary', preset: 'crossfade' },
    ],
    audio: [{
      id: 'music-bed',
      assetId: 'music.wav',
      role: 'music',
      window: { start: 0, end: TOTAL_FRAMES },
      volume: [{ frame: 0, value: 0.2 }],
      mimeType: 'audio/wav',
    }],
  };
}

export async function compileComplexExplainer(
  context: VideoContext = complexExplainerContext,
): Promise<VideoArtifact> {
  const narration = createFakeNarrationProvider({ assets: NARRATION });
  const node = createNodeCompiler({
    services: {
      assets: createFakeAssetProvider({
        assets: {
          'screenshot.png': {
            mimeType: 'image/png',
            intrinsicSize: { width: 1280, height: 720 },
          },
          'demo.mp4': {
            mimeType: 'video/mp4',
            intrinsicSize: { width: 1280, height: 720 },
            media: {
              durationSeconds: { numerator: 9, denominator: 1 },
              sourceFrameRate: { numerator: 30, denominator: 1 },
              hasAudio: false,
            },
          },
        },
      }),
      measurements: createFakeMeasurementProvider(),
      definitions: createExplainerDefinitionRegistry(),
    },
  });
  const compiler = createVideoCompiler({
    services: {
      node,
      narration,
      captions: createFakeCaptionProvider(),
    },
  });
  const result = await compiler.compile(complexExplainerIntent(), context);
  if (!result.ok) {
    throw new Error(result.errors.map((error) => `${error.code}@${error.path}: ${error.message}`).join('\n'));
  }
  return result.artifact;
}

async function main(): Promise<void> {
  const horizontal = await compileComplexExplainer(complexExplainerContext);
  const vertical = await compileComplexExplainer(verticalExplainerContext);
  console.log(`horizontal: ${horizontal.frameCount} frames ${horizontal.viewport.width}x${horizontal.viewport.height}`);
  console.log(`vertical: ${vertical.frameCount} frames ${vertical.viewport.width}x${vertical.viewport.height}`);
  console.log(`scenes: ${horizontal.scenes.map((scene) => scene.id).join(', ')}`);
  console.log(`captions: ${horizontal.captions.length}; audio: ${horizontal.audio.length}`);
}

if (process.argv[1] !== undefined
  && import.meta.url === pathToFileURL(process.argv[1]).href) {
  await main();
}
