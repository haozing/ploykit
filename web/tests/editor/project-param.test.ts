import { describe, expect, it } from 'vitest';

import { resolveProjectUrl } from '../../src/editor/project';

/** ?project= 裸文件名补 /projects/ 前缀（2026-11-08 走查修复的回归锚）：
 *  此前 `?project=mini.json` 被原样当 URL fetch，命中 vite SPA fallback 的
 *  HTML → JSON 解析失败。含 `/` 的形态（路径/URL）语义不变。 */
describe('resolveProjectUrl（?project= 参数 → 文档 URL）', () => {
  it('裸文件名补 /projects/ 前缀（带 .json 扩展名）', () => {
    expect(resolveProjectUrl('mini.json')).toBe('/projects/mini.json');
    expect(resolveProjectUrl('demo.json')).toBe('/projects/demo.json');
  });

  it('裸项目名补前缀且补 .json 扩展名', () => {
    expect(resolveProjectUrl('mini')).toBe('/projects/mini.json');
  });

  it('绝对路径原样返回（不二次拼接）', () => {
    expect(resolveProjectUrl('/projects/mini.json')).toBe('/projects/mini.json');
    expect(resolveProjectUrl('/projects/demo.json')).toBe('/projects/demo.json');
  });

  it('相对路径含 / 原样返回', () => {
    expect(resolveProjectUrl('./my.json')).toBe('./my.json');
    expect(resolveProjectUrl('assets/foo.json')).toBe('assets/foo.json');
  });

  it('完整 URL 原样返回', () => {
    expect(resolveProjectUrl('https://example.com/packs/demo.json')).toBe(
      'https://example.com/packs/demo.json',
    );
  });

  it('扩展名大小写不敏感判断仅对 .json 精确匹配（.JSON 视作名字的一部分再补）', () => {
    // 保守行为：只有小写 .json 被认为"已有扩展名"，.JSON 补成 .JSON.json 由
    // 服务器大小写规则裁决——宁可明显报 404 也别猜错文件。
    expect(resolveProjectUrl('DEMO.JSON')).toBe('/projects/DEMO.JSON.json');
  });
});
