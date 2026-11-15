/**
 * 贴图素材：注入清单加载 + 货架缩略图运行时烘焙（计划 08「编辑器/引擎参数化」§3 步骤 3）。
 *
 * 纪律：本模块只管"提供像素"——assetId → 位图 与 assetId → 内容宽高比 两张
 * 映射表集中在此（preset.ts 不掺渲染细节，renderer.ts 只按 assetId 取图）。
 * 位姿/四角投影仍全归引擎（铁律 2），纹理只是填色的高级形式。
 *
 * 【2026-11-06 参数化】素材 id→src 不再写死（旧 SPRITE_FILES 44 条映射已删），
 * 全由 initSprites(assets) 注入——项目文档（project.ts 的 ProjectDoc 货架清单）
 * 是唯一数据源，"一个项目一份数据"上架新贴图零改码。旧"轨 2 程序化画笔"
 * （TEXTURE_PAINTERS / textureOf）一并退役：其 key 全是已退役 asset_* id 的
 * 死代码（计划 §1 侦查结论），sprite 未命中由消费方（renderer/export）自行
 * 回落色块。
 *
 * 加载约定（【2026-11-11 按需加载】语义更新——audit docs/editor-touch-load-
 * audit-2026-11-11.md §2.3 A/B/E + §2.4 P1；降级/超时/剔除语义沿用旧版）：
 *  - initSprites(assets) 只注册清单**不拉取**：id→src 记入注册表，清空全部缓存
 *    （位图/宽高比/缩略图/在途请求）并推进世代号，随后立即返回——可重入语义
 *    保留（旧项目任何异步尾巴都不得渗进新项目）；真正的网络拉取由
 *    ensureSprite(id) 按需触发（首屏=画布引用 + 货架近视口，不再 30-44 张
 *    全量并行）；
 *  - ensureSprite(id)：复用 loadOneSprite 的 8s 超时/onerror 剔除语义，**单张**
 *    落定后立即做该张的 trimSprite（自然的分块——旧版加载尾期整批同步像素
 *    扫描冻结主线程的病根拔除）；同 id 并发去重；世代号不匹配的结果丢弃；
 *    失败不致命：console.warn 留痕剔除该 id——消费方按 getTexture 未命中自动
 *    回落色块（2026-11-05 修复"色块房间"的教训保留：个别请求挂起绝不拖死
 *    其余 id）；
 *  - 【2026-11-14 失败重试】失败"剔除"升级为"出表 + 指数退避自动重试"（2s/8s/
 *    30s，第 4 次失败封顶停自动重试；手动强制走 forceSpriteRetry）——旧版失败
 *    promise 永占去重表，同 id 永远复用失败结果，弱网整批并发必现"灰块"（用户
 *    报告跨六套）。重试不计进度门计数（requested/settled 只记首次落定，方案 C
 *    门不被重试拖死）；重试成功广播 window resize 补帧（渲染是事件驱动的——
 *    renderer.ensureRoomShell 壳图就绪同款先例，不动 renderer.ts）；
 *  - trimSprite 裁边实测：透明留白裁到内容 bbox（用户反馈"图片边太大"），实测
 *    宽高比存 spriteAspectCache（billboard aspectPx 的真值来源——实测值永远比
 *    手填值可信）；
 *  - texturesReady()：resolve 条件=「已请求（ensureSprite 过）的全部 id 落定」
 *    （成功+失败都算落定）；未请求任何 id 时立即 resolve（未喂清单即就绪的
 *    旧契约保留）；可重复调用。指定子集等待用 awaitSprites(ids)（场景引用
 *    gate 用它收窄——audit §2.4 P1/H：未引用 sprite 的超时不拖住导出）；
 *  - loadOneSprite 优先 img.decode()（§2.3 E）：兑现=像素已在解码管线就绪，
 *    首次 drawImage/getImageData 不再吃主线程同步解码；不支持/失败回落
 *    onload/onerror 老轨。渐进接入三原则不变：首帧不等图（未就绪先画色块，
 *    就绪后 renderFrame 自然替换）、失败不致命、getThumbUrl 对未请求 id 恒
 *    reject（调用方先 ensure 再取）。
 *
 * 货架缩略图（getThumbUrl）：运行时一次性烘焙，取代退役的离线脚本
 * （scripts/bake_sticker_thumbs.py + public/sprites/gen_thumbs/）——离线产物
 * 把"上架新贴图"绑死在"重跑脚本"的人工步骤上（计划 §1 已否决：编辑器侧不许
 * 再有加工/注册步骤）。与导出贴纸共用 dieCutWrap 同一算法现烘白边、并烘入
 * 柔影：货架缩略图与导出贴纸由同一段代码产出同一种边，同工艺承诺落到实处，
 * 换项目零脚本。
 */
import { dieCutWrap } from './diecut';
import { analyzeYawPlan, type YawPlan } from './yaw';

/* ==================== sprite 加载：清单参数化 ==================== */

/** 加载清单条目：id→src 全由调用方（main.applyProject，源自项目文档）给出 */
export interface SpriteDef {
  readonly id: string;
  readonly src: string;
}

