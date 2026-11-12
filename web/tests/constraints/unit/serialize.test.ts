/** serialize 模块单测——docs/07 §3.4/§5.8 测试要点的 headless 化。owner: A5
 *  【精简 2026-11-05·刀3】connector/constraints 校验块已随引擎 Scene 契约删除；
 *  新增 v1 三键迁移固化与槽退役键白名单丢弃固化用例。
 *  【精简 2026-11-05·盛放拆除】slots/placement/removedSlots/Surface 相关校验与
 *  用例已随盛放机制整体删除——v1 迁移固化为四键（+slots），序列化输出不再产出
 *  slots/placement/removedSlots/surface 任一键。 */
import { describe, expect, it } from 'vitest';
import {
  CURRENT_SCHEMA_VERSION,
  DEFAULT_MAX_ITEMS,
  loadScene,
  migrations,
  serializeScene,
} from '../../../src/editor/constraints/serialize/scene';
import { makeBillboardItem, makeGeometry, makeItem, makeScene } from '../fixtures/scene7';
import type { BillboardItem, Scene, SceneItem } from '../../../src/editor/constraints/types';

/** 要点 6 的富场景：2 物品（盛放拆除后均为独立件） */
function makeRichScene(): Scene {
  const i1 = makeItem({ id: 'it_desk', u: 0.3, v: 0.2, w: 0.4, h: 0.3 });
  const i2 = makeItem({ id: 'it_cup', u: 0.52, v: 0.36, w: 0.06, h: 0.06 });
  return makeScene({ items: [i1, i2] });
}

describe('serializeScene / loadScene（§3.4/§5.8）', () => {
  it('要点6：序列化往返——JSON.stringify/parse 后 loadScene 与原 scene 深相等', () => {
    const scene = makeRichScene();
    const doc = serializeScene(scene);
    expect(doc.schemaVersion).toBe(CURRENT_SCHEMA_VERSION); // 顶层带版本锚点
    const round = loadScene(JSON.parse(JSON.stringify(doc)));
    expect(round).toEqual(scene); // 深相等（items 全字段）
  });

  it('要点8：确定性——同场景两次 serialize 字节级一致（JSON.stringify 相等）', () => {
    // 独立构造的两个等价场景：字段序由字面量固定 → 序列化输出逐字节一致
    const a = serializeScene(makeRichScene());
    const b = serializeScene(makeRichScene());
    expect(JSON.stringify(a)).toBe(JSON.stringify(b));
  });

  it('补充：schemaVersion=当前版直载（v1 迁移链为空表，零迁移步骤）', () => {
    const doc = serializeScene(makeRichScene());
    const loaded = loadScene(doc); // 非 JSON 往返也应可用（对象直入）
    expect(loaded.id).toBe('sc_test');
  });
});

describe('盛放拆除：v1 旧档四退役键迁移固化（advancedMode/connectors/constraints/slots）', () => {
  /** v1 形态档：schemaVersion=1 + 四退役键齐全（advancedMode 含合法 v1 值、
   *  connectors/constraints/slots 各含 1 条退役语义元素） */
  const v1Doc = (): Record<string, unknown> => {
    const doc = JSON.parse(JSON.stringify(serializeScene(makeRichScene()))) as Record<string, unknown>;
    doc['schemaVersion'] = 1;
    const scene = doc['scene'] as Record<string, unknown>;
    scene['advancedMode'] = {
      ignoreHalfPlane: false, allowOverhangRatio: 0.3, heightBands: { 'A': [0.12, 0.78] },
    };
    scene['connectors'] = [
      { id: 'k1', itemIds: ['it_desk', 'it_cup'], kind: 'rigid', tolPx: 2, enabled: true },
    ];
    scene['constraints'] = [
      { id: 'c1', kind: 'size-range', level: 'required', itemId: 'it_desk', enabled: true,
        minW: 0.05, maxW: 0.5, minH: 0.05, maxH: 0.5 },
    ];
    scene['slots'] = [
      { id: 'slot1', hostItemId: 'it_desk', index: 0, rect: { u: 0.1, v: 0.1, w: 0.2, h: 0.1 } },
    ];
    return doc;
  };

  it('migration[1] 丢弃四键：schemaVersion=2 且载入后 scene 不含任一键（加载成功）', () => {
    const doc = v1Doc();
    const migrated = migrations[1]!(doc as never);
    expect(migrated.schemaVersion).toBe(2);
    const scene = migrated.scene as unknown as Record<string, unknown>;
    expect(scene).not.toHaveProperty('advancedMode');
    expect(scene).not.toHaveProperty('connectors');
    expect(scene).not.toHaveProperty('constraints');
    expect(scene).not.toHaveProperty('slots');

    const loaded = loadScene(doc);
    const rec = loaded as unknown as Record<string, unknown>;
    expect(rec['connectors']).toBeUndefined();
    expect(rec['constraints']).toBeUndefined();
    expect(rec['slots']).toBeUndefined();
    // 数据主体完好：items 原样保留
    expect(loaded.items).toHaveLength(2);
  });

  it('v2 档残留四键 → 白名单重建自然丢弃（同样加载成功）', () => {
    const doc = JSON.parse(JSON.stringify(serializeScene(makeRichScene()))) as Record<string, unknown>;
    const scene = doc['scene'] as Record<string, unknown>;
    scene['advancedMode'] = 1;
    scene['connectors'] = [{ id: 'k_bad' }];
    scene['constraints'] = [{ id: 'c_bad', kind: 'banana' }];
    scene['slots'] = [{ id: 'slot_bad', hostItemId: 'it_desk', index: 0, rect: { u: 0, v: 0, w: 0.1, h: 0.1 } }];
    const loaded = loadScene(doc);
    const rec = loaded as unknown as Record<string, unknown>;
    expect(rec['connectors']).toBeUndefined();
    expect(rec['constraints']).toBeUndefined();
    expect(rec['advancedMode']).toBeUndefined();
    expect(rec['slots']).toBeUndefined();
  });

  it('序列化输出不再产出退役键（往返字节稳定；含盛放拆除的 slots/placement/removedSlots/surface）', () => {
    const json = JSON.stringify(serializeScene(makeRichScene()));
    expect(json).not.toContain('"connectors"');
    expect(json).not.toContain('"constraints"');
    expect(json).not.toContain('"slots"');
    expect(json).not.toContain('"placement"');
    expect(json).not.toContain('"removedSlots"');
    expect(json).not.toContain('"surface"');
    expect(json).not.toContain('"accepts"');
    expect(json).not.toContain('"maxFootprint"');
    expect(json).not.toContain('"allowOverhang"');
  });
});

