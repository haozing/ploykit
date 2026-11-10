/**
 * gallery 精选作品生成器（docs/12 §5.6 无后端过渡形态 + §5.7 发布数据组装清单）。
 *
 * 【门控】默认不执行（it.skip）——本测试会向 public/projects/works/ 写产物文件，
 * 常驻全量跑会把渲染开销与写盘噪声带给每次 vitest run。需要（重新）生成时显式跑：
 *
 *   MAKE_WORKS=1 npx vitest run tests/works-generator.test.ts
 *
 * 幂等：重复跑先清空 works/<slug>/ 再整体覆盖写出（含 index.json）。
 *
 * 夹具链与 export-paper.test.ts 现役同款：
 *   mock-dom 先 import → 载入 demo.json → normalizeProject（货架目录真源——
 *   ASSET_LIBRARY 已随参数化搬家到项目文档，docs/08 §3 步骤 6/7）→ 手摆 scene.items
 *   → loadScene → deriveFaces → validateRequired（非法位置大声失败——作品数据
 *   合法性的硬保证）→ setRoomShell（作品背景 = demo 的 room_shell_B）→
 *   buildStickerExportBundle（scale=2、catalog 注入）→ 按 docs/12 §5.6 文件清单写出：
 *
 *   public/projects/works/index.json                       （列表页数据源）
 *   public/projects/works/<slug>/project_doc.json          （完整 ProjectDoc raw）
 *   public/projects/works/<slug>/full.png / product.png    （成品图 / 套图）
 *   public/projects/works/<slug>/manifest.json             （bundle 内对应文件原样）
 *   public/projects/works/<slug>/thumbs/nn.png             （stickers/*.png 按
 *                                     manifest.stickers[].file 序号重命名拷入）
 *   public/projects/works/<slug>/index.json                （详情页 DTO——tool-site
 *                                     worksindex.Work 契约，见 WorkDetail 注释）
 *
 * 作品内容：demo.json 的 scene.items 现状为 0 件（走查报告属实）——按任务裁决
 * 用 preset 货架资产口径（demo assets 清单的 id/label/wpx）手工摆 5 件合法位置，
 * 两件作品不同子集 + 不同布置（gallery 不能是空样板间，也不能互为复制）。
 * aspectPx 手填占位即可：编辑器加载时按 trimSprite 实测校正（main.ts applyProject
 * 的 aspectPx 校正段；node 侧无位图，按常见家具比例给值）。
 *
 * remix 链路（docs/12 §5.4/§5.6）：index.json 的 projectDocUrl 经 works.ts
 * remixEditorUrl 换算成 /editor 入口（2026-11-10 全站 id 化：静态精选形无任务
 * id → 降级 /editor 直开）；常驻契约验证在 tests/works.test.ts。
 */
