/** scene.json 序列化与迁移链（docs/07 §3.4/§5.8）。owner: A5 —— 实现
 *  【精简 2026-11-05·盛放拆除】slots 数组解析/sanitizeSlot/RecycleBinEntry.
 *  removedSlots 解析已删——Scene.slots/SceneItem.placement 随盛放机制整体退役；
 *  v1 档残留 slots/placement 键由 migration[1]（slots）与白名单重建（placement）
 *  自然丢弃。
 *  【自由贴纸模式 2026-11-05】schema v3：SceneItem 判别联合（decal=三面 UV 位姿 /
 *  billboard=画布 px 自由贴纸）；sanitizeItem 双形态分支；migration[2] 把 v2 档
 *  billboard 物品（faceId/u/v/w/h 位姿）粗略转换为画布 px（x=u×1280, y=v×720,
 *  wPx=w×1280，损坏容忍回退画布中心——粗落位可接受，用户可再拖）。 */
import { designCanvas } from '../types';
import type {
  RecycleBin,
  Scene,
  SceneDocument,
  SceneGeometry,
  SceneItem,
  SevenPointName,
  Vec2,
} from '../types';

export const CURRENT_SCHEMA_VERSION = 4;

/** v→v+1 逐级升链（每条纯函数、可 headless 单测）。
 * v1→v2（精简 2026-11-05·刀1/刀3/盛放拆除）：丢弃 v1 的四个退役键——advancedMode
 * （刀1，手动排列转型）/connectors（刀3，Connector 组整删）/constraints（刀3，
 * 显式约束收官）/slots（盛放机制整体拆除）。v1 档这些键缺失也合法（migration 对
 * 缺键幂等）；v2 档残留同类键由 buildScene 白名单重建自然丢弃。
 * v2→v3（自由贴纸模式 2026-11-05）：billboard 物品位姿域从三面 UV 改为设计画布
 * px——faceId/u/v/w/h/mountType/rotationDeg → x=u×W / y=v×H / wPx=w×W（W/H=当前
 * 生效画布 designCanvas()——【2026-11-10 画布参数化】normalizeProject 先注入实际
 * 画布，v2 旧档（必为旧 1280×720 空间的 UV 位姿）在旧画布下直载仍按 1280×720 落位）
 * （粗略落位，用户可再拖——旧档实验件精确定位无意义，注释留痕）；decal 物品
 * 原样保留。损坏容忍：u/v/w 非有限时回退画布中心/默认宽（粗落位可接受），
 * 结果钳回画布域。recycleBin 历史条目的 item 同步转换（恢复时原样回填）。
 * 转换后的物品经 sanitizeItem 白名单重建二次净化（未知键丢弃）。
 * v3→v4（每文档画布 2026-11-10）：场景结构零变化——画布重标定（房间等比满屏）
 * 是 ProjectDoc 层的迁移（normalizeProject 负责：变换 geometry/items + 写
 * scene.scene.canvas），场景 schema 不感知画布尺寸，故为恒等步（占位以维持
 * 迁移链无断链，版本号本身即"文档已过画布重标定时代"的标记）。 */
export const migrations: Record<number, (doc: SceneDocument) => SceneDocument> = {
  1: (doc) => {
    const scene = { ...(doc.scene as unknown as Record<string, unknown>) };
    delete scene['advancedMode'];
    delete scene['connectors'];
    delete scene['constraints'];
    delete scene['slots'];
    return { schemaVersion: 2, scene } as unknown as SceneDocument;
  },
  2: (doc) => {
    const scene = { ...(doc.scene as unknown as Record<string, unknown>) };
    scene['items'] = toV3Items(scene['items']);
    const bin = scene['recycleBin'];
    if (isRecord(bin) && Array.isArray(bin['entries'])) {
      scene['recycleBin'] = {
        entries: (bin['entries'] as unknown[]).map((e) => {
          if (!isRecord(e) || !isRecord(e['item'])) return e;
          if (!isLegacyBillboard(e['item'])) return e;
          return { ...e, item: legacyBillboardToV3(e['item']) };
        }),
      };
    }
    return { schemaVersion: 3, scene } as unknown as SceneDocument;
  },
  3: (doc) => doc, // 恒等：v3→v4 画布重标定在 ProjectDoc 层（见上方头注）
};