describe('要点7：损坏输入各抛 Error 且 message 含字段路径/原因', () => {
  /** 合法文档的 JSON 深拷贝（避免测试间共享可变引用） */
  const baseDoc = (): Record<string, unknown> =>
    JSON.parse(JSON.stringify(serializeScene(makeRichScene()))) as Record<string, unknown>;
  const asRecord = (x: unknown): Record<string, unknown> => x as Record<string, unknown>;

  it('非对象（数字/null/字符串/数组/布尔）→ doc 路径', () => {
    for (const bad of [42, null, 'x', [1], true]) {
      expect(() => loadScene(bad)).toThrow(/'doc'/);
    }
  });

  it('缺 schemaVersion / 非正整数 → schemaVersion 路径', () => {
    const d = baseDoc();
    delete d['schemaVersion'];
    expect(() => loadScene(d)).toThrow(/'schemaVersion'/);
    expect(() => loadScene({ ...baseDoc(), schemaVersion: 1.5 })).toThrow(/'schemaVersion'/);
    expect(() => loadScene({ ...baseDoc(), schemaVersion: 0 })).toThrow(/'schemaVersion'/);
  });

  it('schemaVersion=99 → 明确报"不支持的更高版本"（§5.8 不静默降级）', () => {
    expect(() => loadScene({ ...baseDoc(), schemaVersion: 99 })).toThrow(/更高版本/);
  });

  it('缺 points 单点 → message 含 scene.geometry.points.<name> 路径', () => {
    const d = baseDoc();
    const points = asRecord(asRecord(asRecord(asRecord(d['scene']))['geometry'])['points']);
    delete points['pInnerTop'];
    expect(() => loadScene(d)).toThrow(/scene\.geometry\.points\.pInnerTop/);
  });

  it('NaN 坐标 → message 含 scene.geometry.points.<name>.x 路径（§4.9 拒 NaN 入管线）', () => {
    const d = baseDoc();
    const points = asRecord(asRecord(asRecord(asRecord(d['scene']))['geometry'])['points']);
    asRecord(points['pInnerTop'])['x'] = Number.NaN;
    expect(() => loadScene(d)).toThrow(/scene\.geometry\.points\.pInnerTop\.x/);
  });

  it('未知 projectionMode → message 含 scene.projectionMode 路径', () => {
    const d = baseDoc();
    asRecord(d['scene'])['projectionMode'] = 'orthographic';
    expect(() => loadScene(d)).toThrow(/scene\.projectionMode/);
  });

  it('补充：items 非数组 / recycleBin.entries 非数组 / advancedMode 非布尔 / id 非 string', () => {
    const d1 = baseDoc();
    asRecord(d1['scene'])['items'] = {};
    expect(() => loadScene(d1)).toThrow(/scene\.items/);

    const d2 = baseDoc();
    asRecord(asRecord(d2['scene'])['recycleBin'])['entries'] = 'nope';
    expect(() => loadScene(d2)).toThrow(/scene\.recycleBin\.entries/);

    // 精简 2026-11-05·刀1：advancedMode 已随 schema v2 删除——残留键由白名单
    // 重建静默丢弃（不再校验类型），改为断言"加载成功且输出无该键"
    const d3 = baseDoc();
    asRecord(d3['scene'])['advancedMode'] = 1;
    expect(asRecord(loadScene(d3))['advancedMode']).toBeUndefined();

    const d4 = baseDoc();
    asRecord(d4['scene'])['id'] = 7;
    expect(() => loadScene(d4)).toThrow(/scene\.id/);
  });

  it('补充：serializeScene 浅校验失败抛错（顶层形状，与 loadScene 同一套校验）', () => {
    const bad = makeScene({ items: undefined as unknown as Scene['items'] });
    expect(() => serializeScene(bad)).toThrow(/scene\.items/);
  });
});

