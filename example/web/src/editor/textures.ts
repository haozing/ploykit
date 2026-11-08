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
 * 加载约定（语义沿用旧版）：
 *  - initSprites 可重入：项目热切换再次调用时先清全部缓存，再按新清单并行加载；
 *  - 同源 <img> 加载（src 由项目文档给出）；单件 8s 超时 + 失败仅剔除该 id
 *    （console.warn 留痕），不阻塞其余 id——消费方按 getTexture 未命中自动回落
 *    色块（2026-11-05 修复"色块房间"的教训保留：个别请求挂起绝不拖死整批
 *    allSettled）；
 *  - trimSprite 裁边实测：透明留白裁到内容 bbox（用户反馈"图片边太大"），实测
 *    宽高比存 spriteAspectCache（billboard aspectPx 的真值来源——实测值永远比
 *    手填值可信）；
 *  - texturesReady() 渐进接入：不 await 首帧（未就绪时先画色块，就绪后
 *    renderFrame 自然替换），也可 await 阻塞至就绪。
 *
 * 货架缩略图（getThumbUrl）：运行时一次性烘焙，取代退役的离线脚本
 * （scripts/bake_sticker_thumbs.py + public/sprites/gen_thumbs/）——离线产物
 * 把"上架新贴图"绑死在"重跑脚本"的人工步骤上（计划 §1 已否决：编辑器侧不许
 * 再有加工/注册步骤）。与导出贴纸共用 dieCutWrap 同一算法现烘白边、并烘入
 * 柔影：货架缩略图与导出贴纸由同一段代码产出同一种边，同工艺承诺落到实处，
 * 换项目零脚本。
 */
import { dieCutWrap } from './diecut';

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
function trimSprite(img: HTMLImageElement): {
  canvas: HTMLCanvasElement;
  aspect: number;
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
  const ALPHA_EPS = 8; // 半透明 AA 像素也视为内容（<8 视为纯留白）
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
  const cw = maxX - minX + 1;
  const chh = maxY - minY + 1;
  const out = document.createElement('canvas');
  out.width = cw;
  out.height = chh;
  const octx = out.getContext('2d');
  if (!octx) return null;
  octx.drawImage(probe, minX, minY, cw, chh, 0, 0, cw, chh);
  return { canvas: out, aspect: cw / chh };
}

/** sprite 位图缓存：assetId → 已加载位图（仅成功者入表；值多为 trimSprite 裁边
 *  产物 canvas，裁边失败时为原图 <img>） */
const spriteCache = new Map<string, HTMLImageElement | HTMLCanvasElement>();

/** sprite 内容宽高比缓存（裁边后实测；billboard 的 aspectPx 真值来源） */
const spriteAspectCache = new Map<string, number>();

/** 当前项目的加载单例：null=未启动；非 null=进行中/已完成（initSprites 重入即换新） */
let spriteLoadPromise: Promise<Map<string, HTMLImageElement | HTMLCanvasElement>> | null = null;

/** 单张加载超时（ms）：个别请求在弱网/后台页可能永久挂起——超时按失败剔除，
 *  绝不拖死整批 allSettled（2026-11-05 修复"色块房间"）。 */
const SPRITE_LOAD_TIMEOUT_MS = 8000;

/** 单个 <img> 加载（resolve=成功；reject=网络/解码失败/超时）。src 由项目文档
 *  给出（assetsBase+id 派生或显式写明）——本模块不再假设任何路径前缀。 */
function loadOneSprite(assetId: string, src: string): Promise<[string, HTMLImageElement]> {
  return new Promise((resolve, reject) => {
    let settled = false;
    const img = new Image();
    img.decoding = 'async';
    const finish = (ok: boolean) => {
      if (settled) return;
      settled = true;
      if (ok) resolve([assetId, img]);
      else reject(new Error(`sprite 加载失败/超时: ${assetId} → ${src}`));
    };
    img.onload = () => finish(true);
    img.onerror = () => finish(false);
    window.setTimeout(() => finish(false), SPRITE_LOAD_TIMEOUT_MS);
    img.src = src; // 同源（Vite public/ 静态目录），无需 crossOrigin
  });
}

/**
 * 按注入清单加载全部 sprite（可重入）：项目热切换再次调用时先清光上一份项目的
 * 全部痕迹（位图/宽高比/加载单例/缩略图烘焙缓存与队列），再按新清单并行加载——
 * 旧项目任何异步尾巴都不得渗进新项目。成功的入 spriteCache 供 getTexture 同步
 * 查询；失败者 console.warn 留痕并剔除（消费方回落色块）。
 *
 * 防陈旧填充：加载在途时项目又切走（快速连切），旧批结果落定后按世代号放弃
 * 入表——不然旧像素会顶着新 id 混进缓存。
 */
export function initSprites(assets: readonly SpriteDef[]): Promise<void> {
  spriteCache.clear();
  spriteAspectCache.clear();
  clearThumbCaches();
  const gen = ++bakeGeneration;
  spriteLoadPromise = (async () => {
    const loaded = new Map<string, HTMLImageElement | HTMLCanvasElement>();
    const results = await Promise.allSettled(assets.map((def) => loadOneSprite(def.id, def.src)));
    (window as any).__spriteDebug = { settled: results.length, ok: results.filter(r => r.status === 'fulfilled').length };
    if (gen !== bakeGeneration) return loaded; // 加载期间项目又切走了：新批 initSprites 已接管，本批结果作废
    for (const r of results) {
      if (r.status === 'fulfilled') {
        const [id, img] = r.value;
        /* 裁边（用户反馈"图片边太大"）：透明留白裁到内容 bbox，缓存改存裁后
         * canvas；内容宽高比存 aspectCache 供场景校正 aspectPx。 */
        const trimmed = trimSprite(img);
        const bmp = trimmed?.canvas ?? img;
        loaded.set(id, bmp);
        spriteCache.set(id, bmp);
        if (trimmed) spriteAspectCache.set(id, trimmed.aspect);
      } else {
        // 单张失败不致命：剔除该 id，消费方回落色块（防御性降级）
        console.warn('[textures]', r.reason instanceof Error ? r.reason.message : String(r.reason));
      }
    }
    return loaded;
  })();
  return spriteLoadPromise.then(() => undefined);
}

/** 同步查询真实 sprite（renderer.drawItem 每帧调用；未命中/未加载 → null） */
export function getTexture(assetId: string): HTMLImageElement | HTMLCanvasElement | null {
  return spriteCache.get(assetId) ?? null;
}

/** sprite 裁边后内容宽高比（未加载/未裁 → null）。场景构建时用它覆盖手写的
 *  aspectPx——实测值永远比 preset 里的手填值可信（billboard 不变形的保证）。 */
export function getSpriteAspect(assetId: string): number | null {
  return spriteAspectCache.get(assetId) ?? null;
}

/** 全部 sprite 加载落定（成功+失败都算就绪）后 resolve；壳启动渐进接入用。
 *  与旧版的差别只在"清单从哪来"：旧版自带写死清单可自启动；参数化后必须先
 *  有 initSprites 喂清单——未喂时没有在途加载，空货架视作即就绪。 */
export function texturesReady(): Promise<void> {
  return spriteLoadPromise !== null ? spriteLoadPromise.then(() => undefined) : Promise.resolve();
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
