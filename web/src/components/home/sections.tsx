import type { ReactNode } from 'react';
import { CutLine, DoodleArrow, RoundBadge, Sparkle, Squiggle, TapeStrip } from './doodles';
import { sceneCardUrl, type TemplateInfo } from '../../lib/templates';
import type { WorkListItem } from '../../lib/works';

/**
 * 首页非 Hero 各节（tmp/home-restyle-spec.md §6，2026-11-09「贴纸手账」改造）。
 *
 * 纯展示组件：零 hook、零客户端 JS（render:'static' 禁区，rendering.md §4.3），
 * 交互只有 <a href>。数据与文案由 HomePage 传入（SELLING_POINTS/STEPS/FAQ 与
 * JSON-LD 同源，留在页面文件里），本文件只管视觉。装饰涂鸦一律来自
 * home/doodles.tsx（Agent D，spec §3.2 契约，自带 aria-hidden）；本文件新增的
 * 微文案只有装饰徽章短词（"Free" / 数字），无正文改写。
 *
 * 各节处方（spec §6）：
 * - 卖点区：三卡 mk-card + 顶部 TapeStrip 胶带；emoji 图标退役为自绘墨线
 *   inline SVG（下方 InkIcon，一笔画风格）；卡片旋转 -1/0/+1deg 防均质三栏。
 * - 步骤区：数字圆 → RoundBadge 数字贴纸（序号语义仍由 <ol> 提供）；步骤间
 *   DoodleArrow 只在 sm+ 三栏横排时出现。
 * - 精选区：mk-paper-dots 点阵纸面；模板卡 = mk-sticker 模切白框 + 姓名条 +
 *   Free 圆徽章压角（mk-rot-r2）；作品卡同语言——hover 显现按钮原走
 *   .mk-hover-reveal（依赖 a.mk-card 祖先选择器），卡改贴纸语言后用 Tailwind
 *   group-hover 等价实现（纯 CSS，行为不变）；works 空数据降级 = 「空白贴纸
 *   纸」隐喻：虚线框 + CutLine 自绘剪刀裁切线，文案保持原句（含 Coming soon）。
 * - FAQ：details/summary 结构一字不动；墨线卡与橙色 + 由 .mk-faq CSS 演进
 *   自动获得，标记侧零改动。
 * - CTA 收底：CutLine 分隔 + RoundBadge("Free")/Sparkle 点缀，文案不动。
 *
 * 2026-11-09 精雕轮增量（tmp/home-polish-spec.md §E）：间距三级阶梯、精选区
 * 空槽占位、卡密度与旋转补课、FAQ/CTA 母题、md 断点与触屏可达性。
 *
 * 【过渡语言三语分级（定规，2026-11-09）】全页过渡分三级、不得混用升级：
 * 1. CutLine 裁切线 = 最高级，**永久配额仅两处**——hero 底 + CTA 顶，
 *    首尾书挡闭合；后续任何页面不得追加第三道 CutLine。
 * 2. 章间过渡 = 点阵纹理缝（mk-paper-dots 区块边界自然成缝）承担。
 * 3. 簇内过渡 = 短呼吸间距（间距三级阶梯：簇内 64 / 章间 96 / 终点 112）。
 */

/** 卖点图标种类（spec §6：剪刀 / 房间 / 工厂，与原 emoji ✂🖼🏭 一一对应）。 */
export type SellingIcon = 'scissors' | 'room' | 'factory';

export interface SellingPoint {
  icon: SellingIcon;
  title: string;
  desc: string;
}

export interface Step {
  n: string;
  title: string;
  desc: string;
}

export interface FaqItem {
  q: string;
  a: string;
}

