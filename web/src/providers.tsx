import { useEffect, type ReactNode } from 'react';
import { useLocation } from '@tanstack/react-router';
import { useSiteConfig, useWorkspace, type SiteConfig } from '@ploykit/hooks';
import { AppProviders as PloykitAppProviders } from '@ploykit/ui';
import { bootGA4 } from './analytics';
import { setWsWorkspace } from './ws';

/**
 * 根级 Provider 链：每个页面都要，包括公开面。
 *
 * 与 shell.tsx 分开是本文件存在的全部理由——shell 里的 AppShell/侧栏/通知
 * 铃只有登录后页面需要，但 Provider 链必须挂在 router 最外层。两者同处一个
 * 模块，打包器就只能把整个产品壳（侧栏 + 全部图标 + 通知组件）塞进首包，
 * 连落地页和登录页都要下载它们。
 */

const PAGE_TITLES: Array<[RegExp, string]> = [
  [/^\/admin\/users\/./, 'User Details · Admin Console'],
  [/^\/admin\/users/, 'Users · Admin Console'],
  [/^\/admin\/workspaces\/./, 'Workspace Details · Admin Console'],
  [/^\/admin\/workspaces/, 'Workspaces · Admin Console'],
  [/^\/admin\/orders/, 'Orders · Admin Console'],
  [/^\/admin\/plans/, 'Plans · Admin Console'],
  [/^\/admin\/webhook-deliveries/, 'Webhooks · Admin Console'],
  [/^\/admin\/audit/, 'Audit Log · Admin Console'],
  [/^\/admin\/sso/, 'SSO · Admin Console'],
  [/^\/admin\/settings/, 'System · Admin Console'],
  [/^\/admin\/overview/, 'Overview · Admin Console'],
  [/^\/admin/, 'Admin Console'],
  [/^\/account\/profile/, 'Profile · Settings'],
  [/^\/account\/security/, 'Security · Settings'],
  [/^\/account\/tokens/, 'API Tokens · Settings'],
  [/^\/account\/notifications/, 'Notifications · Settings'],
  [/^\/account/, 'Settings'],
  [/^\/settings\/workspace\/general/, 'General · Workspace Settings'],
  [/^\/settings\/workspace\/members/, 'Members · Workspace Settings'],
  [/^\/settings\/workspace\/audit/, 'Audit Log · Workspace Settings'],
  [/^\/settings\/workspace\/usage/, 'Usage · Workspace Settings'],
  [/^\/settings\/workspace\/billing/, 'Billing · Workspace Settings'],
  [/^\/settings\/workspace\/webhooks/, 'Webhooks · Workspace Settings'],
  [/^\/settings\/workspace\/schedules/, 'Schedules · Workspace Settings'],
  [/^\/settings/, 'Workspace Settings'],
  [/^\/billing\/success/, 'Payment Confirmation'],
  [/^\/app/, 'Overview · Sticker Scene Maker'],
  [/^\/dev\/realtime/, 'Realtime Connection (debug) · Sticker Scene Maker'],
  [/^\/invitations/, 'My Invitations · Sticker Scene Maker'],
  [/^\/login$/, 'Sign In · Sticker Scene Maker'],
  [/^\/register$/, 'Create Account · Sticker Scene Maker'],
  [/^\/forgot-password$/, 'Forgot Password · Sticker Scene Maker'],
  [/^\/reset-password$/, 'Set a New Password · Sticker Scene Maker'],
  [/^\/verify-email$/, 'Verify Email · Sticker Scene Maker'],
];

function DocumentTitle() {
  const { pathname } = useLocation();
  useEffect(() => {
    const hit = PAGE_TITLES.find(([re]) => re.test(pathname));
    if (hit) document.title = hit[1];
  }, [pathname]);
  return null;
}

function WsSync() {
  const { current } = useWorkspace();
  useEffect(() => {
    setWsWorkspace(current?.id ?? null);
  }, [current?.id]);
  return null;
}

/** 产品注册键在本地扩展框架的 SiteConfig 类型——框架类型不可能预知产品键。 */
type SiteConfigWithGA4 = SiteConfig & { ga4_measurement_id?: string };

/**
 * GA4 启动器：公开 /config 带回非空 ga4_measurement_id 时注入 gtag.js。
 * 挂在 Provider 链里意味着每个水合页面都会跑；零 JS 页面（hydrate:'none'）
 * 不会执行任何 effect，是统计盲区——营销四页为此已翻回默认水合。
 */
function GA4Boot() {
  const cfg = useSiteConfig();
  const id = (cfg.data as SiteConfigWithGA4 | undefined)?.ga4_measurement_id?.trim();
  useEffect(() => {
    if (id) bootGA4(id);
  }, [id]);
  return null;
}

export function AppProviders({ children }: { children: ReactNode }) {
  return (
    <PloykitAppProviders>
      <WsSync />
      {/* B-orders-7：路由级标题（TanStack 迁移后经 assembler 的 wrapInRouter
          挂在 Router 上下文之内——useLocation 依赖 router context）。 */}
      <DocumentTitle />
      <GA4Boot />
      {children}
    </PloykitAppProviders>
  );
}