/** v2 billboard 判别：renderMode='billboard' 且仍带三面 UV 位姿（faceId 存在） */
function isLegacyBillboard(rec: Record<string, unknown>): boolean {
  return rec['renderMode'] === 'billboard' && rec['faceId'] !== undefined;
}

/** 非有限数回退值（损坏容忍：粗落位即可，用户可再拖） */
function legacyNum(v: unknown, fallback: number): number {
  return typeof v === 'number' && Number.isFinite(v) ? v : fallback;
}

/** v2 billboard 物品 → v3 自由贴纸（x=u×W / y=v×H / wPx=w×W，钳画布域；
 *  W/H = 当前生效画布 designCanvas()——见 migrations 头注画布参数化说明） */
function legacyBillboardToV3(rec: Record<string, unknown>): Record<string, unknown> {
  const canvas = designCanvas();
  const clamp = (v: number, lo: number, hi: number): number => Math.min(hi, Math.max(lo, v));
  const out: Record<string, unknown> = {
    id: rec['id'],
    assetId: rec['assetId'],
    renderMode: 'billboard',
    x: clamp(legacyNum(rec['u'], 0.5) * canvas.width, 0, canvas.width),
    y: clamp(legacyNum(rec['v'], 0.5) * canvas.height, 0, canvas.height),
    wPx: clamp(legacyNum(rec['w'], 0.08) * canvas.width, 1, canvas.width),
  };
  // 渲染/层级公共字段原样搬运（白名单重建再做值域校验）
  for (const key of ['aspectPx', 'anchorX', 'anchorY', 'zBias', 'tags', 'locked', 'liftPx']) {
    if (rec[key] !== undefined) out[key] = rec[key];
  }
  return out;
}

/** items 数组逐元素转换（v2 billboard → v3 自由贴纸；decal/坏元素原样交 sanitize） */
function toV3Items(itemsRaw: unknown): unknown {
  if (!Array.isArray(itemsRaw)) return itemsRaw;
  return itemsRaw.map((raw) =>
    isRecord(raw) && isLegacyBillboard(raw) ? legacyBillboardToV3(raw) : raw,
  );
}

/* ==================== G5-P1-2（开源审计）：载入数量上限 ==================== */

/**
 * 各数组的默认上限（导出供宿主查询/展示）。
 *
 * 为什么需要：loadScene 原先只校验"是数组"，没有任何长度闸——壳层 main.ts 的
 * importSceneJson 直接 JSON.parse + loadScene，粘贴一个大文件即可让编辑器每帧
 * 处理数万物品（实测 1 万 items ≈ 19.7ms/帧、10 万 ≈ 99ms/帧，§2.5 预算 0.8ms），
 * 每帧持续卡死。上限是 DoS 闸而非功能限制：正常场景远小于此，确需更大场景的
 * 宿主可用 opts 显式放宽。
 * 【精简 2026-11-05·刀3】connectors/constraints 两档已随对应数组退役删除。
 * 【精简 2026-11-05·盛放拆除】slots 档（DEFAULT_MAX_SLOTS/maxSlots）随 Scene.slots
 * 退役删除。
 */
export const DEFAULT_MAX_ITEMS = 10_000;

/** loadScene 可选上限覆盖（缺省用上面的 DEFAULT_MAX_*；签名第 2 参可选 → 向后兼容） */
export interface LoadSceneOptions {
  readonly maxItems?: number;
}

/** 解析后的上限（内部形态；null 表示"不限量"，仅供 serializeScene 复用形状校验时使用） */
interface SceneLimits {
  readonly maxItems: number;
}

/** 七点名单（§3.2 命名；校验序固定 → 报错路径确定，首个缺失点即首个报错点） */
const SEVEN_POINT_NAMES: readonly SevenPointName[] = [
  'pInnerBottom',
  'pInnerTop',
  'pOuterLeftTop',
  'pOuterLeftBottom',
  'pOuterRightTop',
  'pOuterRightBottom',
  'pNearCenter',
];

/** 收窄到"普通 JSON 对象"（排除 null 与数组——数组 typeof 也是 'object'，必须显式排除） */
function isRecord(x: unknown): x is Record<string, unknown> {
  return typeof x === 'object' && x !== null && !Array.isArray(x);
}

/** 统一报错出口：message 必含字段路径（如 'scene.geometry.points.pInnerTop.x'）与原因，
 *  调用方可直接展示/定位（§5.8 损坏回退的先决条件：错误必须可诊断，绝不静默）。 */
