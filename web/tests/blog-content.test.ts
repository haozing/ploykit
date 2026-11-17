import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import {
  blogToc,
  groupFaqSections,
  parseBlogContent,
  parseInline,
  slugify,
} from '../src/lib/blogContent';
import { BLOG_IMAGES, blogImageMeta, firstBlogImage } from '../src/lib/blogImages';
import { LEDE_LINKS, TEMPLATE_DESCRIPTIONS, ledeSegments } from '../src/lib/templates';

// 博客正文渲染契约的守漂移测试：internal/blog/content/*.md 走的子集语法
// （h2/h3 带锚点、无序/有序列表、GFM 表格、块级图片、行内链接与加粗）在此
// 钉行为；超出清单的标记必须按字面文本输出（永不解释 raw HTML）。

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

  it('图片语法在行内保持字面文本（图片只在块级被识别）', () => {
    // 前置 `!` 守卫：否则会切成 `!` + 一个假 link（alt 变成可点文本）
    expect(parseInline('see ![alt](/x.webp) here')).toEqual([
      { type: 'text', value: 'see ![alt](/x.webp) here' },
    ]);
  });
});

describe('slugify（标题锚点 id）', () => {
  it('小写化并把非字母数字折成连字符', () => {
    expect(slugify('Step 1 — Print the Template!')).toBe('step-1-print-the-template');
    expect(slugify('FAQ')).toBe('faq');
    expect(slugify('What you need')).toBe('what-you-need');
  });

  it('去掉首尾连字符、连续分隔符折成一个', () => {
    expect(slugify('  — hello   world — ')).toBe('hello-world');
    expect(slugify('A/B & C')).toBe('a-b-c');
  });

  it('无 ASCII 字母数字时返回空串（调用方兜底为 section）', () => {
    expect(slugify('———')).toBe('');
  });
});

describe('parseBlogContent', () => {
  it('h2/h3/段落/列表各自成块，标题带确定性 id', () => {
    const blocks = parseBlogContent(
      ['## A head', '', 'para one', '', '- first', '- second', '', '### Sub'].join('\n'),
    );
    expect(blocks).toEqual([
      { kind: 'h2', text: 'A head', id: 'a-head' },
      { kind: 'p', text: 'para one' },
      { kind: 'ul', items: ['first', 'second'] },
      { kind: 'h3', text: 'Sub', id: 'sub' },
    ]);
  });

  it('重复标题 id 按出现序追加 -2 / -3（TOC 与标题共用同一份）', () => {
    const blocks = parseBlogContent(['## FAQ', '', '## FAQ', '', '### FAQ'].join('\n'));
    expect(blocks.map((b) => (b.kind === 'h2' || b.kind === 'h3' ? b.id : null))).toEqual([
      'faq',
      'faq-2',
      'faq-3',
    ]);
  });

  it('有序列表：连续行合并，start 取首个序号', () => {
    expect(parseBlogContent(['1. one', '2. two', '3. three'].join('\n'))).toEqual([
      { kind: 'ol', start: 1, items: ['one', 'two', 'three'] },
    ]);
    expect(parseBlogContent(['3. third', '4. fourth'].join('\n'))).toEqual([
      { kind: 'ol', start: 3, items: ['third', 'fourth'] },
    ]);
  });

  it('ul 与 ol 不相吞：交替形态各自成块', () => {
    expect(parseBlogContent(['- a', '1. b', '- c'].join('\n'))).toEqual([
      { kind: 'ul', items: ['a'] },
      { kind: 'ol', start: 1, items: ['b'] },
      { kind: 'ul', items: ['c'] },
    ]);
  });

  it('块级图片：整行 ![alt](src) 成 image 块', () => {
    expect(parseBlogContent('![A sheet](/templates/room_shell_A/print-sheet.webp)')).toEqual([
      { kind: 'image', alt: 'A sheet', src: '/templates/room_shell_A/print-sheet.webp' },
    ]);
  });

  it('图片缺 alt 或协议不合法 → 整行按段落字面输出（不静默丢、不变 <img>）', () => {
    expect(parseBlogContent('![](/x.webp)')).toEqual([{ kind: 'p', text: '![](/x.webp)' }]);
    expect(parseBlogContent('![a](javascript:alert(1))')).toEqual([
      { kind: 'p', text: '![a](javascript:alert(1))' },
    ]);
  });

  it('行内图片（前后有文字）不成块，按段落原样保留', () => {
    expect(parseBlogContent('text ![a](/x.webp) more')).toEqual([
      { kind: 'p', text: 'text ![a](/x.webp) more' },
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
      { kind: 'h2', text: 'Head', id: 'head' },
      { kind: 'ul', items: ['item'] },
    ]);
  });
});