/* ================================================================== *
 * G3-P1-4（开源审计）：items 元素级形状校验——坏 JSON 新字段零校验 → NaN 进渲染
 * ================================================================== */

describe('G3-P1-4：items 元素坏值逐项拒载，message 含字段路径', () => {
  const richDoc = (): Record<string, unknown> =>
    JSON.parse(JSON.stringify(serializeScene(makeRichScene()))) as Record<string, unknown>;
  const asRecord = (x: unknown): Record<string, unknown> => x as Record<string, unknown>;
  const firstItem = (d: Record<string, unknown>): Record<string, unknown> =>
    asRecord((asRecord(d['scene'])['items'] as unknown[])[0]);

  type ItemMutator = (item: Record<string, unknown>) => void;
  const cases: ReadonlyArray<readonly [string, ItemMutator, RegExp]> = [
    ['id 非 string', (it) => { it['id'] = 42; }, /scene\.items\[0\]\.id/],
    ['id 空串', (it) => { it['id'] = ''; }, /scene\.items\[0\]\.id/],
    ['assetId 缺失', (it) => { delete it['assetId']; }, /scene\.items\[0\]\.assetId/],
    ['assetId 空串', (it) => { it['assetId'] = ''; }, /scene\.items\[0\]\.assetId/],
    ['mountType 非法', (it) => { it['mountType'] = 'ceiling'; }, /scene\.items\[0\]\.mountType/],
    ['faceId 非法', (it) => { it['faceId'] = 'D'; }, /scene\.items\[0\]\.faceId/],
    ['u 为 string（实测坏值 1）', (it) => { it['u'] = 'string-u'; }, /scene\.items\[0\]\.u/],
    ['v 为 NaN', (it) => { it['v'] = Number.NaN; }, /scene\.items\[0\]\.v/],
    ['w=0', (it) => { it['w'] = 0; }, /scene\.items\[0\]\.w/],
    ['w>1', (it) => { it['w'] = 1.5; }, /scene\.items\[0\]\.w/],
    ['h 为负', (it) => { it['h'] = -0.1; }, /scene\.items\[0\]\.h/],
    ['rotationDeg=Infinity', (it) => { it['rotationDeg'] = Number.POSITIVE_INFINITY; }, /scene\.items\[0\]\.rotationDeg/],
    ['renderMode=banana（实测坏值 2）', (it) => { it['renderMode'] = 'banana'; }, /scene\.items\[0\]\.renderMode/],
    /* 【自由贴纸模式 2026-11-05】aspectPx/anchorX/anchorY 三 case 已迁移到 billboard
     *  坏值 describe——decal 形态不再携带这三个显示域字段（白名单重建自然丢弃，
     *  不再是 decal 的"坏值"）。 */
    ['zBias 字符串', (it) => { it['zBias'] = 'high'; }, /scene\.items\[0\]\.zBias/],
    ['tags 非数组', (it) => { it['tags'] = 'wall-mount-layer'; }, /scene\.items\[0\]\.tags/],
    ['tags 含非 string', (it) => { it['tags'] = ['ok', 42]; }, /scene\.items\[0\]\.tags\[1\]/],
    /* 【精简 2026-11-05·盛放拆除】placement 四个坏值用例已随 SceneItem.placement
     *  退役删除——残留 placement 键由白名单重建自然丢弃（上方迁移 describe 固化）。 */
    ['locked 非 boolean', (it) => { it['locked'] = 'yes'; }, /scene\.items\[0\]\.locked/],
  ];

  for (const [name, mutate, pathRe] of cases) {
    it(`${name} → 抛错且 message 含字段路径`, () => {
      const d = richDoc();
      mutate(firstItem(d));
      expect(() => loadScene(d)).toThrow(pathRe);
    });
  }

  it('items 元素非对象 → scene.items[0] 路径', () => {
    const d = richDoc();
    asRecord(d['scene'])['items'] = [42];
    expect(() => loadScene(d)).toThrow(/scene\.items\[0\]/);
  });

  it('边界合法：rotationDeg=1e308 仍为有限数 → 放行（判据是有限性，不做幅值上限）', () => {
    const d = richDoc();
    firstItem(d)['rotationDeg'] = 1e308;
    expect(() => loadScene(d)).not.toThrow();
  });

  it('合法新字段（billboard/aspectPx/anchor/zBias/tags/locked）往返原样保留', () => {
    const item = makeBillboardItem({
      id: 'it_billboard', x: 123.5, y: 456.7, wPx: 88,
      aspectPx: 591 / 959, anchorX: 0.33, anchorY: 1,
      zBias: 2, tags: ['wall-mount-layer'], locked: false, liftPx: 40,
    });
    const doc = serializeScene(makeScene({ items: [item] }));
    const back = loadScene(JSON.parse(JSON.stringify(doc)));
    expect(back.items[0]).toEqual(item);
  });

  it('v3 双形态同场景：decal 与 billboard 各字段往返深相等（判别联合双分支都过 sanitize）', () => {
    const decal = makeItem({ id: 'it_decal', faceId: 'A', mountType: 'wall', u: 0.2, v: 0.3, w: 0.2, h: 0.2, tags: ['wall-mount-layer'] });
    const bb = makeBillboardItem({ id: 'it_bb', x: 640, y: 360, wPx: 100, aspectPx: 1.2, anchorX: 0.5, anchorY: 0.97, zBias: -3, locked: true, liftPx: 25 });
    const scene = makeScene({ items: [decal, bb] });
    const doc = serializeScene(scene);
    expect(doc.schemaVersion).toBe(4); // CURRENT_SCHEMA_VERSION
    const back = loadScene(JSON.parse(JSON.stringify(doc)));
    expect(back.items).toEqual([decal, bb]);
  });

  // billboard 坏值逐项拒载的表驱动用例在下方独立 describe（vitest 不允许 it 内嵌 it）。
});

