/**
 * 项目文档（ProjectDoc）契约与规范化（计划 08「编辑器/引擎参数化」§2/§3 步骤 1）。
 *
 * 一个项目 = 一份 JSON（public/projects/<name>.json，或任意 URL / 内联对象）：
 * 背景图 + 画布绘制矩形 + 贴图清单 + 引擎场景。波次 2 的 main / textures /
 * panel 都只按本模块导出的 ResolvedProject 消费——"换一份 JSON 就换一个编辑
 * 器"的数据入口收口在这一个文件里，货架清单三处写死（ASSET_LIBRARY /
 * SPRITE_FILES / PANEL_ITEMS 同一清单抄三遍）的痛点由这份契约终结。
 *
 * 职责边界（为什么只查表层）：normalizeProject 只做结构性校验 + 缺省派生；
 * scene 只查存在性，深层校验交给引擎 loadScene（main.applyProject 的正式载入
 * 链：loadScene → deriveFaces → validateRequired → runPipeline）——本层不放走
 * 结构性损坏（缺 background/scene、id 重复在这里就大声失败），也不重复引擎
 * 已有的深校验（两层各自的错误各管一段）。
 *
 * 报错风格仿 packages/constraints 的 loadScene（serialize/scene.ts）：message
 * 必含字段路径与原因，调用方可直接展示/定位（错误必须可诊断，绝不静默）。
 */
import { setDesignCanvas, type Vec2 } from './constraints';
import type { AssetPreset } from './preset';

/* ==================== 契约类型 ==================== */

/** 背景图 + 画布绘制矩形（沿用 ShellDoc.background 形状——原 main.ts ?shell=
 *  加载链路已验证该形状可走通，见计划 §1 侦查结论；该参数已随 2026-11-10
 *  全站 id 化退役） */
export interface ProjectBackground {
  src: string;
  x: number;
  y: number;
  w: number;
  h: number;
  /** 可选：源图裁切 [sx, sy, sw, sh]（等距房间壳才需要） */
  crop?: readonly [number, number, number, number];
  /** 可选：背景抠底参数（波次 5：transparentizeShellBackdrop 从此读，缺省维持现值） */
  keyout?: { tolerance?: number };
}

/** 货架清单条目（能不填就不填——缺省由 normalizeProject 派生，见计划 §2） */
export interface ProjectAssetDef {
  id: string;
  /** 缺省 = id */
  label?: string;
  /** 默认显示宽（设计 px）→ 派生 AssetPreset.defaultWPx */
  wpx?: number;
  /** 无素材色块配色，缺省通用灰 */
  color?: string;
  /** billboard 图片内锚点（归一化；缺省 (0.5,1) 底边中点——引擎/壳已有该缺省） */
  anchorX?: number;
  anchorY?: number;
  /** 贴图 src，缺省 = assetsBase + id + '.png' */
  src?: string;
  /** 形态（2026-11-07 契约补全）：缺省 'billboard'（自由贴纸）。decal=贴面
   *  （四角跟随面单应变形，挂画/地毯类）——声明 decal 时 w/h 必填（UV 域基准
   *  尺寸），mountType 可选（面白名单）。手势 E2E 夹具（decal 回归）即靠这组
   *  字段在项目文档里复活 decal 资产。 */
  renderMode?: 'billboard' | 'decal';
  mountType?: 'wall' | 'floor' | 'any';
  /** decal 条目：UV 域基准尺寸（renderMode:'decal' 时必填） */
  w?: number;
  h?: number;
}

/** 项目文档：文件形状即此接口。assets 可省略 = 空货架（旧 shells/*.json 即此
 *  形状）；scene 保持 unknown——深层形状由引擎契约（Scene JSON v3）定义，
 *  本模块不做二手定义。 */
export interface ProjectDoc {
  background: ProjectBackground;
  assetsBase?: string;
  assets?: readonly ProjectAssetDef[];
  scene: unknown;
}

