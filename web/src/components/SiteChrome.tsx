import { SITE_NAME_EN, SITE_NAV_TOP, SITE_NAV_FOOTER } from '../lib/site';

/**
 * 营销面（英文页）公共站头/站脚（docs/12 §1 转化漏斗 + 任务 G）。
 *
 * render: 'static' 同步渲染——零 hook、零客户端状态，全部真 <a href>：
 * 预渲染 HTML 里直接可用，不依赖水合后的路由（HomePage 原注释同款判据）。
 * ploykit 壳的 AppShell（shell.tsx）是登录后产品壳，与营销面无关——营销页
 * 从未挂过公共站头，本组件是它们的第一个。
 *
 * 样式只用 site.css 的 mk- 类 + Tailwind 原子类；不触碰 ploykit 既有 token。
 *
 * 2026-11-09 墨线化演进（「贴纸手账」母题，tmp/home-restyle-spec.md §6）：
 * - 品牌位 🏠 emoji → 自绘墨线小屋 inline SVG（一笔画涂鸦感，aria-hidden）。
 *   不 import home/doodles.tsx——那是首页专用，站头站脚要被全站营销页复用，
 *   图标就地内联保持零依赖；橙色只做小点缀（门 + 星点），不引入新色相。
 * - 字标交还 mk-heading 默认墨色（Baloo 800），弃原 accent-deep 覆写。
 * - 底色 --mk-paper；border-2 走 var(--mk-line)，token 升级后自动变墨线。
 * - nav hover 手绘感：橙色虚线下划线（Tailwind 任意属性，纯 CSS、零 JS）。
 * - 站脚收边保持 border-t-2 墨线（克制：墨线是手账页的主分隔语言，
 *   虚线裁切母题在首页由 SVG CutLine 组件专属（site.css 虚线双轨定规：
 *   盒框=CSS border-dashed、裁切线=SVG）；布局与链接数据不动。
 * - 2026-11-09 QA 集成修复（Agent E）：390px 视口下 nav 整行伸出右缘 31px、
 *   品牌字标被挤压成多行折行（全站页面横向溢出）。修法是最小布局韧性改动、
 *   不动视觉方向：容器 flex-wrap + 行距 gap-y-2，品牌 whitespace-nowrap 防拆行，
 *   nav 加 ml-auto（换行后仍靠右）+ flex-wrap（更窄视口按钮可换行）；
 *   桌面单行放得下时 flex-wrap 不触发，视觉零变化。
 * - 2026-11-09 首页精雕轮（tmp/home-polish-spec.md §C + 全局裁决 3/7）：
 *   ① nav 链接触区 inline-flex items-center py-2（text-sm 行高 + 上下 8px
 *   ≈36px+ 热区，逼近 WCAG 2.5.5 的 44px 建议下限，误触率下降）；
 *   ② nav hover 语言收敛到 site.css 的 .mk-nav-link（虚线下划线 + offset +
 *   hover/focus-visible 态全部封装在类内，组件侧删掉任意值组——hover 语言
 *   单一真相源，六页一致）；③ HouseMark 笔重 2.2→2（对齐 doodles.tsx 的
 *   偶数笔重体系：2px 标准墨线 / 3px 强调笔，站头图标与首页插画同谱）；
 *   ④ 页脚保持实线下划线——chrome 静区刻意降一级，见 SiteFooter 注释。
 *   ★ 影响面：本组件被全站营销页共享（站头站脚是它们的第一公共 chrome），
 *   以上改动即 About/Docs/Play 等六页同步受益（触区 + 焦点/hover 可达性
 *   均为 a11y 升级），QA 六页回归兜底（spec 全局裁决第 7 条）。
 */

