import { routeTable, type RouteSpec } from '@ploykit/runtime/routes';
import { tanstackAssembler, createPropsLoader } from '@ploykit/runtime/router-tanstack';
import { lazyPage } from '@ploykit/runtime';
import { NotFoundPage } from './pages/NotFoundPage';
import { BlogPost } from './pages/BlogPost';
import { BlogIndex } from './pages/BlogIndex';
import { About, Docs } from './pages/StaticPages';
import { PricingPage } from './pages/PricingPage';
import { HomePage } from './pages/HomePage';
import { TemplatePickPage } from './pages/TemplatePickPage';
import { TemplateLandingPage } from './pages/TemplateLandingPage';
import { GalleryPage } from './pages/GalleryPage';
import { GalleryDetailPage } from './pages/GalleryDetailPage';
import { OnlinePage } from './pages/OnlinePage';
import { PrivacyPage } from './pages/PrivacyPage';
import { TermsPage } from './pages/TermsPage';
import { AppProviders } from './providers';

/**
 * 路由表的单一真源（工厂）。
 *
 * 为什么是工厂而不是一个常量：`/login` 与 `/register` 需要在两个入口上取不同的
 * 形状，而这是构建约束，不是偏好——
 *
 *   - **服务端入口**（entry-server → esbuild → QuickJS 沙箱）必须**同步导入**
 *     这两个页面组件，并把路由标成 `render: 'static'`。沙箱同步调用
 *     renderToString，从不 pump promise；写成懒加载，产物是 Suspense 占位符
 *     `<!--$!-->`，等于空页面（构建期断言 A2′ 会拦；A2 只看空输出，看不见它）。
 *   - **客户端入口**（entry-client → Vite）必须**懒加载**它们，否则它们连同
 *     zod/react-hook-form 一起进入首包，让每条无关路由（尤其博客页）都替它们
 *     付字节。
 *
 * 两条入口本来就是两个独立 bundle，所以这个差异可以成立。用工厂而不是两份
 * 路由表，是为了让剩下 36 条路由只有一处声明——两份表的漂移是必然事故，参数
 * 化把它变成构造上不可能。
 */
export interface AuthRouteSpecs {
  /** `/login` 的完整规格：服务端传同步组件 + render:'static'，客户端传懒组件。 */
  login: RouteSpec
  /** `/register` 的完整规格，同上。 */
  register: RouteSpec
}

/**
 * 两条 auth 路由的 pageId 锚点（`displayName` 属性，不是函数名）。
 *
 * 为什么不能靠函数名：本文件的 `RegisterPage` 与 @ploykit/ui 导出的同名函数
 * 会一起进 SSR bundle，esbuild 会把其中一个改名（实测 `RegisterPage2`），
 * pageId 随之从 `register-page` 漂成 `register-page2`——而**服务端**产出的
 * pageId 会写进 props 脚本的 `data-page-id`，客户端懒页面却仍按
 * `lazyPage('RegisterPage')` 推导，两侧对不上，水合兜底静默失效。
 * `displayName` 是属性赋值，压缩器不改它；锚点常量化在此处，两个入口共用
 * 同一份定义，想漂移都没有第二个地方可改。
 */
const AUTH_PAGE_NAMES = { login: 'Login', register: 'RegisterPage' } as const;

function withStableName(name: string, spec: RouteSpec): RouteSpec {
  const c = spec.component as typeof spec.component & { displayName?: string };
  if (!c.displayName) c.displayName = name;
  return spec;
}

/**
 * 路由真源。
 *
 * 加载策略按「谁需要这段代码」划分：
 *
 * 1. 首包（本文件同步导入）：工具站首页（'/'）、模板两页与博客页——它们是
 *    render: 'static'，必须在 SSR 沙箱里同步可用（见第 3 条）。首页/模板页
 *    均为声明式内容 + <a href> 跳转，水合只为客户端增强（模板页「立即创作」
 *    的 POST 按钮，BlogPost 同款模式）。
 * 2. 懒加载（lazyPage）：其余全部页面。按条线成组——公开面（登录/注册/找回/
 *    重置/验证）、/app 区、账户+工作区设置区、平台管理台。组内页面互相跳转
 *    极频繁（侧栏就是为此设计的），逐页拆只会让每次点击多一次往返；而注册页
 *    单独成块，因为只有它背着 zod 全量。
 * 3. 静态渲染页（`render: 'static'`，必须同步导入）：renderx 在 SSR 沙箱里
 *    同步调用 renderToString，不会等待动态 import 的 promise，懒加载的
 *    static 页会渲染出挂起占位符（构建期断言 A2′ 会拦下来）。
 */

