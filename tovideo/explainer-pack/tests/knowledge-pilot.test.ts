import { describe, expect, it } from 'vitest';

import { createNodeCompiler, type NodeArtifact, type NodeIntent } from 'semantic-node-compiler';
import { createFakeAssetProvider, createFakeMeasurementProvider } from 'semantic-node-compiler/testing';

import { createExplainerDefinitionRegistry, explainerPack } from '../src/index.js';
import { BASE_CONTEXT } from './helpers.js';

function compiler() {
  return createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
      definitions: createExplainerDefinitionRegistry(),
    },
  });
}

function component(definition: string, inputs: Record<string, unknown>): NodeIntent {
  return { specVersion: '5', nodeId: definition, definition, inputs } as unknown as NodeIntent;
}

describe('knowledge pilot components', () => {
  it('publishes the three definitions with catalog metadata', () => {
    for (const name of ['question-hook', 'concept-card', 'claim-evidence']) {
      const entry = explainerPack.manifest.provides.find((item) => item.name === name);
      expect(entry?.family).toBe('definition');
    }
    const registry = createExplainerDefinitionRegistry();
    expect(registry.get('question-hook').component?.category).toBe('narrative');
    expect(registry.get('concept-card').version).toBe('2');
  });

  it('compiles question-hook with a display question and context', async () => {
    const result = await compiler().compile(component('question-hook', {
      question: '为什么同一句话，两个 AI 的表现完全不同？',
      kicker: '开场问题',
      context: '答案不在模型大小，而在它能否动手做事。',
    }), BASE_CONTEXT);
    expect(result.ok, JSON.stringify(result.diagnostics)).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.scene.elements.map((element) => element.id)).toEqual(
      expect.arrayContaining(['plate', 'panel', 'rail', 'question', 'context']),
    );
    expect(result.artifact.boundary.events.enter).toBeDefined();
  });

  it('compiles concept-card with a term, definition and example chip', async () => {
    const result = await compiler().compile(component('concept-card', {
      term: '语义节点',
      definition: '把设计意图编译成可验证、可复现的动画片段。',
      example: '例：一个指标卡 = 背板 + 色带 + 数字。',
    }), BASE_CONTEXT);
    expect(result.ok, JSON.stringify(result.diagnostics)).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.scene.elements.map((element) => element.id)).toEqual(
      expect.arrayContaining(['panel', 'band', 'term', 'definition', 'example-chip', 'example']),
    );
  });

  it('compiles claim-evidence rows and rejects an empty evidence list', async () => {
    const result = await compiler().compile(component('claim-evidence', {
      claim: '约束不等于丑。',
      evidence: ['曲线可以烤进关键帧', '皮肤是预造资产', '排版有明确层级'],
      source: '— 组件体系试点',
    }), BASE_CONTEXT);
    expect(result.ok, JSON.stringify(result.diagnostics)).toBe(true);
    if (result.ok) {
      expect(result.artifact.scene.elements.map((element) => element.id)).toEqual(
        expect.arrayContaining(['claim', 'evidence-1', 'evidence-2', 'evidence-3', 'source']),
      );
    }

    const empty = await compiler().compile(component('claim-evidence', {
      claim: '缺少证据', evidence: [],
    }), BASE_CONTEXT);
    expect(empty.ok).toBe(false);
  });

  it('compiles in portrait without throwing', async () => {
    const result = await compiler().compile(component('concept-card', {
      term: '竖屏', definition: '同一组件在 9:16 下重新求解，而不是拉伸。',
    }), { ...BASE_CONTEXT, viewport: { width: 540, height: 960 } });
    expect(result.ok, JSON.stringify(result.diagnostics)).toBe(true);
  });
});

/**
 * question-hook under a type scale (visual review 2026-12-05). The card's bands
 * are proportional; text that fits them compiles to that layout. Text that
 * does not — the same copy at twice the type — is re-fitted from the measured
 * blocks on the truncation retry: bands grow to what the text needs and the
 * roles step down only as far as the card demands. `overflow: reject` stands:
 * a card that cannot hold even the smallest pair is still refused.
 */