/** 品牌小屋图标：墨线一笔画 + 橙门/橙星点缀（≤24px，SSR 纯静态 SVG）。 */
function HouseMark() {
  return (
    <svg width="22" height="22" viewBox="0 0 24 24" fill="none" aria-hidden="true" className="shrink-0">
      {/* 屋顶：一条带弧度的曲线（手绘抖动感），圆头连接 */}
      {/* 2026-11-09 精雕轮：笔重 2.2→2，对齐全站偶数笔重体系（2px 标准墨线 / 3px 强调笔，见 doodles.tsx 定规） */}
      <path
        d="M3.1 12.3 C6 9.9 9 6.8 12 3.9 C15 6.8 18 9.9 20.9 12.3"
        stroke="var(--mk-ink)"
        strokeWidth="2"
        strokeLinecap="round"
      />
      {/* 墙体 + 地板：第二笔，底边微微下弓，笔触之间留出涂鸦式的叠压 */}
      <path
        d="M5 10.9 L4.9 19.2 C9.6 19.7 14.4 19.7 19.1 19.2 L19 10.9"
        stroke="var(--mk-ink)"
        strokeWidth="2"
        strokeLinecap="round"
      />
      {/* 门：拱形门橙填充 + 墨描边（唯一点睛色之一） */}
      <path
        d="M10.2 19.2 L10.3 15.5 C10.3 14.6 11 14 12 14 C13 14 13.7 14.6 13.7 15.5 L13.8 19.2 Z"
        fill="var(--mk-accent)"
        stroke="var(--mk-ink)"
        strokeWidth="1.6"
        strokeLinejoin="round"
      />
      {/* 星点：屋顶右上一颗小橙星，与门呼应 */}
      <path
        d="M19.4 4.3 L19.4 6.9 M18.1 5.6 L20.7 5.6"
        stroke="var(--mk-accent)"
        strokeWidth="1.6"
        strokeLinecap="round"
      />
    </svg>
  );
}

/** 顶部薄站头：品牌字标 + 三个词簇入口 + 编辑器转化口。 */
export function SiteHeader() {
  return (
    <header className="border-b-2 border-[var(--mk-line)] bg-[var(--mk-paper)]">
      <div className="mx-auto flex max-w-5xl flex-wrap items-center justify-between gap-x-4 gap-y-2 px-6 py-3">
        <a href="/" className="mk-heading text-lg no-underline flex items-center gap-1.5 whitespace-nowrap">
          <HouseMark />
          {SITE_NAME_EN}
        </a>
        <nav aria-label="Site" className="ml-auto flex flex-wrap items-center justify-end gap-4">
          {SITE_NAV_TOP.map((l) => (
            // 2026-11-09 精雕轮：触区 inline-flex items-center py-2（≈36px+，误触率下降）；
            // hover/focus-visible 虚线语言移交 .mk-nav-link（site.css 单一真相源，
            // 已含 hover + focus-visible 态）。保留 no-underline 作 site.css 未合入前的
            // 兜底外观；其属 Tailwind utilities 层，mk-nav-link 无层规则在级联中必胜，
            // 合入后即完全接管 text-decoration，两者不冲突。
            <a
              key={l.to}
              href={l.to}
              className="mk-heading text-sm no-underline mk-nav-link inline-flex items-center py-2"
              style={{ color: 'var(--mk-ink)' }}
            >
              {l.label}
            </a>
          ))}
          <a href="/editor" className="mk-btn mk-btn-primary mk-btn-sm">
            Open Editor
          </a>
        </nav>
      </div>
    </header>
  );
}

/** 站脚：全站导航兜底（About/Docs/Privacy/Terms 只在这里）+ 版权。 */
export function SiteFooter() {
  return (
    <footer className="mt-16 border-t-2 border-[var(--mk-line)] pt-6 pb-10">
      {/* 2026-11-09 精雕轮：页脚链接刻意「降一级」——保持实线下划线（hover:underline），
          不升级为 nav 侧的 .mk-nav-link 虚线橙语言。层级意图：站头 nav 是转化动线
          （橙虚线 = 「可玩」的邀请态），页脚是法律/兜底导航（实线 = 沉默的索引），
          chrome 内部用 hover 语言分级表达主次，避免页脚与站头抢视觉权重。
          触区同理不加强化——页脚是静区，靠 gap-x-5 的呼吸间距即可。 */}
      <nav
        aria-label="Footer"
        className="mx-auto flex max-w-5xl flex-wrap items-center gap-x-5 gap-y-2 px-6"
      >
        {SITE_NAV_FOOTER.map((l) => (
          <a
            key={l.to}
            href={l.to}
            className="text-sm no-underline hover:underline"
            style={{ color: 'var(--mk-ink-soft)' }}
          >
            {l.label}
          </a>
        ))}
      </nav>
      <p className="mx-auto mt-4 max-w-5xl px-6 text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
        © 2026 {SITE_NAME_EN}. All rights reserved.
      </p>
    </footer>
  );
}
