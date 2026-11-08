import { useSEO } from '@ploykit/hooks';
import { SiteHeader } from '../components/SiteChrome';

/**
 * 静态内容页：文档、关于。
 *
 * （docs/12 落地轮：定价页迁往 pages/PricingPage.tsx 英文全节重写；本文件
 * 只保留 Docs/About 两页原样。）
 *
 * 页面保持 `render: 'static'`（构建期预渲染，SEO 首字节不依赖浏览器），但
 * 2026-10-27 GA4 全站统计批撤掉了原先的 `hydrate: 'none'`——页面本身仍是
 * 纯声明式内容，唯一新增的客户端行为是 providers.tsx 的 GA4Boot 注入
 * gtag.js（管理台 ga4_measurement_id 配置后生效）。这是刻意取舍：全站
 * 统计的价值 > 每页各省一份共享入口 JS。
 *
 * 通用判据不变（与 docs/rendering.md §2.1 一致）：关掉 JavaScript 打开这
 * 一页，用户该做的事还能做完 ⇒ 就该是 `hydrate: 'none'`。本页组是判据的
 * 已知例外——"该做的事"里现在包含了"被统计"。
 */

const SHELL = 'mx-auto max-w-3xl px-6 py-16';

/**
 * 内容页 og:image（P2 审计修复补齐）：三页此前没有 og:image，社交分享卡无图。
 * 暂用首页同款 1200×630 模板预览图；等各页专属分享图出图后替换各自路径即可。
 */
const CONTENT_OG_IMAGE = '/templates/room_shell_B/og.jpg';

/** 内容页的跨页导航。三者互为入口，否则用户到了 /pricing 就出不去。 */
const SITE_NAV = [
  { to: '/', label: '首页' },
  { to: '/pricing', label: '定价' },
  { to: '/docs', label: '文档' },
  { to: '/about', label: '关于' },
];

function PageTitle({ children }: { children: React.ReactNode }) {
  return <h1 className="text-4xl font-bold tracking-tight text-foreground">{children}</h1>;
}

/** 内容页页脚：全站导航 + 版权。渲染成真 <a href>（零 JS 页面靠它导航）。 */
function SiteFooter() {
  return (
    <footer className="mt-16 border-t border-border pt-6 text-sm text-muted-foreground">
      <nav className="flex flex-wrap items-center gap-x-5 gap-y-2">
        {SITE_NAV.map((l) => (
          <a key={l.to} href={l.to} className="hover:text-foreground hover:underline">
            {l.label}
          </a>
        ))}
      </nav>
      <p className="mt-4">© 2026 MyProduct. All rights reserved.</p>
    </footer>
  );
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="mt-10">
      <h2 className="text-xl font-semibold text-foreground">{title}</h2>
      <div className="mt-3 space-y-3 text-base leading-7 text-muted-foreground">{children}</div>
    </section>
  );
}

/** /docs —— 文档入口页。纯静态，零 JS。 */
export function Docs() {
  useSEO({
    title: '文档 · MyProduct',
    description: 'MyProduct 的快速上手、工作区管理、任务与通知指南。',
    canonical: '/docs',
    ogSiteName: 'MyProduct',
    ogLocale: 'zh_CN',
    ogImage: CONTENT_OG_IMAGE,
    ogImageAlt: 'MyProduct 产品预览图',
    ogImageWidth: 1200,
    ogImageHeight: 630,
  });
  return (
    <div>
      <SiteHeader />
      <main className={SHELL}>
      <PageTitle>文档</PageTitle>
      <p className="mt-3 text-lg text-muted-foreground">
        从创建工作区到团队协作，按主题查阅。
      </p>
      <Section title="快速开始">
        <ol className="list-decimal space-y-2 pl-5">
          <li>
            在 <a href="/register" className="text-primary hover:underline">注册页</a>{' '}
            创建账号（或使用第三方登录）。
          </li>
          <li>第一个工作区会自动创建，你也可以再建更多。</li>
          <li>邀请成员：进入「工作区 → 成员」，用邮箱邀请或分享加入码。</li>
          <li>在工作区里创建任务、指派负责人、设定优先级与截止日期。</li>
        </ol>
      </Section>
      <Section title="工作区与权限">
        <p>
          每个工作区有独立成员列表与角色。角色决定能看见哪些设置项：成员只能查看，
          管理员可以邀请与修改配置，所有者还可以转让工作区。
        </p>
        <p>
          权限按细粒度权限键控制，侧栏只显示你当前角色可用的入口——看不到的项不是
          被隐藏，是你确实没有权限。
        </p>
      </Section>
      <Section title="通知">
        <p>
          通知分站内与邮件两个通道，可按类型单独开关。邮件通道未配置 SMTP 时降级为
          仅记录日志（开发环境行为），配置后立即生效。
        </p>
      </Section>
      <Section title="数据导出与删除">
        <p>
          账号与工作区数据可在「设置 → 个人资料」导出。删除账号会清空会话与个人数据，
          工作区内的共享内容按所有权归属处理。
        </p>
      </Section>
      <SiteFooter />
      </main>
    </div>
  );
}

/** /about —— 关于页。纯静态，零 JS。 */
export function About() {
  useSEO({
    title: '关于 · MyProduct',
    description: 'MyProduct 是什么、为谁而做，以及联系方式。',
    canonical: '/about',
    ogSiteName: 'MyProduct',
    ogLocale: 'zh_CN',
    ogImage: CONTENT_OG_IMAGE,
    ogImageAlt: 'MyProduct 产品预览图',
    ogImageWidth: 1200,
    ogImageHeight: 630,
  });
  return (
    <div>
      <SiteHeader />
      <main className={SHELL}>
      <PageTitle>关于 MyProduct</PageTitle>
      <p className="mt-3 text-lg text-muted-foreground">
        一站式任务管理与团队协作工具。
      </p>
      <Section title="我们在做什么">
        <p>
          小团队的麻烦很少是"没有工具"，而是工具太分散：任务在一处、讨论在另一处、
          每个人的进度只有自己知道。MyProduct 把这些收在一处——工作区、任务、成员与
          通知同在一个界面里，不需要在十几个标签页之间搬运上下文。
        </p>
      </Section>
      <Section title="设计原则">
        <p>
          <strong className="text-foreground">默认少而清楚。</strong>{' '}
          能用一行说明的事不做成向导；侧栏只显示你有权限用的东西。
        </p>
        <p>
          <strong className="text-foreground">数据留在你的工作区。</strong>{' '}
          每个工作区的数据互相隔离，权限按角色与细粒度权限键双重控制。
        </p>
        <p>
          <strong className="text-foreground">快。</strong>{' '}
          公开页面（首页、定价、文档、博客）以零 JavaScript 交付，纯内容就是纯内容。
        </p>
      </Section>
      <Section title="联系我们">
        <p>
          产品问题、合作、或想告诉我们哪里不顺：
          <a href="/register" className="text-primary hover:underline"> 注册后在工作区内联系</a>
          ，也可以发邮件到 hello@example.com。
        </p>
      </Section>
      <SiteFooter />
      </main>
    </div>
  );
}