describe('G3-P1-4 补充：billboard 自由贴纸坏值逐项拒载，message 含字段路径', () => {
  const doc = (): Record<string, unknown> =>
    JSON.parse(JSON.stringify(serializeScene(makeScene({ items: [makeBillboardItem({})] })))) as Record<string, unknown>;
  const firstItem = (d: Record<string, unknown>): Record<string, unknown> =>
    ((d['scene'] as Record<string, unknown>)['items'] as Record<string, unknown>[])[0]!;
  const cases: ReadonlyArray<readonly [string, (it: Record<string, unknown>) => void, RegExp]> = [
    ['x 非 string', (it) => { it['x'] = 'left'; }, /scene\.items\[0\]\.x/],
    ['x 为 NaN', (it) => { it['x'] = Number.NaN; }, /scene\.items\[0\]\.x/],
    ['x 越上界 1300', (it) => { it['x'] = 1300; }, /scene\.items\[0\]\.x/],
    ['y 为负', (it) => { it['y'] = -1; }, /scene\.items\[0\]\.y/],
    ['y 越上界 800', (it) => { it['y'] = 800; }, /scene\.items\[0\]\.y/],
    ['wPx=0', (it) => { it['wPx'] = 0; }, /scene\.items\[0\]\.wPx/],
    ['wPx 超画布宽', (it) => { it['wPx'] = 2000; }, /scene\.items\[0\]\.wPx/],
    ['wPx 非有限', (it) => { it['wPx'] = Number.POSITIVE_INFINITY; }, /scene\.items\[0\]\.wPx/],
    ['renderMode 缺失（faceId 也没有）', (it) => { delete it['renderMode']; }, /scene\.items\[0\]\.renderMode/],
    ['billboard 带 faceId（v3 脏数据，v2 旧档应走 migration）', (it) => { it['faceId'] = 'C'; }, /scene\.items\[0\]\.renderMode/],
    ['aspectPx=0', (it) => { it['aspectPx'] = 0; }, /scene\.items\[0\]\.aspectPx/],
    ['aspectPx 字符串', (it) => { it['aspectPx'] = 'wide'; }, /scene\.items\[0\]\.aspectPx/],
    ['anchorX 对象', (it) => { it['anchorX'] = { evil: true }; }, /scene\.items\[0\]\.anchorX/],
    ['anchorX 越界 1.5', (it) => { it['anchorX'] = 1.5; }, /scene\.items\[0\]\.anchorX/],
    ['anchorY=NaN', (it) => { it['anchorY'] = Number.NaN; }, /scene\.items\[0\]\.anchorY/],
    ['liftPx 越界 600', (it) => { it['liftPx'] = 600; }, /scene\.items\[0\]\.liftPx/],
    ['zBias 字符串', (it) => { it['zBias'] = 'top'; }, /scene\.items\[0\]\.zBias/],
  ];
  for (const [name, mutate, pathRe] of cases) {
    it(`${name} → 抛错且 message 含字段路径`, () => {
      const d = doc();
      mutate(firstItem(d));
      expect(() => loadScene(d)).toThrow(pathRe);
    });
  }
});