describe('blogToc（详情页目录投影）', () => {
  it('只取 h2，保持出现序，带 id 与文本', () => {
    const blocks = parseBlogContent(
      ['## First', '', 'p', '', '### Sub', '', '## Second'].join('\n'),
    );
    expect(blogToc(blocks)).toEqual([
      { id: 'first', text: 'First' },
      { id: 'second', text: 'Second' },
    ]);
  });
});

describe('groupFaqSections（FAQ 折叠收拢）', () => {
  it('## FAQ 之后的 h3 问 + 紧随 p 答收成一个 faq 块，FAQ 标题仍在', () => {
    const blocks = parseBlogContent(
      [
        '## Before',
        '',
        'lede',
        '',
        '## FAQ',
        '',
        '### Q one?',
        '',
        'Answer one.',
        '',
        'Second paragraph of one.',
        '',
        '### Q two?',
        '',
        'Answer two.',
      ].join('\n'),
    );
    const out = groupFaqSections(blocks);
    expect(out[0]).toEqual({ kind: 'h2', text: 'Before', id: 'before' });
    expect(out[1]).toEqual({ kind: 'p', text: 'lede' });
    expect(out[2]).toEqual({ kind: 'h2', text: 'FAQ', id: 'faq' });
    expect(out[3]).toEqual({
      kind: 'faq',
      items: [
        { q: { id: 'q-one', text: 'Q one?' }, ps: ['Answer one.', 'Second paragraph of one.'] },
        { q: { id: 'q-two', text: 'Q two?' }, ps: ['Answer two.'] },
      ],
    });
  });

  it('下一个 h2 立即收口：FAQ 之后的小节不受影响', () => {
    const blocks = parseBlogContent(
      ['## FAQ', '', '### Q?', '', 'A.', '', '## Closing', '', 'done'].join('\n'),
    );
    const out = groupFaqSections(blocks);
    expect(out.map((b) => b.kind)).toEqual(['h2', 'faq', 'h2', 'p']);
  });

  it('FAQ 段内混入列表 → 列表原样放行，不塞进 summary 语义', () => {
    const blocks = parseBlogContent(
      ['## FAQ', '', '### Q?', '', 'A.', '', '- bullet', '', '### Q2?', '', 'A2.'].join('\n'),
    );
    const out = groupFaqSections(blocks);
    expect(out.map((b) => b.kind)).toEqual(['h2', 'faq', 'ul', 'faq']);
  });

  it('无 ## FAQ 的正文原样返回（不产生 faq 块）', () => {
    const blocks = parseBlogContent(['## A', '', '### B', '', 'p'].join('\n'));
    expect(groupFaqSections(blocks)).toEqual(blocks);
  });
});