/** 自绘墨线小图标（一笔画风格；stroke 走 currentColor，SSR 纯静态 SVG）。 */
const ICON_SHAPES: Record<SellingIcon, ReactNode> = {
  // 剪刀：双柄环 + 交叉刀刃 + 铆点（对应 "Print at Home"）
  scissors: (
    <>
      <circle cx="5.5" cy="6.5" r="2.5" />
      <circle cx="5.5" cy="17.5" r="2.5" />
      <path d="M7.7 8.3 L20 16.9" />
      <path d="M7.7 15.7 L20 7.1" />
      <circle cx="13.2" cy="12" r="1" fill="currentColor" stroke="none" />
    </>
  ),
  // 2.5D 房间：等距六边形轮廓 + 两面墙顶交线 + 立角（对应 "Full Backdrop"）
  room: (
    <>
      <path d="M12 3 L3 8 V16 L12 21 L21 16 V8 Z" />
      <path d="M3 8 L12 13 L21 8" />
      <path d="M12 13 V21" />
    </>
  ),
  // 工厂：锯齿屋顶 + 烟囱 + 一缕烟（对应 "Factory Die-Cut"）
  factory: (
    <>
      <path d="M4 20 V11 L8.5 13.5 V11 L13 13.5 V11 L17.5 13.5 V6.5 H20 V20" />
      <path d="M3 20 H21" />
      <circle cx="18.2" cy="3.9" r="1.2" />
    </>
  ),
};

/** 卖点卡墨线图标（40px；aria-hidden，语义由相邻标题承载）。 */
function InkIcon({ kind }: { kind: SellingIcon }) {
  return (
    <svg
      viewBox="0 0 24 24"
      width={40}
      height={40}
      fill="none"
      stroke="currentColor"
      strokeWidth={2}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      style={{ color: 'var(--mk-ink)' }}
    >
      {ICON_SHAPES[kind]}
    </svg>
  );
}

/** §2.2 卖点区：From Screen to Real Stickers（文案原文由 HomePage 传入）。 */
export function SellingPointsSection({ points }: { points: SellingPoint[] }) {
  // 旋转抖动 -1.5 / 0 / +1.5deg（mk-rot-l1 / 无 / mk-rot-r1）：三栏非均质。
  const rots = ['mk-rot-l1', '', 'mk-rot-r1'];
  const tapeAngles = [-6, 5, -5];
  return (
    // 间距三级阶梯（2026-11-09 精雕轮）：hero 尾 pb-12（HomePage 侧）→ 本章
    // pt-12 = 章间 96；本章 pb-10 + 步骤章 pt-6 = 簇内 64（卖点/步骤是一个簇）。
    <section className="mx-auto max-w-5xl px-6 pt-12 pb-10" aria-labelledby="selling-points">
      <h2 id="selling-points" className="mk-heading text-2xl sm:text-3xl">
        From Screen to Real Stickers
      </h2>
      <p className="mt-3 text-base" style={{ color: 'var(--mk-ink-soft)' }}>
        Every other sticker maker stops at a download. This one follows through
        to paper: home printing, full backdrops, or factory die-cut — your call.
      </p>
      {/* 密度（2026-11-09 精雕轮）：gap-5→gap-6、卡 p-5→p-6；断点改 md——
          sm 双栏下三卡挤成两行不等高，768 起才是稳的三栏。 */}
      <div className="mt-6 grid gap-6 md:grid-cols-3">
        {points.map((p, i) => (
          <div key={p.title} className={`relative ${rots[i % 3] ?? ''}`}>
            {/* 胶带压卡顶：包一层定位 span——TapeStrip 自带 rotate 内联样式，
                居中用负 margin（translate-x 会与其内联 transform 互相覆盖）。 */}
            <span className="absolute -top-2.5 left-1/2 z-10 ml-[-36px]">
              <TapeStrip angle={tapeAngles[i % 3] ?? -4} />
            </span>
            <div className="mk-card h-full p-6">
              <InkIcon kind={p.icon} />
              <h3 className="mk-heading mt-2 text-lg">{p.title}</h3>
              <p className="mt-3 text-sm leading-7" style={{ color: 'var(--mk-ink)' }}>
                {p.desc}
              </p>
            </div>
          </div>
        ))}
      </div>
    </section>
  );
}

