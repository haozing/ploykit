/**
 * gallery 精选作品常驻验证（docs/12 §5.6 无后端过渡的 remix 链路硬保证）。
 *
 * 无门控、CI 友好：public/projects/works/ 产物不存在（尚未跑生成器）→ 整组
 * skip 并在控制台提示用法；产物存在 → 逐件断言「点进 gallery 就能编辑」的契约：
 *
 *   ① index.json 每条目引用文件齐全（cover / projectDocUrl 相对 public/ 解析）；
 *   ② project_doc.json → JSON.parse → normalizeProject 通过 → 引擎链
 *     loadScene → deriveFaces → validateRequired 零违例（remix 打开即合法场景）；
 *   ③ manifest.json 可解析、stickers 数组长度 === thumbs/ 文件数、每张 thumb
 *     是 PNG 魔数（89504E47）；
 *   ④ projectDocUrl 经 works.ts remixEditorUrl 换算成合法 /editor 入口链接
 *     （2026-11-10 全站 id 化：三级判定——显式 remixTemplateId → /editor?template=
 *     <id>；generations 形 → /editor?task=<taskId>；其余降级 /editor。三形都用
 *     纯函数直测，判定逻辑在此回归锚）；
 *   ⑤ 两件作品 scene.items 非空且互不相同（gallery 不能是空样板间——走查教训）。
 *
 * 重新生成产物：MAKE_WORKS=1 npx vitest run tests/works-generator.test.ts
 * （本文件不 import mock-dom：project/constraints 均为纯逻辑，无需 DOM。）
 */