describe('question-hook: type scale', () => {
  // 20 glyphs for the question, 19 for the context.
  const LONG = {
    question: '为什么字阶放大之后，问题仍然要完整可读？',
    kicker: '开场问题',
    context: '答案在于卡片是否按真实字高重新分配空间。',
  };
  const element = (artifact: NodeArtifact, id: string): NodeArtifact['scene']['elements'][number] => {
    const found = artifact.scene.elements.find((item) => item.id === id);
    if (found === undefined) throw new Error(`missing ${id}`);
    return found;
  };
  const overflowCodes = (diagnostics: Array<{ code: string }>): string[] =>
    diagnostics.filter((item) => item.code === 'TEXT_TRUNCATED' || item.code === 'TEXT_OVERFLOW_RECORDED').map((item) => item.code);

  it('re-fits from the measured blocks and steps the roles down only as far as the card demands', async () => {
    const result = await compiler().compile(component('question-hook', LONG), { ...BASE_CONTEXT, typeScale: 2 });
    expect(result.ok, JSON.stringify(result.diagnostics)).toBe(true);
    if (!result.ok) return;
    const { artifact } = result;
    // 960x540: the 96px display question needs 3 lines (346px) and the 64px
    // title 2; the 48px context needs 2 lines (135px), the 32px caption 1. The
    // card holds neither display pair nor title + body, so it settles on
    // title + caption.
    expect(element(artifact, 'question').style.fontSize).toBe(64);
    expect(element(artifact, 'context').style.fontSize).toBe(32);
    expect(element(artifact, 'kicker').style.fontSize).toBe(32);
    const question = element(artifact, 'question').frame;
    const context = element(artifact, 'context').frame;
    const kicker = element(artifact, 'kicker').frame;
    // Bands grew to the measured blocks, and nothing overlaps.
    expect(kicker.height).toBe(45); // ceil(32 x 1.4): the 40px reference band clipped the line box
    expect(question.height).toBe(184); // the 46% reference band already holds 2 title lines
    expect(question.y).toBe(kicker.y + 2 + kicker.height + 8);
    expect(context.height).toBe(56);
    expect(question.y + question.height).toBeLessThan(context.y);
    expect(overflowCodes(artifact.diagnostics)).toEqual([]);
  });

  it('keeps the display question when the card can hold it, growing only the band that truncated', async () => {
    const result = await compiler().compile(component('question-hook', {
      question: '为什么一个只有三十个字的提问，也要用一整块卡片来承载它的上下文和语气？',
      kicker: 'Q&A · 长文本压力样例',
      context: '提问式开场的关键不是字数，而是让画面在第一秒就给出一个必须回答的张力；本变体用更长的问句与补充上下文检验卡片的排版上限。',
    }), { ...BASE_CONTEXT, viewport: { width: 1080, height: 1920 }, typeScale: 2 });
    expect(result.ok, JSON.stringify(result.diagnostics)).toBe(true);
    if (!result.ok) return;
    const { artifact } = result;
    // 1080x1920: the panel is 907x1421. The 96px question fits its 46% band
    // (5 lines = 577px); the 48px context needs 4 lines = 269px against a 14%
    // band of 199px — that band grows, the roles stay.
    expect(element(artifact, 'question').style.fontSize).toBe(96);
    expect(element(artifact, 'question').frame.height).toBe(654);
    expect(element(artifact, 'context').style.fontSize).toBe(48);
    expect(element(artifact, 'context').frame.height).toBe(269);
    expect(overflowCodes(artifact.diagnostics)).toEqual([]);
  });

  it('compiles text that fits the reference bands to the reference layout, at any scale', async () => {
    const copy = { question: '为什么要组件化？', kicker: '开场问题' };
    const scaled = await compiler().compile(component('question-hook', copy), { ...BASE_CONTEXT, viewport: { width: 1080, height: 1920 }, typeScale: 2 });
    const plain = await compiler().compile(component('question-hook', copy), { ...BASE_CONTEXT, viewport: { width: 1080, height: 1920 } });
    expect(scaled.ok && plain.ok).toBe(true);
    if (!scaled.ok || !plain.ok) return;
    const panel = { height: Math.round(1920 * 0.74) };
    for (const artifact of [scaled.artifact, plain.artifact]) {
      expect(element(artifact, 'kicker').frame.height).toBe(Math.round(panel.height * 0.10));
      expect(element(artifact, 'question').frame.height).toBe(Math.round(panel.height * 0.46));
      expect(overflowCodes(artifact.diagnostics)).toEqual([]);
    }
    // Same geometry; only the type differs.
    expect(element(scaled.artifact, 'question').frame).toEqual(element(plain.artifact, 'question').frame);
    expect(element(scaled.artifact, 'question').style.fontSize).toBe(96);
    expect(element(plain.artifact, 'question').style.fontSize).toBe(48);
  });

  it("still rejects a card that cannot hold even the smallest role pair (overflow: reject)", async () => {
    const result = await compiler().compile(component('question-hook', {
      question: '这是一段被故意写得非常长的提问，用来确认即便卡片按照真实字高重新分配了每一块空间，并且在角色阶梯上一路降到了最小的正文角色，这张卡片依然放不下它，于是编译器必须拒绝而不是悄悄裁掉文字。',
    }), { ...BASE_CONTEXT, typeScale: 2 });
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('TEXT_TRUNCATED');
  });
});

