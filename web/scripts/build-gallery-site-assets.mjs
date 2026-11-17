#!/usr/bin/env node
/**
 * build-gallery-site-assets.mjs —— gallery 作品批的站点资产组装（2026-11-17）。
 *
 * 输入：.runtime/gallery-batch/out/<uuid>/{full.webp,card.webp,thumbs/,zip-manifest.json,meta.json}
 *       + .runtime/gallery-batch/docs/<uuid>.json（原始 ProjectDoc）
 *       + .runtime/gallery-batch/curation.json（策展表）
 * 输出：web/public/assets/works/<slug>/  ×15（full/card/thumbs/project_doc/index/manifest）
 *       web/public/assets/works/index.json（官方 2 件 + 新 15 件，新件按策展 order 前置）
 *
 * 字段契约（cmd/internal/worksindex + web/src/lib/works.ts，与既有官方作品逐字段对齐）：
 *   列表 Item：{slug,title,author,tags,remixCount,cover,templateId?}
 *   详情：{slug,title,author,tags,remixCount,derivedFrom,projectDocUrl,remixTemplateId,
 *          fullImage,productImage?,stickers[],print{boardWidthsMm}}
 *   stickers[].index = 场景 items 顺序 1 起（thumbs/NN.png 同号）；label 用导出
 *   manifest 的 label（与模板 assets[] 同源，导入坞已核对）；重复 assetId 复用首编号。
 *
 * project_doc.json = 渲染用合并后 doc（background+assets+scene，已做 recycleBin
 * 归一 + .png→.webp src 迁移）——?doc= 本地库和 remix 通道都吃完整货架。
 *
 * 纪律：只写 web/public/assets/works/ 下的新增目录与 index.json；既有两官方目录只读。
 */
