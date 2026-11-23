import { useState } from 'react';
import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { SITE_NAME_EN } from '../lib/site';
import {
  absoluteUrl,
  paperPrintLabel,
  remixEditorUrl,
  WORK_FULL_HEIGHT,
  WORK_FULL_WIDTH,
  WORK_PRODUCT_HEIGHT,
  WORK_PRODUCT_WIDTH,
  type WorkDetail,
} from '../lib/works';
import { jsonLd } from '../lib/jsonld';

/**
 * 作品详情页 /gallery/:id（docs/12 §5.1 样板间位 + §5.3 内容清单）。
 *
 * render: 'static' + Go Loader（Paths 枚举 slug 进 sitemap/预渲染；未知
 * slug → renderx.ErrPageNotFound → 诚实 404，UnknownPathNotFound 兜底）。
 * 组件 props 缺省/显式 null（Loader 未接线或查无此行）→ 「场景不存在」
 * 空态（TemplateLandingPage 同款软 404 防线；本模块无 mock 作品，undefined
 * 与 null 同样处理）。
 *
 * remix 链路（docs/12 §5.4 匿名分叉）：主 CTA「🎨 Edit this style」→
 * remixEditorUrl(work.projectDocUrl, work.remixTemplateId)——2026-11-10 全站
 * id 化三级判定：显式 remixTemplateId（数据侧声明的模板基底，静态精选形的
 * 正规通道）→ `/editor?template=<id>`（编辑器从 /api/v1/templates/<id>/
 * project_doc 加载贴近作品基调的素材包）；generations 形 projectDocUrl →
 * `/editor?task=<taskId>`（既有进度通道，终态热切换，谱系 origin 由编辑器
 * 自动保留）；两者皆无 → 降级 `/editor` 直开 demo（works.ts remixEditorUrl
 * 头注有完整裁决）。
 *
 * SEO（docs/12 §3）：body 内联 JSON-LD ImageObject + BreadcrumbList（head
 * 栅栏禁 script，TemplateLandingPage 同款做法）。
 */

const BOARD_WIDTHS_DEFAULT = [300, 420, 500, 600];

/** 作品导语 → meta description：优先首句整句（≤ max+30，SERP 不见半句），
 *  否则 158 字符按词边界截断；空值返回 null（调用方回落标题+作者模板句）。 */
function metaFromDescription(text: string | undefined, max = 158): string | null {
  if (!text) return null;
  const flat = text.trim().replace(/\s+/g, ' ');
  const first = /^[^.!?]+[.!?]/.exec(flat)?.[0];
  if (first && first.length <= max + 30) return first;
  if (flat.length <= max) return flat;
  const cut = flat.slice(0, max);
  const at = cut.lastIndexOf(' ');
  return `${(at > 40 ? cut.slice(0, at) : cut).replace(/[.,;:—–-]+$/, '')}…`;
}

/** 详情 JSON-LD：ImageObject（成品）+ BreadcrumbList（首页→列表→本页）。
 *  schema.org 要求 contentUrl/thumbnail/item 为绝对可达 URL（相对路径不合
 *  规范，site-audit-2026-11-13 P1-2）——统一走 works.ts absoluteUrl。
 *  顶层 width/height/encodingFormat 语义上描述 contentUrl 指向的成品大图
 *  （full.webp 1280×1201 WebP）；刀线成品图（product.png 900×695）以嵌套
 *  ImageObject 挂在 schema.org 的 thumbnail 属性上，尺寸/格式随图声明，
 *  缺省回退主图同值。 */