/* ================================================================== *
 * 自由贴纸模式（2026-11-05）：schema v3 双形态 + migration[2]（v2→v3）
 * ================================================================== */

describe('自由贴纸：v3 双形态与 migration[2]（v2 billboard → 画布 px 粗落位）', () => {
  /** v2 形态档：billboard 物品仍带三面 UV 位姿（faceId/u/v/w/h/mountType/rotationDeg）。
   *  手工构造原始 JSON（不经 serializeScene——v3 校验已拒绝"billboard+faceId"形态，
   *  v2 档只能作为原始文档进入迁移链，这正是真实旧档的加载路径）。 */
  const v2Doc = (): Record<string, unknown> => ({
    schemaVersion: 2,
    scene: {
      id: 'sc_test',
      projectionMode: 'perspective',
      geometry: { points: makeGeometry().points },
      items: [
        {
          id: 'it_decal_keep', assetId: 'asset_x',
          mountType: 'wall', faceId: 'A', u: 0.2, v: 0.2, w: 0.2, h: 0.2, rotationDeg: 0,
        },
        {
          id: 'it_bb_legacy', assetId: 'asset_furn_sideboard',
          mountType: 'floor', faceId: 'C',
          u: 0.25, v: 0.5, w: 0.125, h: 0.1, rotationDeg: 0,
          renderMode: 'billboard', aspectPx: 380 / 386, anchorX: 0.232, anchorY: 1,
          zBias: 2, locked: true, liftPx: 30,
        },
      ],
      recycleBin: { entries: [] },
    },
  });

  it('migration[2] 单跑：billboard u/v/w → x=320/y=360/wPx=160，decal 原样，公共字段保留', () => {
    const migrated = migrations[2]!(v2Doc() as never);
    expect(migrated.schemaVersion).toBe(3);
    const items = ((migrated.scene as unknown as Record<string, unknown>)['items'] as unknown[]).map(x => x as Record<string, unknown>);
    const bb = items.find(x => x['id'] === 'it_bb_legacy')!;
    // x=u×1280=320、y=v×720=360、wPx=w×1280=160（粗落位换算公式固化）
    expect(bb['x']).toBe(320);
    expect(bb['y']).toBe(360);
    expect(bb['wPx']).toBe(160);
    expect(bb['renderMode']).toBe('billboard');
    // 三面 UV 位姿键被剥除
    expect(bb['faceId']).toBeUndefined();
    expect(bb['mountType']).toBeUndefined();
    expect(bb['rotationDeg']).toBeUndefined();
    // 公共字段原样搬运
    expect(bb['aspectPx']).toBe(380 / 386);
    expect(bb['anchorX']).toBe(0.232);
    expect(bb['zBias']).toBe(2);
    expect(bb['locked']).toBe(true);
    expect(bb['liftPx']).toBe(30);
    // decal 原样（migration 不触碰）
    const decal = items.find(x => x['id'] === 'it_decal_keep')!;
    expect(decal['faceId']).toBe('A');
    expect(decal['u']).toBe(0.2);
  });

  it('loadScene(v2 档) 全链：迁移 + sanitize 后 billboard/decal 双形态合法载入，往返等于 v3 直写', () => {
    const loaded = loadScene(v2Doc());
    expect(loaded.items).toHaveLength(2);
    const bb = loaded.items.find(x => x.id === 'it_bb_legacy')!;
    expect(bb).toEqual({
      id: 'it_bb_legacy', assetId: 'asset_furn_sideboard',
      renderMode: 'billboard', x: 320, y: 360, wPx: 160,
      aspectPx: 380 / 386, anchorX: 0.232, anchorY: 1,
      zBias: 2, locked: true, liftPx: 30,
    });
    // 迁移产物再序列化/载入幂等（v3 直载路径）
    const doc2 = serializeScene(loaded);
    expect(doc2.schemaVersion).toBe(4);
    expect(loadScene(JSON.parse(JSON.stringify(doc2))).items).toEqual(loaded.items);
  });

  it('损坏容忍：u/v/w 非有限的 v2 billboard → 回退画布中心/默认宽（粗落位，不拒载）', () => {
    const doc = v2Doc();
    const items = ((doc['scene'] as Record<string, unknown>)['items'] as Record<string, unknown>[]);
    items.find(x => x['id'] === 'it_bb_legacy')!['u'] = 'garbage';
    items.find(x => x['id'] === 'it_bb_legacy')!['v'] = Number.NaN;
    delete items.find(x => x['id'] === 'it_bb_legacy')!['w'];
    const loaded = loadScene(doc);
    const bb = loaded.items.find(x => x.id === 'it_bb_legacy')!;
    expect(bb.renderMode).toBe('billboard');
    expect((bb as BillboardItem).x).toBe(640); // 0.5×1280 回退
    expect((bb as BillboardItem).y).toBe(360); // 0.5×720 回退
    expect((bb as BillboardItem).wPx).toBe(102.4); // 0.08×1280 回退
  });

  it('migration[2] 越界钳制：u=1.2/v=-0.3/w=2 → x/y/wPx 钳回画布域（sanitize 前粗钳）', () => {
    const doc = v2Doc();
    const items = ((doc['scene'] as Record<string, unknown>)['items'] as Record<string, unknown>[]);
    const bb = items.find(x => x['id'] === 'it_bb_legacy')!;
    bb['u'] = 1.2;
    bb['v'] = -0.3;
    bb['w'] = 2;
    const loaded = loadScene(doc);
    const out = loaded.items.find(x => x.id === 'it_bb_legacy') as BillboardItem;
    expect(out.x).toBe(1280);
    expect(out.y).toBe(0);
    expect(out.wPx).toBe(1280);
  });

  it('recycleBin 历史条目的 v2 billboard 同步转换（恢复时原样回填 v3 形态）', () => {
    const doc = v2Doc();
    const scene = doc['scene'] as Record<string, unknown>;
    const legacyItem = (((scene['items'] as Record<string, unknown>[]).find(x => x['id'] === 'it_bb_legacy')));
    scene['recycleBin'] = {
      entries: [{ itemId: 'it_bb_legacy', reason: 'user-delete', deletedAtSeq: 5, item: JSON.parse(JSON.stringify(legacyItem)) }],
    };
    const loaded = loadScene(doc);
    const entry = loaded.recycleBin.entries[0]!;
    expect(entry.item.renderMode).toBe('billboard');
    expect((entry.item as BillboardItem).x).toBe(320);
    expect((entry.item as BillboardItem).y).toBe(360);
  });
});

