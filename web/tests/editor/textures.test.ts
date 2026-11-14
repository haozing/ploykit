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
  forceSpriteRetry,
  getSpriteAspect,
  getTexture,
  getThumbUrl,
  initSprites,
  SPRITE_MAX_ATTEMPTS,
  SPRITE_RETRY_BACKOFF_MS,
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


/* ==================== 失败重试 + 指数退避（2026-11-14 灰块修复） ====================
 * 根因：ensureSprite 的 catch 分支只 warn 剔除，但 spriteRequests 已存进落定
 * promise——同 id 永远复用失败 promise，spriteCache 永无此 id → renderer 画
 * 色块（弱网整批 44 张并发必有几张踩 8s 超时，用户报告"跨六套灰块"）。
 * 修后契约：失败 id 从去重表移除，安排退避重试（指数间隔防打爆，≤4 次封顶）；
 * 重试成功广播 resize（渲染事件驱动——renderer.ensureRoomShell 同款先例）把
 * 新纹理补画出来。mock-dom 的 <img> 恒成功，失败用 Image 子类覆写 decode()
 * 模拟（loadOneSprite 的 decode 优先轨）。退避等待全走 setTimeout（宏任务），
 * 测试用 vi.useFakeTimers + runAllTimersAsync 推进。 */

/** 安装计数版 Image：每次 new Image() 记入 imgLoads.n；src 在 failing 集合内
 *  则 decode 拒绝（= loadOneSprite 按失败落定），否则成功。failing 集合是
 *  **模块级 failingSrcs 的本批拷贝**——测试通过改 failingSrcs 切换后续加载
 *  成败（已在途的加载不受影响；改前把本批集合换成 failingSrcs 引用即可
 *  生效）。返回还原函数（finally 里调用）。 */
function installCountingImage(
  imgLoads: { n: number },
  failing: Set<string>,
): () => void {
  failingSrcs = failing; // 本批集合 = 模块级引用：测试直接改 failingSrcs 即切轨
  const g = globalThis as unknown as Record<string, unknown>;
  const Orig = g.Image as new () => unknown;
  g.Image = class extends (Orig as new () => object) {
    constructor(...args: unknown[]) {
      super(...(args as []));
      imgLoads.n += 1;
      const self = this as unknown as MockImageLike;
      self.decode = (): Promise<void> =>
        failingSrcs.has(self.src)
          ? Promise.reject(new Error('mock load failure'))
          : Promise.resolve();
    }
  };
  return () => {
    g.Image = Orig;
  };
}

/** 让指定 src 的 <img> decode 拒绝（= loadOneSprite 按失败落定）；imgLoads
 *  记数 new Image() 次数，供"重新发起加载"断言。返回还原函数。 */
function failImagesFor(srcs: ReadonlySet<string>, imgLoads: { n: number }): () => void {
  return installCountingImage(imgLoads, new Set(srcs));
}

/** 当前计数包装引用的可变失败集合（installCountingImage 赋值，测试中途改
 *  集合即切换后续加载成败——重试链中途换轨的唯一合法手段）。 */
let failingSrcs = new Set<string>();

interface MockImageLike {
  src: string;
  decode(): Promise<void>;
}

