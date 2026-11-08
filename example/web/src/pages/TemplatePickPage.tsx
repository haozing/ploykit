import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { MOCK_TEMPLATES, type TemplateInfo } from '../lib/templates';

/**
 * 背景模板选择页（docs/09 §4.1：网格卡片，数据由 Go Loader 注入）。
 *
 * render: 'static'——SSR 禁区（rendering.md §4.3）：取数只能走 Go Loader 的
 * props 注入（集成阶段在 example/cmd/app/renderx.go 注册
 * RegisterPaths/RegisterLoader('/templates')，返回 { templates }）。
 * 组件把 templates 声明为可选 props：Loader 未接线（vite dev CSR 直开）时
 * 回落 mock 兜底，预渲染与集成后走真实数据——两种路径组件零改动。
 */

const SITE_NAME = '叠景贴纸';

export function TemplatePickPage({ templates }: { templates?: TemplateInfo[] }) {
  const list = templates ?? MOCK_TEMPLATES;

  // P2 审计修复：og 图不再硬编码 room_shell_B——随列表首模板动态取（Loader
  // 注入真实上架数据后自动跟随），空列表回落首页同款 og 图。
  const ogImage = list[0] ? `/templates/${list[0].id}/og.jpg` : '/templates/room_shell_B/og.jpg';

  useSEO({
    title: `选择背景模板 · ${SITE_NAME}`,
    description:
      '挑选一张 2.5D 等距房间背景模板：暖色小屋等风格化场景，选好后 AI 按五类图纸自动生成 30 张透视贴纸进入编辑器创作。',
    canonical: '/templates',
    ogSiteName: SITE_NAME,
    ogLocale: 'zh_CN',
    ogImage,
    ogImageAlt: list[0] ? `${list[0].name}模板预览图` : `${SITE_NAME} 模板预览图`,
    ogImageWidth: 1200,
    ogImageHeight: 630,
  });

  return (
    <div>
      <SiteHeader />
      <main className="mx-auto max-w-4xl px-6 py-16">
        <h1 className="text-4xl font-bold tracking-tight text-foreground">选择背景模板</h1>
      <p className="mt-3 text-lg text-muted-foreground">
        每个模板都是一个三面透视的等距房间。选定后点「立即创作」，AI
        会按五类图纸（靠立家具、墙面装饰、通用摆件、地毯）批量生成贴纸并进入编辑器。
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
                alt={`${t.name}模板的 2.5D 等距房间预览图`}
                width={1152}
                height={864}
                className="aspect-[4/3] w-full object-cover"
                loading="eager"
              />
              <div className="flex items-center justify-between px-4 py-3">
                <span className="text-base font-semibold text-foreground">{t.name}</span>
                <span className="text-sm text-muted-foreground group-hover:text-primary">
                  30 张贴纸 · 5 类图纸 · 查看 →
                </span>
              </div>
            </a>
          </li>
        ))}
      </ul>

      {list.length === 0 && (
        <p className="mt-10 text-muted-foreground">暂无已上架模板，请稍后再来。</p>
      )}
      </main>
      <SiteFooter />
    </div>
  );
}
