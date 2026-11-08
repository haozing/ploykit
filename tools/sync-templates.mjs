#!/usr/bin/env node
/**
 * 把已上架模板的伺服资产从 assets/templates/ 同步到 web/public/templates/。
 *
 * 背景：模板资产两份目录——assets/templates/<id>/ 是 Go 注册表的数据源
 * （cmd/app/main.go 的 STICKER_TEMPLATES_DIR），web/public/templates/<id>/ 是
 * 浏览器静态伺服源（vite 会把 web/public 整体打进 dist）。两份历来靠手工
 * 拷贝，是模板扩产的最大机械卡点；本脚本把这一步自动化，并接进 Makefile
 * 的 build 链（vite build 之前），漏拷在构建期即暴露。
 *
 * 同步规则：
 *   - 遍历 assets/templates/ 一级子目录；template.json 含 "status":"draft"
 *     的模板跳过（与 Go 注册表 templates.go 的拒收口径一致：draft 未上架，
 *     绝不伺服）。
 *   - 白名单同步——只拷伺服侧需要的文件（见 SERVE_FILES/SERVE_DIRS），
 *     不拷生成管线内部文件（如 mount_points.json：仅 Go 管线从 assets 侧
 *     读取，现状 public 侧也确实没有它）。
 *   - 白名单内但源侧不存在的文件按 missing 提示跳过（可选资产，如新模板
 *     尚无白膜壳 shell_white.png），上架完整性由 Go 注册表校验把关。
 *   - 目标缺失→拷入；内容不同（size 或 sha256）→覆盖；相同→跳过。
 *     不用 mtime 判断：git checkout / 跨机拷贝会扰动 mtime，hash 才幂等。
 *
 * Usage: node tools/sync-templates.mjs
 * Idempotent: 对已一致的目录重复运行完全是 no-op。
 */
import { copyFile, mkdir, readdir, readFile, stat } from 'node:fs/promises'
import { createHash } from 'node:crypto'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

// 仓库根 = 本脚本（tools/）的上级；不依赖 cwd，从任意目录调用都生效。
const repoRoot = dirname(dirname(fileURLToPath(import.meta.url)))
const SRC_ROOT = join(repoRoot, 'assets', 'templates')
const DST_ROOT = join(repoRoot, 'web', 'public', 'templates')

// 伺服侧文件白名单（相对模板目录，调研自 web/public/templates/room_shell_B/
// 现状 + 前端引用）：
//   template.json         模板定义（现状 public 已伺服，前端 mock 的数据事实源）
//   project.template.json 编辑器深链拉取（TemplateLandingPage 的 /editor?project=）
//   shell.png             模板预览图（previewUrl，落地页/首页直接 <img>）
//   shell_white.png       白膜壳（可选资产；Go 管线从 assets 侧读，public 留一份）
//   og.jpg                og:image 分享卡（多页面 SEO 引用）
//   refs/                 图纸参考图目录（template.json sheets[].refs 相对引用）
const SERVE_FILES = [
  'template.json',
  'project.template.json',
  'shell.png',
  'shell_white.png',
  'og.jpg',
]
const SERVE_DIRS = ['refs']

let copied = 0
let overwrote = 0
let upToDate = 0
let templatesSynced = 0
let templatesSkipped = 0

async function sha256(path) {
  return createHash('sha256').update(await readFile(path)).digest('hex')
}

// 内容是否一致：先比 size（零读盘快判），同 size 再比 sha256——同尺寸不同
// 内容的覆盖场景（改图后重新生成）不会被 size 漏判。
async function sameContent(src, dst, srcStat, dstStat) {
  if (srcStat.size !== dstStat.size) return false
  return (await sha256(src)) === (await sha256(dst))
}

// 递归列出目录下全部文件，返回 posix 风格相对路径（展示统一用 /）。
async function listFiles(dir, prefix = '') {
  const out = []
  for (const e of await readdir(dir, { withFileTypes: true })) {
    const rel = prefix ? `${prefix}/${e.name}` : e.name
    if (e.isDirectory()) out.push(...(await listFiles(join(dir, e.name), rel)))
    else if (e.isFile()) out.push(rel)
  }
  return out
}

const label = (s) => s.padEnd(10)

const entries = await readdir(SRC_ROOT, { withFileTypes: true }).catch(() => null)
if (!entries) {
  console.error(`sync-templates: 模板源目录不存在: ${SRC_ROOT}`)
  process.exit(2)
}

for (const entry of entries) {
  if (!entry.isDirectory()) continue // style_cards.json 等散文件不属于任何模板

  const id = entry.name
  const srcDir = join(SRC_ROOT, id)
  const dstDir = join(DST_ROOT, id)

  let tpl
  try {
    tpl = JSON.parse(await readFile(join(srcDir, 'template.json'), 'utf8'))
  } catch (err) {
    console.log(`sync-templates: [${id}] skipped: template.json 不可读/非法 (${err.message})`)
    templatesSkipped++
    continue
  }
  if (String(tpl.status ?? '').trim().toLowerCase() === 'draft') {
    console.log(`sync-templates: [${id}] skipped: status "draft"（未上架，不同步到 public）`)
    templatesSkipped++
    continue
  }

  // 收集白名单相对路径：固定文件 ∩ 源存在 + SERVE_DIRS 递归展开。
  const rels = []
  const missing = []
  for (const name of SERVE_FILES) {
    try {
      await stat(join(srcDir, name))
      rels.push(name)
    } catch {
      missing.push(name)
    }
  }
  for (const dirName of SERVE_DIRS) {
    try {
      rels.push(...(await listFiles(join(srcDir, dirName), dirName)))
    } catch {
      missing.push(`${dirName}/`)
    }
  }

  const copiedHere = []
  const overwroteHere = []
  const sameHere = []
  for (const rel of rels) {
    const parts = rel.split('/')
    const src = join(srcDir, ...parts)
    const dst = join(dstDir, ...parts)
    const srcStat = await stat(src)
    let dstStat
    try {
      dstStat = await stat(dst)
    } catch {
      dstStat = null
    }
    if (dstStat && (await sameContent(src, dst, srcStat, dstStat))) {
      upToDate++
      sameHere.push(rel)
      continue
    }
    await mkdir(dirname(dst), { recursive: true })
    await copyFile(src, dst)
    if (dstStat) {
      overwrote++
      overwroteHere.push(rel)
    } else {
      copied++
      copiedHere.push(rel)
    }
  }

  templatesSynced++
  console.log(`sync-templates: [${id}]`)
  for (const rel of copiedHere) console.log(`  ${label('copied')} ${rel}`)
  for (const rel of overwroteHere) console.log(`  ${label('overwrote')} ${rel}`)
  console.log(`  ${label('up-to-date')} ${sameHere.join(', ') || '(无)'}`)
  if (missing.length) {
    console.log(`  ${label('missing')} 源侧无此白名单文件，跳过: ${missing.join(', ')}`)
  }
}

console.log(
  `sync-templates: 扫描 ${templatesSynced + templatesSkipped} 个模板: ` +
    `${templatesSynced} 个已同步 (copied ${copied}, overwrote ${overwrote}, up-to-date ${upToDate}), ` +
    `${templatesSkipped} 个跳过`,
)