function fail(path: string, reason: string): never {
  throw new Error(`scene.json 校验失败——字段 '${path}'：${reason}`);
}

/* ---------------- 基础字段读取（校验 + 收窄，路径由调用方给出） ---------------- */

function requireNonEmptyString(rec: Record<string, unknown>, key: string, path: string): string {
  const v = rec[key];
  if (typeof v !== 'string' || v.length === 0) fail(path, '应为非空 string');
  return v;
}

function requireFinite(rec: Record<string, unknown>, key: string, path: string): number {
  const v = rec[key];
  // 有限数：NaN/Infinity 一律拒绝——§4.9"绝不放 NaN 进管线"的第一道闸
  if (typeof v !== 'number' || !Number.isFinite(v)) {
    fail(path, '应为有限数（拒绝 NaN/Infinity）');
  }
  return v;
}

function requireFiniteInt(rec: Record<string, unknown>, key: string, path: string): number {
  const v = requireFinite(rec, key, path);
  if (!Number.isInteger(v)) fail(path, '应为整数');
  return v;
}

/** opts 上限解析：显式给出时必须为 ≥0 的有限整数（负数/NaN/小数都是宿主接线错误，大声失败） */
function resolveLimit(value: number | undefined, fallback: number, name: string): number {
  if (value === undefined) return fallback;
  if (typeof value !== 'number' || !Number.isFinite(value) || !Number.isInteger(value) || value < 0) {
    fail(`opts.${name}`, '应为 ≥0 的有限整数');
  }
  return value;
}

/** 数组长度闸：先于逐元素校验执行（O(1) 拒绝，避免在超大数组上做无谓遍历） */
function checkLimit(length: number, max: number | undefined, label: string, p: string): void {
  if (max !== undefined && length > max) {
    fail(`${p}.${label}`, `${label} 数量 ${length} 超过上限 ${max}（可在 opts 调整）`);
  }
}

/* ==================== G3-P1-4 / G5-P2-1（开源审计）：元素级白名单重建 ==================== */

/**
 * 物品校验 + 白名单重建（双形态判别，自由贴纸模式 2026-11-05）。
 *
 * 形态判别：faceId 存在 = decal（face 物品）；faceId 不存在 = billboard（自由贴纸，
 * 此时 renderMode 必须显式为 'billboard'）。v2 旧档的"billboard+faceId"形态由
 * migration[2] 在 sanitize 之前转换（本函数遇到该形态属 v3 直载脏数据，大声失败）。
 *
 * 背景（G3-P1-4）：原实现只做 `Array.isArray(items)`，元素内容零校验，实测可放行
 * `u='string-u'`、`renderMode='banana'`、`aspectPx='not-a-number'`、`anchorX={evil:true}`
 * 等坏值；validateRequired 又只查位姿/尺寸有限性，坏值直达
 * 渲染（run.ts 对 aspectPx 做除法 → NaN → topLeftScreen NaN），击穿 §4.9。
 *
 * 污染防御（G5-P2-1）：只拷贝下列已知字段，`__proto__`/`constructor`/未知键一律丢弃。
 * 注意不能简单 `{...raw}`——对象展开走 CopyDataProperties，会把 JSON.parse 产生的
 * 自有 `__proto__` 键原样搬进新对象；必须显式逐字段白名单。
 */
function sanitizeItem(raw: unknown, p: string): SceneItem {
  if (!isRecord(raw)) fail(p, '应为物品对象');
  const id = requireNonEmptyString(raw, 'id', `${p}.id`);
  const assetId = requireNonEmptyString(raw, 'assetId', `${p}.assetId`);
  const renderMode = raw['renderMode'];
  if (renderMode !== undefined && renderMode !== 'decal' && renderMode !== 'billboard') {
    fail(`${p}.renderMode`, "应为 'decal' 或 'billboard'（缺省 = 'decal'）");
  }
  if (raw['faceId'] !== undefined) {
    return sanitizeDecalItem(raw, id, assetId, renderMode, p);
  }
  return sanitizeBillboardItem(raw, id, assetId, renderMode, p);
}

/** decal（face 物品）校验 + 白名单重建：mountType/faceId/u/v/w/h/rotationDeg 必需，
 *  渲染/层级公共字段可选。字段序与 types.ts DecalItem 声明序一致（往返字节稳定）。 */