describe('G5-P2-1（开源审计）：白名单重建剔除 __proto__/constructor/未知键', () => {
  const richDoc = (): Record<string, unknown> =>
    JSON.parse(JSON.stringify(serializeScene(makeRichScene()))) as Record<string, unknown>;
  const asRecord = (x: unknown): Record<string, unknown> => x as Record<string, unknown>;

  it('items[0] 的自有 __proto__/constructor/未知键在 loadScene 后全部消失，且无全局污染', () => {
    const d = richDoc();
    const items = asRecord(d['scene'])['items'] as Record<string, unknown>[];
    // JSON.parse 的 "__proto__" 是自有可枚举属性（非对象字面量的原型设置语义）——
    // 正是实测"未被清洗"的输入形态。
    const polluted = JSON.parse(
      JSON.stringify(items[0]).replace(
        '{',
        '{"__proto__":{"polluted":true},"constructor":"evil","evilExtra":123,',
      ),
    ) as Record<string, unknown>;
    expect(Object.keys(polluted)).toContain('__proto__'); // 前提自证：输入确实带自有原型键
    items[0] = polluted;

    const loaded = loadScene(d);
    const it0 = loaded.items[0]!;
    expect(Object.keys(it0)).not.toContain('__proto__');
    expect(Object.keys(it0)).not.toContain('constructor');
    expect(Object.keys(it0)).not.toContain('evilExtra');
    expect((it0 as unknown as Record<string, unknown>)['polluted']).toBeUndefined();
    expect(({} as Record<string, unknown>)['polluted']).toBeUndefined(); // 全局 Object.prototype 未被污染
    expect(it0).toEqual(makeRichScene().items[0]); // 其余已知字段完整保留
  });

  /* 【精简 2026-11-05·盛放拆除】"placement 内层杂键"/"slots 元素杂键"两用例已随
   *  placement/slots 契约退役删除——残留键由白名单重建自然丢弃（上方迁移 describe
   *  已固化"v2 残留 slots → 丢弃"）。 */

  it('recycleBin 条目同样白名单重建（历史快照不成为污染旁路）', () => {
    const d = richDoc();
    const scene = asRecord(d['scene']);
    scene['recycleBin'] = {
      entries: [{
        itemId: 'old_plant',
        reason: 'user-delete',
        deletedAtSeq: 3,
        junkEntry: true,
        item: JSON.parse(
          `{"__proto__":{"bad":1},"evilExtra":2,${JSON.stringify(makeItem({ id: 'old_plant' })).slice(1)}`,
        ) as Record<string, unknown>,
      }],
    };
    // 前提自证：输入确实带自有 __proto__ 键
    const rawEntry = (asRecord(d['scene'])['recycleBin'] as { entries: Record<string, unknown>[] }).entries[0]!;
    expect(Object.keys(rawEntry['item'] as Record<string, unknown>)).toContain('__proto__');

    const loaded = loadScene(d);
    const entry = loaded.recycleBin.entries[0]!;
    expect(Object.keys(entry)).not.toContain('junkEntry');
    expect(Object.keys(entry.item)).not.toContain('__proto__');
    expect((entry.item as unknown as Record<string, unknown>)['evilExtra']).toBeUndefined();
    expect(entry).toEqual({
      itemId: 'old_plant',
      reason: 'user-delete',
      deletedAtSeq: 3,
      item: makeItem({ id: 'old_plant' }),
    });
  });

  it('recycleBin.entries[i].deletedAtSeq 非整数 → 带条目路径报错', () => {
    const d = richDoc();
    asRecord(d['scene'])['recycleBin'] = {
      entries: [{
        itemId: 'old_plant', reason: 'user-delete', deletedAtSeq: 1.5,
        item: makeItem({ id: 'old_plant' }),
      }],
    };
    expect(() => loadScene(d)).toThrow(/scene\.recycleBin\.entries\[0\]\.deletedAtSeq/);
  });
});

