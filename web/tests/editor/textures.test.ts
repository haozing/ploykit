/**
 * textures.ts 按需加载契约测试（2026-11-11 重构：audit docs/editor-touch-load-
 * audit-2026-11-11.md §2.3 A/B/E + §2.4 P1）：
 *  - initSprites 只注册清单不拉取（无 ensure 前 cache 恒空、texturesReady 即就绪
 *    ——"未喂清单即就绪"的旧契约在"未请求"语义下延续）；
 *  - ensureSprite 单张拉取 + 单张 trimSprite 入 spriteCache/spriteAspectCache
 *    （decode() 优先轨在测试 mock 下同样走通——MockImage 已补 decode）；
 *  - 同 id 并发去重（只产生一次 <img>）；未注册 id 落定不 reject（warn 留痕、
 *    cache 未命中 → 消费方回落色块）；
 *  - awaitSprites 子集等待：未请求过的 id 视作即落定且**不触发拉取**；
 *  - 热切换世代作废：在途 ensure 的旧结果不污染新项目缓存；
 *  - getThumbUrl 对未请求 id 恒 reject（panel 链先 ensure 再取的前提）。
 *
 * mock-dom 的 onload/decode 都在微任务里兑现——不 sleep，setTimeout(0) 一拍
 * 推进即可断言。
 */
import './helpers/mock-dom';
import { describe, expect, it, vi } from 'vitest';
import {
  awaitSprites,
  ensureAllSprites,
  ensureSprite,
  firstSpriteIds,
  getSpriteAspect,
  getTexture,
  getThumbUrl,
  initSprites,
  spriteProgress,
  texturesReady,
  type SpriteDef,
} from '../../src/editor/textures';

const DEFS: readonly SpriteDef[] = [
  { id: 'a', src: '/sprites/a.png' },
  { id: 'b', src: '/sprites/b.png' },
  { id: 'c', src: '/sprites/c.png' },
];

/** 推进一拍（宏任务）：mock 的 onload/decode 微任务与烘焙队列的 setTimeout(0)
 *  都已兑现。 */
const tick = (): Promise<void> => new Promise((r) => { setTimeout(r, 0); });