/** §2.3 How it works：Pick → Place → Print（文案原文由 HomePage 传入）。 */
export function StepsSection({ steps }: { steps: Step[] }) {
  const badgeAngles = [-5, 3, -3];
  // 旋转补课（2026-11-09 精雕轮）：步骤卡与卖点卡同语言错落 -1.5/0/+1.5deg。
  const cardRots = ['mk-rot-l1', '', 'mk-rot-r1'];
  return (
    // 间距三级阶梯（2026-11-09 精雕轮）：卖点 pb-10 + 本章 pt-6 = 簇内 64；
    // 本章 pb-12 + 精选 pt-12 = 章间 96。
    <section className="mx-auto max-w-5xl px-6 pt-6 pb-12" aria-labelledby="how-it-works">
      <h2 id="how-it-works" className="mk-heading text-2xl sm:text-3xl">
        Pick · Place · Print
      </h2>
      <div className="relative mt-6">
        <ol className="grid gap-6 md:grid-cols-3">
          {steps.map((s, i) => (
            <li key={s.n} className={`mk-card p-6 ${cardRots[i % 3] ?? ''}`}>
              {/* 数字贴纸徽章（RoundBadge 自带 aria-hidden；序号语义由 <ol> 提供）。 */}
              <RoundBadge text={s.n} angle={badgeAngles[i % 3] ?? -6} />
              <h3 className="mk-heading mt-3 text-lg">{s.title}</h3>
              <p className="mt-3 text-sm leading-7" style={{ color: 'var(--mk-ink)' }}>
                {s.desc}
              </p>
            </li>
          ))}
        </ol>
        {/* 步骤间手绘箭头：改 md+ 才出现（2026-11-09——断点随网格改 md，sm 双栏
            没有第三栏，箭头悬空）；pointer-events-none 不挡点击，绝对定位落在
            栏间空隙（轻微压卡是有意的贴纸拼贴感）。left 取「栏界 - 半个箭头宽」：
            gap-6 = 24px、w-12 = 48px ⇒ 33.333%/66.667% - 24px，箭头中心正压栏界。 */}
        <span className="pointer-events-none absolute left-[calc(33.333%-24px)] top-[36%] z-10 hidden mk-rot-r2 md:block">
          <DoodleArrow className="w-12" />
        </span>
        <span className="pointer-events-none absolute left-[calc(66.667%-24px)] top-[36%] z-10 hidden mk-rot-l1 md:block">
          <DoodleArrow className="w-12" />
        </span>
      </div>
    </section>
  );
}

/**
 * §2.4 精选区：点阵纸面上贴「模切白框卡」。
 * works 封面仍消费 /assets/works 数据侧产物（现状依赖，占位图问题数据侧修，
 * spec §5.7 不在本任务范围——QA 报告记录即可）。
 */