/* ================================================================== *
 * G5-P1-2（开源审计）：loadScene 数量上限（DoS 闸）
 * ================================================================== */

describe('G5-P1-2：loadScene 数量上限 + opts 放宽（connectors/constraints/slots 档已随退役删除）', () => {
  const docWithItems = (n: number): Record<string, unknown> => {
    const d = JSON.parse(JSON.stringify(serializeScene(makeRichScene()))) as Record<string, unknown>;
    const scene = d['scene'] as Record<string, unknown>;
    scene['items'] = Array.from({ length: n }, (_, i) => makeItem({ id: `it_${i}` }));
    return d;
  };

  it('导出常量：items=10000', () => {
    expect(DEFAULT_MAX_ITEMS).toBe(10000);
  });

  it('9999 通过 / 10000 通过 / 10001 拒绝（message 含数量与上限）', () => {
    expect(loadScene(docWithItems(9999)).items).toHaveLength(9999);
    expect(loadScene(docWithItems(10000)).items).toHaveLength(10000);
    expect(() => loadScene(docWithItems(10001))).toThrow(
      /items 数量 10001 超过上限 10000（可在 opts 调整）/,
    );
  });

  it('opts.maxItems=20000 后 10001 放行（签名第 2 参可选、向后兼容）', () => {
    expect(loadScene(docWithItems(10001), { maxItems: 20000 }).items).toHaveLength(10001);
  });

  it('opts 非法（负数/小数/NaN）→ opts.* 路径明确报错', () => {
    const d = docWithItems(1);
    expect(() => loadScene(d, { maxItems: -1 })).toThrow(/opts\.maxItems/);
    expect(() => loadScene(d, { maxItems: 1.5 })).toThrow(/opts\.maxItems/);
    expect(() => loadScene(d, { maxItems: Number.NaN })).toThrow(/opts\.maxItems/);
  });
});


/* ================================================================== *
 * 【精简 2026-11-05·盛放拆除】原 H3（RecycleBinEntry.removedSlots 槽快照）与
 * Slot.surface（盛放表面 liftNorm）两个 describe 块已随盛放机制整体删除——
 * Scene.slots/RecycleBinEntry.removedSlots/Slot.surface 契约退役，残留键由
 * 白名单重建自然丢弃（上方迁移 describe 固化）。
 * ================================================================== */

/* ================================================================== *
 * 【K 2026-11-05】billboard rotationDeg/flipX（旋转+翻转解禁）白名单契约
 * ================================================================== */

