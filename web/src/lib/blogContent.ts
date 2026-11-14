/**
 * 博客正文渲染契约：种子里的长文教程是 markdown 子集，本模块是它唯一的
 * 解析实现（纯函数、零依赖、node 环境可测——tests/blog-content.test.ts）。
 *
 * 为什么不是完整 markdown：正文真源在 internal/blog/content/*.md，由我们自己
 * 逐字产出，需要的结构化能力就五样——h2/h3、无序列表、GFM 管道表格、行内
 * 链接与加粗。引入 react-markdown/marked 会把 SSR 沙箱 bundle 与首包一起拖大，
 * 而 dangerouslySetInnerHTML 类方案在 QuickJS 沙箱里还要多背一层消毒责任；
 * 子集解析器产出 React 文本节点（天然转义），raw HTML 永远不会被解释。
 *
 * 支持的语法（内容侧写作纪律，超出清单的标记不会被渲染）：
 *   ## / ###          标题（# 一级标题由页面 title 承担，正文不用）
 *   - 开头的行         无序列表（连续行合并成一个块）
 *   |a|b|c| 管道行    表格：首行表头，第二行必须是 |---| 分隔行，其后为数据行
 *   [text](/path)     行内链接（相对站内路径或 http(s) 外链）
 *   **bold**          行内加粗
 * 其余每一行都是一个段落；空行只是分隔，不产生输出。
 */

export type Inline =
  | { type: 'text'; value: string }
  | { type: 'bold'; value: string }
  | { type: 'link'; text: string; href: string };

export type Block =
  | { kind: 'h2'; text: string }
  | { kind: 'h3'; text: string }
  | { kind: 'p'; text: string }
  | { kind: 'ul'; items: string[] }
  | { kind: 'table'; header: string[]; rows: string[][] };

/** 行内解析：扫描 **bold** 与 [text](href)，其余为字面文本（含未闭合标记）。 */
export function parseInline(s: string): Inline[] {
  const out: Inline[] = [];
  let buf = '';
  const flush = () => {
    if (buf !== '') out.push({ type: 'text', value: buf });
    buf = '';
  };
  let i = 0;
  while (i < s.length) {
    // 加粗：非贪婪找闭合 **
    if (s.startsWith('**', i)) {
      const end = s.indexOf('**', i + 2);
      if (end > i + 2) {
        flush();
        out.push({ type: 'bold', value: s.slice(i + 2, end) });
        i = end + 2;
        continue;
      }
    }
    // 链接：[text](href)，href 不含空白与右括号；限定 http(s) 或站内相对路径
    if (s[i] === '[') {
      const m = /^\[([^\]]+)\]\(([^()\s]+)\)/.exec(s.slice(i));
      if (m && (/^https?:\/\//.test(m[2]) || m[2].startsWith('/') || m[2].startsWith('#'))) {
        flush();
        out.push({ type: 'link', text: m[1], href: m[2] });
        i += m[0].length;
        continue;
      }
    }
    buf += s[i];
    i += 1;
  }
  flush();
  return out;
}

const isTableRow = (line: string) => line.startsWith('|');

/** 分隔行：| --- | :---: | 之类（单元格只含 -、:、空白）。 */
const isTableSeparator = (line: string) =>
  isTableRow(line) && line.slice(1).split('|').every((c) => /^[\s:-]*$/.test(c));

const tableCells = (line: string): string[] => {
  const body = line.endsWith('|') ? line.slice(1, -1) : line.slice(1);
  return body.split('|').map((c) => c.trim());
};

/** 正文 → 块序列。容错：形似表格但缺分隔行的管道行按普通段落输出。 */
export function parseBlogContent(md: string): Block[] {
  const lines = md.split(/\r?\n/);
  const blocks: Block[] = [];
  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i];
    if (line.trim() === '') continue;
    if (line.startsWith('### ')) {
      blocks.push({ kind: 'h3', text: line.slice(4).trim() });
      continue;
    }
    if (line.startsWith('## ')) {
      blocks.push({ kind: 'h2', text: line.slice(3).trim() });
      continue;
    }
    if (line.startsWith('- ')) {
      const items: string[] = [];
      while (i < lines.length && lines[i].startsWith('- ')) {
        items.push(lines[i].slice(2).trim());
        i += 1;
      }
      i -= 1; // for 循环统一 +1
      blocks.push({ kind: 'ul', items });
      continue;
    }
    if (isTableRow(line)) {
      if (i + 1 < lines.length && isTableSeparator(lines[i + 1])) {
        const header = tableCells(line);
        const rows: string[][] = [];
        i += 2;
        while (i < lines.length && isTableRow(lines[i])) {
          rows.push(tableCells(lines[i]));
          i += 1;
        }
        i -= 1;
        blocks.push({ kind: 'table', header, rows });
        continue;
      }
      // 非表格的管道行：整行按段落文本原样保留
      blocks.push({ kind: 'p', text: line.trim() });
      continue;
    }
    blocks.push({ kind: 'p', text: line.trim() });
  }
  return blocks;
}