/** 规范化后的货架条目 = AssetPreset + 必有的 src（textures.ts 据此加载贴图）。
 *  aspectPx 一律不带：图片宽高比加载后由 trimSprite 实测（textures.ts 已有），
 *  契约明令不许手填——手填值必与实测打架（变形/白边错位）。 */
export interface ResolvedAsset extends AssetPreset {
  readonly src: string;
}

/** 规范化产物：背景 + 画布尺寸 + 场景（原样透传，交引擎 loadScene 深校验）+
 *  货架（数组序即货架顺序）。canvas（【2026-11-10 每文档画布】）= 本文档的
 *  设计画布尺寸（宽恒 960、高随房间裁切比）——语义真源是文档里的
 *  scene.scene.canvas；normalizeProject 产物显式带出（shell 层 setDesignCanvas
 *  注入引擎 / 导出 manifest / 快照回写都以它为准，不再引用任何写死画布）。 */
export interface ResolvedProject {
  background: ProjectBackground;
  canvas: Vec2;
  scene: unknown;
  assets: readonly ResolvedAsset[];
}

/* ==================== 校验助手（仿 constraints serialize/scene.ts 同名助手） ==================== */

/** 收窄到"普通 JSON 对象"（排除 null 与数组——数组 typeof 也是 'object'，必须显式排除） */
function isRecord(x: unknown): x is Record<string, unknown> {
  return typeof x === 'object' && x !== null && !Array.isArray(x);
}

/** 统一报错出口：message 必含字段路径（如 'assets[2].id'）与原因——与引擎
 *  loadScene 同款可诊断性，调用方（boot/panel.notify）可直接展示定位。 */
function fail(path: string, reason: string): never {
  throw new Error(`project.json validation failed — field '${path}': ${reason}`);
}

/** 必填非空字符串（background.src / assets[].id） */
function requireNonEmptyString(rec: Record<string, unknown>, key: string, path: string): string {
  const v = rec[key];
  if (typeof v !== 'string' || v.length === 0) fail(path, 'expected a non-empty string');
  return v;
}

/** 必填有限数（background.x/y/w/h）——NaN/Infinity 一律拒绝（不放坏数进渲染，
 *  §4.9"绝不放 NaN 进管线"同款闸门） */
function requireFinite(rec: Record<string, unknown>, key: string, path: string): number {
  const v = rec[key];
  if (typeof v !== 'number' || !Number.isFinite(v)) {
    fail(path, 'expected a finite number (NaN/Infinity rejected)');
  }
  return v;
}

/** 可选非空字符串读取：缺失/空串/类型不符 → undefined（派生缺省接管） */
function optNonEmptyString(rec: Record<string, unknown>, key: string): string | undefined {
  const v = rec[key];
  return typeof v === 'string' && v.length > 0 ? v : undefined;
}

/** 可选有限数读取：缺失/类型不符/非有限 → undefined（派生缺省接管）。
 *  为什么不报错：报错清单（计划 §2）只覆盖结构性损坏（背景/scene/id）；数值
 *  档字段宽容归一——坏值回落缺省好过整份文档拒载（填坏了不该全灭）。 */
function optFinite(rec: Record<string, unknown>, key: string): number | undefined {
  const v = rec[key];
  return typeof v === 'number' && Number.isFinite(v) ? v : undefined;
}

/* ==================== 每文档画布（2026-11-10 画布重标定） ====================
 * 画布语义：**房间裁切区等比满屏**——宽恒 960、高随模板（H = round(ch·960/cw)），
 * 零内部留白、零变形。真源 = 文档 scene.scene.canvas；旧文档（无 canvas 字段 =
 * legacy 1280×720 空间）在此原地迁移（幂等），迁移产物经 setDesignCanvas 注入
 * 引擎（loadScene 值域/深度归一/拖拽钳制随之跟随当前文档画布）。
 *
 * 数学（与 tmp/migrate-canvas/migrate_canvas.py 同式，orchestrator 拍板）：
 *   旧绘制 s_old = bg.h/ch（高度受限 contain），dx = bg.x + (bg.w − cw·s_old)/2，
 *   dy = bg.y；新画布 H = round(ch·960/cw)，k = (960/cw)/s_old；
 *   仿射 X = (x−dx)·k，Y = (y−dy)·k，w' = w·k。
 *   不变量：房间左/上缘 → (0,0)，右缘 → 960，下缘 → H（脚本侧已对 11 份文档
 *   断言全 PASS）；crop/src 不变（drawShellImage 新公式天然适配，零改码）。
 */