const AppGroup = lazyPage('AppPage', () =>
  import('./routes-app').then((m) => ({ default: m.AppPage })),
);
const Invitations = lazyPage('InvitationsPage', () =>
  import('./routes-app').then((m) => ({ default: m.InvitationsPage })),
);
const BillingSuccess = lazyPage('BillingSuccessRoute', () =>
  import('./routes-app').then((m) => ({ default: m.BillingSuccessRoute })),
);

const ForgotPassword = lazyPage('ForgotPasswordPage', () =>
  import('./routes-auth-misc').then((m) => ({ default: m.ForgotPassword })),
);
const ResetPassword = lazyPage('ResetPasswordPage', () =>
  import('./routes-auth-misc').then((m) => ({ default: m.ResetPassword })),
);
const VerifyEmail = lazyPage('VerifyEmailPage', () =>
  import('./routes-auth-misc').then((m) => ({ default: m.VerifyEmail })),
);

const SettingsGroup = {
  Account: lazyPage('AccountProfile', () =>
    import('./routes-settings').then((m) => ({ default: m.AccountProfile })),
  ),
  AccountSecurity: lazyPage('AccountSecurity', () =>
    import('./routes-settings').then((m) => ({ default: m.AccountSecurity })),
  ),
  AccountTokens: lazyPage('AccountTokens', () =>
    import('./routes-settings').then((m) => ({ default: m.AccountTokens })),
  ),
  AccountNotifications: lazyPage('AccountNotifications', () =>
    import('./routes-settings').then((m) => ({ default: m.AccountNotifications })),
  ),
  WorkspaceGeneral: lazyPage('WorkspaceGeneral', () =>
    import('./routes-settings').then((m) => ({ default: m.WorkspaceGeneral })),
  ),
  WorkspaceMembers: lazyPage('WorkspaceMembers', () =>
    import('./routes-settings').then((m) => ({ default: m.WorkspaceMembers })),
  ),
  WorkspaceRoles: lazyPage('WorkspaceRoles', () =>
    import('./routes-settings').then((m) => ({ default: m.WorkspaceRoles })),
  ),
  WorkspaceAudit: lazyPage('WorkspaceAudit', () =>
    import('./routes-settings').then((m) => ({ default: m.WorkspaceAudit })),
  ),
  WorkspaceUsage: lazyPage('WorkspaceUsage', () =>
    import('./routes-settings').then((m) => ({ default: m.WorkspaceUsage })),
  ),
  WorkspaceBilling: lazyPage('WorkspaceBilling', () =>
    import('./routes-settings').then((m) => ({ default: m.WorkspaceBilling })),
  ),
  WorkspaceWebhooks: lazyPage('WorkspaceWebhooks', () =>
    import('./routes-settings').then((m) => ({ default: m.WorkspaceWebhooks })),
  ),
  WorkspaceSchedules: lazyPage('WorkspaceSchedules', () =>
    import('./routes-settings').then((m) => ({ default: m.WorkspaceSchedules })),
  ),
};

const AdminGroup = {
  Index: lazyPage('AdminIndex', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminIndex })),
  ),
  Overview: lazyPage('AdminOverview', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminOverview })),
  ),
  Users: lazyPage('AdminUsers', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminUsers })),
  ),
  UserDetail: lazyPage('AdminUserDetail', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminUserDetail })),
  ),
  Workspaces: lazyPage('AdminWorkspaces', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminWorkspaces })),
  ),
  WorkspaceDetail: lazyPage('AdminWorkspaceDetail', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminWorkspaceDetail })),
  ),
  Orders: lazyPage('AdminOrders', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminOrders })),
  ),
  Plans: lazyPage('AdminPlans', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminPlans })),
  ),
  WebhookDeliveries: lazyPage('AdminWebhookDeliveries', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminWebhookDeliveries })),
  ),
  Audit: lazyPage('AdminAudit', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminAudit })),
  ),
  SSO: lazyPage('AdminSSO', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminSSO })),
  ),
  Settings: lazyPage('AdminSettings', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminSettings })),
  ),
  ThemeReview: lazyPage('AdminThemeReview', () =>
    import('./routes-admin').then((m) => ({ default: m.AdminThemes })),
  ),
};

const AccountIndex = lazyPage('AccountIndex', () =>
  import('./routes-settings').then((m) => ({ default: m.AccountIndex })),
);
const SettingsIndex = lazyPage('SettingsIndex', () =>
  import('./routes-settings').then((m) => ({ default: m.SettingsIndex })),
);

const Realtime = lazyPage('RealtimeRoute', () =>
  import('./routes-app').then((m) => ({ default: m.RealtimeRoute })),
);

// 编辑器（docs/09 §4.1）：Canvas2D 重交互页，纯 CSR 不参与 SSR，lazy 成独立
// chunk（编辑器核心 + constraints 引擎只让进编辑器的人下载）。
const Editor = lazyPage('EditorPage', () =>
  import('./pages/EditorPage').then((m) => ({ default: m.EditorPage })),
);