/**
 * 单张 sprite 裁边：把 PNG 的透明留边裁掉，返回"紧贴内容"的新位图与内容宽高比。
 * 为什么：AI 生成图（chair 内容仅占画布 54%）与部分 catalog 图四周有大片透明
 * 边——billboard 整图直绘会把留白画出来（用户反馈"图片边太大"）。裁到内容
 * bbox 后：显示矩形=内容本身；aspectPx 也应按裁后内容比算（见 getSpriteAspect）。
 * 实现：drawImage 到离屏 canvas 逐像素扫 alpha 求 bbox（一次性、加载期完成，
 * 不进帧循环）；裁切加 2px 安全边（抗边缘 AA 半透明像素被剃掉）。
 * 无 alpha 或全透明图返回 null（调用方保留原图不裁）。
 */
/** 内容判定阈值（trim 扫描与命中掩膜共用）：半透明 AA 像素也视为内容（<8 视为纯留白） */
const ALPHA_EPS = 8;

function trimSprite(img: HTMLImageElement): {
  canvas: HTMLCanvasElement;
  aspect: number;
  plan: YawPlan | null;
  mask: SpriteHitMask;
} | null {
  const w = img.naturalWidth;
  const h = img.naturalHeight;
  if (w === 0 || h === 0) return null;
  const probe = document.createElement('canvas');
  probe.width = w;
  probe.height = h;
  const pctx = probe.getContext('2d', { willReadFrequently: true });
  if (!pctx) return null;
  pctx.drawImage(img, 0, 0);
  let data: Uint8ClampedArray;
  try {
    data = pctx.getImageData(0, 0, w, h).data;
  } catch {
    return null; // 跨域污染等异常：保留原图
  }
  let minX = w, minY = h, maxX = -1, maxY = -1;
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      if (data[(y * w + x) * 4 + 3]! > ALPHA_EPS) {
        if (x < minX) minX = x;
        if (x > maxX) maxX = x;
        if (y < minY) minY = y;
        if (y > maxY) maxY = y;
      }
    }
  }
  if (maxX < 0) return null; // 全透明
  const PAD = 2; // 安全边：防内容边缘 AA 半透明被裁
  minX = Math.max(0, minX - PAD);
  minY = Math.max(0, minY - PAD);
  maxX = Math.min(w - 1, maxX + PAD);
  maxY = Math.min(h - 1, maxY + PAD);
  // 【2026-11-12 yaw】面分解（PAD 后 bbox = 裁后 canvas 坐标系，条带表 src
  // 可直接 drawImage 索引）；像素数据已在手，零额外 getImageData。检出侧板带
  // 才返回 plan（null = 曲面/平板贴纸，yawDeg 无视觉效果，见 yaw.ts 模块头）
  const plan = analyzeYawPlan({ data, width: w, height: h }, { x0: minX, y0: minY, x1: maxX, y1: maxY });
  const cw = maxX - minX + 1;
  const chh = maxY - minY + 1;
  const out = document.createElement('canvas');
  out.width = cw;
  out.height = chh;
  const octx = out.getContext('2d');
  if (!octx) return null;
  octx.drawImage(probe, minX, minY, cw, chh, 0, 0, cw, chh);
  /* 【2026-11-15 内容感知命中】掩膜顺带产出（像素已在手，零额外 getImageData）：
   * bbox 内透明区（树冠 V 口/bbox 角/PAD 带也可有半透明）不再"可点中"，见
   * hit-content.ts。降采样格 ALPHA_EPS 同 trim 扫描口径（AA 半透明算内容）。 */
  const mask = buildHitMask(data, w, { x0: minX, y0: minY, x1: maxX, y1: maxY });
  return { canvas: out, aspect: cw / chh, plan, mask };
}

/* ==================== 内容感知命中掩膜（2026-11-15） ====================
 * 缺陷：命中判定打在显示矩形（=trim 后内容 bbox）上，bbox 内像素级透明区
 * （树冠 V 口/bbox 角）也可点中——相邻物品时更近者的透明区"挡住"后放物品
 * （用户报告①②）。修法：trimSprite 扫描像素时顺带产出 alpha 掩膜（降采样
 * 布尔格），命中点采样拒收透明候选——消费方 hit-content.ts，渲染零消费
 * （视觉零变化）。掩膜坐标 = 裁后内容 bbox 域（与显示矩形一一对应：显示
 * [0,wPx]×[0,hPx] → 内容 [0,1]² → 掩膜格）。 */

/** 掩膜降采样格边长（内容 px；格内任一像素 alpha>EPS 即记有内容——保守超集
 *  防细分内容被下采样抹掉后漏选；错误方向是"多选"=与引擎矩形语义同向）。 */
const HIT_MASK_CELL_PX = 16;

/** sprite 命中掩膜：内容 bbox 的 alpha 占用降采样格（内容归一坐标 × 格数索引）。
 *  纯数据可序列化（测试断言/调试用）；gw/gh ≥ 1 恒成立。 */
export interface SpriteHitMask {
  readonly gw: number;
  readonly gh: number;
  /** 行主序位格表（0=全透明格，>0=格内有 alpha>ALPHA_EPS 像素） */
  readonly cells: Uint8Array;
}