export function FeaturedSection({
  templates,
  works,
}: {
  templates: TemplateInfo[];
  works: WorkListItem[];
}) {
  // 模板卡旋转按序错落：-1.5 / 0 / +1.5deg 循环（贴纸册页的随手贴感）。
  const cardRots = ['mk-rot-l1', '', 'mk-rot-r1'];
  // 作品卡旋转错拍（2026-11-09 精雕轮）：与模板卡反向起拍（r1/l1/0 循环），
  // 上下两组卡片不会出现同相位旋转的均质感。
  const workRots = ['mk-rot-r1', 'mk-rot-l1', ''];
  return (
    <section className="mk-paper-dots py-12" aria-labelledby="featured">
      <div className="mx-auto max-w-5xl px-6">
        {/* 2026-11-12 词密度审计：复数 sticker scenes 是词库 L4 主攻锚
            （KGR 0.084 蓝海，docs/seo-sticker-maker… §6.2「复数是头部承接
            位」）——首页原单复数倒挂 12:2，标题位承载复数词组。下方货架
            （模板×2 行 + 精选作品）语义本就是复数场景。 */}
        <h2 id="featured" className="mk-heading text-2xl sm:text-3xl">
          Start from ready-made sticker scenes
        </h2>

        <h3 className="mk-heading mt-6 text-xl">Room templates</h3>
        {/* 数据不满三张时给卡加帽（2026-11-09 精雕轮）：单卡不再被 1fr 拉成
            巨幅、暴露精选区空洞；max-w-xs 保留贴纸尺寸直觉。 */}
        <div
          className={`mt-4 grid grid-cols-2 gap-5 lg:grid-cols-3 ${
            templates.length < 3 ? '[&>a]:max-w-xs' : ''
          }`}
        >
          {templates.map((t, i) => (
            <a
              key={t.id}
              href={`/templates/${t.id}`}
              className={`group relative block no-underline mk-wiggle-hover ${cardRots[i % 3] ?? ''}`}
            >
              {/* 模切白框贴纸（mk-sticker）+ hover 轻晃（既有 mk-wiggle 关键帧，
                  纯 CSS 动画，SSR 禁区不破）。 */}
              <div className="mk-sticker mk-wiggle">
                <img
                  src={sceneCardUrl(t.id)}
                  alt={`${t.name} — finished isometric sticker scene with furniture placed`}
                  width={560}
                  height={420}
                  loading="lazy"
                  className="aspect-[4/3] w-full rounded-[10px] object-cover"
                />
              </div>
              {/* 姓名条：白底墨线小标签，压住贴纸下缘；far 档小影（2026-11-09
                  影子三档 token——小件用 --mk-shadow-far，与卡身 mid 档分层）。 */}
              <div
                className="mx-auto -mt-2.5 flex w-[86%] items-center rounded-xl border-2 bg-white px-3 py-1.5"
                style={{ borderColor: 'var(--mk-line)', boxShadow: 'var(--mk-shadow-far)' }}
              >
                <span className="mk-heading truncate text-base" style={{ color: 'var(--mk-ink)' }}>
                  {t.name}
                </span>
              </div>
              {/* 无障碍兜底：圆徽章是装饰（aria-hidden），Free 信息由 sr-only 保留。 */}
              <span className="sr-only">Free</span>
              {/* Free 圆徽章压角（mk-rot-r2 = 3deg；RoundBadge angle 传 0 免叠加）。 */}
              <span className="absolute -right-2 -top-2 z-10 mk-rot-r2">
                <RoundBadge text="Free" angle={0} />
              </span>
            </a>
          ))}
          {/* 虚线空槽占位卡（2026-11-09 精雕轮，spec §E2）：精选数据不满三张时，
              在模板卡后补一张「刀版空位」——盒框虚线（CSS border-dashed）+
              CutLine 剪刀（裁切母题本体）+ 装饰短句，呼应册页没贴满的隐喻。
              非链接 div、整卡 aria-hidden：不进读屏树与键盘序；短句属新增
              装饰文案位（文案冻结红线只约束既有正文）；数据点亮后自动消失。 */}
          {templates.length < 3 && (
            <div
              aria-hidden="true"
              className="flex aspect-[4/3] flex-col items-center justify-center gap-2 rounded-2xl border-2 border-dashed p-4"
              style={{ borderColor: 'var(--mk-line)', color: 'var(--mk-ink-soft)' }}
            >
              <CutLine className="w-full max-w-[160px]" />
              <p className="mk-heading text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
                More rooms are being cut
              </p>
            </div>
          )}
        </div>

        <h3 className="mk-heading mt-10 text-xl">Curated sticker scenes</h3>
        {works.length > 0 ? (
          // 作品网格同样按数据加帽（2026-11-09 精雕轮：<4 张时 300px 帽），
          // 少量卡片不再被 1fr 撑成大空块。
          <div
            className={`mt-4 grid grid-cols-2 gap-5 sm:grid-cols-3 lg:grid-cols-4 ${
              works.length < 4 ? '[&>a]:max-w-[300px]' : ''
            }`}
          >
            {works.map((w, i) => (
              // wiggle 统一（2026-11-09 精雕轮，spec §E11）：作品卡与模板卡同语言——
              // <a> 挂 mk-wiggle-hover、内层贴纸 div 挂 mk-wiggle（纯 CSS，零 JS）；
              // 旋转错拍见上方 workRots 注释。
              <a
                key={w.slug}
                href={`/gallery/${w.slug}`}
                className={`group relative block no-underline mk-wiggle-hover ${workRots[i % 3] ?? ''}`}
              >
                <div className="mk-sticker mk-wiggle relative">
                  <img
                    src={w.cover}
                    alt={`${w.title} — a finished sticker scene by ${w.author}`}
                    width={1280}
                    height={720}
                    loading="lazy"
                    className="aspect-video w-full rounded-[10px] object-cover"
                  />
                  {/* hover 显现按钮：行为与原 .mk-hover-reveal 一致（含键盘
                      focus-visible），纯 CSS、零 JS。触屏可达（2026-11-09）：
                      无 hover 设备上常显（[@media(hover:none)] 任意值变体）。 */}
                  <span className="mk-btn mk-btn-primary mk-btn-sm absolute bottom-2 right-2 opacity-0 transition-opacity duration-150 group-focus-visible:opacity-100 group-hover:opacity-100 [@media(hover:none)]:opacity-100">
                    Edit this style
                  </span>
                </div>
                {/* 姓名条与模板卡统一：w-[86%] + far 档小影（2026-11-09 精雕轮）。 */}
                <div
                  className="mx-auto -mt-2.5 w-[86%] rounded-xl border-2 bg-white px-2.5 py-1.5"
                  style={{ borderColor: 'var(--mk-line)', boxShadow: 'var(--mk-shadow-far)' }}
                >
                  <p className="mk-heading truncate text-sm" style={{ color: 'var(--mk-ink)' }}>
                    {w.title}
                  </p>
                  <p className="mt-0.5 truncate text-xs" style={{ color: 'var(--mk-ink-soft)' }}>
                    by {w.author} · {w.remixCount} remixes
                  </p>
                </div>
              </a>
            ))}
          </div>
        ) : (
          // /assets/works/index.json 缺失/为空的优雅降级：主线拷入数据即自动点亮。
          // 「空白贴纸纸」隐喻：虚线框 + CutLine 自绘剪刀裁切线（✂ 只允许出现在
          // 裁切线母题内，此处即母题本体）；文案保持原句。
          // 虚线双轨定规（2026-11-09）：盒框虚线 = CSS border-dashed（此处），
          // 裁切母题虚线 = SVG CutLine（7/6 节距），两轨语义不混用。
          <div
            className="mt-4 rounded-2xl border-2 border-dashed bg-white p-8 text-center"
            style={{ borderColor: 'var(--mk-line)' }}
          >
            <CutLine className="mx-auto w-full max-w-xs" />
            {/* 标题色换 --mk-accent-ink（2026-11-09 精雕轮）：小号橙字在软纸面上
                换用 AA 达标（4.52:1）的新 token。 */}
            <p className="mk-heading mt-4 text-lg" style={{ color: 'var(--mk-accent-ink)' }}>
              Coming soon
            </p>
            <p className="mt-2 text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
              The first curated sticker scenes are being printed, photographed
              and packed. Check back shortly — each one will be openable in
              the editor with a single click.
            </p>
          </div>
        )}
        <p className="mt-4 text-sm">
          {/* 链接色换 --mk-blue-ink（2026-11-09 精雕轮：teal 链接 AA 4.87:1）；
              hover 虚线下划线与站头 nav 的手绘虚线语言统一（任意值变体）。 */}
          <a
            href="/gallery"
            className="font-bold no-underline hover:[text-decoration:underline_dashed] hover:[text-underline-offset:4px]"
            style={{ color: 'var(--mk-blue-ink)' }}
          >
            Browse the full gallery →
          </a>
        </p>
      </div>
    </section>
  );
}