describe('种子全文契约（读真实 .md）', () => {
  const readMd = (slug: string) =>
    readFileSync(new URL(`../../internal/blog/content/${slug}.md`, import.meta.url), 'utf8');

  it('nativity 教程文走子集契约：无 h1、无 raw HTML、内链三向齐全', () => {
    // 直接读种子真源：该 .md 由 go:embed 搬进 DB，渲染契约归本模块管——
    // 在前端侧钉「内容语法不超子集清单」，防未来修订引入渲染器不支持的标记。
    const md = readMd('popsicle-stick-nativity-scene');
    // 子集纪律：一级标题归页面 title，正文不写 h1；渲染器永不解释 raw HTML，
    // 正文里也不该出现（出现即字面漏出给读者）。
    expect(md.split(/\r?\n/).some((l) => /^#\s/.test(l))).toBe(false);
    expect(md).not.toMatch(/<\w+[\s>]/);
    // 全文可解析且块类型都在契约内。
    const blocks = parseBlogContent(md);
    expect(blocks.length).toBeGreaterThan(20);
    for (const b of blocks) {
      expect(['h2', 'h3', 'p', 'ul', 'ol', 'image', 'table']).toContain(b.kind);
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

  it('nativity 教程文 FAQ 段能收拢成折叠块', () => {
    const blocks = groupFaqSections(parseBlogContent(readMd('popsicle-stick-nativity-scene')));
    const faq = blocks.find((b) => b.kind === 'faq');
    expect(faq).toBeDefined();
    expect(faq && faq.kind === 'faq' && faq.items.length).toBeGreaterThanOrEqual(5);
  });

  it('how-to 教程文带主词、带图、带 blog→blog 内链', () => {
    const md = readMd('how-to-make-your-own-stickers');
    // 词面纪律：2900 月搜主词必须在正文出现（此前 2228 词里精确 0 次）。
    expect(md.toLowerCase()).toContain('how to make your own stickers');
    // 配图（真实产品产出，非 AI 生图）与内链闭环。
    expect(md).toContain('![');
    expect(md).toContain('](/blog/popsicle-stick-nativity-scene)');
    const blocks = parseBlogContent(md);
    expect(blocks.some((b) => b.kind === 'image')).toBe(true);
    expect(blocks.some((b) => b.kind === 'ol')).toBe(true);
  });
});

describe('图片注册表守漂移（正文引用的每张图都必须登记尺寸）', () => {
  const readMd = (slug: string) =>
    readFileSync(new URL(`../../internal/blog/content/${slug}.md`, import.meta.url), 'utf8');

  for (const slug of ['how-to-make-your-own-stickers', 'popsicle-stick-nativity-scene']) {
    it(`${slug}: 每个块级图片的 src 都在 BLOG_IMAGES 且 alt 非空`, () => {
      const blocks = parseBlogContent(readMd(slug));
      const images = blocks.filter((b) => b.kind === 'image');
      expect(images.length).toBeGreaterThan(0);
      for (const img of images) {
        if (img.kind !== 'image') continue;
        expect(img.alt.trim().length).toBeGreaterThan(10);
        expect(blogImageMeta(img.src), `未登记尺寸的图片 src: ${img.src}`).toBeDefined();
      }
    });
  }

  it('firstBlogImage 取正文第一张已登记图片（og:image / JSON-LD 数据源）', () => {
    const blocks = parseBlogContent(
      ['## A', '', '![First shot](/templates/room_shell_A/print-sheet.webp)'].join('\n'),
    );
    expect(firstBlogImage(blocks)).toEqual({
      src: '/templates/room_shell_A/print-sheet.webp',
      width: 1200,
      height: 1280,
    });
  });

  it('未登记 src 时 firstBlogImage 跳过（不拿错尺寸骗浏览器）', () => {
    const blocks = parseBlogContent(['## A', '', '![Unknown](/blog/x/unknown.webp)'].join('\n'));
    expect(firstBlogImage(blocks)).toBeNull();
  });

  it('注册表条目尺寸为正整数（防止手抄错）', () => {
    for (const [src, meta] of Object.entries(BLOG_IMAGES)) {
      expect(Number.isInteger(meta.width) && meta.width > 0, src).toBe(true);
      expect(Number.isInteger(meta.height) && meta.height > 0, src).toBe(true);
    }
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