/** 从整图像素数据构建 bbox 域掩膜（trimSprite 主扫描后顺带调用，零二次读像素） */
function buildHitMask(
  data: Uint8ClampedArray,
  imgW: number,
  bbox: { x0: number; y0: number; x1: number; y1: number },
): SpriteHitMask {
  const cw = bbox.x1 - bbox.x0 + 1;
  const chh = bbox.y1 - bbox.y0 + 1;
  const gw = Math.max(1, Math.ceil(cw / HIT_MASK_CELL_PX));
  const gh = Math.max(1, Math.ceil(chh / HIT_MASK_CELL_PX));
  const cells = new Uint8Array(gw * gh);
  for (let y = bbox.y0; y <= bbox.y1; y++) {
    const gy = Math.min(gh - 1, Math.floor((y - bbox.y0) / HIT_MASK_CELL_PX));
    for (let x = bbox.x0; x <= bbox.x1; x++) {
      if (data[(y * imgW + x) * 4 + 3]! <= ALPHA_EPS) continue;
      const gx = Math.min(gw - 1, Math.floor((x - bbox.x0) / HIT_MASK_CELL_PX));
      cells[gy * gw + gx] = 1;
      // 行内右侧格若已标记可整格跳过——仍逐像素简单扫（加载期一次性，可读性优先）
    }
  }
  return { gw, gh, cells };
}

/** sprite 命中掩膜缓存：与 spriteCache/spriteAspectCache 同生命周期
 *  （initSprites 清空、trimSprite 顺带写入）。 */
const spriteHitMaskCache = new Map<string, SpriteHitMask>();

/** sprite 命中掩膜（hit-content.ts 每次命中候选消费；null=未加载/trim 失败/
 *  全透明图——调用方按"矩形语义原样"处理）。 */
export function getSpriteHitMask(assetId: string): SpriteHitMask | null {
  return spriteHitMaskCache.get(assetId) ?? null;
}

/** 测试专用：清指定 id 的掩膜（视觉零变化自证用——掩膜不在/在渲染应逐字节一致）。
 *  生产代码不得调用。 */
export function __clearHitMaskForTests(assetId: string): void {
  spriteHitMaskCache.delete(assetId);
}

/** sprite 位图缓存：assetId → 已加载位图（仅成功者入表；值多为 trimSprite 裁边
 *  产物 canvas，裁边失败时为原图 <img>）。【2026-11-11 按需加载】仅含「已
 *  ensure 过且成功」的 id——未请求 id 恒未命中，getTexture 回落色块语义不变 */
const spriteCache = new Map<string, HTMLImageElement | HTMLCanvasElement>();

/** sprite 内容宽高比缓存（裁边后实测；billboard 的 aspectPx 真值来源） */
const spriteAspectCache = new Map<string, number>();

/** yaw 面分解缓存（trimSprite 顺带分析；null=已分析但无 plan——曲面/平板贴纸
 *  yawDeg 无视觉效果。与 spriteCache 同生命周期：initSprites 清空、按需分析）。 */
const yawPlanCache = new Map<string, YawPlan>();

/** 注册清单：assetId → src（initSprites 注入登记，ensureSprite 按此拉取）。
 *  空表=未喂清单（无东西可拉，texturesReady 即就绪）。 */
const spriteDefs = new Map<string, string>();

/** 按需请求表：assetId → 落定 promise（永不 reject；initSprites 重入清空）。
 *  双职责：同 id 并发去重 + texturesReady/awaitSprites 的等待对象快照源。
 *  【2026-11-14 失败重试】语义收窄：**只有未落定/成功**的请求占表——落定失败
 *  的 id 出表（此前失败 promise 永占表 → 同 id 永远复用失败结果，spriteCache
 *  永无此 id → renderer 永画色块，弱网整批并发必现的"灰块"根因）。 */
const spriteRequests = new Map<string, Promise<void>>();

/** 单张加载超时（ms）：个别请求在弱网/后台页可能永久挂起——超时按失败剔除，
 *  绝不拖死整批 allSettled（2026-11-05 修复"色块房间"）。 */
const SPRITE_LOAD_TIMEOUT_MS = 8000;

/* ==================== 失败自动重试（2026-11-14 灰块修复） ====================
 * 弱网/后台页整批 44 张并发时必有几张踩 8s 超时或网络错——失败 id 出去重表后
 * 安排指数退避重试（2s/8s/30s，第 4 次失败封顶停自动重试）。防打爆理由：超时
 * 多源于带宽拥塞，立即重发等于雪上加霜；指数间隔给网络恢复留窗口。封顶理由：
 * 永久性失败（404/坏图）不该无限轮询；手动场景走 forceSpriteRetry（重新拖拽
 * 该贴纸强制重试，重置计数）。重试成功广播 window resize（渲染是事件驱动的，
 * renderer.ensureRoomShell 壳图就绪同款先例——不动 renderer.ts，新纹理下一帧
 * 经 main.resize()→applyViewport()→renderFrame() 自然替换色块）。 */

/** 指数退避间隔（ms）：第 2/3/4 次尝试前各等 2s/8s/30s。导出供测试断言。 */
export const SPRITE_RETRY_BACKOFF_MS = [2000, 8000, 30000] as const;

/** 单 id 最大尝试次数（首次 + 3 次自动重试；≥ 此数停止自动重试）。导出供测试断言。 */
export const SPRITE_MAX_ATTEMPTS = 4;

/** 每 id 重试状态：已失败次数（成功/世代切换即清）、在途退避 timer、末次失败
 *  落定 promise（封顶后 ensureSprite 复用它，保持"永不 reject"的落定语义）。
 *  世代号不单独存——timer 回调经 ensureSprite 的常规世代检查自会作废旧批结果。 */
const spriteRetryState = new Map<
  string,
  { failures: number; timer: number; lastJob: Promise<void> }
>();