/** 新画布统一宽（房间裁切区等比放大的目标宽） */
const CANVAS_TARGET_W = 960;

/** 画布重标定计划：新画布尺寸 + 旧→新仿射参数 */
interface CanvasPlan {
  readonly w: number;
  readonly h: number;
  readonly dx: number;
  readonly dy: number;
  readonly k: number;
}

/**
 * 从背景（含可选 crop）推导画布重标定计划。crop 合法（4 有限数、cw/ch>0）走
 * 「裁切区 contain 绘制」反解；crop 缺失/坏值回落背景矩形本体（宽容归一：
 * crop 由消费方各自容错的本模块纪律一致——但坏值不再参与几何推导）。
 */
function deriveCanvasPlan(bg: ProjectBackground): CanvasPlan {
  const crop = bg.crop;
  if (
    Array.isArray(crop) && crop.length === 4 &&
    crop.every((v) => typeof v === 'number' && Number.isFinite(v))
  ) {
    const [, , cw, ch] = crop as readonly [number, number, number, number];
    if (!(cw > 0) || !(ch > 0)) fail('background.crop', 'width/height must be positive numbers');
    const sOld = bg.h / ch;
    const dx = bg.x + (bg.w - cw * sOld) / 2;
    return {
      w: CANVAS_TARGET_W,
      h: Math.round((ch * CANVAS_TARGET_W) / cw),
      dx,
      dy: bg.y,
      k: CANVAS_TARGET_W / cw / sOld,
    };
  }
  if (!(bg.w > 0)) fail('background.w', 'expected a positive number (without crop, the background width is the canvas baseline)');
  return {
    w: CANVAS_TARGET_W,
    h: Math.round((bg.h * CANVAS_TARGET_W) / bg.w),
    dx: bg.x,
    dy: bg.y,
    k: CANVAS_TARGET_W / bg.w,
  };
}

/**
 * legacy 文档原地重标定（mutation 有意为之）：boot/openRecord/resetToTemplate
 * 的 rawDoc 就是同一对象——原地升级让快照直通方案（main.snapshotDoc 展开
 * rawDoc）写出的库档天然是重标定后的一致形状（背景/几何/货架同空间），不会
 * 出现"旧背景 + 新场景"的缝合档。
 *
 * 变换对象：background 重写为 {x:0,y:0,w:960,h:H,crop/keyout/src 不变}；
 * scene.scene.geometry.points 七点；scene.scene.items[]（billboard 画布 px 域
 * x/y/wPx/liftPx 同乘 k；decal UV 域不动）；scene.scene.recycleBin 条目 item
 * 同则；assets[].wpx（billboard 默认显示宽，设计 px）同乘；写入
 * scene.scene.canvas；schemaVersion 3→4（仅 3 bump——v1/v2 保真以维持引擎迁移
 * 链 1→2→3 的语义升级，链尾 3→4 为恒等步）。
 */