/**
 * claim-evidence rows (2026-12-05 type-scale review). A row is a tall
 * proportional band; the check used to be centred on the ROW and landed well
 * below a one-line evidence (~150px under it on a 1080x1920 card). It is now
 * centred on the text block the row carries, and never taller than that block
 * needs.
 */
describe('claim-evidence: checks sit beside their evidence', () => {
  const artifactOf = async () => {
    const result = await compiler().compile(component('claim-evidence', {
      claim: '约束不等于丑。',
      evidence: ['曲线可以烤进关键帧', '皮肤是预造资产', '排版有明确层级'],
      source: '— 组件体系试点',
    }), { ...BASE_CONTEXT, viewport: { width: 1080, height: 1920 }, typeScale: 2 });
    expect(result.ok, JSON.stringify(result.diagnostics)).toBe(true);
    if (!result.ok) throw new Error('claim-evidence did not compile');
    return result.artifact;
  };
  const byId = (artifact: NodeArtifact, id: string) => {
    const found = artifact.scene.elements.find((item) => item.id === id);
    if (found === undefined) throw new Error(`missing ${id}`);
    return found;
  };

  it('centres each check on its evidence text and keeps it left of the text', async () => {
    const artifact = await artifactOf();
    for (const index of [1, 2, 3]) {
      const text = byId(artifact, `evidence-${index}`);
      const check = byId(artifact, `check-${index}`);
      if (text.content?.type !== 'text') throw new Error('evidence is not text');
      const blockHeight = text.content.lines.length * text.content.fontSize * text.content.lineHeight;
      const centre = check.frame.y + check.frame.height / 2;
      const where = `row ${index}`;
      expect(centre, where).toBeGreaterThan(text.frame.y);
      expect(centre, where).toBeLessThan(text.frame.y + blockHeight);
      expect(check.frame.height, where).toBeLessThanOrEqual(blockHeight * 1.3 + 1);
      expect(check.frame.x + check.frame.width, where).toBeLessThan(text.frame.x);
    }
  });

  it('rides the claim underline and the source rule with the text they belong to', async () => {
    const artifact = await artifactOf();
    const tracks = artifact.motion.tracks;
    for (const id of ['claim-underline', 'source-rule']) {
      expect(tracks.some((track) => track.target === `${id}.opacity`), `${id} has no opacity track`).toBe(true);
    }
  });
});