import './helpers/mock-dom'; // 必须最先：先装 window/document，再加载应用模块
import { describe, expect, it } from 'vitest';
import { mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { deriveFaces, loadScene, validateRequired } from '../../src/editor/constraints';
import { buildStickerExportBundle, type CatalogLookup } from '../../src/editor/export';
import { normalizeProject, type ProjectDoc } from '../../src/editor/project';
import { setRoomShell } from '../../src/editor/renderer';

const MAKE_WORKS = process.env.MAKE_WORKS === '1';
const itGen = MAKE_WORKS ? it : it.skip;

const HERE = dirname(fileURLToPath(import.meta.url));
const WORKS_DIR = join(HERE, '..', '..', 'public', 'projects', 'works');

/* ==================== 货架目录真源（demo assets） ==================== */

/** demo 原始 JSON：作品 = demo 结构 + 改后的 scene（§5.7「对导出快照的第二次打包」
 *  的无后端版：ProjectDoc raw 原样发布） */
const DEMO_RAW: unknown = JSON.parse(readFileSync(join(HERE, '..', '..', 'public', 'projects', 'demo.json'), 'utf8'));

/** 货架目录（normalizeProject 派生：id/label/color/tag/src 全齐，喂 catalog） */
const DEMO_RESOLVED = normalizeProject(DEMO_RAW);
const catalogLookup: CatalogLookup = (assetId) => DEMO_RESOLVED.assets.find((a) => a.assetId === assetId);

/* ==================== 两件精选作品（手摆） ==================== */

/** 手摆件规格：贴图资产 id + 画布位姿。billboard 域（validateRequired）：x∈[0,1280]、
 *  y∈[0,720]、wPx∈(0,1280]、aspectPx 有限正数。数组序 = 绘制序（远→近：地毯最先）。 */
interface PlacedSpec {
  assetId: string;
  x: number;
  y: number;
  wPx: number;
  aspectPx: number;
}

interface WorkDef {
  slug: string;
  title: string;
  tags: string[];
  sceneId: string;
  items: PlacedSpec[];
}

const WORKS: readonly WorkDef[] = [
  {
    slug: 'warmth-showcase-room',
    title: '暖阳样板间',
    tags: ['客厅', '暖色', '样板间'],
    sceneId: 'sc_work_warmth_showcase',
    items: [
      { assetId: 'gen_fs_4', x: 620, y: 700, wPx: 260, aspectPx: 1.0 }, // 花纹圆地毯（先画=最远）
      { assetId: 'gen_ff_0', x: 430, y: 640, wPx: 200, aspectPx: 1.35 }, // 双人小沙发
      { assetId: 'gen_ff_3', x: 645, y: 668, wPx: 120, aspectPx: 1.0 }, // 圆茶几
      { assetId: 'gen_af_4', x: 285, y: 628, wPx: 95, aspectPx: 0.45 }, // 落地灯
      { assetId: 'gen_ff_7', x: 900, y: 652, wPx: 135, aspectPx: 0.85 }, // 龟背竹盆栽
    ],
  },
  {
    slug: 'cream-candy-room',
    title: '奶油糖果屋',
    tags: ['童趣', '玩具', '奶油色'],
    sceneId: 'sc_work_cream_candy',
    items: [
      { assetId: 'gen_fs_4', x: 600, y: 705, wPx: 230, aspectPx: 1.0 }, // 花纹圆地毯（与作品1共用资产、异位异景）
      { assetId: 'gen_ff_2', x: 360, y: 648, wPx: 165, aspectPx: 1.2 }, // 豆袋沙发
      { assetId: 'gen_fs_1', x: 590, y: 662, wPx: 140, aspectPx: 1.1 }, // 玩具箱积木
      { assetId: 'gen_fs_2', x: 810, y: 658, wPx: 130, aspectPx: 1.0 }, // 木马摇摇
      { assetId: 'gen_ff_6', x: 700, y: 695, wPx: 85, aspectPx: 1.0 }, // 黄抱枕
    ],
  },
];

/** demo 深拷贝 → 换场景 id + 手摆 items → 作品 ProjectDoc raw（normalizeProject 必须能过） */
function buildWorkDoc(def: WorkDef): ProjectDoc {
  const doc = JSON.parse(JSON.stringify(DEMO_RAW)) as ProjectDoc;
  const inner = (doc.scene as { scene: { id: string; items: unknown[] } }).scene;
  inner.id = def.sceneId;
  inner.items = def.items.map((s, i) => ({
    id: `it_${i + 1}_${s.assetId}`,
    assetId: s.assetId,
    renderMode: 'billboard' as const,
    x: s.x,
    y: s.y,
    wPx: s.wPx,
    aspectPx: s.aspectPx,
  }));
  return doc;
}

/** index.json 条目（docs/12 §6.2 迁移表对齐：slug→uuid、署名/计数换真数据时
 *  列表页只换数据源不改组件 props） */
interface WorkIndexEntry {
  slug: string;
  title: string;
  author: string;
  tags: string[];
  remixCount: number;
  cover: string;
  projectDocUrl: string;
  servedFrom: 'static';
}

/** 详情页 DTO（tool-site cmd/internal/worksindex.Work 的镜像契约——gallery 详情页
 *  数据源；manifest.stickers 只有 billboard 件【export.ts 过滤 renderMode===
 *  'billboard'】，decal 件不出现在素材墙、由详情页读 backgroundOnlyItems 说明） */
interface WorkDetail {
  slug: string;
  title: string;
  author: string;
  tags: string[];
  remixCount: number;
  derivedFrom: null;
  projectDocUrl: string;
  fullImage: string;
  productImage: string;
  stickers: { index: number; label: string; thumb: string; renderMode: 'billboard' }[];
  print: { boardWidthsMm: number[] };
}

/* ==================== 生成 ==================== */

describe('gallery 精选作品生成器（MAKE_WORKS=1 门控）', () => {
  itGen(
    '产 2 件精选作品 + index.json：全链 loadScene→deriveFaces→validateRequired→buildStickerExportBundle，按 §5.6 清单写出',
    { timeout: 120_000 },
    async () => {
      const entries: WorkIndexEntry[] = [];
      const written: string[] = [];

      for (const def of WORKS) {
        const doc = buildWorkDoc(def);

        /* --- 契约链：normalizeProject（发布数据组装的契约保证） --- */
        const resolved = normalizeProject(doc);

        /* --- 引擎全链：非法位置大声失败（作品数据合法性的硬保证） --- */
        const scene = loadScene(doc.scene);
        const faces = deriveFaces(scene.geometry, scene.projectionMode);
        const violations = validateRequired(scene, faces);
        expect(
          violations,
          `作品 ${def.slug} 场景存在非法摆放（手摆位置必须过 validateRequired）：${JSON.stringify(violations)}`,
        ).toEqual([]);

        /* --- 导出链（与 export-paper.test.ts 同式：先注房间壳再建 bundle） --- */
        setRoomShell(resolved.background);
        const bundle = await buildStickerExportBundle(scene, faces, { scale: 2 }, catalogLookup);
        const byName = new Map(bundle.files.map((f) => [f.name, f.bytes] as const));
        const manifest = JSON.parse(new TextDecoder().decode(byName.get('manifest.json')!)) as {
          stickers: { file: string }[];
        };
        expect(manifest.stickers.length, `${def.slug} 贴纸数应与手摆件数一致`).toBe(def.items.length);

        /* --- 写出（幂等：先清空该作品目录再重建） --- */
        const dir = join(WORKS_DIR, def.slug);
        rmSync(dir, { recursive: true, force: true });
        mkdirSync(join(dir, 'thumbs'), { recursive: true });
        const put = (name: string, bytes: Uint8Array): void => {
          writeFileSync(join(dir, name), bytes);
          written.push(`works/${def.slug}/${name}`);
        };
        put('project_doc.json', new TextEncoder().encode(JSON.stringify(doc, null, 2) + '\n'));
        expect(byName.get('full.png'), 'bundle 应含 full.png').toBeDefined();
        expect(byName.get('product.png'), 'bundle 应含 product.png').toBeDefined();
        put('full.png', byName.get('full.png')!);
        put('product.png', byName.get('product.png')!);
        put('manifest.json', byName.get('manifest.json')!); // bundle 内文件原样
        manifest.stickers.forEach((st, i) => {
          const bytes = byName.get(st.file);
          expect(bytes, `bundle 应含 ${st.file}`).toBeDefined();
          put(`thumbs/${String(i + 1).padStart(2, '0')}.png`, bytes!); // 按 manifest 序号重命名
        });

        entries.push({
          slug: def.slug,
          title: def.title,
          author: '小屋摆摆官方',
          tags: def.tags,
          remixCount: 0,
          cover: `/projects/works/${def.slug}/full.png`,
          projectDocUrl: `/projects/works/${def.slug}/project_doc.json`,
          servedFrom: 'static',
        });

        /* --- 详情页 DTO：<slug>/index.json（tool-site worksindex.Work 契约；print
         *    卡板宽四档为 manifest 现役口径；paperPrint 路由字段为可选——扁平模式
         *    产物无该段，omit 由消费端可选字段语义兜底） --- */
        const detail: WorkDetail = {
          slug: def.slug,
          title: def.title,
          author: '小屋摆摆官方',
          tags: def.tags,
          remixCount: 0,
          derivedFrom: null,
          projectDocUrl: `/projects/works/${def.slug}/project_doc.json`,
          fullImage: `/projects/works/${def.slug}/full.png`,
          productImage: `/projects/works/${def.slug}/product.png`,
          stickers: manifest.stickers.map((st, i) => ({
            index: i + 1,
            label: (st as { label?: string }).label ?? '',
            thumb: `/projects/works/${def.slug}/thumbs/${String(i + 1).padStart(2, '0')}.png`,
            renderMode: 'billboard',
          })),
          print: { boardWidthsMm: [300, 420, 500, 600] },
        };
        writeFileSync(join(dir, 'index.json'), JSON.stringify(detail, null, 2) + '\n', 'utf8');
        written.push(`works/${def.slug}/index.json`);
      }

      /* --- index.json（列表页数据源；字段名与 docs/12 §6.2 迁移表对齐） --- */
      mkdirSync(WORKS_DIR, { recursive: true });
      writeFileSync(join(WORKS_DIR, 'index.json'), JSON.stringify(entries, null, 2) + '\n', 'utf8');
      written.push('works/index.json');

      console.log(
        `[works-generator] 已生成 ${entries.length} 件精选作品（覆盖写出）：\n  ${written.join('\n  ')}`,
      );
      expect(entries.map((e) => e.slug)).toEqual(['warmth-showcase-room', 'cream-candy-room']);
    },
  );
});