/** 单个 <img> 加载（resolve=成功；reject=网络/解码失败/超时）。src 由项目文档
 *  给出（assetsBase+id 派生或显式写明）——本模块不再假设任何路径前缀。
 *  【2026-11-11 decode() 预解码】环境支持时优先 img.decode()（audit §2.3 E）：
 *  兑现=像素已在解码管线就绪，首次 drawImage/getImageData 不再吃主线程同步
 *  解码；拒绝（加载/解码失败）按 onerror 语义剔除。无 decode（旧环境/测试
 *  mock）回落 onload/onerror 老轨。decode 分支下不另挂 onload 放行：缓存
 *  命中时 onload 早于 decode 兑现，若由 onload 放行会把同步解码重新带回
 *  首次绘制。先设 src 再调 decode——浏览器与测试 mock（微任务 FIFO）都保证
 *  decode 兑现时图已载入。 */
function loadOneSprite(assetId: string, src: string): Promise<[string, HTMLImageElement]> {
  return new Promise((resolve, reject) => {
    let settled = false;
    let timer = 0;
    const img = new Image();
    img.decoding = 'async';
    const finish = (ok: boolean) => {
      if (settled) return;
      settled = true;
      if (timer !== 0) window.clearTimeout(timer);
      if (ok) resolve([assetId, img]);
      else reject(new Error(`sprite 加载失败/超时: ${assetId} → ${src}`));
    };
    timer = window.setTimeout(() => finish(false), SPRITE_LOAD_TIMEOUT_MS);
    img.src = src; // 同源（Vite public/ 静态目录），无需 crossOrigin
    let viaDecode = false;
    if (typeof img.decode === 'function') {
      try {
        img.decode().then(() => finish(true), () => finish(false));
        viaDecode = true;
      } catch { /* decode 同步抛（非常规环境）：回落老轨 */ }
    }
    if (!viaDecode) {
      img.onload = () => finish(true);
      img.onerror = () => finish(false);
    }
  });
}

/** E2E 探针 __spriteDebug 的运行计数（requested/settled/ok 随按需拉取推进） */
function bumpSpriteDebug(patch: { requested?: boolean; ok?: boolean }): void {
  const d = (window as any).__spriteDebug;
  if (d == null || typeof d !== 'object') return;
  if (patch.requested === true) d.requested = (d.requested ?? 0) + 1;
  if (patch.ok !== undefined) {
    d.settled = (d.settled ?? 0) + 1;
    if (patch.ok) d.ok = (d.ok ?? 0) + 1;
  }
}

/* ==================== 素材进度（2026-11-12 方案 C 首屏门） ====================
 * 计数器与 __spriteDebug 同源事件驱动：requested=ensure 过的 id 数（去重后），
 * settled=落定数（成功+失败都算——弱网个别 8s 超时不会让进度条卡死）。
 * 消费方：main.EditorApi.whenSceneReady/assetProgress → React 壳（EditorPage）
 * 的门期进度条与门后顶部 hairline。initSprites 清零（世代切换）。 */
let progressRequested = 0;
let progressSettled = 0;

/** 门期首屏批大小（清单序前 N 张 ≈ 货架两行可见区；导出供壳层进度换算）。 */
export const FIRST_SPRITE_BATCH = 12;

/** 素材加载进度快照（同步轮询用）。registered=清单总数（分母）。 */
export function spriteProgress(): { registered: number; requested: number; settled: number } {
  return { registered: spriteDefs.size, requested: progressRequested, settled: progressSettled };
}

/** 清单序前 n 个 id（门期首屏批；不足取全部）。 */
export function firstSpriteIds(n: number): string[] {
  return [...spriteDefs.keys()].slice(0, Math.max(0, n));
}

/** 全量预取（fire-and-forget；已 ensure 的 id 由 spriteRequests 表天然去重）。
 * 门后调用——不与首屏批抢带宽（2026-11-11 按需加载架构的初衷保留）。 */
export function ensureAllSprites(): void {
  for (const id of spriteDefs.keys()) void ensureSprite(id);
}

/**
 * 注册清单（可重入，**不拉取**）：项目热切换再次调用时先清光上一份项目的全部
 * 痕迹（清单/位图/宽高比/在途请求/缩略图烘焙缓存与队列），再按新清单登记
 * id→src，随后立即返回——旧项目任何异步尾巴都不得渗进新项目（在途
 * ensureSprite 的结果按世代号丢弃入表，防旧像素顶着新 id 混进缓存）。
 * 真正的拉取由 ensureSprite 按需触发：main.applyProject 对场景引用 id 批量
 * ensure（画布贴纸立即加载），panel 货架卡进近视口懒 ensure（audit §2.3 A）。
 */
export function initSprites(assets: readonly SpriteDef[]): Promise<void> {
  spriteCache.clear();
  spriteAspectCache.clear();
  yawPlanCache.clear();
  spriteHitMaskCache.clear(); // 内容感知命中掩膜随世代清零
  clearThumbCaches();
  spriteRequests.clear();
  spriteDefs.clear();
  clearSpriteRetryState(); // 【2026-11-14 失败重试】退避计数/在途 timer 随世代清零
  progressRequested = 0; // 进度计数随世代清零（方案 C 门）
  progressSettled = 0;
  ++bakeGeneration; // 在途 ensure 的旧世代结果作废（见 ensureSprite 的世代检查）
  for (const def of assets) spriteDefs.set(def.id, def.src);
  /* E2E 探针（语义随按需加载推进为运行计数）：registered=本批清单条数，
   * requested=ensureSprite 去重后请求过的 id 数，settled/ok=落定/成功计数。
   * 旧版一次性 {settled, ok} 全批快照退役——全量批已不存在。 */
  (window as any).__spriteDebug = { registered: spriteDefs.size, requested: 0, settled: 0, ok: 0 };
  return Promise.resolve();
}