function migrateLegacyDoc(doc: Record<string, unknown>, bg: ProjectBackground, plan: CanvasPlan): void {
  const env = doc['scene'];
  if (!isRecord(env)) return; // 引擎 loadScene 会拒载（大声失败），此处不二次报错
  const inner = env['scene'];
  if (!isRecord(inner)) return;

  // 背景重写：原地更新同一对象（normalizeProject 的 background 局部量与 rawDoc
  // 的 doc.background 同引用——两处同时升级，杜绝"旧背景+新场景"缝合档）
  bg.x = 0;
  bg.y = 0;
  bg.w = plan.w;
  bg.h = plan.h;
  doc['background'] = bg;

  const scaleCanvasItem = (raw: unknown): unknown => {
    if (!isRecord(raw)) return raw;
    if (raw['faceId'] !== undefined) return raw; // decal：位姿真源在 UV 域，画布无感
    if (raw['renderMode'] !== 'billboard') return raw; // 缺省 decal / 旧 v2 billboard（faceId 形态）均不在此列
    const out: Record<string, unknown> = { ...raw };
    if (typeof out['x'] === 'number') {
      out['x'] = (out['x'] - plan.dx) * plan.k;
    }
    if (typeof out['y'] === 'number') {
      out['y'] = (out['y'] - plan.dy) * plan.k;
    }
    // 贴边钳制（引擎拖拽同款哲学：着地点域=画布域）：legacy 物品允许停在房间
    // 裁切区外的留白边（x<dx / x>右缘 / y 贴 720 底缘——720·k 可超 H 达 ~0.4px），
    // 仿射后落在 [0,W]×[0,H] 之外会被 loadScene 拒载（整档打不开）——钳进画布，
    // 边缘件贴边摆放（现役 11 份文档实测零钳制，此路只兜旧档边角场景）
    if (typeof out['x'] === 'number') {
      out['x'] = Math.min(plan.w, Math.max(0, out['x']));
    }
    if (typeof out['y'] === 'number') {
      out['y'] = Math.min(plan.h, Math.max(0, out['y']));
    }
    if (typeof out['wPx'] === 'number') out['wPx'] = out['wPx'] * plan.k;
    if (typeof out['liftPx'] === 'number') out['liftPx'] = out['liftPx'] * plan.k;
    return out;
  };

  const geo = inner['geometry'];
  if (isRecord(geo) && isRecord(geo['points'])) {
    const pts = geo['points'] as Record<string, unknown>;
    for (const key of Object.keys(pts)) {
      const p = pts[key];
      if (isRecord(p) && typeof p['x'] === 'number' && typeof p['y'] === 'number') {
        pts[key] = { x: (p['x'] - plan.dx) * plan.k, y: (p['y'] - plan.dy) * plan.k };
      }
    }
  }
  if (Array.isArray(inner['items'])) inner['items'] = inner['items'].map(scaleCanvasItem);
  const bin = inner['recycleBin'];
  if (isRecord(bin) && Array.isArray(bin['entries'])) {
    for (const e of bin['entries']) {
      if (isRecord(e) && 'item' in e) e['item'] = scaleCanvasItem(e['item']);
    }
  }
  const assets = doc['assets'];
  if (Array.isArray(assets)) {
    for (const a of assets) {
      if (isRecord(a) && typeof a['wpx'] === 'number') a['wpx'] = a['wpx'] * plan.k;
    }
  }

  inner['canvas'] = { x: plan.w, y: plan.h };
  if (env['schemaVersion'] === 3) env['schemaVersion'] = 4;
}

/* ==================== 缺省派生 ==================== */

/** color 缺省通用灰（计划 §2"color 缺省通用灰"的定值：中性灰，与纸面/现役
 *  色板都不冲突，仅作无素材色块的兜底） */
const DEFAULT_COLOR = '#999999';

/** assetsBase ↔ id 的 src 拼接：base 非空时补齐斜杠——'/sprites/gen/'（自带尾
 *  斜杠）与 '/sprites/gen'（不带）两种写法产出同一个 src；base 省略（空串）=
 *  裸文件名（相对当前页面解析）。 */
function joinAssetSrc(assetsBase: string, id: string): string {
  const file = `${id}.png`;
  if (assetsBase === '') return file;
  return assetsBase.endsWith('/') ? assetsBase + file : `${assetsBase}/${file}`;
}

