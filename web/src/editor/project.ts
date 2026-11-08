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
import type { AssetPreset } from './preset';

/* ==================== 契约类型 ==================== */

/** 背景图 + 画布绘制矩形（沿用 ShellDoc.background 形状——main.ts 的 ?shell=
 *  加载链路已验证该形状可走通，见计划 §1 侦查结论） */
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
 *  形状，?project=/shells/roomA.json 仍可加载）；scene 保持 unknown——深层
 *  形状由引擎契约（Scene JSON v3）定义，本模块不做二手定义。 */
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

/** 规范化产物：背景 + 场景（原样透传，交引擎 loadScene 深校验）+ 货架
 *  （数组序即货架顺序） */
export interface ResolvedProject {
  background: ProjectBackground;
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
  throw new Error(`project.json 校验失败——字段 '${path}'：${reason}`);
}

/** 必填非空字符串（background.src / assets[].id） */
function requireNonEmptyString(rec: Record<string, unknown>, key: string, path: string): string {
  const v = rec[key];
  if (typeof v !== 'string' || v.length === 0) fail(path, '应为非空 string');
  return v;
}

/** 必填有限数（background.x/y/w/h）——NaN/Infinity 一律拒绝（不放坏数进渲染，
 *  §4.9"绝不放 NaN 进管线"同款闸门） */
function requireFinite(rec: Record<string, unknown>, key: string, path: string): number {
  const v = rec[key];
  if (typeof v !== 'number' || !Number.isFinite(v)) {
    fail(path, '应为有限数（拒绝 NaN/Infinity）');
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
  if (!isRecord(doc)) fail('doc', '应为 JSON 对象');

  /* --- background：必需（校验式与 main.ts loadShellParam 对 ShellDoc.background 同款） --- */
  const bgRaw = doc['background'];
  if (!isRecord(bgRaw)) fail('background', '缺失（需 { src, x, y, w, h } 对象）');
  const background: ProjectBackground = {
    src: requireNonEmptyString(bgRaw, 'src', 'background.src'),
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
  if (doc['scene'] === undefined) fail('scene', '缺失（引擎 Scene JSON，由 loadScene 深校验）');

  /* --- assets：可省略（= 空货架，旧 shells/*.json 即此形状）；给出时逐条校验 --- */
  const assetsRaw = doc['assets'];
  if (assetsRaw !== undefined && !Array.isArray(assetsRaw)) {
    fail('assets', '可省略，给出时应为数组');
  }
  const defs: readonly unknown[] = assetsRaw === undefined ? [] : assetsRaw;
  // assetsBase 非字符串按未填处理（宽容归一，理由见 optFinite）
  const assetsBase = typeof doc['assetsBase'] === 'string' ? doc['assetsBase'] : '';

  const seenIds = new Set<string>();
  const usedTags = new Set<string>();
  const assets = defs.map((def, i): ResolvedAsset => {
    const path = `assets[${i}]`;
    if (!isRecord(def)) fail(path, '条目应为对象（{ id, ... }）');
    const id = requireNonEmptyString(def, 'id', `${path}.id`);
    if (seenIds.has(id)) fail(`${path}.id`, `重复：'${id}'`);
    seenIds.add(id);
    // 契约明令不许填 aspectPx（宽高比加载后由 trimSprite 实测）——显式给出即
    // 作者误解契约，大声失败好过静默丢弃后变形
    if ('aspectPx' in def) fail(`${path}.aspectPx`, '契约不许填（宽高比加载后由 trimSprite 实测）');

    const wpx = optFinite(def, 'wpx');
    const anchorX = optFinite(def, 'anchorX');
    const anchorY = optFinite(def, 'anchorY');
    // renderMode：结构枚举（填了但不是两值之一 → 作者误解契约，大声失败）；
    // decal 时 w/h 必填（缺了 spawn 即退化，宁拒载不放坏数据进管线）
    const renderModeRaw = def['renderMode'] ?? 'billboard';
    if (renderModeRaw !== 'billboard' && renderModeRaw !== 'decal') {
      fail(`${path}.renderMode`, `应为 'billboard' | 'decal'，收到 ${JSON.stringify(renderModeRaw)}`);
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
      fail(`${path}.mountType`, `应为 'wall' | 'floor' | 'any'，收到 ${JSON.stringify(mountTypeRaw)}`);
    }
    const asset: ResolvedAsset = {
      assetId: id,
      label: optNonEmptyString(def, 'label') ?? id, // label 缺省 = id
      color: optNonEmptyString(def, 'color') ?? DEFAULT_COLOR,
      tag: deriveTag(id, usedTags),
      renderMode: renderModeRaw,
      src: optNonEmptyString(def, 'src') ?? joinAssetSrc(assetsBase, id),
      // 透传档可缺省，条件展开（readonly 契约字段不可构造后再赋值）
      ...(wpx !== undefined ? { defaultWPx: wpx } : {}),
      ...(anchorX !== undefined ? { anchorX } : {}),
      ...(anchorY !== undefined ? { anchorY } : {}),
      ...(isDecal ? { w: decalW, h: decalH } : {}),
      ...(isDecal && mountTypeRaw !== undefined ? { mountType: mountTypeRaw } : {}),
    };
    return asset;
  });

  return { background, scene: doc['scene'], assets };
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
  const res = await fetch(url);
  if (!res.ok) {
    throw new Error(`项目文档加载失败：HTTP ${res.status}（${url}）`);
  }
  const raw: unknown = await res.json();
  return { raw, resolved: normalizeProject(raw) };
}

/**
 * 拉取项目文档并规范化（只取 resolved 的旧入口）。【2026-11-08】主体已上移
 * loadProjectDoc（多文档库要同时拿 raw + resolved 两份），本函数保留为薄包装
 * ——兼容既有调用方/历史外链脚本（?project= 时代的入口签名），避免为一次
 * 返回值形状变化制造无谓破坏；新代码一律走 loadProjectDoc。
 */
export async function fetchProjectDoc(url: string): Promise<ResolvedProject> {
  return (await loadProjectDoc(url)).resolved;
}

/**
 * ?project= 参数 → 文档 URL（2026-11-08 走查修复）：裸文件名自动补 /projects/
 * 前缀。此前 `?project=mini.json` 被原样当 URL fetch → 命中 /mini.json → vite
 * SPA fallback 返回 HTML → JSON 解析失败弹「项目加载失败」——外部分享链接最
 * 容易写出的形态反而是坏的。补全规则（保守，只救"明确是裸名"的形态）：
 * - 含 `/`（绝对路径 / 相对路径 / 完整 URL）：原样返回，调用方语义不变；
 * - 否则视作项目名：补 /projects/ 前缀，缺 .json 扩展名时补上
 *   （`mini.json` → /projects/mini.json，`mini` → /projects/mini.json）。
 */
export function resolveProjectUrl(param: string): string {
  if (param.includes('/')) return param;
  const withExt = param.endsWith('.json') ? param : `${param}.json`;
  return `/projects/${withExt}`;
}