function WorkJsonLd({ work }: { work: WorkDetail }) {
  const thumb = work.productImage ?? work.fullImage;
  const isProduct = !!work.productImage;
  const data = {
    '@context': 'https://schema.org',
    '@graph': [
      {
        '@type': 'ImageObject',
        name: `${work.title} · ${SITE_NAME_EN} sticker scene`,
        description: work.description ??
          `A finished 2.5D sticker room scene by ${work.author}, openable and editable in the free ${SITE_NAME_EN} editor.`,
        contentUrl: absoluteUrl(work.fullImage),
        thumbnailUrl: absoluteUrl(thumb),
        thumbnail: {
          '@type': 'ImageObject',
          url: absoluteUrl(thumb),
          width: isProduct ? WORK_PRODUCT_WIDTH : WORK_FULL_WIDTH,
          height: isProduct ? WORK_PRODUCT_HEIGHT : WORK_FULL_HEIGHT,
          encodingFormat: isProduct ? 'image/png' : 'image/webp',
        },
        width: WORK_FULL_WIDTH,
        height: WORK_FULL_HEIGHT,
        encodingFormat: 'image/webp',
        inLanguage: 'en',
      },
      {
        '@type': 'BreadcrumbList',
        itemListElement: [
          { '@type': 'ListItem', position: 1, name: 'Home', item: absoluteUrl('/') },
          { '@type': 'ListItem', position: 2, name: 'Gallery', item: absoluteUrl('/gallery') },
          {
            '@type': 'ListItem',
            position: 3,
            name: work.title,
            item: absoluteUrl(`/gallery/${work.slug}`),
          },
        ],
      },
    ],
  };
  return (
    <script
      type="application/ld+json"
      dangerouslySetInnerHTML={{ __html: jsonLd(data) }}
    />
  );
}