/** 【2026-11-11 WebP 化】内置模板资产 URL 迁移：/templates/ 前缀的 .png 引用
 *  改写为 .webp（构建期全量转码，PNG 已从伺服面退场）。旧文档（IndexedDB 草
 *  稿/云端项目）存的是 .png src，不迁移则 404 色块；normalize 是全部加载
 *  路径（boot/库/云/任务产物）的必经点，在此改写即全覆盖、幂等。键控
 *  /templates/ 前缀——/uploads（自定义主题 gen 件）与 /sprites 不受影响。 */
function migrateTemplateSrc(src: string): string {
  if (src.startsWith('/templates/') && src.endsWith('.png')) {
    return `${src.slice(0, -4)}.webp`;
  }
  return src;
}

/** tag 派生（实例 id 前缀文字，渲染在无素材色块上）：id 去掉全部非字母数字 →
 *  小写 → 取前 4 位（与 ASSET_LIBRARY 现役 tag 同法：'gen_ad_0' → 'genad0' →
 *  'gad0'）；同批撞车（两件截出同一前缀）追加序号 '-2'/'-3'…保证唯一——tag
 *  重复会让两件物品的色块无法辨认。极端情形 id 不含任何字母数字（纯中文）时
 *  基码为空串，照常编号——色块标签可读性差属数据作者的填法问题，不在此发明
 *  第二套规则。 */
function deriveTag(id: string, used: Set<string>): string {
  const base = id.replace(/[^a-zA-Z0-9]/g, '').toLowerCase().slice(0, 4);
  let tag = base;
  let seq = 2;
  while (used.has(tag)) {
    tag = `${base}-${seq}`;
    seq += 1;
  }
  used.add(tag);
  return tag;
}

/* ==================== 规范化 ==================== */

/**
 * 项目文档校验 + 缺省派生：非法形状抛带字段路径的 Error（见 fail），合法文档
 * 规范化为 ResolvedProject（货架条目全部补齐必有字段，消费方无需再写缺省逻辑）。
 *
 * 派生规则（计划 §2"能不填就不填"）：label 缺省=id；src 缺省=assetsBase+id+
 * '.png'；color 缺省 '#999999'；tag 由 id 派生（见 deriveTag）；renderMode
 * 缺省 'billboard'、显式 'decal' 时 w/h 必填且 mountType/w/h 透传（2026-11-07
 * 契约补全：decal 资产经项目文档可达）；anchorX/anchorY/wpx→defaultWPx 透传
 * （可缺省——引擎/壳已有缺省 (0.5,1)）；aspectPx 一律不带（显式填了直接报错
 * ——契约不许）。
 */
