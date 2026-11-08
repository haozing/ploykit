import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { MOCK_TEMPLATES, type TemplateInfo } from '../lib/templates';
import { SITE_NAME_EN } from '../lib/site';

/**
 * 背景模板选择页（docs/09 §4.1：网格卡片，数据由 Go Loader 注入）。
 *
 * render: 'static'——SSR 禁区（rendering.md §4.3）：取数只能走 Go Loader 的
 * props 注入（集成阶段在 example/cmd/app/renderx.go 注册
 * RegisterPaths/RegisterLoader('/templates')，返回 { templates }）。
 * 组件把 templates 声明为可选 props：Loader 未接线（vite dev CSR 直开）时
 * 回落 mock 兜底，预渲染与集成后走真实数据——两种路径组件零改动。
 *
 * 2026-11-08 语言裁决（SEO 审计）：原中文面（「选择背景模板 · 叠景贴纸」）
 * 与选词文档 §6.3 冲突——/templates/{id} 是英文长尾词承接页，列表页作为
 * hub 必须同语言。本页全面英文化 + 补 ItemList JSON-LD（审计 D 项）+
 * 卡片 lazy 化（审计 G 项：规模化 LCP 预防）+ 人群化文案（P2 cozy +
 * 匿名即玩，替代原「五类图纸」供给侧规格话术）。
 */

export function TemplatePickPage({ templates }: { templates?: TemplateInfo[] }) {
  const list = templates ?? MOCK_TEMPLATES;

  // P2 审计修复：og 图不再硬编码 room_shell_B——随列表首模板动态取（Loader
  // 注入真实上架数据后自动跟随），空列表回落首页同款 og 图。
  const ogImage = list[0] ? `/templates/${list[0].id}/og.jpg` : '/templates/room_shell_B/og.jpg';

  useSEO({
    title: `Free Sticker Scene Templates — Printable 2.5D Rooms · ${SITE_NAME_EN}`,
    description:
      'Pick a free 2.5D isometric room template, fill it with drag-and-drop stickers, and print your sticker scene at home. No sign-up — new cozy themes land weekly.',
    canonical: '/templates',
    ogSiteName: SITE_NAME_EN,
    ogLocale: 'en_US',
    ogImage,
    ogImageAlt: list[0]
      ? `${list[0].name} — 2.5D sticker scene template preview`
      : `${SITE_NAME_EN} sticker scene template preview`,
    ogImageWidth: 1200,
    ogImageHeight: 630,
  });

  return (
    <div>
      <SiteHeader />
      <main className="mx-auto max-w-4xl px-6 py-16">
        <h1 className="text-4xl font-bold tracking-tight text-foreground">
          Free Sticker Scene Templates
        </h1>
        <p className="mt-3 text-lg text-muted-foreground">
          Every template is a cozy 2.5D room — two walls and a floor, already
          drawn in perspective. Pick one, drag in the included sticker packs,
          and turn it into a printable little world. Free, no sign-up.
        </p>

        <ul className="mt-10 grid gap-6 sm:grid-cols-2">
          {list.map((t) => (
            <li key={t.id}>
              <a
                href={`/templates/${t.id}`}
                className="group block overflow-hidden rounded-xl border border-border transition hover:border-primary"
              >
                <img
                  src={t.previewUrl}
                  alt={`${t.name} — 2.5D isometric room template preview`}
                  width={1152}
                  height={864}
                  className="aspect-[4/3] w-full object-cover"
                  loading="lazy"
                />
                <div className="flex items-center justify-between gap-2 px-4 py-3">
                  <span className="text-base font-semibold text-foreground">{t.name}</span>
                  <span className="flex items-center gap-2 text-sm text-muted-foreground group-hover:text-primary">
                    <span className="rounded-full border border-border px-2 py-0.5 text-xs">
                      Free
                    </span>
                    30 stickers · Open →
                  </span>
                </div>
              </a>
            </li>
          ))}
        </ul>

        {list.length === 0 && (
          <p className="mt-10 text-muted-foreground">
            No templates yet — new scenes are on the way. Check back soon.
          </p>
        )}

        {/* ItemList JSON-LD（2026-11-08 审计 D 项）：head 栅栏禁 script，
            照 HomePage 既有做法内联 body。 */}
        {list.length > 0 && (
          <script
            type="application/ld+json"
            dangerouslySetInnerHTML={{
              __html: JSON.stringify({
                '@context': 'https://schema.org',
                '@type': 'ItemList',
                itemListElement: list.map((t, i) => ({
                  '@type': 'ListItem',
                  position: i + 1,
                  url: `/templates/${t.id}`,
                  name: t.name,
                })),
              }),
            }}
          />
        )}
      </main>
      <SiteFooter />
    </div>
  );
}