function sanitizeDecalItem(
  raw: Record<string, unknown>,
  id: string,
  assetId: string,
  renderMode: unknown,
  p: string,
): SceneItem {
  if (renderMode === 'billboard') {
    // v3 直载脏数据（v2 旧档应经 migration[2] 先转换）：大声失败优于静默误读
    fail(`${p}.renderMode`, "billboard 自由贴纸不携带 faceId（无面概念）");
  }
  const mountType = raw['mountType'];
  if (mountType !== 'wall' && mountType !== 'floor' && mountType !== 'any') {
    fail(`${p}.mountType`, "应为 'wall'/'floor'/'any'（§3.1 类别-面白名单）");
  }
  const faceId = raw['faceId'];
  if (faceId !== 'A' && faceId !== 'B' && faceId !== 'C') {
    fail(`${p}.faceId`, "应为 'A'/'B'/'C'");
  }
  const u = requireFinite(raw, 'u', `${p}.u`);
  const v = requireFinite(raw, 'v', `${p}.v`);
  const w = requireFinite(raw, 'w', `${p}.w`);
  if (!(w > 0) || w > 1) fail(`${p}.w`, '应为 (0,1] 内的有限数（与 clamp 域一致）');
  const h = requireFinite(raw, 'h', `${p}.h`);
  if (!(h > 0) || h > 1) fail(`${p}.h`, '应为 (0,1] 内的有限数（与 clamp 域一致）');
  const rotationDeg = requireFinite(raw, 'rotationDeg', `${p}.rotationDeg`);

  // 白名单对象：只装已知字段（字段序与 types.ts DecalItem 声明序一致，保证往返字节稳定）。
  // aspectPx/anchorX/anchorY 是 billboard 自由贴纸的显示域字段（DecalItem 无此域）——
  // decal 条目即便残留（v2 实验档）也由白名单重建自然丢弃。
  const out: SceneItem = { id, assetId, mountType, faceId, u, v, w, h, rotationDeg };
  if (renderMode !== undefined) out.renderMode = renderMode as 'decal';

  sanitizeCommonFields(raw, out, p);
  return out;
}

/** billboard（自由贴纸）校验 + 白名单重建：x/y/wPx 必需（画布 px 域），
 *  aspectPx/anchorX/anchorY/rotationDeg/flipX 与公共字段可选。无 faceId/u/v/w/h/
 *  mountType（残留键由白名单重建自然丢弃）。字段序与 types.ts BillboardItem
 *  声明序一致。 */
function sanitizeBillboardItem(
  raw: Record<string, unknown>,
  id: string,
  assetId: string,
  renderMode: unknown,
  p: string,
): SceneItem {
  if (renderMode !== 'billboard') {
    fail(`${p}.renderMode`, "faceId 缺失的自由贴纸必须显式 renderMode='billboard'");
  }
  // 【2026-11-10 画布参数化】值域基准 = 当前生效画布 designCanvas()（normalizeProject
  // 先于 loadScene 注入实际画布；直载旧场景按 legacy 默认 1280×720）
  const cv = designCanvas();
  const x = requireFinite(raw, 'x', `${p}.x`);
  if (x < 0 || x > cv.width) fail(`${p}.x`, `应 ∈ [0,${cv.width}]（设计画布宽，着地点域）`);
  const y = requireFinite(raw, 'y', `${p}.y`);
  if (y < 0 || y > cv.height) fail(`${p}.y`, `应 ∈ [0,${cv.height}]（设计画布高，着地点域）`);
  const wPx = requireFinite(raw, 'wPx', `${p}.wPx`);
  if (!(wPx > 0) || wPx > cv.width) {
    fail(`${p}.wPx`, `应为 (0,${cv.width}] 内的有限数（显示宽，设计 px）`);
  }

  const out: SceneItem = { id, assetId, renderMode: 'billboard', x, y, wPx };

  const aspectPx = raw['aspectPx'];
  if (aspectPx !== undefined) {
    if (typeof aspectPx !== 'number' || !Number.isFinite(aspectPx) || aspectPx <= 0) {
      fail(`${p}.aspectPx`, '应为有限正数（图片宽高比 pxW/pxH，拒绝 NaN/Infinity/≤0）');
    }
    out.aspectPx = aspectPx;
  }

  // anchorX/anchorY：归一化图片内锚点，合法域 [0,1]（缺省 (0.5,1) 由渲染侧兜底）
  for (const key of ['anchorX', 'anchorY'] as const) {
    const val = raw[key];
    if (val === undefined) continue;
    if (typeof val !== 'number' || !Number.isFinite(val)) {
      fail(`${p}.${key}`, '应为有限数（拒绝 NaN/Infinity）');
    }
    if (val < 0 || val > 1) fail(`${p}.${key}`, '应 ∈ [0,1]（归一化图片内锚点）');
    out[key] = val;
  }

  // rotationDeg（【K 2026-11-05】billboard 旋转解禁）：有限数、任意值（纯视觉
  // 姿态无面域上限）；缺省 0 不写键（向后兼容，往返字节稳定）
  const rotationDeg = raw['rotationDeg'];
  if (rotationDeg !== undefined) {
    if (typeof rotationDeg !== 'number' || !Number.isFinite(rotationDeg)) {
      fail(`${p}.rotationDeg`, '应为有限数（拒绝 NaN/Infinity）');
    }
    if (rotationDeg !== 0) out.rotationDeg = rotationDeg;
  }

  // yawDeg（【2026-11-12 伪 3D 视角微调】）：有限数（渲染侧钳 ±20，等距素材
  // 物理边界）；缺省 0 不写键（与 rotationDeg 同约定）
  const yawDeg = raw['yawDeg'];
  if (yawDeg !== undefined) {
    if (typeof yawDeg !== 'number' || !Number.isFinite(yawDeg)) {
      fail(`${p}.yawDeg`, '应为有限数（拒绝 NaN/Infinity）');
    }
    if (yawDeg !== 0) out.yawDeg = yawDeg;
  }

  // flipX（【K 2026-11-05】镜像翻转）：boolean；缺省 false 不写键（向后兼容）
  const flipX = raw['flipX'];
  if (flipX !== undefined) {
    if (typeof flipX !== 'boolean') fail(`${p}.flipX`, '应为 boolean');
    if (flipX) out.flipX = flipX;
  }

  sanitizeCommonFields(raw, out, p);
  return out;
}