export function normalizeProject(doc: unknown): ResolvedProject {
  if (!isRecord(doc)) fail('doc', 'expected a JSON object');

  /* --- background：必需（校验式与 main.ts loadShellParam 对 ShellDoc.background 同款） --- */
  const bgRaw = doc['background'];
  if (!isRecord(bgRaw)) fail('background', 'missing (requires a { src, x, y, w, h } object)');
  const background: ProjectBackground = {
    // 2026-11-11 WebP 化：内置模板 .png src 迁移（见 migrateTemplateSrc 头注）
    src: migrateTemplateSrc(requireNonEmptyString(bgRaw, 'src', 'background.src')),
    x: requireFinite(bgRaw, 'x', 'background.x'),
    y: requireFinite(bgRaw, 'y', 'background.y'),
    w: requireFinite(bgRaw, 'w', 'background.w'),
    h: requireFinite(bgRaw, 'h', 'background.h'),
  };
  // crop / keyout：契约允许但不在报错清单内——原样透传（消费方各自容错：crop
  // 由 setRoomShell 使用，keyout 由波次 5 的抠底参数化读取）
  if (bgRaw['crop'] !== undefined) {
    background.crop = bgRaw['crop'] as ProjectBackground['crop']; // 受控断言：深校验交消费方
  }
  if (bgRaw['keyout'] !== undefined) {
    background.keyout = bgRaw['keyout'] as ProjectBackground['keyout']; // 受控断言：同上
  }

  /* --- scene：只查存在性（深层校验交给引擎 loadScene——见模块头职责边界） --- */
  if (doc['scene'] === undefined) fail('scene', 'missing (engine Scene JSON, deeply validated by loadScene)');

  /* --- 每文档画布（【2026-11-10 画布重标定】）---
   * 文档带 scene.scene.canvas = 已重标定，采纳其尺寸；缺失 = legacy 1280×720
   * 空间 → 按自身 background/crop 推导仿射并原地迁移（幂等：迁移后带 canvas
   * 字段，二次 normalize 零变换）。两种路径都把最终画布 setDesignCanvas 注入
   * 引擎——本项目文档后续的一切 loadScene（本函数调用方 applyProject /
   * precheckSceneDoc / resetToTemplate 试载）值域/深度/钳制全部跟随当前文档。 */
  let canvas: Vec2;
  const sceneEnv = doc['scene'];
  if (isRecord(sceneEnv) && isRecord(sceneEnv['scene']) && isRecord(sceneEnv['scene']['canvas'])) {
    const c = sceneEnv['scene']['canvas'] as Record<string, unknown>;
    const cx = c['x'];
    const cy = c['y'];
    if (
      typeof cx !== 'number' || !Number.isFinite(cx) || cx <= 0 ||
      typeof cy !== 'number' || !Number.isFinite(cy) || cy <= 0
    ) {
      fail('scene.scene.canvas', 'expected a { x, y } object of finite positive numbers (source of truth for the canvas size)');
    }
    canvas = { x: cx, y: cy };
  } else {
    const plan = deriveCanvasPlan(background);
    migrateLegacyDoc(doc, background, plan);
    canvas = { x: plan.w, y: plan.h };
  }
  setDesignCanvas(canvas.x, canvas.y);

  /* --- assets：可省略（= 空货架，旧 shells/*.json 即此形状）；给出时逐条校验 --- */
  const assetsRaw = doc['assets'];
  if (assetsRaw !== undefined && !Array.isArray(assetsRaw)) {
    fail('assets', 'optional; must be an array when present');
  }
  const defs: readonly unknown[] = assetsRaw === undefined ? [] : assetsRaw;
  // assetsBase 非字符串按未填处理（宽容归一，理由见 optFinite）
  const assetsBase = typeof doc['assetsBase'] === 'string' ? doc['assetsBase'] : '';

  const seenIds = new Set<string>();
  const usedTags = new Set<string>();
  const assets = defs.map((def, i): ResolvedAsset => {
    const path = `assets[${i}]`;
    if (!isRecord(def)) fail(path, 'entry must be an object ({ id, ... })');
    const id = requireNonEmptyString(def, 'id', `${path}.id`);
    if (seenIds.has(id)) fail(`${path}.id`, `duplicate: '${id}'`);
    seenIds.add(id);
    // 契约明令不许填 aspectPx（宽高比加载后由 trimSprite 实测）——显式给出即
    // 作者误解契约，大声失败好过静默丢弃后变形
    if ('aspectPx' in def) fail(`${path}.aspectPx`, 'not allowed by the contract (aspect ratio is measured by trimSprite after loading)');

    const wpx = optFinite(def, 'wpx');
    const anchorX = optFinite(def, 'anchorX');
    const anchorY = optFinite(def, 'anchorY');
    // renderMode：结构枚举（填了但不是两值之一 → 作者误解契约，大声失败）；
    // decal 时 w/h 必填（缺了 spawn 即退化，宁拒载不放坏数据进管线）
    const renderModeRaw = def['renderMode'] ?? 'billboard';
    if (renderModeRaw !== 'billboard' && renderModeRaw !== 'decal') {
      fail(`${path}.renderMode`, `expected 'billboard' | 'decal', got ${JSON.stringify(renderModeRaw)}`);
    }
    const isDecal = renderModeRaw === 'decal';
    let decalW: number | undefined;
    let decalH: number | undefined;
    if (isDecal) {
      decalW = requireFinite(def, 'w', `${path}.w`);
      decalH = requireFinite(def, 'h', `${path}.h`);
    }
    // mountType：decal 的面白名单（'wall'|'floor'|'any'）；billboard 不产
    const mountTypeRaw = def['mountType'];
    if (mountTypeRaw !== undefined && mountTypeRaw !== 'wall' && mountTypeRaw !== 'floor' && mountTypeRaw !== 'any') {
      fail(`${path}.mountType`, `expected 'wall' | 'floor' | 'any', got ${JSON.stringify(mountTypeRaw)}`);
    }
    const asset: ResolvedAsset = {
      assetId: id,
      label: optNonEmptyString(def, 'label') ?? id, // label 缺省 = id
      color: optNonEmptyString(def, 'color') ?? DEFAULT_COLOR,
      tag: deriveTag(id, usedTags),
      renderMode: renderModeRaw,
      // 2026-11-11 WebP 化：内置模板 .png src 迁移（显式 src 与 assetsBase 拼接
      // 两种来源都过 migrate——拼接缺省只产 /sprites 等非模板路径，透传不变形）
      src: migrateTemplateSrc(optNonEmptyString(def, 'src') ?? joinAssetSrc(assetsBase, id)),
      // 透传档可缺省，条件展开（readonly 契约字段不可构造后再赋值）
      ...(wpx !== undefined ? { defaultWPx: wpx } : {}),
      ...(anchorX !== undefined ? { anchorX } : {}),
      ...(anchorY !== undefined ? { anchorY } : {}),
      ...(isDecal ? { w: decalW, h: decalH } : {}),
      ...(isDecal && mountTypeRaw !== undefined ? { mountType: mountTypeRaw } : {}),
    };
    return asset;
  });

  return { background, canvas, scene: doc['scene'], assets };
}

