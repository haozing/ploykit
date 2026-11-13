#!/usr/bin/env node
/**
 * 给构建产物的 index.html 注入字体 preload（2026-11-13 Lighthouse CLS 批）。
 *
 * 问题：@fontsource-variable 的 @font-face 默认 font-display: swap，字体
 * 晚于首绘到达时浏览器用兜底字体先绘、再换成真字体 —— 标题换行行数变化，
 * 首页 hero 栅格 items-center 于是把右侧图片卡整体垂直重排（Lighthouse
 * 实测 CLS 0.150，其中 0.114 记在 <div class="mk-rot-r1"> 上）。
 *
 * 解法：只 preload 首屏真正用到的 latin 子集（display 族 Baloo 2 + 正文字族
 * Geist），字体与 CSS 同批到达 → 首绘前完成 swap → 零位移。其余语言子集
 * （cyrillic/devanagari/vietnamese）保持惰性，不浪费带宽。
 *
 * 为什么在 vite build 之后跑：woff2 文件名带内容哈希，构建前无从得知；
 * 而 SSR/prerender 的 head 继承自 dist/index.html（renderx ShellHead），
 * 所以在 dist 上注入一次，构建期预渲染与运行期 SSR 两处一起生效。
 *
 * 幂等：已注入过（存在 data-font-preload 标记）就跳过。
 * 用法：node tools/inject-font-preload.mjs [distDir]
 */
import { readFile, writeFile, readdir } from 'node:fs/promises'
import { join } from 'node:path'

const dist = process.argv[2] || 'web/dist'
const htmlPath = join(dist, 'index.html')

const MARKER = 'data-font-preload'
/** 首屏字体族 → 匹配 latin 子集的资产文件名片段（vite 输出形如
 *  baloo-2-latin-wght-normal-XXXX.woff2）。刻意不含 -latin-ext-。 */
const WANT = [
  { family: 'Baloo 2', match: /^baloo-2-latin-wght-normal-[\w-]+\.woff2$/ },
  { family: 'Geist', match: /^geist-latin-wght-normal-[\w-]+\.woff2$/ },
]

const html = await readFile(htmlPath, 'utf8')
if (html.includes(MARKER)) {
  console.log('inject-font-preload: already injected, skipping')
  process.exit(0)
}

const assets = await readdir(join(dist, 'assets'))
const links = []
for (const want of WANT) {
  const file = assets.find((a) => want.match.test(a))
  if (!file) {
    console.warn(`inject-font-preload: no latin woff2 for ${want.family}, skipped`)
    continue
  }
  links.push(
    `    <link ${MARKER} rel="preload" as="font" type="font/woff2" href="/assets/${file}" crossorigin />`,
  )
}
if (links.length === 0) {
  console.error('inject-font-preload: no fonts matched; index.html untouched')
  process.exit(1)
}

// 插在 theme-color 之前（最早一批 head 子元素），保证先于 CSS 被发现
const anchor = html.indexOf('    <meta name="theme-color"')
if (anchor < 0) throw new Error('index.html: theme-color anchor not found')
const out = html.slice(0, anchor) + links.join('\n') + '\n' + html.slice(anchor)
await writeFile(htmlPath, out)
console.log(`inject-font-preload: ${links.length} preload link(s) → ${htmlPath}`)