/**
 * 按需拉取单张 sprite（audit §2.3 A 主菜）：注册清单取 src → loadOneSprite
 * （8s 超时/onerror 剔除/decode 预解码语义都在那）→ **单张落定后立即
 * trimSprite**（每张自成一个分块——旧版"allSettled 后一个同步 for 循环整批
 * 全分辨率像素扫描"的加载尾期主线程冻结随之消失，§2.3 B）→ 入
 * spriteCache/spriteAspectCache。约定：
 *  - 同 id 并发去重：首个请求入 spriteRequests 表，后续调用复用同一 promise；
 *  - 落定 promise 永不 reject：失败（超时/网络/未注册）console.warn 留痕后
 *    按"落定"处理——消费方 getTexture/getSpriteAspect 未命中自然回落色块，
 *    texturesReady/awaitSprites 也不会被个别失败拖挂；
 *  - 【2026-11-14 失败重试】落定失败的 id **出 spriteRequests 表**（不再永占
 *    去重表——旧版同 id 永远复用失败 promise，spriteCache 永无此 id，renderer
 *    永画色块：弱网整批并发必现的"灰块"根因），并安排指数退避自动重试
 *    （2s/8s/30s，第 4 次失败封顶停自动重试；手动强制重试走 forceSpriteRetry）。
 *    退避窗口/封顶期的 ensureSprite 复用末次失败落定 promise（防消费方反复
 *    ensure 把退避打穿成加载风暴）；重试进度门计数（requested/settled）只记
 *    首次请求，重试不加计数（门分母不变，进度条不因重试倒退/卡死）；重试成功
 *    清空该 id 重试态并广播 resize 补帧（渲染事件驱动，见模块头失败重试段的
 *    先例说明）；
 *  - 世代号不匹配（请求在途时项目热切换）：结果丢弃不入表、不留痕；
 *  - 未注册 id（清单未喂或不在清单）：与单张加载失败同语义（warn 剔除，重试
 *    不适用——清单里没有的 id 不会变出来）。
 */
export function ensureSprite(assetId: string): Promise<void> {
  const inflight = spriteRequests.get(assetId);
  if (inflight !== undefined) return inflight;
  const retry = spriteRetryState.get(assetId);
  if (retry !== undefined && (retry.timer !== 0 || retry.failures >= SPRITE_MAX_ATTEMPTS)) {
    // 退避窗口内/已封顶：复用末次失败落定 promise——绝不立即重发（退避防打爆；
    // 封顶后只有 forceSpriteRetry 能复活）
    return retry.lastJob;
  }
  // retry 存在但 timer 已清零 = 自动重试回调发起的重新加载（isRetry）
  return startSpriteAttempt(assetId, retry !== undefined);
}

/** 单次加载尝试（ensureSprite 与自动/手动重试的公共体）。isRetry=true 不动
 *  进度门计数（requested/settled 只记首次），成功时广播 resize 补帧。 */
function startSpriteAttempt(assetId: string, isRetry: boolean): Promise<void> {
  if (!isRetry) progressRequested++; // 新请求计数（去重后首调；重试不加——门分母不变）
  const gen = bakeGeneration;
  const src = spriteDefs.get(assetId);
  bumpSpriteDebug({ requested: !isRetry });
  const settleCount = () => {
    if (gen === bakeGeneration && !isRetry) progressSettled++; // settled 只记首次落定
  };
  const job = (src === undefined
    ? Promise.reject(new Error(`sprite 未注册（清单未喂或 id 不在清单）: ${assetId}`))
    : loadOneSprite(assetId, src).then(([id, img]) => {
        if (gen !== bakeGeneration) return; // 请求在途时项目又切走了：结果作废
        /* 裁边（用户反馈"图片边太大"）：透明留白裁到内容 bbox，缓存改存裁后
         * canvas；内容宽高比存 aspectCache 供场景校正 aspectPx。 */
        const trimmed = trimSprite(img);
        const bmp = trimmed?.canvas ?? img;
        spriteCache.set(id, bmp);
        if (trimmed) {
          spriteAspectCache.set(id, trimmed.aspect);
          if (trimmed.plan) yawPlanCache.set(id, trimmed.plan);
          spriteHitMaskCache.set(id, trimmed.mask); // 内容感知命中（见掩膜段注释）
        }
        // 【2026-11-14 失败重试】重试成功广播 resize 补帧（渲染是事件驱动的，
        // 壳层 main.resize()→applyViewport()→renderFrame() 把新纹理补画出来；
        // 首次成功不广播——applyProject/addItemAt 的落定链各自安排了补帧）
        if (isRetry) {
          spriteRetryState.delete(id);
          window.dispatchEvent(new Event('resize'));
        }
        bumpSpriteDebug({ ok: true });
      })
  ).catch((err: unknown) => {
    // 单张失败不致命：剔除该 id（新世代下才留痕/计数），消费方回落色块
    if (gen === bakeGeneration) {
      console.warn('[textures]', err instanceof Error ? err.message : String(err));
      bumpSpriteDebug({ ok: false });
      // 【2026-11-14 失败重试】失败出去重表 + 安排指数退避自动重试（未注册 id
      // 除外：清单里没有的 id 不会变出来，重试无意义）。封顶后停止自动重试，
      // ensureSprite 复用末次失败 promise（手动场景 forceSpriteRetry 强制重走）。
      if (src !== undefined) {
        spriteRequests.delete(assetId);
        scheduleSpriteRetry(assetId, job);
      }
    }
  }).then(settleCount);
  spriteRequests.set(assetId, job);
  return job;
}

