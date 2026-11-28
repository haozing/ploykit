import { describe, expect, it } from 'vitest';

import { LINE_BOIL_ALGORITHM, seedFrom } from '../src/algorithms.js';
import { validateArtifact } from '../src/artifacts.js';
import { BASE_CONTEXT, DEMO_INTENT, makeCompiler } from './helpers.js';

async function compileWith(style: string, context: unknown = BASE_CONTEXT) {
  const compiler = makeCompiler();
  const result = await compiler.compile({ ...DEMO_INTENT, style }, context);
  if (!result.ok) throw new Error(`expected ok, got ${result.errors.map((item) => item.code).join(', ')}`);
  return result.artifact;
}

describe('style: hand-drawn@v1', () => {
  it('展开粗糙路径与 line boil 参数，并写入自描述的 style recipe', async () => {
    const artifact = await compileWith('hand-drawn');
    expect(artifact.scene.style).toEqual({
      stroke: 'rough',
      texture: 'paper',
      motionTexture: 'line-boil',
      seed: 42,
      background: '#fffdf5',
      roughPath: { amplitude: 2.5, segments: 10 },
      lineBoil: { algorithm: LINE_BOIL_ALGORITHM, amplitude: 1.2, cadence: 3 },
    });
    expect(artifact.requirements).toContain('line-boil');
    expect(artifact.requirements).toContain('stroke-draw');
  });

  it('records the line-boil algorithm id and rejects an unknown one', async () => {
    const artifact = await compileWith('hand-drawn');
    expect(artifact.scene.style.lineBoil?.algorithm).toBe(LINE_BOIL_ALGORITHM);

    const tampered = JSON.parse(JSON.stringify(artifact)) as { scene: { style: { lineBoil: { algorithm: string } } } };
    tampered.scene.style.lineBoil.algorithm = 'other-boil@v1';
    expect(validateArtifact(tampered).map((item) => item.code)).toContain('ARTIFACT_INVALID');
  });

  it('关系路径被确定性抖动，点数增加且端点不变', async () => {
    const artifact = await compileWith('hand-drawn');
    const relation = artifact.scene.relations[0];
    expect(relation).toBeDefined();
    if (!relation) return;
    expect(relation.path.points.length).toBe(11);
    expect(relation.length).toBeGreaterThan(160);
    expect(relation.path.points[0]).toEqual({ x: 400, y: 260 });
    expect(relation.path.points.at(-1)).toEqual({ x: 560, y: 260 });
  });

  it('相同 Intent/Context 完全可重放，seed 改变则抖动不同', async () => {
    const first = await compileWith('hand-drawn');
    const second = await compileWith('hand-drawn');
    expect(second).toEqual(first);

    const reseeded = await compileWith('hand-drawn', { ...BASE_CONTEXT, seed: 43 });
    expect(reseeded.scene.relations[0]?.path.points).not.toEqual(first.scene.relations[0]?.path.points);
    expect(reseeded.scene.style.seed).toBe(43);
  });

  it('path 元素同样烘焙粗糙点，default 风格保持原始折线', async () => {
    const intent = {
      specVersion: '5',
      nodeId: 'path-node',
      children: [
        { id: 'curve', type: 'path', points: [{ x: 50, y: 50 }, { x: 200, y: 80 }], strokeWidth: 3 },
      ],
    };
    const handDrawn = await makeCompiler().compile({ ...intent, style: 'hand-drawn' }, BASE_CONTEXT);
    expect(handDrawn.ok).toBe(true);
    if (!handDrawn.ok) return;
    const roughContent = handDrawn.artifact.scene.elements[0]?.content;
    expect(roughContent?.type).toBe('path');
    if (roughContent?.type === 'path') expect(roughContent.points.length).toBe(11);

    const clean = await makeCompiler().compile({ ...intent, style: 'default' }, BASE_CONTEXT);
    expect(clean.ok).toBe(true);
    if (!clean.ok) return;
    const cleanContent = clean.artifact.scene.elements[0]?.content;
    if (cleanContent?.type === 'path') expect(cleanContent.points.length).toBe(2);
    expect(clean.artifact.scene.style.motionTexture).toBe('stable');
    expect(clean.artifact.requirements).not.toContain('line-boil');
  });
});

describe('style: deterministic seeds', () => {
  it('seedFrom 对同一 key 稳定，对不同 key 分离', () => {
    expect(seedFrom(42, 'flow')).toBe(seedFrom(42, 'flow'));
    expect(seedFrom(42, 'flow')).not.toBe(seedFrom(42, 'other'));
    expect(seedFrom(42, 'flow')).not.toBe(seedFrom(43, 'flow'));
  });
});
