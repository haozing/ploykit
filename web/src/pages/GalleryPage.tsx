import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { SITE_NAME_EN } from '../lib/site';
import {
  WORK_FULL_HEIGHT,
  WORK_FULL_WIDTH,
  type WorkListItem,
} from '../lib/works';

/**
 * 作品列表页 /gallery（docs/12 §1 轻配词：sticker room scene / miniature
 * sticker scene；§5.2 布局裁定：统一卡片网格 4/3/2 列，不用瀑布流——作品
 * 封面统一源图真实比例 1280×1201（site-audit-2026-11-13 P1-1：曾误用
 * aspect-video 强裁 16:9 丢 44% 画面），瀑布流的唯一优势不存在）。
 *
 * render: 'static' + Go Loader（renderx.go / cmd/render 双处注册，返回
 * { works }）：数据源 /assets/works/index.json（官方精选模式，docs/12
 * §5.6）。文件缺失/为空 → 空态（Loader 侧空数组，页面不猜数据）；Loader
 * 未接线的开发期 → 组件 props 缺省同样走空态（本模块无 mock 作品——
 * 任务红线：勿硬编码作品）。
 */
export function GalleryPage({ works }: { works?: WorkListItem[] }) {
  const list = works ?? [];

  useSEO({
    title: `Sticker Scene Gallery — Free Printable Sticker Scenes · ${SITE_NAME_EN}`,
    description:
      'Browse finished sticker room scenes made with Sticker Scene Maker: miniature rooms and sticker scenes you can open in the free editor and remix with one click.',
    canonical: '/gallery',
    ogSiteName: SITE_NAME_EN,
    ogLocale: 'en_US',
    ogImage: list[0]?.cover ?? '/templates/room_shell_B/og.jpg',
    ogImageAlt: list[0] ? `${list[0].title} — sticker scene cover` : `${SITE_NAME_EN} gallery`,
    // og:image:width/height 必须与实际产出图一致（P2）：有作品时是 1280×1201
    // 的 full.webp；空列表兜底是模板 og.jpg（1200×630）。两者不同，条件声明。
    ogImageWidth: list[0] ? WORK_FULL_WIDTH : 1200,
    ogImageHeight: list[0] ? WORK_FULL_HEIGHT : 630,
  });

  return (
    <div>
      <SiteHeader />
      <main className="mx-auto max-w-5xl px-6 py-12">
        <h1 className="mk-heading text-3xl sm:text-4xl">Sticker scene gallery</h1>
        <p className="mt-3 text-lg" style={{ color: 'var(--mk-ink-soft)' }}>
          Finished miniature sticker scenes — rooms that were arranged and
          exported with the free editor. Open any scene and keep editing it in
          your own style: one click loads the original layout, no sign-up.
        </p>

        {list.length > 0 ? (
          <ul className="mt-8 grid grid-cols-2 gap-5 sm:grid-cols-3 lg:grid-cols-4">
            {list.map((w) => (
              <li key={w.slug}>
                <a href={`/gallery/${w.slug}`} className="mk-card block h-full no-underline">
                  <div className="relative">
                    <img
                      src={w.cover}
                      alt={`${w.title} — sticker room scene by ${w.author}`}
                      width={WORK_FULL_WIDTH}
                      height={WORK_FULL_HEIGHT}
                      loading="lazy"
                      /* 2026-11-13：cover 是 1280×1201 近方形（非 16:9），
                         object-cover 会裁上下；改 object-contain + 白底，
                         整张场景完整可见（列高靠 aspect 类保持一致） */
                      className="aspect-[1280/1201] w-full bg-white object-contain"
                    />
                    <span className="mk-hover-reveal mk-btn mk-btn-primary mk-btn-sm absolute right-2 bottom-2">
                      Edit this style
                    </span>
                  </div>
                  <div className="px-3 py-2.5">
                    <p className="mk-heading truncate text-sm" style={{ color: 'var(--mk-ink)' }}>
                      {w.title}
                    </p>
                    <p className="mt-0.5 truncate text-xs" style={{ color: 'var(--mk-ink-soft)' }}>
                      by {w.author} · {w.remixCount} remixes
                    </p>
                    {w.tags.length > 0 && (
                      <div className="mt-2 flex flex-wrap gap-1.5">
                        {w.tags.slice(0, 3).map((tag) => (
                          <span key={tag} className="mk-pill">
                            {tag}
                          </span>
                        ))}
                      </div>
                    )}
                  </div>
                </a>
              </li>
            ))}
          </ul>
        ) : (
          <div
            className="mt-8 rounded-2xl border-2 border-dashed p-10 text-center"
            style={{ borderColor: 'var(--mk-accent)', background: 'var(--mk-accent-soft)' }}
          >
            {/* 2026-11-09 QA（Agent E）：去 🖼 emoji 图标——全站禁 emoji 当图标
                （tmp/home-restyle-spec.md §1 禁令），文案原句保留。 */}
            <p className="mk-heading text-xl" style={{ color: 'var(--mk-accent-deep)' }}>
              The gallery is being stocked
            </p>
            <p className="mx-auto mt-3 max-w-md text-sm" style={{ color: 'var(--mk-ink)' }}>
              Curated sticker room scenes are being arranged and exported with
              the free editor right now. In the meantime, every room template is
              open in the editor — you can make the first scene yourself.
            </p>
            <div className="mt-5 flex flex-wrap items-center justify-center gap-3">
              <a href="/templates" className="mk-btn mk-btn-primary mk-btn-sm">
                Browse Templates
              </a>
              <a href="/editor" className="mk-btn mk-btn-ghost mk-btn-sm">
                Open the Editor
              </a>
            </div>
          </div>
        )}
      </main>
      <SiteFooter />
    </div>
  );
}