/**
 * 拉取项目文档并保留原始 JSON（2026-11-08 多文档库·boot 启动路由用）：fetch →
 * !res.ok 抛含 HTTP 状态的错（loadShellParam 同款大声失败，附 url 便于定位）→
 * res.json()（JSON 语法错由原生 SyntaxError 抛，自带位置信息）→ raw 原样返回 +
 * normalizeProject 做形状校验+派生。
 *
 * 为什么要把 raw 一起交出去：多文档库的"模板会话"要拿**未加工的作者 JSON** 作
 * docState.rawDoc——快照（main.snapshotDoc）走直通方案时原样带回 crop/keyout
 * 等契约可选字段；normalizeProject 的产物（ResolvedProject）丢掉了 assetsBase
 * 与未派生形状，投影回去是有损的，不能当快照基底。
 */
export async function loadProjectDoc(url: string): Promise<{ raw: unknown; resolved: ResolvedProject }> {
  // no-cache：project.template.json 更新（贴纸包/背景换版）后，裸刷新不能被
  // HTTP 缓存钉在旧 JSON 上（2026-11-10 用户实测踩坑——模板 doc 是低频改写、
  // 高频读取的锚点文件，每次都带条件请求校验，代价可忽略）。
  const res = await fetch(url, { cache: 'no-cache' });
  if (!res.ok) {
    throw new Error(`Failed to load project document: HTTP ${res.status} (${url})`);
  }
  const raw: unknown = await res.json();
  return { raw, resolved: normalizeProject(raw) };
}

/**
 * 【2026-11-10 删除退役】fetchProjectDoc（loadProjectDoc 的 resolved-only 薄
 * 包装，零调用方）与 resolveProjectUrl（?project= 裸名补 /projects/ 前缀）
 * 随 ?project= 退役一并移除——全站编辑器入口 id 化（?template=/?task=/?doc=，
 * EditorPage 是唯一 URL 语义层），任意 URL 直开通道不复存在，函数失去存在
 * 理由（回归锚 tests/editor/project-param.test.ts 同批删除）。
 */
