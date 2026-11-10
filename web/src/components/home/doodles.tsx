import type { JSX } from 'react';

/**
 * 首页涂鸦装饰库（黑白可爱「贴纸手账」风）——Agent D 交付。
 * 2026-11-09 /templates 精雕轮：本库已升级为全站装饰库——/templates 页
 * 消费新增导出 DieCellGrid（刀版格阵，见文末）；既有六导出仍服务首页。
 *
 * 契约出处：tmp/home-restyle-spec.md §3.2（导出签名逐字一致，B/C 按此 import）；
 * 消费的 CSS 类仅 §3.1 的 .mk-badge-round / .mk-tape（由 Agent A 并行提供）。
 * 全部组件：纯 SVG / styled div，零 hook、零客户端 JS、SSR 安全；aria-hidden 自带；
 * 线条色 stroke="currentColor"（RoundBadge / TapeStrip 的色由 CSS 类给）。
 * 2026-11-09。
 *
 * 笔重定规（2026-11-09 精雕轮新增，全库涂鸦统一对表取值）：
 *   - 2px   = 标准墨线（默认档：CutLine 虚线、Sparkle 轮廓）；
 *   - 3px   = 强调笔（仅大面积视觉主角：Squiggle 波浪、DoodleArrow 主弧）；
 *   - 1.5–1.6 = 仅限剪刀等细密件（CutLine 剪刀指环/刃线现状保留）；
 *     样条虚线同走 1.5 细密件档（DieCellGrid 刀版格 dashed rect）。
 * 新增涂鸦禁止出现第四档自由笔重；越档值须上报裁决，不得擅改设计。
 */

/**
 * 全宽虚线裁切线 + 左端自绘小剪刀（两条椭圆环 + 两条交叉刃线，涂鸦感；禁 emoji ✂）。
 * 典型用法：hero 底部/CTA 区通栏收边 `<CutLine className="w-full my-6" />`。
 * SVG 不设 viewBox（用户单位 = 像素），剪刀固定在左端不随宽度拉伸，
 * 虚线用 <line x2="100%"> 无限延展——任何容器宽度下都不变形。
 */
export function CutLine({ className }: { className?: string }): JSX.Element {
  return (
    <svg
      aria-hidden
      className={className}
      width="100%"
      height={16}
      fill="none"
      role="presentation"
    >
      {/* 剪刀指环 ×2：上下错落的手绘椭圆环 */}
      <ellipse cx={6} cy={4.5} rx={3.2} ry={2.7} stroke="currentColor" strokeWidth={1.6} />
      <ellipse cx={6} cy={11.5} rx={3.2} ry={2.7} stroke="currentColor" strokeWidth={1.6} />
      {/* 交叉刃线 ×2：Q 曲线微微弓弯，铰点约在中部，刃尖朝右侧虚线张开 */}
      <path
        d="M9 5.5 Q15.5 9.5 24.5 11.5"
        stroke="currentColor"
        strokeWidth={1.6}
        strokeLinecap="round"
      />
      <path
        d="M9 10.5 Q15.5 6.5 24.5 4.5"
        stroke="currentColor"
        strokeWidth={1.6}
        strokeLinecap="round"
      />
      {/* 虚线裁切线：2px 墨线质感，右端到容器边缘 */}
      <line
        x1={34}
        y1={8}
        x2="100%"
        y2={8}
        stroke="currentColor"
        strokeWidth={2}
        strokeDasharray="7 6"
        strokeLinecap="round"
      />
    </svg>
  );
}

/**
 * 手绘波浪下划线（2.5 个周期的 Q/T 波峰波谷，笔触带轻微不均匀的手抖感）。
 * 典型用法：绝对定位套在关键词下方 `<span className="relative">word<Squiggle className="absolute left-0 -bottom-1 w-full" /></span>`。
 * preserveAspectRatio="none" 允许随宿主宽度拉伸（高度不变）。
 */