/** 两形态共享的可选字段（zBias/tags/locked/liftPx）校验 + 白名单重建 */
function sanitizeCommonFields(raw: Record<string, unknown>, out: SceneItem, p: string): void {
  const zBias = raw['zBias'];
  if (zBias !== undefined) {
    if (typeof zBias !== 'number' || !Number.isFinite(zBias)) {
      fail(`${p}.zBias`, '应为有限数（拒绝 NaN/Infinity）');
    }
    // 整数性建议但不强制：深度模块按档位排序且钳 ±64，历史文档/宿主可能给出
    // 小幅非整数档；只要有限即不会污染渲染，故此处只守"有限"这一硬边界。
    out.zBias = zBias;
  }

  const tags = raw['tags'];
  if (tags !== undefined) {
    if (!Array.isArray(tags)) fail(`${p}.tags`, '应为 string 数组');
    const copied: string[] = [];
    for (let i = 0; i < tags.length; i++) {
      const tag = tags[i];
      if (typeof tag !== 'string') fail(`${p}.tags[${i}]`, '应为 string');
      copied.push(tag);
    }
    out.tags = copied;
  }

  const locked = raw['locked'];
  if (locked !== undefined) {
    if (typeof locked !== 'boolean') fail(`${p}.locked`, '应为 boolean');
    out.locked = locked;
  }

  // 手动抬升（2026-11-05）：可选，有限数且 ∈ [0,500]；缺省不写（向后兼容）
  const liftPx = raw['liftPx'];
  if (liftPx !== undefined) {
    if (typeof liftPx !== 'number' || !Number.isFinite(liftPx) || liftPx < 0 || liftPx > 500) {
      fail(`${p}.liftPx`, '应为 [0,500] 内的有限数');
    }
    out.liftPx = liftPx;
  }
}

/** 几何校验 + 重建：7 点逐点 x/y 有限（未知点键丢弃） */
function buildGeometry(raw: unknown, p: string): SceneGeometry {
  if (!isRecord(raw)) fail(p, '应为对象');
  const pointsRaw = raw['points'];
  if (!isRecord(pointsRaw)) fail(`${p}.points`, '应为对象');
  const points = {} as Record<SevenPointName, Vec2>;
  for (const name of SEVEN_POINT_NAMES) {
    const pt = pointsRaw[name];
    if (!isRecord(pt)) fail(`${p}.points.${name}`, '应为 {x,y} 对象');
    const x = pt['x'];
    const y = pt['y'];
    // 有限数对：NaN/Infinity 一律拒绝——§4.9"绝不放 NaN 进管线"的第一道闸
    if (typeof x !== 'number' || !Number.isFinite(x)) {
      fail(`${p}.points.${name}.x`, '应为有限数（拒绝 NaN/Infinity）');
    }
    if (typeof y !== 'number' || !Number.isFinite(y)) {
      fail(`${p}.points.${name}.y`, '应为有限数（拒绝 NaN/Infinity）');
    }
    points[name] = { x, y };
  }
  return { points };
}

