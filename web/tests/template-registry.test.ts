import { readdirSync, readFileSync, existsSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import { TEMPLATE_DESCRIPTIONS, TEMPLATE_TAGS } from '../src/lib/templates';

// 模板登记完整性守卫（2026-11-27，随 room_shell_candy 上架新增）。
//
// 背景：模板 id 键控的前端表（标签 / 落地页文案）此前没有任何测试——新增模板
// 时漏登记不会报错，只是悄悄「无标签、只出现在 All 里」+ 落地页退回通用兜底
// 文案（文案里的件数与实际不符也无人发现）。本测试把「上架即登记」变成硬约束。
//
// 真源：assets/templates/<id>/template.json 的 status（published = 上架；
// draft 不伺服，不要求登记）与 project.template.json 的 assets 件数。

const ROOT = join(fileURLToPath(import.meta.url), '..', '..', '..');
const TEMPLATES_DIR = join(ROOT, 'assets', 'templates');

interface PackInfo {
  id: string;
  status: string;
  pieceCount: number;
}

function scanPacks(): PackInfo[] {
  if (!existsSync(TEMPLATES_DIR)) return [];
  const out: PackInfo[] = [];
  for (const name of readdirSync(TEMPLATES_DIR, { withFileTypes: true })) {
    if (!name.isDirectory()) continue;
    const dir = join(TEMPLATES_DIR, name.name);
    const manifestPath = join(dir, 'template.json');
    if (!existsSync(manifestPath)) continue;
    // status 缺省视为 published（与 internal/theme/seed.go 同款兼容）
    const status = (JSON.parse(readFileSync(manifestPath, 'utf8')).status ?? 'published') as string;
    const projectPath = join(dir, 'project.template.json');
    const pieceCount = existsSync(projectPath)
      ? ((JSON.parse(readFileSync(projectPath, 'utf8')).assets ?? []) as unknown[]).length
      : 0;
    out.push({ id: name.name, status, pieceCount });
  }
  return out;
}

const packs = scanPacks();
const published = packs.filter((p) => p.status === 'published');

describe('模板前端登记完整性', () => {
  it('仓库里确实有已上架模板（扫描本身没坏）', () => {
    expect(published.length).toBeGreaterThan(0);
  });

  // 文案里「Drag the N included stickers」的 N 必须等于 pack 实际件数——
  // 这是对外的商品描述，写错就是失实宣称（site-audit-7pages 的 P0 同类）。
  const countRe = /Drag the (\d+) included stickers/i;

  for (const p of published) {
    it(`${p.id}：有标签（否则货架里只出现在 All）`, () => {
      const tags = TEMPLATE_TAGS[p.id];
      expect(tags, `${p.id} 未登记 TEMPLATE_TAGS`).toBeDefined();
      expect(tags!.length).toBeGreaterThan(0);
    });

    it(`${p.id}：有落地页文案（否则退回通用兜底）`, () => {
      expect(TEMPLATE_DESCRIPTIONS[p.id], `${p.id} 未登记 TEMPLATE_DESCRIPTIONS`).toBeDefined();
    });

    it(`${p.id}：文案里的件数 = pack 实际 ${p.pieceCount} 件`, () => {
      const desc = TEMPLATE_DESCRIPTIONS[p.id]!;
      const m = desc.match(countRe);
      expect(m, `${p.id} 文案缺「Drag the N included stickers」件数句`).not.toBeNull();
      expect(Number(m![1])).toBe(p.pieceCount);
    });
  }
});