// 兜底：未知路径 → 真 404 页（2026-11-23）。此前是 `<Navigate to="/" replace />`
// ——未知 URL 硬载时 Go 侧给 404 + CSR 壳，客户端却跳回首页：用户看不到 404 页，
// URL 也被改写成 '/'。同步实现——它渲染在任何页面之前，走懒加载只会让 404 多等
// 一次网络往返（HTTP 状态码仍由 Go 侧 mux 兜底给出）。
function CatchAll() {
  return <NotFoundPage />;
}

/** 路由级渲染错误兜底（框架 v0.35.0 `defaultErrorComponent`）：此前 TanStack
 *  默认组件是英文调试风的 "Something went wrong! Show Error"（2026-11-23 报障的
 *  一半原因）。无依赖的内联样式，错误页不引入额外 chunk；恢复/回首页都给出口。 */
function RouteError({ error, reset }: { error: unknown; reset: () => void }) {
  return (
    <div className="mx-auto max-w-3xl px-6 py-16">
      <h1 className="mk-heading text-3xl">This page failed to render</h1>
      <p className="mt-3 text-lg" style={{ color: 'var(--mk-ink-soft)' }}>
        Something went wrong on our side. You can try loading the page again,
        or head back to the homepage.
      </p>
      <div className="mt-6 flex flex-wrap gap-3">
        <button type="button" className="mk-btn mk-btn-primary" onClick={reset}>
          Try again
        </button>
        <a href="/" className="mk-btn mk-btn-ghost">
          Back to home
        </a>
      </div>
      {error instanceof Error && error.message ? (
        <p className="mt-4 text-xs" style={{ color: 'var(--mk-ink-soft)' }}>
          {error.message}
        </p>
      ) : null}
    </div>
  );
}

