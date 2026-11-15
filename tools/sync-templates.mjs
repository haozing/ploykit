#!/usr/bin/env node
/**
 * 把已上架模板的盘上 blob（shell/og/pack/refs）导出为 web/public/templates/
 * 静态伺服缓存。
 *
 * 2026-11-10 角色重定义（模板域 DB 化，docs/adr-themes-db-2026-11-10.md）：
 * 模板结构 JSON（template.json / project.template.json / mount_points.json）
 * 真源已迁 themes 表（internal/theme/model.go 契约），运行时统一走
 * /api/v1/templates* 端点——JSON 不再进入公共伺服面，白名单已剔除 *.json。
 * 种子侧（启动期 SeedBuiltin）直接读 assets/templates/<id>/ 原文，不经本
 * 脚本。源侧仍为 assets/templates/<id>/（blob 真源留盘、id 键控）；Phase 3
 * 计划把导出源反转为 DB→文件（按 themes 行投影 blob），届时本脚本再改。
 *
 * 旧残留：web/public/templates/<id>/ 下历史导出的 *.json 仍在盘上（git 层
 * 已退跟踪）。本脚本保持幂等覆盖语义、不删目标侧多余文件——需要干净可以
 * 手动删除这些 JSON（运行时零消费，删除不影响任何链路）。
 *
 * 同步规则：
 *   - 遍历 assets/templates/ 一级子目录；template.json 含 "status":"draft"
 *     的模板跳过（与 themes 表 published 口径一致：draft 未上架，绝不伺服）。
 *     draft 判定仍读源侧 template.json——只读不拷。
 *   - 白名单同步——只拷伺服侧需要的二进制 blob（见 SERVE_FILES/SERVE_DIRS）。
 *   - 白名单内但源侧不存在的文件按 missing 提示跳过（可选资产，如新模板
 *     尚无白膜壳 shell_white.png），上架完整性由种子通道把关（internal/theme/seed.go：draft 跳过 + id/name/双文件校验）。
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

// 伺服侧 blob 白名单（相对模板目录；2026-11-10 起剔除全部 *.json——模板
// 结构 JSON 真源在 themes 表，运行时走 /api/v1/templates*，public 不伺服
// JSON；mount_points.json 历来不拷：仅 Go 管线从 assets 侧读取）：
//   shell.png             模板预览图（previewUrl，落地页/首页直接 <img>）
//   og.jpg                og:image 分享卡（多页面 SEO 引用）
//   refs/                 图纸参考图目录（template.json sheets[].refs 相对引用）
//   pack/                 贴纸包切件（project_doc assets[].src 引用，
//                         2026-11-10 五套贴纸包烘焙——编辑器侧边栏货架图源）
// 【2026-11-11 死重清理】shell_white.png 出列（白膜壳仅 Go 生图管线从 assets/
// 侧读，web 零引用——public 里的 2 份共 3.85MB 纯死重；sync 保持"幂等覆盖、
// 不删多余文件"语义，存量由本批手动删除，出列防回流）。
const SERVE_FILES = [
  'shell.webp',
  // 【2026-11-15 壳图清晰度升级批】1448×1086 高清档（编辑器大屏动态选图 +
  // 导出恒用大图；1152 shell.webp 仍为缺省档，老缓存零硬依赖——404 自动回落）
  'shell-1448.webp',
  'og.jpg',
  // 2026-11-13 展示批：完整造景（scene）/ AI 平铺纸样（showcase）/
  // 编辑器导出坞真实预览（export-preview）/ 程序化纸样（print-sheet）
  'scene.webp',
  'scene-card.webp',
  'scene-960.webp',  // hero 响应式 960w 档（2026-11-13 image delivery 批）
  'showcase.webp',
  'export-preview.webp',
  'print-sheet.webp',
]
const SERVE_DIRS = ['refs', 'pack']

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