/** 安排单 id 的下一次指数退避自动重试；封顶（failures ≥ SPRITE_MAX_ATTEMPTS）
 *  只记次数不再排 timer。timer 回调里再次 ensureSprite（世代检查自会作废旧批）。
 *  【计数语义】failures 在安排时 +1（= 已消耗的尝试次数），封顶判定看它。 */
function scheduleSpriteRetry(assetId: string, failedJob: Promise<void>): void {
  const st = spriteRetryState.get(assetId) ?? { failures: 0, timer: 0, lastJob: failedJob };
  st.failures += 1;
  st.lastJob = failedJob;
  if (st.failures >= SPRITE_MAX_ATTEMPTS) {
    spriteRetryState.set(assetId, st);
    return; // 第 4 次失败：封顶，停止自动重试
  }
  if (st.timer !== 0) window.clearTimeout(st.timer); // 理论不可达（串行失败），防御性清旧
  const delay = SPRITE_RETRY_BACKOFF_MS[Math.min(st.failures - 1, SPRITE_RETRY_BACKOFF_MS.length - 1)]!;
  st.timer = window.setTimeout(() => {
    const cur = spriteRetryState.get(assetId);
    if (cur !== undefined) cur.timer = 0;
    void ensureSprite(assetId); // timer 清零后 ensure 走 isRetry 轨（重试不加门计数）
  }, delay);
  spriteRetryState.set(assetId, st);
}

/** 手动强制重试（重新拖拽该贴纸等显式用户动作）：清该 id 全部重试态（含封顶
 *  计数与在途退避 timer）后重新走完整加载链。封顶 id 由此口子复活。手动重试
 *  不计入门计数（isRetry 轨）——门分母只属于首屏批。 */
export function forceSpriteRetry(assetId: string): Promise<void> {
  const st = spriteRetryState.get(assetId);
  if (st !== undefined && st.timer !== 0) window.clearTimeout(st.timer);
  spriteRetryState.delete(assetId);
  spriteRequests.delete(assetId);
  return startSpriteAttempt(assetId, true);
}

/** 世代切换清重试态（initSprites 调用）：所有在途退避 timer 一并清掉。 */
function clearSpriteRetryState(): void {
  for (const st of spriteRetryState.values()) {
    if (st.timer !== 0) window.clearTimeout(st.timer);
  }
  spriteRetryState.clear();
}

/** 同步查询真实 sprite（renderer.drawItem 每帧调用；未命中/未加载 → null） */
export function getTexture(assetId: string): HTMLImageElement | HTMLCanvasElement | null {
  return spriteCache.get(assetId) ?? null;
}

/**
 * 测试专用：直接注入纹理（绕过 fetch 加载链）。
 *
 * 【2026-11-11 灰图出口硬堵配套】export 的 assertSceneTexturesLoaded 上线后，
 * "不喂清单 → 色块轨"的旧测试契约失效——导出前场景引用的 sprite 必须有真身。
 * 本口子把合成 canvas 直灌 spriteCache + 补登记 spriteRequests（awaitSprites
 * 等待对象快照源），测试即可在 beforeAll 注入小色块纹理后正常走完整导出管线
 * （drawFrame 消费真实纹理轨，不再借道降级）。生产代码不得调用。
 */
export function __injectTextureForTests(assetId: string, tex: HTMLCanvasElement): void {
  spriteCache.set(assetId, tex);
  spriteAspectCache.set(assetId, tex.width / Math.max(1, tex.height));
  // 【2026-11-12 yaw】测试注入纹理同跑面分解（有 plan 才能测 yaw 渲染）；
  // ctx 不支持 getImageData 的环境静默跳过（yaw 相关测试自带合成位图走
  // yaw.test.ts 纯函数路径，不依赖此处）
  try {
    const ctx = tex.getContext('2d', { willReadFrequently: true } as CanvasRenderingContext2DSettings);
    if (ctx) {
      const img = ctx.getImageData(0, 0, tex.width, tex.height);
      const plan = analyzeYawPlan(
        img,
        { x0: 0, y0: 0, x1: tex.width - 1, y1: tex.height - 1 },
      );
      if (plan) yawPlanCache.set(assetId, plan);
      /* 【2026-11-15 内容感知命中】注入纹理同产掩膜（bbox=全图）——命中测试
       * 走同一缓存链；getImageData 不可用时无掩膜 → 命中回落矩形语义。 */
      spriteHitMaskCache.set(
        assetId,
        buildHitMask(img.data, tex.width, { x0: 0, y0: 0, x1: tex.width - 1, y1: tex.height - 1 }),
      );
    }
  } catch { /* 测试环境无像素读取能力：无 plan/掩膜，yaw/命中回落矩形语义 */ }
  if (!spriteRequests.has(assetId)) {
    spriteRequests.set(assetId, Promise.resolve());
  }
}

