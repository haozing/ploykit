import { describe, expect, it } from 'vitest';
import { templateLandingTitle } from '../src/pages/TemplateLandingPage';
import { TEMPLATE_PICK_TITLE } from '../src/pages/TemplatePickPage';

// 2026-11-14 SEO 工单 3+4（docs/seo-page-plan-2026-11-14.md §2 双轨口径 + §3
// 工单3/4）的 title 词面契约守漂移测试：搜索轨词形（printable sticker
// template(s)，词族 sticker template 1300/KD20）必须前置占位，scene 词面按
// 双轨口径保留在品牌位（不删除——社媒轨词形）。钉三条硬指标：总长预算、
// 搜索词形位置、scene 词面存续。

// DB themes 表现存 5 个已上架模板的 name（internal/theme/lexicon.go 四个 +
// assets/templates/room_shell_A/template.json 一个；最长 31 字符）。
const DB_TEMPLATE_NAMES = [
  'Warm Cabin Sticker Scene',
  'Garden Cottage Sticker Scene',
  'Nativity Stable Sticker Scene',
  'Gingerbread House Sticker Scene',
  'Dino Kids Room Sticker Scene',
];

describe('工单3：/templates 集合页 title', () => {
  it('总长 ≤60', () => {
    expect(TEMPLATE_PICK_TITLE.length).toBeLessThanOrEqual(60);
  });

  it('搜索轨词形占 head：head 短语 = "Free Printable Sticker Templates"，"Sticker Templates" 起于第 16 字符', () => {
    expect(TEMPLATE_PICK_TITLE.startsWith('Free Printable Sticker Templates')).toBe(true);
    expect(TEMPLATE_PICK_TITLE.indexOf('Sticker Templates')).toBe(15);
  });

  it('scene 词面按双轨口径保留在品牌位（"· Sticker Scene Maker" 后缀完整）', () => {
    expect(TEMPLATE_PICK_TITLE.endsWith('Sticker Scene Maker')).toBe(true);
  });

  it('零需求词形 "Sticker Scene Templates" 不再出现在 title（工单背景：[主题] sticker scene 实测 0 关键词）', () => {
    expect(TEMPLATE_PICK_TITLE).not.toContain('Sticker Scene Templates');
  });
});

describe('工单4：模板详情页 title 公式 templateLandingTitle', () => {
  it('搜索轨词形 "Printable Sticker Template" 占第 1–26 字符（前 30 达标）', () => {
    for (const name of DB_TEMPLATE_NAMES) {
      const title = templateLandingTitle(name);
      expect(title.startsWith('Printable Sticker Template — ')).toBe(true);
    }
  });

  it('现库全部 DB name 下总长 ≤70（最长 name 31 字符 → 65）', () => {
    for (const name of DB_TEMPLATE_NAMES) {
      expect(templateLandingTitle(name).length).toBeLessThanOrEqual(70);
    }
  });

  it('scene 词面经 name 保留在品牌位 + "Free" 子词在场', () => {
    for (const name of DB_TEMPLATE_NAMES) {
      const title = templateLandingTitle(name);
      expect(title).toContain(name);
      expect(title).toContain('Sticker Scene');
      expect(title).toContain('Free');
    }
  });

  it('公式预算文档化：name ≤36 字符时 title ≤70（超线即破预算，换公式需同步本测试）', () => {
    expect(templateLandingTitle('X'.repeat(36)).length).toBeLessThanOrEqual(70);
    expect(templateLandingTitle('X'.repeat(37)).length).toBeGreaterThan(70);
  });
});