describe('ensureSprite 失败重试（2026-11-14 灰块修复）', () => {
  it('复现→修复：失败后自动重试重新发起加载，成功则入缓存可画（不再永卡灰块）', async () => {
    vi.useFakeTimers();
    const imgLoads = { n: 0 };
    try {
      await initSprites(DEFS);
      // 第 1 次失败、第 2 次（自动重试）成功——failImagesFor 按计数切换成败
      let loads = 0;
      const g = globalThis as unknown as Record<string, unknown>;
      const Orig = g.Image as new () => unknown;
      g.Image = class extends (Orig as new () => object) {
        constructor(...args: unknown[]) {
          super(...(args as []));
          loads += 1;
          imgLoads.n = loads;
          const self = this as unknown as MockImageLike;
          self.decode = (): Promise<void> =>
            loads === 1 ? Promise.reject(new Error('mock load failure')) : Promise.resolve();
        }
      };
      void ensureSprite('a'); // 首次拉取（失败 → 自动安排退避重试）
      await vi.runAllTimersAsync(); // 失败落定 + 退避到期 + 重试成功（链跑完）
      expect(imgLoads.n).toBe(2); // 重试真实发起了第二次加载（修复前：恒复用失败 promise，n=1）
      expect(getTexture('a')).not.toBeNull(); // 重试成功 → 缓存就位（灰块消失）
      void ensureSprite('a'); // 成功后再 ensure：去重空转，不加加载
      await vi.runAllTimersAsync();
      expect(imgLoads.n).toBe(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it('成功路径不受影响：inflight 去重仍生效（失败修复不回归旧契约）', async () => {
    await initSprites(DEFS);
    const imgLoads = { n: 0 };
    const restore = failImagesFor(new Set(), imgLoads); // 全成功
    try {
      const p1 = ensureSprite('a');
      const p2 = ensureSprite('a');
      expect(p1).toBe(p2);
      await Promise.all([p1, p2]);
      await ensureSprite('a');
      expect(imgLoads.n).toBe(1); // 去重：一次加载
      expect(getTexture('a')).not.toBeNull();
    } finally {
      restore();
    }
  });

  it('指数退避：失败后立即重 ensure 不重拉（复用失败落定），到期才由 timer 重发', async () => {
    vi.useFakeTimers();
    const imgLoads = { n: 0 };
    const restore = installCountingImage(imgLoads, new Set(['/sprites/a.png']));
    try {
      await initSprites(DEFS);
      void ensureSprite('a'); // 首次拉取（失败）
      await vi.advanceTimersByTimeAsync(1); // 只推一拍：失败落定、退避 timer 挂起
      expect(getTexture('a')).toBeNull();
      expect(imgLoads.n).toBe(1);
      void ensureSprite('a'); // 退避窗口内：复用末次失败 promise，不重拉
      await vi.advanceTimersByTimeAsync(SPRITE_RETRY_BACKOFF_MS[0]! - 2);
      expect(imgLoads.n).toBe(1); // 退避期内零新加载
      failingSrcs.delete('/sprites/a.png'); // 退避到期后的重发会成功
      await vi.advanceTimersByTimeAsync(2); // 到期 → 重发（成功）
      await vi.runAllTimersAsync();
      expect(imgLoads.n).toBe(2); // 退避到期 → 第二次加载真实发起
      expect(getTexture('a')).not.toBeNull(); // 重发成功入缓存
    } finally {
      restore();
      vi.useRealTimers();
    }
  });

  it('连续 4 次失败后停止自动重试：ensureSprite 复用终态 promise、零新 <img>；forceSpriteRetry 可强制重走', async () => {
    vi.useFakeTimers();
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
    const imgLoads = { n: 0 };
    const restore = installCountingImage(imgLoads, new Set(['/sprites/a.png']));
    try {
      await initSprites(DEFS);
      void ensureSprite('a'); // 首次拉取
      await vi.runAllTimersAsync(); // 链跑完：首次 + 3 次自动重试 = 封顶
      expect(imgLoads.n).toBe(SPRITE_MAX_ATTEMPTS);
      void ensureSprite('a');
      await vi.runAllTimersAsync();
      expect(imgLoads.n).toBe(SPRITE_MAX_ATTEMPTS); // 封顶后 ensure 不再自动重拉
      expect(getTexture('a')).toBeNull(); // 仍按失败语义回落色块
      failingSrcs.delete('/sprites/a.png'); // 强制重试这次会成功
      void forceSpriteRetry('a'); // 手动强制重试（重新拖拽该贴纸场景）
      await vi.runAllTimersAsync();
      expect(imgLoads.n).toBe(SPRITE_MAX_ATTEMPTS + 1);
      expect(getTexture('a')).not.toBeNull(); // 强制重试走成功轨
    } finally {
      restore();
      warn.mockRestore();
      vi.useRealTimers();
    }
  });

  it('进度计数语义：重试不计入门分母（requested/settled 只记首次）', async () => {
    vi.useFakeTimers();
    try {
      await initSprites(DEFS);
      let loads = 0;
      const g = globalThis as unknown as Record<string, unknown>;
      const Orig = g.Image as new () => unknown;
      g.Image = class extends (Orig as new () => object) {
        constructor(...args: unknown[]) {
          super(...(args as []));
          loads += 1;
          const self = this as unknown as MockImageLike;
          self.decode = (): Promise<void> =>
            loads === 1 ? Promise.reject(new Error('fail#1')) : Promise.resolve();
        }
      };
      void ensureSprite('a'); // 首次拉取（失败 → 自动重试成功）
      await vi.runAllTimersAsync();
      expect(spriteProgress()).toEqual({
        registered: 3,
        requested: 1, // 重试不加 requested（门分母不变，进度条不倒退）
        settled: 1, // 重试不加 settled（门只记首次落定）
      });
      expect(getTexture('a')).not.toBeNull(); // 但纹理照常入缓存
    } finally {
      vi.useRealTimers();
    }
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