export function buildRouteTable(auth: AuthRouteSpecs) {
  return routeTable(
  {
    // 工具站首页（docs/12 §2 全节落地）：hero/卖点/三步/精选区/FAQ/CTA。
    // 有 Loader（Go 注入 { templates, works }，精选区数据源；works 缺失时
    // 组件降级「Coming soon」占位）→ Makefile warm 清单必须含 '/'。
    // GA4 全站统计（2026-10-27）放弃零 JS：信标是浏览器侧 JS，不水合就没有
    // 统计。判据取舍记档见 pages/StaticPages.tsx 顶部注释。
    '/': { component: HomePage, render: 'static' },
    // 模板选择页 / 模板落地页（docs/09 §4.1）：static + Go Loader 注入
    // （Loader 返回 { templates } / { template }，未知 id → 诚实 404）。
    // 落地页是参数化 static 路径：renderx 启动对账要求配套 RegisterPaths，
    // 缺失会在启动/prerender 时大声失败（rendering.md §4.1）。
    '/templates': { component: TemplatePickPage, render: 'static' },
    '/templates/:id': { component: TemplateLandingPage, render: 'static' },
    // 作品 gallery 两页（docs/12 §5）：列表 + 详情，克隆 '/templates' 模式
    // （Loader 读 /assets/works 静态精选目录；未知 slug → 诚实 404）。
    // 详情主 CTA 是 remix 链路：works.ts remixEditorUrl(projectDocUrl, remixTemplateId)
    // 三级换算（显式 remixTemplateId → /editor?template=<id>；generations 形 →
    // /editor?task=<taskId>；其余降级 /editor 直开），编辑器零改码。
    '/gallery': { component: GalleryPage, render: 'static' },
    '/gallery/:id': { component: GalleryDetailPage, render: 'static' },
    // 独立工具 landing page（docs/12 §1：sticker maker online 词簇头）。
    '/online': { component: OnlinePage, render: 'static' },
    // 编辑器：重交互 Canvas2D，纯 CSR + 独立 chunk（不参与 SSR/预渲染）。
    '/editor': { component: Editor },
    // 内容面：纯声明式页面，原本零 JS（hydrate: 'none'）；GA4 全站统计批
    // （2026-10-27）翻回默认水合——预渲染不变，只是不再跳过水合。
    // pricing/docs/12 §7.2（免费真卡 + Coming soon 占位）；privacy/terms
    // （docs/12 §7.1 清单）为英文营销面的法务页。
    '/pricing': { component: PricingPage, render: 'static' },
    '/privacy': { component: PrivacyPage, render: 'static' },
    '/terms': { component: TermsPage, render: 'static' },
    '/docs': { component: Docs, render: 'static' },
    '/about': { component: About, render: 'static' },
    // 有 Loader → 运行期缓存渲染（数据决定型）；「收藏」按钮需要水合，保持
    // 同步导入（static 页不能在沙箱里等 promise）。
    '/blog/:slug': { component: BlogPost, render: 'static' },
    // 博客索引（SEO 工单 1 前置依赖）：此前 /blog 不存在，全站 0 内链指向
    // 博客——教程文落地必补的可达性路由。static + Go Loader（blog.ListSummaries
    // 投影，renderx.go / cmd/render 双侧注册），组件同为同步导入（static 页
    // 不能懒加载，见文件头第 3 条）。
    '/blog': { component: BlogIndex, render: 'static' },

    // 公开面：登录与注册预渲染（见上方 import 处的取舍说明）；其余低频公开页
    // 各自成块。
    '/login': withStableName(AUTH_PAGE_NAMES.login, auth.login),
    '/register': withStableName(AUTH_PAGE_NAMES.register, auth.register),
    '/forgot-password': { component: ForgotPassword },
    '/reset-password': { component: ResetPassword },
    '/verify-email': { component: VerifyEmail },

    // 登录后：按功能区懒加载（见文件头注释）。
    '/app': { component: AppGroup },
    '/dev/realtime': { component: Realtime },
    '/invitations': { component: Invitations },
    '/billing/success': { component: BillingSuccess },

    '/account': { component: AccountIndex },
    '/account/profile': { component: SettingsGroup.Account },
    '/account/security': { component: SettingsGroup.AccountSecurity },
    '/account/tokens': { component: SettingsGroup.AccountTokens },
    '/account/notifications': { component: SettingsGroup.AccountNotifications },

    '/settings': { component: SettingsIndex },
    '/settings/workspace/general': { component: SettingsGroup.WorkspaceGeneral },
    '/settings/workspace/members': { component: SettingsGroup.WorkspaceMembers },
    '/settings/workspace/roles': { component: SettingsGroup.WorkspaceRoles },
    '/settings/workspace/audit': { component: SettingsGroup.WorkspaceAudit },
    '/settings/workspace/usage': { component: SettingsGroup.WorkspaceUsage },
    '/settings/workspace/billing': { component: SettingsGroup.WorkspaceBilling },
    '/settings/workspace/webhooks': { component: SettingsGroup.WorkspaceWebhooks },
    '/settings/workspace/schedules': { component: SettingsGroup.WorkspaceSchedules },

    '/admin': { component: AdminGroup.Index },
    '/admin/overview': { component: AdminGroup.Overview },
    '/admin/users': { component: AdminGroup.Users },
    '/admin/users/:id': { component: AdminGroup.UserDetail },
    '/admin/workspaces': { component: AdminGroup.Workspaces },
    '/admin/workspaces/:id': { component: AdminGroup.WorkspaceDetail },
    '/admin/orders': { component: AdminGroup.Orders },
    '/admin/plans': { component: AdminGroup.Plans },
    '/admin/webhook-deliveries': { component: AdminGroup.WebhookDeliveries },
    '/admin/audit': { component: AdminGroup.Audit },
    '/admin/sso': { component: AdminGroup.SSO },
    '/admin/settings': { component: AdminGroup.Settings },
    // 自定义主题审核面（internal/theme Phase 2/3 契约）：产品域 admin 端点
    // /api/v1/admin/themes*，与框架 /api/admin/* 互不相干；沿用 AdminGroup
    // 同一 chunk + RequirePlatformAdmin 门（见 routes-admin.tsx）。
    '/admin/themes': { component: AdminGroup.ThemeReview },

    '/*': { component: CatchAll }, // 兜底回首页（'/*' 过 Go 投影校验）
  },
  tanstackAssembler({
    // Product 全局 Provider 组合（含 useLocation 的 DocumentTitle）必须活在
    // router context 之内：TanStack 的 RouterProvider 由 assembler 在渲染期
    // 挂载，产品侧拿不到它的外层，所以经 InnerWrap 从内侧包。SSR 沙箱与水合
    // 首帧都走这条路径（PloykitProvider 的 auth 拉取在 useEffect 里，同步渲染
    // 不触发网络；Toaster 渲染空壳 section）。
    wrapInRouter: (children) => <AppProviders>{children}</AppProviders>,
    // props-on-navigation（2026-11-23）：SPA 导航到 Loader 页（首页/模板/
    // gallery/blog）时向 GET /__renderx/props 取 props——此前导航目标拿不到
    // props（首页回落单条 mock 模板，刷新才恢复）。首屏仍走 SSR props 脚本，
    // 水合字节不变；服务端半边见 cmd/app/renderx.go 同批挂载。
    loadProps: createPropsLoader(),
    // TanStack 路由级默认错误 UI（英文调试风）换成产品错误页；见 RouteError。
    defaultErrorComponent: RouteError,
  }),
);
}