/**
 * 回收站条目校验 + 白名单重建（G5-P2-1 同一策略）。
 * 为什么连历史快照也重建：entry.item 是"恢复时原样回填"的完整物品真源——若此处
 * 放行坏 renderMode/aspectPx，恢复路径会把 NaN 带进渲染；若放行 __proto__ 杂键，
 * 同样会把污染键搬回 items。item 复用 sanitizeItem（同一套字段域，拒绝原因与
 * items[i] 完全一致，只是路径前缀不同）。
 */
function sanitizeRecycleEntry(raw: unknown, p: string): RecycleBin['entries'][number] {
  if (!isRecord(raw)) fail(p, '应为回收站条目对象');
  const itemId = requireNonEmptyString(raw, 'itemId', `${p}.itemId`);
  const reason = raw['reason'];
  if (reason !== 'support-removed' && reason !== 'user-delete') {
    fail(`${p}.reason`, "应为 'support-removed' 或 'user-delete'");
  }
  const deletedAtSeq = requireFiniteInt(raw, 'deletedAtSeq', `${p}.deletedAtSeq`);

  // 白名单对象：只装已知字段（字段序与 types.ts RecycleBinEntry 声明序一致，
  // 保证往返字节稳定）。【精简 2026-11-05·盛放拆除】removedSlots 可选字段解析
  // 已删——旧档条目里的 removedSlots 键由白名单重建自然丢弃。
  return {
    itemId,
    reason,
    item: sanitizeItem(raw['item'], `${p}.item`),
    deletedAtSeq,
  };
}

/**
 * Scene 形状校验 + 白名单重建（顶层必需字段 + items/recycleBin.entries 逐元素）。
 *
 * 历史注释更新（G3-P1-4）：原实现刻意只校验"是数组"、把元素语义交给 validateRequired/
 * deriveFaces；但 validateRequired 并不覆盖 renderMode/aspectPx/anchorX/anchorY，
 * 坏 JSON 因此长出 NaN 直通渲染的路径。现在加载期即逐项校验物品形状（首道闸），
 * validateRequired 的 checkFinite 同步补查渲染字段（第二道闸，防绕过 loadScene 的宿主）。
 *
 * limits=null 表示不做数量上限（serializeScene 复用本函数做"什么是合法 Scene 形状"
 * 的单一定义；上限只针对不可信输入 loadScene，避免限制宿主正常导出）。
 */
function buildScene(raw: unknown, p: string, limits: SceneLimits | null): Scene {
  if (!isRecord(raw)) fail(p, '应为 JSON 对象');
  const id = raw['id'];
  if (typeof id !== 'string') fail(`${p}.id`, '应为 string');
  const projectionMode = raw['projectionMode'];
  if (projectionMode !== 'perspective' && projectionMode !== 'isometric') {
    fail(`${p}.projectionMode`, "应为 'perspective' 或 'isometric'");
  }
  const geometry = buildGeometry(raw['geometry'], `${p}.geometry`);

  const itemsRaw = raw['items'];
  if (!Array.isArray(itemsRaw)) fail(`${p}.items`, '应为数组');
  checkLimit(itemsRaw.length, limits?.maxItems, 'items', p);
  const items: SceneItem[] = [];
  for (let i = 0; i < itemsRaw.length; i++) {
    items.push(sanitizeItem(itemsRaw[i], `${p}.items[${i}]`));
  }

  // recycleBin：types.ts 与 §3.4 示例均为 { entries: [...] }（任务简述"recycleBin 为数组"
  // 系笔误，以文档/类型契约为准——详见交付报告"契约问题"）。entries 是历史快照，
  // 恢复时由宿主原样回填；即使不立即渲染，也逐条白名单重建（见 sanitizeRecycleEntry）。
  const bin = raw['recycleBin'];
  if (!isRecord(bin)) fail(`${p}.recycleBin`, '应为 { entries: [] } 对象');
  const entriesRaw = bin['entries'];
  if (!Array.isArray(entriesRaw)) fail(`${p}.recycleBin.entries`, '应为数组');
  const entries: RecycleBin['entries'][number][] = [];
  for (let i = 0; i < entriesRaw.length; i++) {
    entries.push(sanitizeRecycleEntry(entriesRaw[i], `${p}.recycleBin.entries[${i}]`));
  }

  // advancedMode/connectors/constraints/slots 已随 schema v2 删除（migration 丢弃 v1 键；
  // v2 档若残留这些键，白名单重建（只装已知字段）自然丢弃——serialize 测试固化该行为）。
  return {
    id,
    projectionMode,
    geometry,
    items,
    recycleBin: { entries },
  };
}