export function GalleryDetailPage({ work }: { work?: WorkDetail | null }) {
  // 成品/套图视图切换（水合后的客户端增强；SSR 渲染默认成品视图）。
  const [view, setView] = useState<'scene' | 'sheet'>('scene');

  const seoReady = !!work;
  useSEO({
    title: seoReady
      ? `${work.title} — Printable Sticker Scene by ${work.author} · ${SITE_NAME_EN}`
      : `Scene not found · ${SITE_NAME_EN}`,
    description: seoReady
      ? // 有 description 用每页唯一导语（2026-11-23 SEO 内容批），缺省回落模板句
        metaFromDescription(work.description) ??
        `${work.title}: a finished miniature sticker scene by ${work.author}. Open it in the free editor and edit this style with one click — no sign-up.`
      : 'This sticker scene does not exist or is no longer published.',
    canonical: seoReady ? `/gallery/${work.slug}` : '/gallery',
    ogSiteName: SITE_NAME_EN,
    ogLocale: 'en_US',
    ogImage: seoReady ? work.fullImage : '/templates/room_shell_B/og.jpg',
    ogImageAlt: seoReady ? `${work.title} — finished sticker scene` : `${SITE_NAME_EN} gallery`,
    // og:image:width/height 与实际产出图一致（P2）：有作品时是 1280×1201 的
    // full.webp；空态兜底是模板 og.jpg（1200×630）。两者不同，条件声明。
    ogImageWidth: seoReady ? WORK_FULL_WIDTH : 1200,
    ogImageHeight: seoReady ? WORK_FULL_HEIGHT : 630,
  });

  // 空态：Loader 显式 null（下架/查无此行）或未接线。早退必须在全部 hooks
  // 之后（rules of hooks）。
  if (!work) {
    return (
      <div>
        <SiteHeader />
        <main className="mx-auto max-w-3xl px-6 py-16">
          <h1 className="mk-heading text-3xl">Scene not found</h1>
          <p className="mt-4 text-lg" style={{ color: 'var(--mk-ink-soft)' }}>
            This sticker scene does not exist or is no longer published. Browse
            the gallery for scenes you can edit.
          </p>
          <a href="/gallery" className="mk-btn mk-btn-ghost mt-6">
            ← Back to gallery
          </a>
        </main>
        <SiteFooter />
      </div>
    );
  }

  const decals = work.stickers.filter((s) => s.renderMode === 'decal');
  const solids = work.stickers.filter((s) => s.renderMode !== 'decal');
  const boardWidths = work.print?.boardWidthsMm?.length
    ? work.print.boardWidthsMm
    : BOARD_WIDTHS_DEFAULT;
  const sheetImage = work.productImage;
  // nativity 族额外挂手工教程内链（三件 nativity 作品 tags 均含 Nativity）
  const isNativity = work.tags.some((t) => t.toLowerCase() === 'nativity');

  return (
    <div>
      <SiteHeader />
      <main className="mx-auto max-w-5xl px-6 py-10">
        <p className="text-sm">
          <a
            href="/gallery"
            className="no-underline hover:underline"
            style={{ color: 'var(--mk-ink-soft)' }}
          >
            ← All scenes
          </a>
        </p>

        {/* 标题 + 署名行 + 谱系行（§5.3：署名/谱系） */}
        <h1 className="mk-heading mt-2 text-3xl sm:text-4xl">{work.title}</h1>
        <p className="mt-2 text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
          Scene by <strong style={{ color: 'var(--mk-ink)' }}>{work.author}</strong>
          {' · '}
          {work.remixCount} remixes
          {work.derivedFrom ? (
            <>
              {' · '}
              {/* remix 谱系（Scratch 惯例：Remixed from 反链 + 署名） */}
              <a href={`/gallery/${work.derivedFrom}`} className="hover:underline">
                Remixed from an earlier scene
              </a>
            </>
          ) : (
            ' · Original scene'
          )}
        </p>
        {work.tags.length > 0 && (
          <div className="mt-3 flex flex-wrap gap-1.5">
            {work.tags.map((tag) => (
              <span key={tag} className="mk-pill">
                {tag}
              </span>
            ))}
          </div>
        )}

        {/* 作品导语（2026-11-23 SEO 内容批）：每页唯一的正文首段，15 个
            gallery 详情页此前只有 350 词左右的模板化版面，这是主要加深位；
            缺 description 的旧数据不渲染本段（零破坏）。 */}
        {work.description && (
          <p className="mt-4 max-w-3xl text-lg leading-8" style={{ color: 'var(--mk-ink)' }}>
            {work.description}
          </p>
        )}

        {/* 主/次 CTA（remix 链路：id 化入口，works.ts remixEditorUrl 裁决） */}
        <div className="mt-5 flex flex-wrap items-center gap-3">
          <a
            href={remixEditorUrl(work.projectDocUrl, work.remixTemplateId)}
            className="mk-btn mk-btn-primary"
          >
            Edit this style          </a>
          {/* 下载素材包：占位（发布/打包管线 V1.1 开放前不可下载，如实标注） */}
          <span
            className="mk-btn mk-btn-ghost"
            aria-disabled="true"
            title="Asset-pack downloads open together with public publishing"
          >
            Download asset pack — coming soon
          </span>
        </div>
        <p className="mt-2 text-xs" style={{ color: 'var(--mk-ink-soft)' }}>
          “Edit this style” opens this room in the editor with the same sticker
          pack — arrange your own version, then export your own print pack.
        </p>

        {/* 成品大图 + 成品/套图视图切换（有 productImage 才出现切换）。
            2026-11-13 修复（用户报「gallery 图片展示有问题」）：原实现固定
            aspect-[1280/1201] + object-cover——切到 Die-cut sheet（900×1100
            竖图）时被强裁掉 44% 且左右留白错位；两图比例本就不同，改为
            按当前视图给 width/height + object-contain（保真不裁切）。 */}
        <figure className="mk-soft mt-8 rounded-3xl p-4">
          <img
            key={view}
            src={view === 'sheet' && sheetImage ? sheetImage : work.fullImage}
            alt={
              view === 'sheet' && sheetImage
                ? `${work.title} — die-cut sticker sheet view: the room backdrop above, stickers with dashed cut lines below`
                : `${work.title} — finished sticker scene, full view`
            }
            width={view === 'sheet' && sheetImage ? WORK_PRODUCT_WIDTH : WORK_FULL_WIDTH}
            height={view === 'sheet' && sheetImage ? WORK_PRODUCT_HEIGHT : WORK_FULL_HEIGHT}
            loading="eager"
            className="mx-auto h-auto w-full max-w-full rounded-2xl border-2 border-white object-contain"
          />
          {sheetImage && (
            <div
              className="mt-3 flex items-center justify-center gap-2"
              role="group"
              aria-label="Scene view"
            >
              <button
                type="button"
                aria-pressed={view === 'scene'}
                onClick={() => setView('scene')}
                className={
                  'mk-btn mk-btn-sm ' + (view === 'scene' ? 'mk-btn-primary' : 'mk-btn-ghost')
                }
              >
                Finished scene
              </button>
              <button
                type="button"
                aria-pressed={view === 'sheet'}
                onClick={() => setView('sheet')}
                className={
                  'mk-btn mk-btn-sm ' + (view === 'sheet' ? 'mk-btn-primary' : 'mk-btn-ghost')
                }
              >
                Die-cut sheet
              </button>
            </div>
          )}
          <figcaption className="mt-2 text-center text-xs" style={{ color: 'var(--mk-ink-soft)' }}>
            {view === 'sheet' && sheetImage
              ? 'Die-cut sheet — room backdrop above, stickers with transparent margins and dashed cut lines below.'
              : 'Full scene render — exactly what the editor canvas shows.'}
          </figcaption>
        </figure>

        {/* 尺寸与打印信息卡（读 manifest：板宽档 / 打印路线语义 / 白边档 / 工厂 PDF）。
            P2-2（site-audit-2026-11-13）：原板宽四列表格每格逐字同文（thin
            content）——改成两句说明（板宽档位一句 + 贴纸张数随比例一句），
            数据照读 manifest（档位数动态进文案，无表）。 */}
        <section className="mk-card mt-8 p-5" aria-label="Sizes and printing">
          <h2 className="mk-heading text-lg">Sizes &amp; printing</h2>
          <p className="mt-3 text-sm leading-6" style={{ color: 'var(--mk-ink)' }}>
            The full scene prints at any of the standard board widths —{' '}
            {boardWidths.map((mm) => `${mm} mm`).join(', ')} — so you can pick
            the size that fits your wall or shelf.
          </p>
          <p className="mt-2 text-sm leading-6" style={{ color: 'var(--mk-ink-soft)' }}>
            Sticker sheets scale with the board width you choose: pick a wider
            board and every sticker comes out proportionally larger.
          </p>
          <ul className="mt-3 space-y-1 text-sm" style={{ color: 'var(--mk-ink)' }}>
            <li>
              <strong>Print route:</strong>{' '}
              {/* works.ts paperPrintLabel 的 default 分支会兜底成 "Print at home
                  on A4"——manifest 未声明路线时不该指名纸张，页面侧先拦住未声明
                  的情形给中性表述；已声明路线仍走 works.ts 的语义文案。 */}
              {work.print?.paperPrintRoute
                ? paperPrintLabel(work.print.paperPrintRoute)
                : 'Print at home — export pages are sized for typical home printing'}
            </li>
            <li>
              <strong>Die-cut margin:</strong>{' '}
              {/* 2026-11-13：导出边改透明留白 + 浅灰虚线（弃奶油/白边），
                  文案同步；whiteEdgeMm 仍为历史 manifest 字段，有值就照实显示 */}
              {work.print?.whiteEdgeMm != null
                ? `${work.print.whiteEdgeMm} mm transparent margin`
                : 'transparent margin, light-gray dashed cut line'}
            </li>
            <li>
              <strong>Factory die-cut PDF:</strong>{' '}
              {work.print?.factoryPdf
                ? 'included in the asset pack (CutContour spot color)'
                : 'not included for this scene'}
            </li>
          </ul>
        </section>

        {/* 素材墙（manifest.stickers[] 逐件 thumbs；decal 件单列说明） */}
        {work.stickers.length > 0 && (
          <section className="mt-8" aria-label="Stickers in this scene">
            <h2 className="mk-heading text-lg">
              Stickers in this scene ({work.stickers.length})
            </h2>
            <ul className="mt-4 grid grid-cols-3 gap-4 sm:grid-cols-5 lg:grid-cols-6">
              {solids.map((s) => (
                <li key={s.index} className="mk-card flex flex-col items-center p-3">
                  <img
                    src={s.thumb}
                    alt={s.label ?? `Sticker ${s.index}`}
                    width={256}
                    height={256}
                    loading="lazy"
                    className="h-20 w-20 object-contain"
                  />
                  <span
                    className="mt-2 text-center text-xs leading-4"
                    style={{ color: 'var(--mk-ink)' }}
                  >
                    {s.label ?? `#${s.index}`}
                  </span>
                </li>
              ))}
            </ul>
            {decals.length > 0 && (
              <p className="mt-3 text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
                Plus {decals.length} flat rug/backdrop piece
                {decals.length > 1 ? 's' : ''} ({decals.map((d) => d.label ?? `#${d.index}`).join(', ')})
                — printed with the backdrop, not cut out separately.
              </p>
            )}
          </section>
        )}

        {/* 公开声明 + 举报占位（§5.5 社区自律；公开上传开放前如实占位） */}
        <section className="mk-card mt-8 p-5 text-sm" aria-label="About this scene">
          <h2 className="mk-heading text-lg">About publishing</h2>
          <p className="mt-2" style={{ color: 'var(--mk-ink)' }}>
            This scene was arranged by the credited author with the free editor;
            sticker artwork is AI-designed by {SITE_NAME_EN}. Scenes are shared
            for personal, non-commercial play. Public publishing (with review)
            and reporting open in a future update — until then every scene here
            is hand-picked by the team.
          </p>
        </section>

        {/* 内链闭环（2026-11-23 SEO 内容批）：gallery 详情此前只有 remix 谱系
            与编辑器 CTA，是站内唯一不给模板/教程导权的页面。三条上下文锚：
            同款模板落地页 / 打印教程 / nativity 手工教程（仅 nativity 族）。 */}
        <section className="mt-8" aria-label="Related pages">
          <h2 className="mk-heading text-lg">Make your own version</h2>
          <ul className="mt-3 space-y-2 text-sm leading-6" style={{ color: 'var(--mk-ink)' }}>
            {work.remixTemplateId && (
              <li>
                This room is built on the{' '}
                <a
                  href={`/templates/${work.remixTemplateId}`}
                  className="font-semibold underline underline-offset-4 hover:opacity-90"
                  style={{ color: 'var(--mk-accent)' }}
                >
                  printable sticker template
                </a>{' '}
                — open it in the editor, arrange your own scene, or print it as it is.
              </li>
            )}
            <li>
              Printing at home for the first time?{' '}
              <a
                href="/blog/how-to-make-your-own-stickers"
                className="font-semibold underline underline-offset-4 hover:opacity-90"
                style={{ color: 'var(--mk-accent)' }}
              >
                The sticker-making guide
              </a>{' '}
              covers paper choice, print settings and the four ways to cut.
            </li>
            {isNativity && (
              <li>
                Making a Christmas craft with kids?{' '}
                <a
                  href="/blog/popsicle-stick-nativity-scene"
                  className="font-semibold underline underline-offset-4 hover:opacity-90"
                  style={{ color: 'var(--mk-accent)' }}
                >
                  The popsicle-stick nativity guide
                </a>{' '}
                turns a printed sheet into a standing manger scene.
              </li>
            )}
            <li>
              <a
                href="/gallery"
                className="font-semibold underline underline-offset-4 hover:opacity-90"
                style={{ color: 'var(--mk-accent)' }}
              >
                Browse all sticker scenes
              </a>
              , or{' '}
              <a
                href="/templates"
                className="font-semibold underline underline-offset-4 hover:opacity-90"
                style={{ color: 'var(--mk-accent)' }}
              >
                browse every printable template
              </a>
              .
            </li>
          </ul>
        </section>

        <WorkJsonLd work={work} />
      </main>
      <SiteFooter />
    </div>
  );
}
