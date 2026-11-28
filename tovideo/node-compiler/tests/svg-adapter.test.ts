import { describe, expect, it } from 'vitest';

import { renderArtifactToSvg, renderBundleToSvg } from '../examples/svg-adapter.js';
import { BASE_CONTEXT, DEMO_INTENT, makeCompiler } from './helpers.js';

describe('example adapter: SVG consumes only the artifact', () => {
  it('在默认风格下按帧渲染矩形、文本与连接线', async () => {
    const result = await makeCompiler().compile(DEMO_INTENT, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;

    const svg = renderArtifactToSvg(result.artifact, 6);
    expect(svg.startsWith('<svg')).toBe(true);
    expect(svg).toContain('width="960" height="540"');
    expect(svg).toContain('<rect');
    expect(svg).toContain('两种渲染方案对比');
    // card fade-in is halfway at frame 6
    expect(svg).toContain('opacity="0.5"');
    // connector has not started at frame 6
    expect(svg).not.toContain('<polyline points="400,260');
  });

  it('draw 进度与 hold 语义按 artifact 轨道采样', async () => {
    const result = await makeCompiler().compile(DEMO_INTENT, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;

    const early = renderArtifactToSvg(result.artifact, 12);
    const mid = renderArtifactToSvg(result.artifact, 20);
    const late = renderArtifactToSvg(result.artifact, 40);
    expect(early).not.toContain('<polyline');
    expect(mid).toContain('<polyline');
    expect(late).toContain('<polyline');
  });

  it('hand-drawn 风格渲染纸底与逐帧抖动折线', async () => {
    const result = await makeCompiler().compile({ ...DEMO_INTENT, style: 'hand-drawn' }, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const svg = renderArtifactToSvg(result.artifact, 30);
    expect(svg).toContain('fill="#fffdf5"');
    expect(svg).toContain('<polyline');
    const frameA = renderArtifactToSvg(result.artifact, 30);
    const frameB = renderArtifactToSvg(result.artifact, 33);
    expect(frameA).not.toBe(frameB);
  });

  it('叶子 bundle 与叶子 Artifact 渲染结果一致', async () => {
    const result = await makeCompiler().compile(DEMO_INTENT, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(renderBundleToSvg({ artifact: result.artifact, children: [] }, 6))
      .toBe(renderArtifactToSvg(result.artifact, 6));
  });

  it('组合场景用 renderBundleToSvg 递归渲染子节点', async () => {
    const result = await makeCompiler().compile({
      specVersion: '5',
      nodeId: 'composition',
      layout: { mode: 'free' },
      children: [
        {
          id: 'card-a',
          type: 'node-instance',
          definition: 'card',
          inputs: { title: '方案 A', accent: '#3e7bfa' },
          frame: { x: 80, y: 100, width: 280, height: 180 },
        },
        {
          id: 'card-b',
          type: 'node-instance',
          definition: 'card',
          inputs: { title: '方案 B', accent: '#2f9e44' },
          frame: { x: 600, y: 100, width: 280, height: 180 },
        },
      ],
      timeline: { end: 60 },
    }, { ...BASE_CONTEXT, viewport: { width: 960, height: 540 } });
    expect(result.ok).toBe(true);
    if (!result.ok) return;

    const svg = renderBundleToSvg({ artifact: result.artifact, children: result.children }, 6);
    expect(svg).toContain('<g transform="translate(80 100)"');
    expect(svg).toContain('<g transform="translate(600 100)"');
    expect(svg).toContain('方案 A');
    expect(svg).toContain('方案 B');
    // 子节点在自身局部帧里渲染：容器透明度来自父节点轨道。
    expect(svg).toContain('opacity="0.5"');
  });
});