/** §2.5 FAQ：结构红线——details/summary 原生折叠一字不动（JSON-LD 同源）。 */
export function FaqSection({ items }: { items: FaqItem[] }) {
  return (
    <section className="mx-auto max-w-3xl px-6 py-12" aria-labelledby="faq">
      {/* 2026-11-12 词密度审计：H2 承载 L1+L2 品牌词组（sticker scene maker
          ——词库 docs/seo… §6.1），原 "Frequently asked questions" 零目标词；
          同时更贴 PAA 问句承接。FAQPage JSON-LD 无 name 字段，无同步面。 */}
      <h2 id="faq" className="mk-heading text-2xl sm:text-3xl">
        Sticker scene maker FAQ
      </h2>
      {/* 母题补课（2026-11-09 精雕轮）：H2 下手绘波浪装饰线（与 hero 关键词
          同款语言、同款墨色继承，aria-hidden 纯装饰不进读屏树）。 */}
      <span aria-hidden="true" className="mt-2 block w-32">
        <Squiggle className="h-2 w-full" />
      </span>
      {/* 整叠隐喻（2026-11-09 精雕轮）：列表容器微旋（mk-rot-l0 = -0.75deg）
          + 顶部一条胶带压住整叠 FAQ，像一沓便签钉在册页上；details/summary
          结构与文案一字不动（JSON-LD 同源红线）。胶带定位法与卖点卡同款
          （负 margin 居中，避免与内联 rotate 互相覆盖）。 */}
      <div className="relative mt-6">
        <span className="absolute -top-2.5 left-1/2 z-10 ml-[-36px]">
          <TapeStrip angle={5} />
        </span>
        <div className="mk-rot-l0 space-y-3">
          {items.map((f) => (
            <details key={f.q} className="mk-faq">
              <summary>{f.q}</summary>
              <div>{f.a}</div>
            </details>
          ))}
        </div>
      </div>
    </section>
  );
}