export function Squiggle({ className }: { className?: string }): JSX.Element {
  return (
    <svg
      aria-hidden
      className={className}
      style={{ display: 'block' }}
      width={120}
      height={12}
      viewBox="0 0 120 12"
      preserveAspectRatio="none"
      fill="none"
      role="presentation"
    >
      {/* M 起 + Q 首段 + 4 个 T 反射段 = 5 个半波（2.5 周期）；端点 y 略有出入制造手绘感。
          3px 强调笔（见文件头笔重定规）。non-scaling-stroke：本组件 preserveAspectRatio="none"，
          宿主用 w-full 等拉伸宽度时 x/y 缩放比不等，笔画会被非均匀放大（竖段变粗、横段变细）；
          挂上后 strokeWidth 恒按最终屏幕像素计，3px 笔宽在任何拉伸宽度下保持恒定不变形（2026-11-09 精雕轮）。 */}
      <path
        d="M2 6 Q13.5 1.5 25 6.5 T48 6.5 T71 6 T94 6.5 T117 6"
        stroke="currentColor"
        strokeWidth={3}
        strokeLinecap="round"
        strokeLinejoin="round"
        vectorEffect="non-scaling-stroke"
      />
    </svg>
  );
}

/**
 * 手绘弯箭头（二次贝塞尔弧线 + 实心三角箭头头部），flip=true 时水平镜像。
 * 典型用法：步骤区步骤之间 `<DoodleArrow className="hidden sm:block" flip />` 指示流向。
 */
export function DoodleArrow({
  className,
  flip,
}: {
  className?: string;
  flip?: boolean;
}): JSX.Element {
  return (
    <svg
      aria-hidden
      className={className}
      style={flip ? { transform: 'scaleX(-1)', transformOrigin: 'center' } : undefined}
      width={60}
      height={48}
      viewBox="0 0 60 48"
      fill="none"
      role="presentation"
    >
      {/* 弧线：自左下陡起、向右上摊平，笔势先急后缓 */}
      <path
        d="M5 42 Q8 14 42 11"
        stroke="currentColor"
        strokeWidth={3}
        strokeLinecap="round"
      />
      {/* 实心三角头：沿弧线末端切线方向（约 -5°），三顶点略不对称保留手绘感。
          笔重核对（2026-11-09 精雕轮）：此处 1.5 越出文件头两档笔重体系——但它不是墨线笔，
          而是实心 fill 形借 stroke + join=round 软化三角角点，视觉上是形状边缘不是线条。
          按定规「越档上报、不擅改设计」原值保留，留待裁决。 */}
      <path
        d="M55 10 L44 5.5 L46.5 16 Z"
        fill="currentColor"
        stroke="currentColor"
        strokeWidth={1.5}
        strokeLinejoin="round"
      />
    </svg>
  );
}

/**
 * 四芒星墨线轮廓（定稿：描边版而非填充版——与全库「墨线」语言一致）。
 * 凹边用 Q 曲线、join 用 round，圆润不尖锐。
 * 典型用法：hero/CTA 旁零散点缀 `<Sparkle className="w-5 h-5" />`，可配旋转类。
 */
export function Sparkle({ className }: { className?: string }): JSX.Element {
  return (
    <svg
      aria-hidden
      className={className}
      width={24}
      height={24}
      viewBox="0 0 24 24"
      fill="none"
      role="presentation"
    >
      {/* 上→右→下→左→上 四个尖角，凹边内收成星形 */}
      <path
        d="M12 2 Q14 10 22 12 Q14 14 12 22 Q10 14 2 12 Q10 10 12 2 Z"
        stroke="currentColor"
        strokeWidth={2}
        strokeLinejoin="round"
      />
    </svg>
  );
}

