import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { parseBlogContent, parseInline } from '../src/lib/blogContent';
import { LEDE_LINKS, TEMPLATE_DESCRIPTIONS, ledeSegments } from '../src/lib/templates';

// 博客正文渲染契约的守漂移测试：internal/blog/content/*.md 走的子集语法
// （h2/h3、列表、GFM 表格、行内链接与加粗）在此钉行为；超出清单的标记
// 必须按字面文本输出（永不解释 raw HTML）。

describe('parseInline', () => {
  it('纯文本原样通过', () => {
    expect(parseInline('plain words only')).toEqual([
      { type: 'text', value: 'plain words only' },
    ]);
  });

  it('加粗切成 bold 段', () => {
    expect(parseInline('a **bold** b')).toEqual([
      { type: 'text', value: 'a ' },
      { type: 'bold', value: 'bold' },
      { type: 'text', value: ' b' },
    ]);
  });

  it('站内相对链接与外链都成为 link', () => {
    expect(parseInline('[maker](/online) and [docs](https://example.com/x)')).toEqual([
      { type: 'link', text: 'maker', href: '/online' },
      { type: 'text', value: ' and ' },
      { type: 'link', text: 'docs', href: 'https://example.com/x' },
    ]);
  });

  it('未闭合标记按字面文本输出', () => {
    expect(parseInline('oops **still text [not a link](nope nope)')).toEqual([
      { type: 'text', value: 'oops **still text [not a link](nope nope)' },
    ]);
  });

  it('javascript: 伪协议不成为链接', () => {
    expect(parseInline('[x](javascript:alert(1))')).toEqual([
      { type: 'text', value: '[x](javascript:alert(1))' },
    ]);
  });
});

describe('parseBlogContent', () => {
  it('h2/h3/段落/列表各自成块', () => {
    const blocks = parseBlogContent(
      ['## A head', '', 'para one', '', '- first', '- second', '', '### Sub'].join('\n'),
    );
    expect(blocks).toEqual([
      { kind: 'h2', text: 'A head' },
      { kind: 'p', text: 'para one' },
      { kind: 'ul', items: ['first', 'second'] },
      { kind: 'h3', text: 'Sub' },
    ]);
  });

  it('GFM 管道表格：表头 + 数据行，单元格去空白', () => {
    const blocks = parseBlogContent(
      [
        '| Paper | Works with |',
        '| --- | --- |',
        '| Matte vinyl | Inkjet |',
        '| Kraft | Laser |',
      ].join('\n'),
    );
    expect(blocks).toEqual([
      {
        kind: 'table',
        header: ['Paper', 'Works with'],
        rows: [
          ['Matte vinyl', 'Inkjet'],
          ['Kraft', 'Laser'],
        ],
      },
    ]);
  });

  it('缺分隔行的管道行退化为段落（容错不炸）', () => {
    const blocks = parseBlogContent(['| a | b |', '| c | d |'].join('\n'));
    expect(blocks).toEqual([
      { kind: 'p', text: '| a | b |' },
      { kind: 'p', text: '| c | d |' },
    ]);
  });

  it('CRLF 与空行分隔都能解析', () => {
    const blocks = parseBlogContent('para\r\n\r\n## Head\r\n\r\n- item');
    expect(blocks).toEqual([
      { kind: 'p', text: 'para' },
      { kind: 'h2', text: 'Head' },
      { kind: 'ul', items: ['item'] },
    ]);
  });

  it('nativity 教程文全文走子集契约：无 h1、无 raw HTML、内链三向齐全', () => {
    // 直接读种子真源：该 .md 由 go:embed 搬进 DB，渲染契约归本模块管——
    // 在前端侧钉「内容语法不超子集清单」，防未来修订引入渲染器不支持的标记。
    const md = readFileSync(
      new URL('../../internal/blog/content/popsicle-stick-nativity-scene.md', import.meta.url),
      'utf8',
    );
    // 子集纪律：一级标题归页面 title，正文不写 h1；渲染器永不解释 raw HTML，
    // 正文里也不该出现（出现即字面漏出给读者）。
    expect(md.split(/\r?\n/).some((l) => /^#\s/.test(l))).toBe(false);
    expect(md).not.toMatch(/<\w+[\s>]/);
    // 全文可解析且块类型都在契约内。
    const blocks = parseBlogContent(md);
    expect(blocks.length).toBeGreaterThan(20);
    for (const b of blocks) {
      expect(['h2', 'h3', 'p', 'ul', 'table']).toContain(b.kind);
    }
    // 三向内链：print-sheet 直链、nativity 详情页、/templates 集合页；
    // 材料清单表格在场（渲染器 GFM 管道表）。
    expect(md).toContain('](/templates/room_shell_nativity/print-sheet.webp)');
    expect(md).toContain('](/templates/room_shell_nativity)');
    expect(md).toContain('](/templates)');
    expect(blocks.some((b) => b.kind === 'table')).toBe(true);
    // 两条 PAA 原问（SERP 实抓）必须在 FAQ 里逐字在场。
    expect(md).toContain('How do you make a manger from popsicle sticks?');
    expect(md).toContain('How can I display my nativity scene?');
  });
});

describe('lede 内链（nativity → 教程文，2026-11-17 追加授权批）', () => {
  it('phrase 与 nativity 文案表逐字对齐（守漂移：改文案必须同步改 LEDE_LINKS）', () => {
    const desc = TEMPLATE_DESCRIPTIONS.room_shell_nativity;
    expect(desc).toBeDefined();
    for (const [id, link] of Object.entries(LEDE_LINKS)) {
      expect(TEMPLATE_DESCRIPTIONS[id], `LEDE_LINKS 键 ${id} 必须有文案表条目`).toBeDefined();
      expect(desc.includes(link.phrase), `phrase 必须逐字在 ${id} 文案里`).toBe(true);
    }
  });

  it('nativity lede 劈三段且短语成锚：href 指向教程文 slug，前后文拼接无损', () => {
    const desc = TEMPLATE_DESCRIPTIONS.room_shell_nativity!;
    const seg = ledeSegments('room_shell_nativity', desc);
    expect(seg).not.toBeNull();
    expect(seg!.href).toBe('/blog/popsicle-stick-nativity-scene');
    expect(seg!.phrase).toBe('our popsicle stick nativity scene guide');
    // 拼接无损：before + phrase + after === 原文（词面零改动的机器证明）
    expect(seg!.before + seg!.phrase + seg!.after).toBe(desc);
    // 词面纪律：nativity 条目品牌句原样在 before 里开头
    expect(seg!.before.startsWith('A gentle wooden nativity stable')).toBe(true);
  });

  it('其余 5 套模板未命中 → ledeSegments 返回 null（纯文本渲染路径不变）', () => {
    for (const id of ['room_shell_A', 'room_shell_B', 'room_shell_christmas', 'room_shell_dino', 'room_shell_gingerbread']) {
      expect(LEDE_LINKS[id], `${id} 不得入 LEDE_LINKS`).toBeUndefined();
      expect(ledeSegments(id, TEMPLATE_DESCRIPTIONS[id] ?? '')).toBeNull();
    }
    // 未知 id（兜底模板/未来模板）同样 null。
    expect(ledeSegments('room_shell_future', 'any text')).toBeNull();
  });

  it('词面漂移容错：phrase 不在场时返回 null 而不是炸页面', () => {
    expect(ledeSegments('room_shell_nativity', '文案被改后 phrase 不在了')).toBeNull();
  });
});