import { describe, expect, it } from 'vitest';
import { existsSync, readFileSync, readdirSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { deriveFaces, loadScene, validateRequired } from '../../src/editor/constraints';
import { normalizeProject } from '../../src/editor/project';
import { remixEditorUrl } from '../../src/lib/works';

const HERE = dirname(fileURLToPath(import.meta.url));
// 仓库模式迁移修正（原 '..' 一层 → 迁移前 example/web 布局残留）：从
// tests/editor 上溯到 web/ 再进 public/——此前门永远指向不存在的
// web/tests/public，整组静默 skip（2026-11-10 修，借 id 化改造一并纠正）。
const PUBLIC_DIR = join(HERE, '..', '..', 'public');
const WORKS_DIR = join(PUBLIC_DIR, 'projects', 'works');
// 现役目录（2026-11-10 起站点真正消费的数据源：Go worksindex / 前端 Loader 都
// 读 web/public/assets/works——上面的 projects/works 是 works-generator 的旧
// 产物位置，仅存留作本文件既有用例的数据）。remixTemplateId 恢复（⑦）锚这里。
const ASSETS_WORKS_DIR = join(PUBLIC_DIR, 'assets', 'works');
const hasAssetsIndex = existsSync(join(ASSETS_WORKS_DIR, 'index.json'));
const assetsSlugs: string[] = hasAssetsIndex
  ? (
      JSON.parse(readFileSync(join(ASSETS_WORKS_DIR, 'index.json'), 'utf8')) as {
        works: { slug: string }[];
      }
    ).works.map((w) => w.slug)
  : [];

/** index.json 条目（生成器侧 WorkIndexEntry 的镜像；servedFrom 收窄在断言里查） */
interface WorkIndexEntry {
  slug: string;
  title: string;
  author: string;
  tags: string[];
  remixCount: number;
  cover: string;
  projectDocUrl: string;
  servedFrom: string;
}

const hasIndex = existsSync(join(WORKS_DIR, 'index.json'));
const entries: WorkIndexEntry[] = hasIndex
  ? (JSON.parse(readFileSync(join(WORKS_DIR, 'index.json'), 'utf8')) as WorkIndexEntry[])
  : [];

if (!hasIndex) {
  console.warn(
    '[works] public/projects/works/index.json 不存在——gallery 验证整组跳过。' +
      '先跑生成器：MAKE_WORKS=1 npx vitest run tests/works-generator.test.ts',
  );
}
const d = hasIndex ? describe : describe.skip;

/** 站点绝对路径 → public/ 内实际文件路径（'/projects/works/…' → <public>/projects/works/…） */
function publicPath(sitePath: string): string {
  return join(PUBLIC_DIR, sitePath.replace(/^\//, ''));
}

/** 读作品的 project_doc.json raw（① 已断言存在） */
function readWorkDoc(entry: WorkIndexEntry): { doc: { scene: { scene: { items: unknown[] } } } } {
  return JSON.parse(readFileSync(publicPath(entry.projectDocUrl), 'utf8')) as {
    scene: { scene: { items: unknown[] } };
  };
}

d('gallery 精选作品（无后端过渡 · remix 链路硬保证）', () => {
  it('① index.json 每条目引用的文件全部存在（cover/projectDocUrl 相对 public/ 解析）', () => {
    expect(entries.length, '精选作品应至少 2 件').toBeGreaterThanOrEqual(2);
    for (const e of entries) {
      expect(e.slug, `slug 应为 kebab-case：${e.slug}`).toMatch(/^[a-z0-9][a-z0-9-]*$/);
      expect(e.servedFrom, `${e.slug} servedFrom`).toBe('static');
      // author 不硬编码具体值（works.ts 头注铁律：前端不硬编码作品数据；原
      // '小屋摆摆官方' 是中文化时期断言，2026-11-08 全英文站点后数据已换
      // 'Sticker Scene Maker Team'——内容归生成器管，这里只验形状）。
      expect(e.author, `${e.slug} author`).toMatch(/\S/);
      expect(e.remixCount, `${e.slug} remixCount`).toBe(0);
      expect(
        existsSync(publicPath(e.cover)),
        `${e.slug} cover 缺失（${e.cover} 相对 public/ 应存在）`,
      ).toBe(true);
      expect(
        existsSync(publicPath(e.projectDocUrl)),
        `${e.slug} projectDocUrl 缺失（${e.projectDocUrl} 相对 public/ 应存在）`,
      ).toBe(true);
    }
  });

  it('② project_doc.json → normalizeProject 通过 → 引擎链 loadScene→deriveFaces→validateRequired 零违例', () => {
    for (const e of entries) {
      const raw: unknown = readWorkDoc(e);
      // 抛错即测试失败（normalizeProject 大声失败语义，原样透传）
      const resolved = normalizeProject(raw);
      expect(resolved.assets.length, `${e.slug} 货架清单不应为空`).toBeGreaterThan(0);
      const scene = loadScene(resolved.scene);
      const faces = deriveFaces(scene.geometry, scene.projectionMode);
      const violations = validateRequired(scene, faces);
      expect(
        violations,
        `${e.slug} 场景存在非法摆放：${JSON.stringify(violations)}`,
      ).toEqual([]);
    }
  });

  it('③ manifest.json 可解析；stickers 数组长度 === thumbs/ 文件数；每张 thumb 是 PNG 魔数（89504E47）', () => {
    for (const e of entries) {
      const dir = publicPath(`/projects/works/${e.slug}`);
      const manifest = JSON.parse(readFileSync(join(dir, 'manifest.json'), 'utf8')) as {
        stickers: { file: string }[];
      };
      expect(Array.isArray(manifest.stickers), `${e.slug} manifest.stickers 应为数组`).toBe(true);
      expect(manifest.stickers.length, `${e.slug} stickers 不应为空`).toBeGreaterThan(0);
      const thumbs = readdirSync(join(dir, 'thumbs'))
        .filter((f) => f.endsWith('.png'))
        .sort();
      expect(thumbs.length, `${e.slug} thumbs/ 文件数应等于 manifest.stickers 长度`).toBe(
        manifest.stickers.length,
      );
      for (const t of thumbs) {
        const head = readFileSync(join(dir, 'thumbs', t)).subarray(0, 4);
        expect(
          [head[0], head[1], head[2], head[3]],
          `${e.slug}/thumbs/${t} 应为 PNG 魔数 89504E47`,
        ).toEqual([0x89, 0x50, 0x4e, 0x47]);
      }
    }
  });

  it('④ projectDocUrl 经 remixEditorUrl 换算成合法 /editor 入口（2026-11-10 id 化三级判定回归锚）', () => {
    // legacy 树形状（本文件 WORKS_DIR 的数据侧产物）：无 remixTemplateId 且无
    // 生成任务 id → 三级判定落到第 3 级，remix 降级 /editor 直开（works.ts
    // remixEditorUrl 头注的裁决）。
    for (const e of entries) {
      expect(e.projectDocUrl, `${e.slug} projectDocUrl 形态`).toMatch(
        /^\/projects\/works\/[a-z0-9-]+\/project_doc\.json$/,
      );
      expect(
        remixEditorUrl(e.projectDocUrl),
        `无基底无任务的静态精选形必须降级 /editor：${e.projectDocUrl}`,
      ).toBe('/editor');
    }
    // 第 1 级：显式 remixTemplateId（数据侧声明的模板基底）→ /editor?template=
    expect(remixEditorUrl('/assets/works/warmth-showcase-room/project_doc.json', 'room_shell_B')).toBe(
      '/editor?template=room_shell_B',
    );
    // 显式基底压过 generations 形（按序短路，顺序即优先级）
    expect(remixEditorUrl('/api/v1/generations/t1/project_doc.json', 'room_shell_B')).toBe(
      '/editor?template=room_shell_B',
    );
    // 第 2 级：generations 形（internal/sticker ProjectDocURL 的既定形状）提取
    // taskId 走 /editor?task= 通道——works 数据迁任务产物 URL 后 remix 自动升级。
    expect(remixEditorUrl('/api/v1/generations/01ABC-def/project_doc.json')).toBe(
      '/editor?task=01ABC-def',
    );
    expect(remixEditorUrl('/api/v1/generations/t1/manifest.json')).toBe('/editor?task=t1');
    // 第 3 级：未声明基底且无任务 id → 降级 /editor（demo 起步的最后防线）。
    expect(remixEditorUrl('/assets/works/x/project_doc.json')).toBe('/editor');
  });

  it('⑤ 两件作品 scene.items 非空且互不相同（gallery 不能是空样板间）', () => {
    const itemSets = entries.map((e) => {
      const doc = readWorkDoc(e);
      expect(
        Array.isArray(doc.scene.scene.items) && doc.scene.scene.items.length > 0,
        `${e.slug} scene.items 为空——gallery 不能是空样板间`,
      ).toBe(true);
      return JSON.stringify(doc.scene.scene.items);
    });
    expect(new Set(itemSets).size, '各作品 scene.items 必须互不相同').toBe(itemSets.length);
  });

  it('⑥ <slug>/index.json 详情页 DTO 与 worksindex.Work 契约对齐（tool-site gallery 详情页数据源）', () => {
    for (const e of entries) {
      const dir = publicPath(`/projects/works/${e.slug}`);
      const detail = JSON.parse(readFileSync(join(dir, 'index.json'), 'utf8')) as {
        slug: string;
        title: string;
        author: string;
        derivedFrom: unknown;
        projectDocUrl: string;
        fullImage: string;
        productImage: string;
        stickers: { index: number; label: string; thumb: string; renderMode: string }[];
        print: { boardWidthsMm: number[] };
      };
      // worksindex.Get 的硬门槛：projectDocUrl 为空 → 详情页 notFound（诚实 404）
      expect(detail.projectDocUrl, `${e.slug} detail.projectDocUrl 必填（remix CTA）`).toBe(
        e.projectDocUrl,
      );
      expect(detail.slug).toBe(e.slug);
      expect(detail.author).toBe('小屋摆摆官方');
      expect(detail.derivedFrom, '精选作品无谱系').toBeNull();
      expect(detail.fullImage).toBe(e.cover);
      expect(detail.productImage, `${e.slug} productImage`).toMatch(/product\.png$/);
      expect(
        existsSync(publicPath(detail.productImage)),
        `${e.slug} product.png 存在`,
      ).toBe(true);
      const manifest = JSON.parse(readFileSync(join(dir, 'manifest.json'), 'utf8')) as {
        stickers: { file: string }[];
      };
      expect(detail.stickers.length, `${e.slug} 素材墙与 manifest.stickers 对齐`).toBe(
        manifest.stickers.length,
      );
      detail.stickers.forEach((st, i) => {
        expect(st.index).toBe(i + 1);
        expect(st.renderMode).toBe('billboard');
        expect(existsSync(publicPath(st.thumb)), `${e.slug} 素材墙 thumb 存在：${st.thumb}`).toBe(
          true,
        );
      });
      expect(detail.print.boardWidthsMm, '板宽四档现役口径').toEqual([300, 420, 500, 600]);
    }
  });
});

const dAssets = hasAssetsIndex ? describe : describe.skip;

dAssets('现役 /assets/works 精选（remixTemplateId 恢复 · 2026-11-10）', () => {
  it('⑦ 每件详情 index.json 显式声明 remixTemplateId；基底模板 pack 贴纸图真实存在；remix CTA 产出 /editor?template= 入口', () => {
    expect(assetsSlugs.length, '现役精选应至少 2 件').toBeGreaterThanOrEqual(2);
    for (const slug of assetsSlugs) {
      const detail = JSON.parse(
        readFileSync(join(ASSETS_WORKS_DIR, slug, 'index.json'), 'utf8'),
      ) as { projectDocUrl: string; remixTemplateId?: string };
      // 数据侧显式声明（上轮 ?project= 退役的降级补正：静态精选形 remix 的
      // 正规通道是模板 id，不再指望从 projectDocUrl 提取任何 id）。
      expect(detail.projectDocUrl, `${slug} projectDocUrl 现役形状`).toMatch(
        /^\/assets\/works\/[a-z0-9-]+\/project_doc\.json$/,
      );
      expect(
        detail.remixTemplateId,
        `${slug} 应显式声明 remixTemplateId（remix 恢复）`,
      ).toMatch(/^[a-zA-Z0-9][a-zA-Z0-9_-]*$/);
      // 基底模板真实可加载：目录在、pack/ 贴纸图非空（remix 打开即有素材，
      // 编辑器从 GET /api/v1/templates/<id>/project_doc 走同一份模板数据）。
      const tplDir = join(PUBLIC_DIR, 'templates', detail.remixTemplateId!);
      expect(existsSync(tplDir), `${slug} 基底模板目录存在：${tplDir}`).toBe(true);
      // 2026-11-11 WebP 化：pack 贴纸构建期全量转 .webp（PNG 已退场），守卫跟随
      const pack = readdirSync(join(tplDir, 'pack')).filter((f) => f.endsWith('.webp'));
      expect(pack.length, `${slug} 基底 pack 贴纸图非空`).toBeGreaterThan(0);
      // remix CTA 实际产出（works.ts remixEditorUrl 三级判定第 1 级）。
      expect(remixEditorUrl(detail.projectDocUrl, detail.remixTemplateId)).toBe(
        `/editor?template=${encodeURIComponent(detail.remixTemplateId!)}`,
      );
    }
  });
});