/**
 * 圆形贴纸徽章：挂 .mk-badge-round（橙底墨线硬影 + Baloo 800，样式全由 CSS 类给），
 * 默认旋转 -6deg 可用 angle 覆盖。text 为 1-3 词装饰短词（如 "Print & cut!"），
 * aria-hidden 挡读屏但视觉上文字可读、可选中。
 * 典型用法：hero 拼贴一角 `<RoundBadge text="Print & cut!" />`。
 */
export function RoundBadge({ text, angle }: { text: string; angle?: number }): JSX.Element {
  return (
    <div
      aria-hidden
      className="mk-badge-round"
      style={{ transform: `rotate(${angle ?? -6}deg)` }}
    >
      {text}
    </div>
  );
}

/**
 * 和纸胶带条：挂 .mk-tape（绝对定位小条 + 半透明橙，定位 inset 由使用方 className 传入合并），
 * 默认旋转 -4deg 可用 angle 覆盖；使用方容器需 relative。
 * 典型用法：卡片顶部压角 `<div className="relative"><TapeStrip className="left-1/2 -top-2 -ml-9" />...</div>`。
 */
export function TapeStrip({
  className,
  angle,
}: {
  className?: string;
  angle?: number;
}): JSX.Element {
  return (
    <div
      aria-hidden
      className={className ? `mk-tape ${className}` : 'mk-tape'}
      style={{ transform: `rotate(${angle ?? -4}deg)` }}
    />
  );
}

/**
 * 刀版格阵（3 格方形虚线刀版样条）：贴纸寄样卡/刀版母题的共享格阵。
 * 视觉范本为 HomePage 寄样卡的局部 DieCell（40×40 viewBox 的 SVG dashed
 * rect、rx=6 圆角、1.5 细密件笔重、strokeDasharray "3.5 3" 节距——对齐
 * CutLine「7 6」节距的等比缩小），此处代码独立实现、不 import 页面文件
 * （首页局部件不迁移、不去重，范围铁律）。
 *
 * 消费方：/templates showpiece 拼贴（压左下角 ~110px 档，T 节交付）。
 * aria-hidden 约定：根元素自带 aria-hidden——整块是纯装饰母题，读屏完全
 * 跳过；thumbs 嵌入的缩略 img 一律 alt=""，不参与可访问名。白底卡体
 * （border-2 var(--mk-line) + bg-white + var(--mk-shadow-far)）由使用方
 * 自己包，组件本体只出 3 格刀版；总宽由 className 控制，格子三等分均分。
 *
 * thumbs 按序填进前 N 格（N≤3，超出忽略）：object-contain、lazy、带
 * width/height 防 CLS，落位 12% 内缩（与首页寄样卡同位置语言）；余格
 * 留空刀版。零 hook、SSR 安全。2026-11-09。
 */
export function DieCellGrid({ thumbs, className }: {
  thumbs?: { src: string; w: number; h: number }[];
  className?: string;
}): JSX.Element {
  const list = thumbs ?? [];
  return (
    <div
      aria-hidden
      className={
        className
          ? `grid grid-cols-3 gap-[3px] ${className}`
          : 'grid grid-cols-3 gap-[3px]'
      }
    >
      {[0, 1, 2].map((i) => {
        const t = list[i];
        return (
          <span key={i} className="relative block">
            {/* 单格刀版样条：与首页 DieCell 同语言的 SVG dashed rect */}
            <svg
              aria-hidden
              viewBox="0 0 40 40"
              className="block w-full"
              fill="none"
              role="presentation"
            >
              <rect
                x={1}
                y={1}
                width={38}
                height={38}
                rx={6}
                stroke="currentColor"
                strokeWidth={1.5}
                strokeDasharray="3.5 3"
              />
            </svg>
            {t && (
              <img
                src={t.src}
                alt=""
                width={t.w}
                height={t.h}
                loading="lazy"
                className="absolute left-[12%] top-[12%] h-[76%] w-[76%] object-contain"
              />
            )}
          </span>
        );
      })}
    </div>
  );
}
