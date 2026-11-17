/**
 * 博客正文渲染契约：种子里的长文教程是 markdown 子集，本模块是它唯一的
 * 解析实现（纯函数、零依赖、node 环境可测——tests/blog-content.test.ts）。
 *
 * 为什么不是完整 markdown：正文真源在 internal/blog/content/*.md，由我们自己
 * 逐字产出，需要的结构化能力就七样——h2/h3（带锚点）、无序/有序列表、GFM
 * 管道表格、行内链接、加粗、块级图片。引入 react-markdown/marked 会把 SSR
 * 沙箱 bundle 与首包一起拖大，而 dangerouslySetInnerHTML 类方案在 QuickJS
 * 沙箱里还要多背一层消毒责任；子集解析器产出 React 文本节点（天然转义），
 * raw HTML 永远不会被解释。
 *
 * 支持的语法（内容侧写作纪律，超出清单的标记不会被渲染）：
 *   ## / ###          标题（# 一级标题由页面 title 承担，正文不用）
 *   - 开头的行         无序列表（连续行合并成一个块）
 *   1. 开头的行        有序列表（连续行合并；起始序号透传为 <ol start>）
 *   ![alt](/path)     块级图片——**必须独占一行**，alt 必填、src 走链接同款
 *                     白名单；行内图片不支持（写成连续文本时不解释）
 *   |a|b|c| 管道行    表格：首行表头，第二行必须是 |---| 分隔行，其后为数据行
 *   [text](/path)     行内链接（相对站内路径或 http(s) 外链）
 *   **bold**          行内加粗
 * 其余每一行都是一个段落；空行只是分隔，不产生输出。
 *
 * 标题锚点（2026-11-17 SEO/可读性批）：h2/h3 在解析期就带确定性 id（slugify
 * + 全文去重），TOC 与详情页标题共用同一份——不依赖运行时 DOM 计算，SSR/
 * 客户端产物逐字节一致。slugify 只用 ASCII 规则：QuickJS 沙箱里
 * String.prototype.normalize 与 Unicode property regex 的可用性不可依赖。
 */

export type Inline =
  | { type: 'text'; value: string }
  | { type: 'bold'; value: string }
  | { type: 'link'; text: string; href: string };

/** FAQ 段内的一条问答：标题升格为 <details>，其后的段落组为答案正文。 */
export interface FaqItem {
  q: { id: string; text: string };
  ps: string[];
}

export type Block =
  | { kind: 'h2'; text: string; id: string }
  | { kind: 'h3'; text: string; id: string }
  | { kind: 'p'; text: string }
  | { kind: 'ul'; items: string[] }
  | { kind: 'ol'; start: number; items: string[] }
  | { kind: 'image'; src: string; alt: string }
  | { kind: 'table'; header: string[]; rows: string[][] }
  // faq 是**派生块**：parseBlogContent 永不产出，由 groupFaqSections 收拢
  // `## FAQ` 之后的 h3+p 序列（渲染层拿去折叠成 details）。
  | { kind: 'faq'; items: FaqItem[] };

/** 行内链接/图片共用的 href 白名单：http(s) 外链、站内绝对路径、页内锚。 */
const isSafeHref = (href: string): boolean =>
  /^https?:\/\//.test(href) || href.startsWith('/') || href.startsWith('#');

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
    // 链接：[text](href)，href 不含空白与右括号；限定 http(s) 或站内相对路径。
    // 前置 `!` 守卫：图片语法（![alt](src)）只在块级被识别，落到行内时必须
    // 保持字面文本——否则会切成 `!` + 一个假链接（`!` 后面跟 [alt](href)）。
    if (s[i] === '[' && (i === 0 || s[i - 1] !== '!')) {
      const m = /^\[([^\]]+)\]\(([^()\s]+)\)/.exec(s.slice(i));
      if (m && isSafeHref(m[2])) {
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

/** 有序列表行：`1. text`（数字后必须跟 `.` + 至少一个空白）。 */
const olMatch = (line: string) => /^(\d+)\.\s+(.*)$/.exec(line);

/** 块级图片：整行恰为 ![alt](src)，alt 可为空但必须成对出现。 */
const imageMatch = (line: string) => /^!\[([^\]]*)\]\(([^()\s]+)\)$/.exec(line.trim());

/**
 * 标题 → 锚点 id。只保留 a-z0-9，其余连续段折成单个 `-`，去首尾 `-`。
 * 例：`Step 1 — Print the template` → `step-1-print-the-template`。
 *
 * 刻意不做：Unicode 规范化（normalize）、词形变换、大小写以外的清洗——
 * 幂等、可预测、跨 QuickJS/Node 逐字符一致是此处唯一要求，重复标题的
 * 去重由调用方（parseBlogContent 的计数表）负责。
 */
