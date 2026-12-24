import { describe, expect, it } from 'vitest';

import type { NodeArtifact, RelationPart } from '../src/index.js';
import { normalizeRelationResult } from '../src/index.js';
import { validateArtifact } from '../src/artifacts.js';
import { BASE_CONTEXT, DEMO_INTENT, makeCompiler } from './helpers.js';

async function demoArtifact(): Promise<NodeArtifact> {
  const result = await makeCompiler().compile(DEMO_INTENT, BASE_CONTEXT);
  if (!result.ok) throw new Error(`expected ok, got ${result.errors.map((item) => item.code).join(', ')}`);
  return result.artifact;
}

describe('relation parts: normalization', () => {
  it('normalizes a legacy connect result into one connector Path part', () => {
    const normalized = normalizeRelationResult({
      path: { points: [{ x: 0, y: 0 }, { x: 100, y: 0 }] },
      fromAnchor: 'right',
      toAnchor: 'left',
      length: 100,
      bbox: { x: 0, y: 0, width: 100, height: 1 },
      capabilities: ['svg-path'],
    }, 'flow');
    expect(normalized.parts).toEqual([{
      type: 'path',
      id: 'flow.path',
      role: 'connector',
      path: { points: [{ x: 0, y: 0 }, { x: 100, y: 0 }] },
    }]);
    expect(normalized.length).toBe(100);
    expect(normalized.fromAnchor).toBe('right');
  });

  it('passes through new parts and derives missing length from the first path', () => {
    const parts: RelationPart[] = [
      {
        type: 'path',
        id: 'note.leader',
        role: 'leader',
        path: { points: [{ x: 0, y: 0 }, { x: 30, y: 40 }] },
      },
      {
        type: 'text',
        id: 'note.text',
        frame: { x: 30, y: 40, width: 120, height: 24 },
        text: '点击这里开始',
        textStyle: 'label',
      },
      {
        type: 'region',
        id: 'note.region',
        frame: { x: 10, y: 10, width: 100, height: 80 },
        shape: 'rect',
        role: 'highlight',
      },
    ];
    const normalized = normalizeRelationResult({
      parts,
      bbox: { x: 0, y: 0, width: 150, height: 120 },
      capabilities: ['svg-path', 'rect', 'text'],
    }, 'note');
    expect(normalized.parts).toBe(parts);
    expect(normalized.length).toBe(50);
  });
});

describe('relation parts: compiled artifact', () => {
  it('publishes connect as a stable connector Path part', async () => {
    const artifact = await demoArtifact();
    const relation = artifact.scene.relations[0];
    expect(relation?.parts).toHaveLength(1);
    expect(relation?.parts?.[0]).toMatchObject({
      type: 'path',
      id: 'flow.path',
      role: 'connector',
    });
    if (relation?.parts?.[0]?.type === 'path') {
      expect(relation.parts[0].path.points).toEqual(relation.path.points);
    }
    expect(validateArtifact(artifact)).toEqual([]);
  });

  it('rejects duplicate part ids in the artifact', async () => {
    const artifact = JSON.parse(JSON.stringify(await demoArtifact())) as NodeArtifact;
    const relation = artifact.scene.relations[0];
    if (relation === undefined) throw new Error('missing relation');
    const duplicate = (relation.parts?.[0] as RelationPart | undefined) ?? {
      type: 'path' as const,
      id: 'flow.path',
      role: 'connector' as const,
      path: { points: [{ x: 0, y: 0 }, { x: 1, y: 1 }] },
    };
    relation.parts = [...(relation.parts ?? []), {
      type: 'region',
      id: duplicate.id,
      frame: { x: 10, y: 10, width: 20, height: 20 },
      shape: 'rect',
      role: 'highlight',
    } as RelationPart];
    expect(validateArtifact(artifact).map((item) => item.code))
      .toContain('ARTIFACT_RELATION_PART_DUPLICATE');
  });

  it('rejects a relation text part outside the viewport', async () => {
    const artifact = JSON.parse(JSON.stringify(await demoArtifact())) as NodeArtifact;
    const relation = artifact.scene.relations[0];
    if (relation === undefined) throw new Error('missing relation');
    relation.parts = [{ ...(relation.parts?.[0] as RelationPart) }, {
      type: 'text',
      id: 'flow.overflow',
      frame: { x: 900, y: 10, width: 200, height: 30 },
      text: '越界标注',
      textStyle: 'label',
    }] as RelationPart[];
    expect(validateArtifact(artifact).map((item) => item.code))
      .toContain('ARTIFACT_RELATION_PART_INVALID');
  });

  it('rejects an empty text part and an unknown part type at the schema gate', async () => {
    const artifact = JSON.parse(JSON.stringify(await demoArtifact())) as NodeArtifact;
    const relation = artifact.scene.relations[0];
    if (relation === undefined) throw new Error('missing relation');
    relation.parts = [{
      type: 'text',
      id: 'flow.empty',
      frame: { x: 10, y: 10, width: 80, height: 20 },
      text: '',
      textStyle: 'label',
    }] as RelationPart[];
    expect(validateArtifact(artifact).length).toBeGreaterThan(0);

    relation.parts = [{ type: 'blob', id: 'flow.blob' } as unknown as RelationPart];
    expect(validateArtifact(artifact).length).toBeGreaterThan(0);
  });

  it('renders every path and text part, not only the legacy path field', async () => {
    const artifact = JSON.parse(JSON.stringify(await demoArtifact())) as NodeArtifact;
    const relation = artifact.scene.relations[0];
    if (relation === undefined) throw new Error('missing relation');
    const first = relation.parts?.[0] as Extract<RelationPart, { type: 'path' }>;
    relation.parts = [
      first,
      {
        type: 'path',
        id: 'flow.second-path',
        role: 'leader',
        path: { points: [{ x: 420, y: 300 }, { x: 460, y: 340 }] },
      },
      {
        type: 'text',
        id: 'flow.note',
        frame: { x: 420, y: 300, width: 160, height: 28 },
        text: '独立文字部件',
        textStyle: 'label',
      },
    ];
    expect(validateArtifact(artifact)).toEqual([]);
    const { renderArtifactToSvg } = await import('../renderer/svg.js');
    const svg = renderArtifactToSvg(artifact, 89);
    expect(svg).toContain('420,300 460,340');
    expect(svg).toContain('独立文字部件');
  }, 15000);
});