import { existsSync, mkdirSync, readFileSync, writeFileSync, cpSync, readdirSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(SCRIPT_DIR, '..', '..');
const BATCH = path.join(REPO, '.runtime', 'gallery-batch');
const WORKS = path.join(REPO, 'web', 'public', 'assets', 'works');

const curation = JSON.parse(readFileSync(path.join(BATCH, 'curation.json'), 'utf8'));
const officialIndex = JSON.parse(readFileSync(path.join(WORKS, 'index.json'), 'utf8'));

const officialSlugs = new Set(officialIndex.works.map((w) => w.slug));
if (officialSlugs.size !== officialIndex.works.length) throw new Error('官方 index 有重复 slug');
const seen = new Set(officialSlugs);

const AUTHOR = 'Sticker Scene Maker Team';
const listItems = [];   // 总 index.json（官方保序在前？——不：策展 order 的新作品前置，官方殿后保既有 URL 权重）
const details = [];

for (const docId of readdirSync(path.join(BATCH, 'out'))) {
  const cur = curation.works[docId];
  if (!cur) throw new Error(`策展表缺条目: ${docId}`);
  const { slug, title, tags } = cur;
  if (seen.has(slug)) throw new Error(`slug 冲突: ${slug}`);
  seen.add(slug);

  const outDir = path.join(BATCH, 'out', docId);
  const meta = JSON.parse(readFileSync(path.join(outDir, 'meta.json'), 'utf8'));
  if (meta.error) throw new Error(`${docId} 渲染有 error，拒绝上架`);
  const manifest = JSON.parse(readFileSync(path.join(outDir, 'zip-manifest.json'), 'utf8'));

  // 原始 doc + 渲染归一（recycleBin/{entries:[]} + .png→.webp）——与渲染管线同规则重放
  const raw = JSON.parse(readFileSync(path.join(BATCH, 'docs', `${docId}.json`), 'utf8'));
  if (raw.scene?.scene) raw.scene.scene.recycleBin = { entries: [] };
  let tplDir = '';
  const src0 = (raw.assets || [])[0]?.src || '';
  const m = src0.match(/templates\/([^/]+)\//);
  if (m) {
    tplDir = m[1];
    for (const a of raw.assets) {
      if (a.src?.startsWith('/templates/') && a.src.endsWith('.png')) a.src = a.src.slice(0, -4) + '.webp';
    }
  } else {
    const sid = raw.scene?.scene?.id || '';
    tplDir = sid.startsWith('sc_tpl_') ? sid.slice(7) : (sid.startsWith('sc_nativity') ? 'room_shell_nativity' : null);
    if (!tplDir) throw new Error(`无法判模板: ${docId}`);
    const tpl = JSON.parse(readFileSync(path.join(REPO, 'assets', 'templates', tplDir, 'project.template.json'), 'utf8'));
    for (const a of tpl.assets) {
      if (a.src?.startsWith('/templates/') && a.src.endsWith('.png')) a.src = a.src.slice(0, -4) + '.webp';
    }
    raw.background = tpl.background;
    raw.assetsBase = tpl.assetsBase;
    raw.assets = tpl.assets;
  }

  // stickers：场景 items 序 1 起；label 优先导出 manifest（同件级真源），缺失回退 assets[]
  const labelById = new Set();
  const assetLabel = new Map((raw.assets || []).map((a) => [a.id, a.label || a.id]));
  const manifestLabels = new Map((manifest.stickers || []).map((s) => [s.assetId, s.label]));
  const stickers = [];
  const used = new Map(); // assetId → 首个 index（重复件复用同一 thumb）
  let idx = 0;
  for (const it of raw.scene.scene.items) {
    idx++;
    let thumbIdx = used.get(it.assetId);
    if (thumbIdx === undefined) { thumbIdx = idx; used.set(it.assetId, idx); }
    stickers.push({
      index: idx,
      label: manifestLabels.get(it.assetId) || assetLabel.get(it.assetId) || it.assetId,
      thumb: `/assets/works/${slug}/thumbs/${String(thumbIdx).padStart(2, '0')}.png`,
      renderMode: it.renderMode,
    });
  }

  // 落目录
  const dest = path.join(WORKS, slug);
  if (existsSync(dest)) throw new Error(`目标目录已存在（防覆盖）: ${slug}`);
  mkdirSync(path.join(dest, 'thumbs'), { recursive: true });
  cpSync(path.join(outDir, 'full.webp'), path.join(dest, 'full.webp'));
  cpSync(path.join(outDir, 'card.webp'), path.join(dest, 'card.webp'));
  for (const f of readdirSync(path.join(outDir, 'thumbs'))) {
    cpSync(path.join(outDir, 'thumbs', f), path.join(dest, 'thumbs', f));
  }
  writeFileSync(path.join(dest, 'project_doc.json'), JSON.stringify(raw));
  writeFileSync(path.join(dest, 'manifest.json'), JSON.stringify(manifest));

  const detail = {
    slug,
    title,
    author: AUTHOR,
    tags,
    remixCount: 0,
    derivedFrom: null,
    projectDocUrl: `/assets/works/${slug}/project_doc.json`,
    remixTemplateId: tplDir,
    fullImage: `/assets/works/${slug}/full.webp`,
    stickers,
    print: { boardWidthsMm: [300, 420, 500, 600] },
    cover: `/assets/works/${slug}/card.webp`,
  };
  details.push(detail);
  // 详情契约文件（worksindex.Get 读 <slug>/index.json；缺它 prerender 404）
  writeFileSync(path.join(dest, 'index.json'), JSON.stringify(detail, null, 2) + '\n');
  listItems.push({
    slug,
    title,
    author: AUTHOR,
    tags,
    remixCount: 0,
    cover: `/assets/works/${slug}/card.webp`,
    templateId: tplDir,
  });
}

if (details.length !== 15) throw new Error(`预期 15 件，实得 ${details.length}`);

// 总 index：新作品按策展 order 前置，官方 2 件殿后（既有详情 URL 不动）
const bySlug = new Map(listItems.map((w) => [w.slug, w]));
const ordered = curation.order.map((s) => {
  const w = bySlug.get(s);
  if (!w) throw new Error(`order 里的 slug 没有对应作品: ${s}`);
  return w;
});
for (const w of officialIndex.works) ordered.push(w);

const finalIndex = {
  works: ordered,
};
// 官方条目含 projectDocUrl/servedFrom 等列表态字段——保留原样，新条目按列表契约精简
writeFileSync(path.join(WORKS, 'index.json'), JSON.stringify(finalIndex, null, 2) + '\n');
console.log(`index.json: ${ordered.length} 条（新 ${ordered.length - officialIndex.works.length} + 官方 ${officialIndex.works.length}）`);
for (const d of details) console.log(`  + ${d.slug} (${d.stickers.length} stickers, ${d.remixTemplateId})`);
