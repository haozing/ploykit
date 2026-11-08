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
 *   ④ projectDocUrl 形态能被 boot 的裸名/路径规则（resolveProjectUrl）正确解析
 *     ——含 '/' 原样 fetch，remix 链路 /editor?project=<projectDocUrl> 逻辑自洽
 *     （loadProjectDoc 依赖浏览器 fetch 相对路径，node 无法直测，故测解析规则）；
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
import { normalizeProject, resolveProjectUrl } from '../../src/editor/project';

const HERE = dirname(fileURLToPath(import.meta.url));
const PUBLIC_DIR = join(HERE, '..', 'public');
const WORKS_DIR = join(PUBLIC_DIR, 'projects', 'works');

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
      expect(e.author, `${e.slug} author`).toBe('小屋摆摆官方');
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

  it('④ projectDocUrl 形态被 boot 的 resolveProjectUrl 规则正确解析（含 / 原样 fetch——remix 链路逻辑自洽）', () => {
    for (const e of entries) {
      expect(e.projectDocUrl, `${e.slug} projectDocUrl 形态`).toMatch(
        /^\/projects\/works\/[a-z0-9-]+\/project_doc\.json$/,
      );
      // boot 的规则：含 '/' → 原样返回（调用方语义不变）——/editor?project=<该值>
      // 会按站点绝对路径直接 fetch project_doc.json，编辑器零改码（docs/12 §5.6）。
      expect(
        resolveProjectUrl(e.projectDocUrl),
        `含 '/' 的 projectDocUrl 必须被原样 fetch：${e.projectDocUrl}`,
      ).toBe(e.projectDocUrl);
    }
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
