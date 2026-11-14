import { describe, expect, it } from 'vitest';
import { parseBlogContent, parseInline } from '../src/lib/blogContent';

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
});