describe('textures 按需加载契约', () => {
  it('initSprites 只注册清单不拉取：cache 恒空、texturesReady 即就绪、探针 registered/requested 就位', async () => {
    await initSprites(DEFS);
    expect(getTexture('a')).toBeNull();
    expect(getSpriteAspect('a')).toBeNull();
    expect((window as unknown as Record<string, Record<string, number>>).__spriteDebug).toMatchObject({
      registered: 3,
      requested: 0,
      settled: 0,
      ok: 0,
    });
    let resolved = false;
    void texturesReady().then(() => { resolved = true; });
    await tick();
    expect(resolved).toBe(true); // 未请求任何 id → 立即 resolve（旧契约保留）
  });

  it('ensureSprite 单张拉取+裁边入表；未 ensure 的 id 不受影响', async () => {
    await initSprites(DEFS);
    await ensureSprite('a');
    expect(getTexture('a')).not.toBeNull();
    // mock 64×64 纯色满幅 → bbox 全图 → aspect=1（decode 优先轨兑现时 natural
    // 尺寸已就位的旁证：若 decode 早于 src 兑现，trim 会因 0 尺寸返回 null）
    expect(getSpriteAspect('a')).toBeCloseTo(1);
    expect((window as unknown as Record<string, Record<string, number>>).__spriteDebug).toMatchObject({
      registered: 3,
      requested: 1,
      settled: 1,
      ok: 1,
    });
    expect(getTexture('b')).toBeNull(); // 按需：兄弟 id 不被顺带拉取
  });

  it('同 id 并发/重复 ensureSprite 去重：只产生一次 <img> 加载', async () => {
    await initSprites(DEFS);
    let images = 0;
    const Orig = (globalThis as unknown as Record<string, unknown>).Image as new () => unknown;
    (globalThis as unknown as Record<string, unknown>).Image = class extends (Orig as new () => object) {
      constructor(...args: unknown[]) {
        super(...(args as []));
        images += 1;
      }
    };
    try {
      const p1 = ensureSprite('a');
      const p2 = ensureSprite('a');
      expect(p1).toBe(p2); // 复用同一落定 promise
      await Promise.all([p1, p2]);
      expect(images).toBe(1);
      await ensureSprite('a'); // 已落定再 ensure：仍复用，不重拉
      expect(images).toBe(1);
      expect(getTexture('a')).not.toBeNull();
    } finally {
      (globalThis as unknown as Record<string, unknown>).Image = Orig;
    }
  });

  it('未注册 id：ensureSprite 落定不 reject（warn 留痕、cache 未命中回落色块）', async () => {
    await initSprites(DEFS);
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
    try {
      await expect(ensureSprite('ghost')).resolves.toBeUndefined();
      expect(getTexture('ghost')).toBeNull();
      expect(warn).toHaveBeenCalledTimes(1);
      expect((window as unknown as Record<string, Record<string, number>>).__spriteDebug).toMatchObject({
        requested: 1,
        settled: 1,
        ok: 0,
      });
    } finally {
      warn.mockRestore();
    }
  });

  it('awaitSprites：子集等待；未请求过的 id 视作即落定且不触发拉取', async () => {
    await initSprites(DEFS);
    void ensureSprite('a');
    void ensureSprite('b');
    await awaitSprites(['a']); // 子集 a 落定即 resolve（b 不阻塞）
    expect(getTexture('a')).not.toBeNull();
    let resolved = false;
    void awaitSprites(['c']).then(() => { resolved = true; });
    await tick();
    expect(resolved).toBe(true); // 未请求的 c 视作即落定
    expect(getTexture('c')).toBeNull(); // 且没有被顺带触发加载
  });

  it('热切换世代作废：在途 ensure 的旧结果不污染新项目缓存', async () => {
    await initSprites(DEFS);
    const p = ensureSprite('a'); // 在途（微任务尚未跑）
    await initSprites([{ id: 'x', src: '/sprites/x.png' }]); // 热切换：清表+世代+1
    await p;
    expect(getTexture('a')).toBeNull(); // 旧世代结果丢弃
    expect(getTexture('x')).toBeNull(); // 新清单只注册未拉取
    await ensureSprite('x');
    expect(getTexture('x')).not.toBeNull();
    expect(getTexture('a')).toBeNull(); // 新批次不会回头补拉旧 id
  });

  it('getThumbUrl：未请求 id reject；ensure 后烘焙产出 dataURL（换装链前提）', async () => {
    await initSprites(DEFS);
    await expect(getThumbUrl('a')).rejects.toThrow();
    await ensureSprite('a');
    const url = await getThumbUrl('a');
    expect(url.startsWith('data:image/png')).toBe(true);
  });

  it('texturesReady：已请求批全部落定后 resolve；可重复调用', async () => {
    await initSprites(DEFS);
    void ensureSprite('a');
    void ensureSprite('b');
    let done = false;
    void texturesReady().then(() => { done = true; });
    await tick();
    expect(done).toBe(true);
    expect(getTexture('a')).not.toBeNull();
    expect(getTexture('b')).not.toBeNull();
    await expect(texturesReady()).resolves.toBeUndefined();
  });
});


/* ==================== 方案 C 首屏门：进度计数契约（2026-11-12） ==================== */

describe('spriteProgress / 首屏批 / 全量预取', () => {
  it('计数契约：initSprites 清零 → ensure 计 requested → 落定计 settled（含失败）', async () => {
    await initSprites(DEFS);
    expect(spriteProgress()).toEqual({ registered: 3, requested: 0, settled: 0 });
    void ensureSprite('a');
    expect(spriteProgress()).toEqual({ registered: 3, requested: 1, settled: 0 });
    await tick();
    expect(spriteProgress().settled).toBe(1); // a 落定（成功）
    void ensureSprite('missing'); // 未注册 id：拒绝轨也落定
    await tick();
    expect(spriteProgress()).toEqual({ registered: 3, requested: 2, settled: 2 });
    void ensureSprite('a'); // 重复 ensure：去重不计数
    await tick();
    expect(spriteProgress().requested).toBe(2);
  });

  it('firstSpriteIds 清单序前 N + ensureAllSprites 全量 fire（去重幂等）', async () => {
    await initSprites(DEFS);
    expect(firstSpriteIds(2)).toEqual(['a', 'b']);
    expect(firstSpriteIds(99)).toEqual(['a', 'b', 'c']);
    ensureAllSprites();
    ensureAllSprites(); // 幂等：spriteRequests 表去重
    expect(spriteProgress().requested).toBe(3);
    await tick();
    expect(spriteProgress().settled).toBe(3);
  });

  it('热切换清零：initSprites 重入后进度归零', async () => {
    await initSprites(DEFS);
    ensureAllSprites();
    await tick();
    expect(spriteProgress().settled).toBe(3);
    await initSprites([{ id: 'x', src: '/sprites/x.png' }]);
    expect(spriteProgress()).toEqual({ registered: 1, requested: 0, settled: 0 });
  });
});