/** sprite 裁边后内容宽高比（未加载/未裁 → null）。场景构建时用它覆盖手写的
 *  aspectPx——实测值永远比 preset 里的手填值可信（billboard 不变形的保证）。 */
export function getSpriteAspect(assetId: string): number | null {
  return spriteAspectCache.get(assetId) ?? null;
}

/** yaw 面分解结果（renderer.drawItemBillboard 每帧消费；null=未加载或无
 *  plan——调用方按"yawDeg 无视觉效果"处理，渲染回落整图直绘）。 */
export function getYawPlan(assetId: string): YawPlan | null {
  return yawPlanCache.get(assetId) ?? null;
}

/** 已请求的全部 sprite 落定（成功+失败都算落定）后 resolve；壳启动渐进接入用。
 *  快照语义：只等调用时刻已在 spriteRequests 表里的请求，此后新 ensure 的 id
 *  不纳入（可重复调用互不干扰）。未请求任何 id（含未喂清单）→ 立即 resolve
 *  ——旧契约"未喂清单时即就绪"原样保留（export.smoke 等测试依赖此语义）。 */
export function texturesReady(): Promise<void> {
  return awaitSprites(spriteRequests.keys());
}

/** 等指定 id 子集落定（**不触发新拉取**——未请求过的 id 视作即落定）。场景
 *  子集 gate（applyProject 的 aspectPx 校正、export 的前置等待）用它把"全清单
 *  落定"收窄为"实际引用落定"（audit §2.4 P1/H：未引用 sprite 的 8s 超时不
 *  拖住导出；调用方负责先对子集 ensureSprite）。 */
export function awaitSprites(ids: Iterable<string>): Promise<void> {
  const jobs: Promise<void>[] = [];
  for (const id of ids) {
    const job = spriteRequests.get(id);
    if (job !== undefined) jobs.push(job);
  }
  return jobs.length === 0 ? Promise.resolve() : Promise.all(jobs).then(() => undefined);
}

/* ==================== 货架缩略图：运行时一次性烘焙 ==================== */

/**
 * 烘焙参数与退役离线脚本（bake_sticker_thumbs.py）逐项对齐：SCALE=3 烘焙空间
 * （2x/3x 屏不糊，1x 屏浏览器降采样自带抗锯齿）、内容最长边 174=58×3（货架
 * img 屏显高 58px）、白边 6px@3x≈屏上 2px（dieCutWrap 的 Minkowski 膨胀半径，
 * 与导出贴纸 3mm 白边同语义）。另把货架 CSS 的单层暖棕柔影一并烘进 PNG——
 * 卡片运行时零滤镜（CSS drop-shadow 逐像素滤镜是 44 卡滚动卡顿的旧病根）。
 */

/** 烘焙空间 = 屏显像素 ×3 */
const THUMB_SCALE = 3;
/** 内容最长边上限（px@3x）：货架 img 屏显高 58px */
const THUMB_CONTENT_MAX = 58 * THUMB_SCALE;
/** 白边宽（px@3x）：屏上 ~2px，与现役烘焙参数一致 */
const THUMB_BORDER_PX = 2 * THUMB_SCALE;
/** 柔影（@3x）＝货架 CSS 现役单层投影 drop-shadow(0 3px 4px rgba(107,83,53,.28)) 的 3 倍 */
const THUMB_SHADOW_COLOR = 'rgba(107, 83, 53, .28)';
const THUMB_SHADOW_OFFSET_Y = 3 * THUMB_SCALE;
const THUMB_SHADOW_BLUR = 4 * THUMB_SCALE;
/** 画布留 shadow 余量：canvas 阴影向外溢出约 blur（下边再加 offsetY），+2px 保险 */
const THUMB_SHADOW_MARGIN = THUMB_SHADOW_BLUR + 2;

/** 烘焙成品缓存：assetId → dataURL（initSprites 换项目时清空——旧项目缩略图作废） */
const thumbUrlCache = new Map<string, string>();

/** 在途烘焙去重：同一 id 的并发 getThumbUrl 复用同一 promise（不重复排烘） */
const thumbPending = new Map<string, Promise<string>>();

/** 串行烘焙队列队尾。链上环节自身永不 reject（成败经闭包 resolve/reject 传递），
 *  队列恒 resolved——单张烘焙失败不拆后续任务的台。 */
let bakeChain: Promise<void> = Promise.resolve();

/** 烘焙世代号：initSprites 换项目时 +1——排队中的旧任务开跑时发现世代已变即
 *  作废拒绝（不然旧项目排队的烘焙会在新项目的缓存里落地）。 */
let bakeGeneration = 0;

/** 清光缩略图缓存与在途去重表（initSprites 重入时调用；世代号由调用方推进，
 *  旧排队任务开跑时经世代检查自行作废）。 */
function clearThumbCaches(): void {
  thumbUrlCache.clear();
  thumbPending.clear();
  bakeChain = Promise.resolve();
}

/**
 * 取某贴图的货架缩略图 dataURL（白边常驻 + 烘入柔影，CSS 零滤镜）：
 * trimSprite 裁边 canvas → 内容降采样到最长边 174px@3x → dieCutWrap 白边 →
 * 暖棕柔影 → PNG dataURL 存缓存。烘焙在串行队列里跑（44 张一次性同步
 * toDataURL 会长时间霸占主线程——一张一拍，帧间有呼吸）。id 未加载（或烘焙
 * 过程中项目被热切换）则 reject，调用方退回素材原图展示。
 */