/**
 * Scene 形状校验（serializeScene 入口）：复用 buildScene 的单一校验定义，
 * 丢弃重建结果——只关心"合法/不合法"，序列化仍装帧原对象（不做深拷贝）。
 */
function validateSceneShape(scene: unknown, p: string): void {
  buildScene(scene, p, null);
}

/** 序列化：Scene（本身无缓存字段，Faces 是派生不入档）；顶层带 schemaVersion */
export function serializeScene(s: Scene): SceneDocument {
  // 浅校验（复用加载同一套形状校验，serialize/load 共享一个"什么是合法 Scene 形状"
  // 的定义，避免双轨漂移）：写出垃圾文档比拒绝写出更糟——下游 loadScene 会因缺字段
  // 整文件拒载（§5.8 损坏回退），等于把用户数据锁死。
  validateSceneShape(s, 'scene');
  // Scene 无缓存字段（H/H⁻¹/quad/depthKey 均挂在派生 Face 上、不入档，§3.4），
  // 直接引用装帧即可，不做深拷贝——确定性由字段序固定保证（同对象两次 stringify 逐字节一致）。
  return { schemaVersion: CURRENT_SCHEMA_VERSION, scene: s };
}

/**
 * 加载：JSON 结构校验（缺字段/类型错 → 抛错并带字段路径）→ schemaVersion 迁移链升至当前版
 * → 元素级形状校验 + 白名单重建（G3-P1-4/G5-P2-1）→ 返回净化后的 Scene。
 *
 * 数量上限（G5-P1-2）：第 2 参可选，缺省用 DEFAULT_MAX_*；超限抛错并给出实测数量与
 * 上限（宿主可据消息提示用户，或用 opts 显式放宽）。上限检查先于逐元素校验（O(1) 拒绝）。
 *
 * 构造性校验（凸性/引用完整性/数值域）仍交给调用方接 validateRequired/deriveFaces——
 * 加载期只拒"结构性损坏与坏字段值"，语义问题统一走 required 断言。
 */
export function loadScene(doc: unknown, opts?: LoadSceneOptions): Scene {
  if (!isRecord(doc)) fail('doc', '应为 JSON 对象');
  const v = doc['schemaVersion'];
  if (typeof v !== 'number' || !Number.isInteger(v) || v < 1) {
    fail('schemaVersion', `应为正整数（实际 ${String(v)}）`);
  }
  if (v > CURRENT_SCHEMA_VERSION) {
    // §5.8：未知更高版本明确报错——静默降级等于用旧语义误读新数据，比拒载更危险
    fail('schemaVersion', `不支持的更高版本 ${v}（当前支持 ${CURRENT_SCHEMA_VERSION}）`);
  }
  if (!isRecord(doc['scene'])) fail('scene', '应为 JSON 对象');

  const limits: SceneLimits = {
    maxItems: resolveLimit(opts?.maxItems, DEFAULT_MAX_ITEMS, 'maxItems'),
  };

  // 迁移链：先逐级升至当前版，再做形状校验——未来版本的迁移可能改写字段结构
  //（v1→v2 改名/搬移字段），若先按新版形状校验旧文档会把合法旧档误判为损坏。
  // v === CURRENT 时零开销直通；缺链环节显式报错而非跳过（断链即版本管理事故，要大声失败）。
  let migrated = doc as unknown as SceneDocument; // 受控断言：上方已过 doc/scene 对象检查
  for (let from = v; from < CURRENT_SCHEMA_VERSION; from++) {
    const step = migrations[from];
    if (!step) fail('migrations', `缺少 v${from}→v${from + 1} 迁移函数`);
    migrated = step(migrated);
  }
  return buildScene(migrated.scene, 'scene', limits);
}
