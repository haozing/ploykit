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
  { to: '/', label: 'Home' },
  { to: '/pricing', label: 'Pricing' },
  { to: '/docs', label: 'Docs' },
  { to: '/about', label: 'About' },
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
    title: 'Docs · MyProduct',
    description: 'Quick start, workspace management, tasks, and notifications in MyProduct.',
    canonical: '/docs',
    ogSiteName: 'MyProduct',
    ogLocale: 'en_US',
    ogImage: CONTENT_OG_IMAGE,
    ogImageAlt: 'MyProduct product preview',
    ogImageWidth: 1200,
    ogImageHeight: 630,
  });
  return (
    <div>
      <SiteHeader />
      <main className={SHELL}>
      <PageTitle>Docs</PageTitle>
      <p className="mt-3 text-lg text-muted-foreground">
        From creating your first workspace to team collaboration, organized by topic.
      </p>
      <Section title="Quick start">
        <ol className="list-decimal space-y-2 pl-5">
          <li>
            Create an account on the <a href="/register" className="text-primary hover:underline">sign-up page</a>{' '}
            (or sign in with a third-party provider).
          </li>
          <li>A first workspace is created for you automatically; you can add more at any time.</li>
          <li>Invite teammates: open "Workspace → Members" and invite by email or share a join code.</li>
          <li>Create tasks in the workspace, assign owners, and set priorities and due dates.</li>
        </ol>
      </Section>
      <Section title="Workspaces and permissions">
        <p>
          Each workspace has its own member list and roles. Roles decide what you can see:
          members have read access, admins can invite people and change settings, and owners
          can also transfer the workspace.
        </p>
        <p>
          Access is controlled by fine-grained permission keys, so the sidebar only shows the
          entries your current role allows — an item you cannot see is not hidden, you simply
          do not have the permission.
        </p>
      </Section>
      <Section title="Notifications">
        <p>
          Notifications are delivered in-app and by email, and each type can be toggled
          separately. Without SMTP configured, the email channel falls back to logging only
          (dev-environment behavior) and starts delivering as soon as SMTP is set up.
        </p>
      </Section>
      <Section title="Data export and deletion">
        <p>
          You can export your account and workspace data from "Settings → Profile". Deleting
          your account clears sessions and personal data; shared content in workspaces is
          handled according to workspace ownership.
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
    title: 'About · MyProduct',
    description: 'What MyProduct is, who it is for, and how to reach us.',
    canonical: '/about',
    ogSiteName: 'MyProduct',
    ogLocale: 'en_US',
    ogImage: CONTENT_OG_IMAGE,
    ogImageAlt: 'MyProduct product preview',
    ogImageWidth: 1200,
    ogImageHeight: 630,
  });
  return (
    <div>
      <SiteHeader />
      <main className={SHELL}>
      <PageTitle>About MyProduct</PageTitle>
      <p className="mt-3 text-lg text-muted-foreground">
        Task management and team collaboration in one place.
      </p>
      <Section title="What we are building">
        <p>
          Small teams rarely struggle from a lack of tools — they struggle from tools being
          scattered: tasks live in one place, discussions in another, and each person's
          progress stays in their own head. MyProduct brings it all together — workspaces,
          tasks, members, and notifications in a single interface, so you stop shuttling
          context across a dozen browser tabs.
        </p>
      </Section>
      <Section title="Design principles">
        <p>
          <strong className="text-foreground">Less, but clear, by default.</strong>{' '}
          If one sentence explains it, we do not build a wizard; the sidebar only shows what
          you are allowed to use.
        </p>
        <p>
          <strong className="text-foreground">Your data stays in your workspace.</strong>{' '}
          Workspaces are isolated from each other, and access is controlled by both roles
          and fine-grained permission keys.
        </p>
        <p>
          <strong className="text-foreground">Fast.</strong>{' '}
          Public pages (home, pricing, docs, blog) ship with zero JavaScript — content is
          just content.
        </p>
      </Section>
      <Section title="Contact us">
        <p>
          For product questions, partnerships, or anything that feels off, reach us in your
          workspace after you{' '}
          <a href="/register" className="text-primary hover:underline">sign up</a>, or email
          hello@example.com.
        </p>
      </Section>
      <SiteFooter />
      </main>
    </div>
  );
}