export function getThumbUrl(id: string): Promise<string> {
  const done = thumbUrlCache.get(id);
  if (done !== undefined) return Promise.resolve(done);
  const inflight = thumbPending.get(id);
  if (inflight !== undefined) return inflight;
  const gen = bakeGeneration;
  const job = new Promise<string>((resolve, reject) => {
    const run = async (): Promise<void> => {
      thumbPending.delete(id);
      if (gen !== bakeGeneration) {
        reject(new Error(`缩略图烘焙作废（项目已热切换）: ${id}`));
      } else {
        try {
          const url = bakeThumb(id);
          thumbUrlCache.set(id, url);
          resolve(url);
        } catch (err) {
          reject(err instanceof Error ? err : new Error(String(err)));
        }
      }
      // 队尾让出主线程一拍再烘下一张：烘焙是同步重活（逐像素包边 + PNG 编码）
      await new Promise<void>((r) => { window.setTimeout(r, 0); });
    };
    // .then(run, run)：run 永不 reject（成败经闭包传递），前环万一异常也照常
    // 推进——队列恒 resolved，失败只影响当前这张
    bakeChain = bakeChain.then(run, run);
  });
  thumbPending.set(id, job);
  return job;
}

/**
 * 烘焙单张（同步重活，只在串行队列里跑）：取 spriteCache 里 trimSprite 产出的
 * 裁边 canvas → 降采样 → dieCutWrap 白边 → 落影画布 → toDataURL。
 */
function bakeThumb(assetId: string): string {
  const bmp = spriteCache.get(assetId);
  if (bmp === undefined) {
    throw new Error(`缩略图烘焙失败：贴图未加载（或已随项目切换清除）: '${assetId}'`);
  }
  // spriteCache 值多为裁边 canvas；裁边失败回落原图 <img> 时先栅格化——
  // dieCutWrap 只吃 canvas
  const content = bmp instanceof HTMLCanvasElement ? bmp : rasterizeBitmap(bmp);
  const small = downscaleToMax(content, THUMB_CONTENT_MAX);
  const wrapped = dieCutWrap(small, THUMB_BORDER_PX, '#fff');
  // 落影画布：四周留 blur 余量、下边再多 offsetY（阴影向下偏移）——防柔影被
  // 画布裁边
  const out = document.createElement('canvas');
  out.width = wrapped.width + THUMB_SHADOW_MARGIN * 2;
  out.height = wrapped.height + THUMB_SHADOW_MARGIN * 2 + THUMB_SHADOW_OFFSET_Y;
  const ctx = out.getContext('2d');
  if (ctx === null) throw new Error(`缩略图烘焙失败：Canvas 2D 上下文不可用: '${assetId}'`);
  ctx.shadowColor = THUMB_SHADOW_COLOR;
  ctx.shadowOffsetY = THUMB_SHADOW_OFFSET_Y;
  ctx.shadowBlur = THUMB_SHADOW_BLUR;
  // 一次 drawImage = 影在下、贴纸在上（canvas 阴影按源 alpha 取形，与 CSS
  // drop-shadow 同观感）
  ctx.drawImage(wrapped, THUMB_SHADOW_MARGIN, THUMB_SHADOW_MARGIN);
  return out.toDataURL('image/png');
}

/** <img> → canvas（trimSprite 失败回落原图时的兜底栅格化） */
function rasterizeBitmap(img: HTMLImageElement): HTMLCanvasElement {
  const c = document.createElement('canvas');
  c.width = Math.max(1, img.naturalWidth);
  c.height = Math.max(1, img.naturalHeight);
  const ctx = c.getContext('2d');
  if (ctx === null) throw new Error('Canvas 2D 上下文不可用，无法栅格化贴图');
  ctx.drawImage(img, 0, 0);
  return c;
}

/**
 * 内容降采样到最长边 ≤ maxEdge（只缩不放——小图保原尺寸，与退役脚本 PIL
 * thumbnail"从不放大"的语义一致）。逐级减半到 ≤2×目标再一次到位：大比例单步
 * drawImage 会跳采样出锯齿/糊边，分级让插值每步只做温和缩放，画质贴近退役
 * 脚本的 LANCZOS。
 */
function downscaleToMax(src: HTMLCanvasElement, maxEdge: number): HTMLCanvasElement {
  if (Math.max(src.width, src.height) <= maxEdge) return src;
  let cur = src;
  while (Math.max(cur.width, cur.height) > maxEdge * 2) {
    const half = document.createElement('canvas');
    half.width = Math.max(1, Math.round(cur.width / 2));
    half.height = Math.max(1, Math.round(cur.height / 2));
    const hctx = half.getContext('2d');
    if (hctx === null) return cur; // 环境不支持 2d（理论不可达）：宁大勿崩
    hctx.imageSmoothingQuality = 'high';
    hctx.drawImage(cur, 0, 0, half.width, half.height);
    cur = half;
  }
  const k = maxEdge / Math.max(cur.width, cur.height);
  const out = document.createElement('canvas');
  out.width = Math.max(1, Math.round(cur.width * k));
  out.height = Math.max(1, Math.round(cur.height * k));
  const octx = out.getContext('2d');
  if (octx === null) return cur;
  octx.imageSmoothingQuality = 'high';
  octx.drawImage(cur, 0, 0, out.width, out.height);
  return out;
}