/** §2.6 CTA 收底：CutLine 分隔 + 居中大按钮（文案一字不动）。 */
export function CtaSection() {
  return (
    <section className="mk-soft py-12">
      {/* 裁切线收口（CutLine 永久配额两处之二，见文件头定规）：提宽到
          max-w-5xl，与 hero 底的裁切线首尾同宽闭合（2026-11-09 精雕轮）。 */}
      <div className="mx-auto max-w-5xl px-6">
        <CutLine className="w-full" />
      </div>
      <div className="mx-auto max-w-3xl px-6">
        <div className="relative mt-10 text-center">
          {/* 装饰位：Free 圆徽章 + 星光（doodles 自带 aria-hidden）。2026-11-09
              QA 迭代1：sm(640-767) 档容器收窄（max-w-3xl 不满宽），百分比定位的
              徽章/星光被拉进标题字形区（700px 实测徽章压「?」、星光压「R」），
              显示门禁从 sm 提到 md——md 起容器恒为 720px，装饰落回文字侧空档。 */}
          <span className="pointer-events-none absolute -top-3 right-[6%] hidden mk-rot-r2 md:block">
            <RoundBadge text="Free" angle={0} />
          </span>
          <span className="pointer-events-none absolute -top-1 left-[8%] hidden md:block">
            <Sparkle className="w-8" />
          </span>
          {/* "sticker scene" 主词组进 CTA 标题位（2026-11-12 词密度审计裁决，
              推翻本处旧「文本逐字不动」——"little world" 情绪钩已由 hero H1
              逐字承载，收尾标题位让给 L4 主攻词组；Squiggle span 手法同法
              保留，装饰 aria-hidden 语义不变）；sm:text-3xl→sm:text-4xl
              收底放大（2026-11-09 精雕轮）。 */}
          <h2 className="mk-heading text-2xl sm:text-4xl">
            Ready to build your{' '}
            <span className="relative inline-block">
              first sticker scene
              <Squiggle className="absolute -bottom-2 left-0 h-2 w-full" />
            </span>
            ?
          </h2>
          <p className="mt-3 text-base" style={{ color: 'var(--mk-ink)' }}>
            Open the editor, pick a room, and a finished sticker scene can be
            on paper tonight.
          </p>
          <div className="mt-6 flex flex-wrap items-center justify-center gap-3">
            {/* 主钮挂 mk-btn-lg（2026-11-09 精雕轮：全页终点的大热区主按钮，
                与 hero 主钮同档；Agent A 提供的尺寸类，按契约直接消费）。 */}
            <a href="/editor" className="mk-btn mk-btn-primary mk-btn-lg">
              Open the Editor — Free
            </a>
            <a href="/templates" className="mk-btn mk-btn-ghost">
              Browse Templates
            </a>
          </div>
        </div>
      </div>
    </section>
  );
}