describe('billboard rotationDeg/flipX 白名单：放行/缺省不写/坏值拒载', () => {
  it('rotationDeg=任意有限值（含负角/大角）+ flipX=true 往返原样保留', () => {
    const item = makeBillboardItem({ id: 'it_bb_rot', x: 100, y: 200, wPx: 90, rotationDeg: -730.5, flipX: true });
    const doc = serializeScene(makeScene({ items: [item] }));
    const back = loadScene(JSON.parse(JSON.stringify(doc)));
    expect(back.items[0]).toEqual(item);
  });

  it('缺省不写键：载入档显式 rotationDeg=0 / flipX=false 经白名单重建后键被省略（向后兼容）', () => {
    const item = makeBillboardItem({ id: 'it_bb_zero', x: 100, y: 200, wPx: 90 });
    (item as unknown as Record<string, unknown>)['rotationDeg'] = 0;
    (item as unknown as Record<string, unknown>)['flipX'] = false;
    const doc = serializeScene(makeScene({ items: [item] }));
    const back = loadScene(JSON.parse(JSON.stringify(doc)));
    const bb = back.items[0]! as unknown as Record<string, unknown>;
    expect('rotationDeg' in bb).toBe(false);
    expect('flipX' in bb).toBe(false);
    expect(bb['rotationDeg']).toBeUndefined();
    expect(bb['flipX']).toBeUndefined();
  });

  it('rotationDeg 非有限（NaN/Infinity）→ 抛错含字段路径', () => {
    for (const bad of [Number.NaN, Number.POSITIVE_INFINITY, '30']) {
      const item = makeBillboardItem({ id: 'it_bb_bad', x: 1, y: 2, wPx: 10, rotationDeg: bad as number });
      expect(() => serializeScene(makeScene({ items: [item] }))).toThrow(/items\[0\]\.rotationDeg/);
    }
  });

  it('flipX 非 boolean → 抛错含字段路径', () => {
    const item = makeBillboardItem({ id: 'it_bb_badf', x: 1, y: 2, wPx: 10, flipX: 'yes' as unknown as boolean });
    expect(() => serializeScene(makeScene({ items: [item] }))).toThrow(/items\[0\]\.flipX/);
  });

  it('validateRequired 第二道闸：绕过 loadScene 的 rotationDeg=NaN / flipX 非boolean 被捕获', async () => {
    const { validateRequired } = await import('../../../src/editor/constraints/constraints/validate');
    const { deriveFaces } = await import('../../../src/editor/constraints/geometry/faces');
    const scene = makeScene({
      items: [
        makeBillboardItem({ id: 'it_v1', x: 100, y: 100, wPx: 50, rotationDeg: Number.NaN }),
        makeBillboardItem({ id: 'it_v2', x: 200, y: 100, wPx: 50, flipX: 1 as unknown as boolean }),
      ],
    });
    const faces = deriveFaces(scene.geometry, scene.projectionMode);
    const vs = validateRequired(scene, faces);
    const msgs = vs.map((v) => v.message).join('；');
    expect(msgs).toContain('rotationDeg');
    expect(msgs).toContain('flipX');
    expect(vs.some((v) => v.kind === 'inside-face')).toBe(true); // rotationDeg 归 pose 类
    expect(vs.some((v) => v.kind === 'invalid-field')).toBe(true); // flipX 归渲染类
  });
});

/* ================================================================== *
 * 【2026-11-12】billboard yawDeg（伪 3D 视角微调）白名单契约——与
 * rotationDeg 同款三件：有限值往返 / 缺省与 0 剥键 / 坏值拒载 + validate 第二道闸
 * ================================================================== */

describe('billboard yawDeg 白名单：放行/缺省不写/坏值拒载', () => {
  it('yawDeg=有限值（含负角）与 rotationDeg/flipX 复合往返原样保留', () => {
    const item = makeBillboardItem({ id: 'it_bb_yaw', x: 100, y: 200, wPx: 90, yawDeg: -15, rotationDeg: 30, flipX: true });
    const doc = serializeScene(makeScene({ items: [item] }));
    const back = loadScene(JSON.parse(JSON.stringify(doc)));
    expect(back.items[0]).toEqual(item);
  });

  it('缺省不写键：载入档显式 yawDeg=0 经白名单重建后键被省略（向后兼容 + 序列化精简）', () => {
    const item = makeBillboardItem({ id: 'it_bb_yaw0', x: 100, y: 200, wPx: 90 });
    (item as unknown as Record<string, unknown>)['yawDeg'] = 0;
    const doc = serializeScene(makeScene({ items: [item] }));
    const back = loadScene(JSON.parse(JSON.stringify(doc)));
    const bb = back.items[0]! as unknown as Record<string, unknown>;
    expect('yawDeg' in bb).toBe(false);
  });

  it('yawDeg 非有限（NaN/Infinity/字符串）→ 抛错含字段路径', () => {
    for (const bad of [Number.NaN, Number.POSITIVE_INFINITY, '5']) {
      const item = makeBillboardItem({ id: 'it_bb_ybad', x: 1, y: 2, wPx: 10, yawDeg: bad as number });
      expect(() => serializeScene(makeScene({ items: [item] }))).toThrow(/items\[0\]\.yawDeg/);
    }
  });

  it('validateRequired 第二道闸：绕过 loadScene 的 yawDeg=NaN 被捕获（pose 类）', async () => {
    const { validateRequired } = await import('../../../src/editor/constraints/constraints/validate');
    const { deriveFaces } = await import('../../../src/editor/constraints/geometry/faces');
    const scene = makeScene({
      items: [makeBillboardItem({ id: 'it_vy', x: 100, y: 100, wPx: 50, yawDeg: Number.NaN })],
    });
    const faces = deriveFaces(scene.geometry, scene.projectionMode);
    const vs = validateRequired(scene, faces);
    expect(vs.some((v) => v.message.includes('yawDeg') && v.kind === 'inside-face')).toBe(true);
  });
});