export function slugify(text: string): string {
  return text
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '');
}

/** 正文 → 块序列。容错：形似表格但缺分隔行的管道行按普通段落输出。 */
export function parseBlogContent(md: string): Block[] {
  const lines = md.split(/\r?\n/);
  const blocks: Block[] = [];
  // 标题 id 去重表：同名标题按出现序追加 -2/-3…（TOC 与标题共用同一 id）。
  const seenIds = new Map<string, number>();
  const uniqueId = (text: string): string => {
    const root = slugify(text) || 'section';
    const n = seenIds.get(root) ?? 0;
    seenIds.set(root, n + 1);
    return n === 0 ? root : `${root}-${n + 1}`;
  };

  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i];
    if (line.trim() === '') continue;
    if (line.startsWith('### ')) {
      const text = line.slice(4).trim();
      blocks.push({ kind: 'h3', text, id: uniqueId(text) });
      continue;
    }
    if (line.startsWith('## ')) {
      const text = line.slice(3).trim();
      blocks.push({ kind: 'h2', text, id: uniqueId(text) });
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
    // 有序列表：排在无序之后（`- ` 不会命中数字规则，顺序只影响可读性），
    // 排在表格之前（`|` 与数字开头不相交，但保持在列表族内便于阅读）。
    const first = olMatch(line);
    if (first) {
      const start = Number(first[1]);
      const items: string[] = [first[2].trim()];
      while (i + 1 < lines.length) {
        const next = olMatch(lines[i + 1]);
        if (!next) break;
        items.push(next[2].trim());
        i += 1;
      }
      blocks.push({ kind: 'ol', start, items });
      continue;
    }
    // 块级图片：只有整行恰为 ![alt](src) 且 src 过白名单才算；否则落段落
    // 按字面输出（缺 alt 或协议不合法的写法绝不能变成 `<img>`）。
    const img = imageMatch(line);
    if (img && img[1].trim() !== '' && isSafeHref(img[2])) {
      blocks.push({ kind: 'image', alt: img[1].trim(), src: img[2] });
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

/**
 * 目录投影：只取 h2（长文的一级小节），供详情页 TOC 渲染真 `<a href="#id">`。
 * 返回零长度时调用方不渲染 TOC（短文没有目录的意义）。
 */
export function blogToc(blocks: Block[]): { id: string; text: string }[] {
  return blocks.filter((b) => b.kind === 'h2').map((b) => ({ id: b.id, text: b.text }));
}

/**
 * `## FAQ` 段收拢：把该 h2 之后的 h3（问）+ 紧随的 p（答）压成 faq 块，渲染层
 * 折叠成 <details>。边界规则：
 *   - 遇到下一个 h2 立即收口（`## FAQ` 之后的非问答小节不受影响）；
 *   - h3 开新条目；p 追加到当前条目；连续多个 p 按序并入 ps（多段答案）；
 *   - 其他块（列表/表格/图片/ol）先收口再原样放行——FAQ 里混入结构化块时
 *     宁可回到平铺形态，也不把列表塞进 <summary>。
 * 段内没有 h3 时等同于无变化（`## FAQ` 只有散文的写法仍按原文渲染）。
 */
export function groupFaqSections(blocks: Block[]): Block[] {
  const out: Block[] = [];
  // inFaq 与 items 分开记：`## FAQ` 之后、第一条 h3 之前若有一句引导散文，
  // 它仍需原样输出且不能让 FAQ 模式提前收口（内容侧现在没有，但改稿会踩）。
  let inFaq = false;
  let items: FaqItem[] | null = null;
  const flush = () => {
    if (items && items.length > 0) out.push({ kind: 'faq', items });
    items = null;
  };
  for (const b of blocks) {
    if (b.kind === 'h2') {
      flush();
      inFaq = /^faq$/i.test(b.text.trim());
      out.push(b);
      continue;
    }
    if (!inFaq) {
      out.push(b);
      continue;
    }
    if (b.kind === 'h3') {
      if (!items) items = [];
      items.push({ q: { id: b.id, text: b.text }, ps: [] });
      continue;
    }
    if (b.kind === 'p' && items && items.length > 0) {
      items[items.length - 1].ps.push(b.text);
      continue;
    }
    // 落在 FAQ 段里的其他块（引导散文 / 列表 / 表格 / 图片）：先收口已积累的
    // 问答，再把该块原样放行——绝不让结构块挤进 <summary> 的语义里。
    flush();
    out.push(b);
  }
  flush();
  return out;
}
