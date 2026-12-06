import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { MOCK_TEMPLATES, TEMPLATE_EXTRA_SECTIONS, exportPreviewUrl, ledeSegments, normalizeTemplateSrc, sceneUrl, templateDescription, templateMetaDescription, type TemplateInfo } from '../lib/templates';
import { SITE_NAME_EN } from '../lib/site';
import { jsonLd } from '../lib/jsonld';
import { useEffect, useState } from 'react';

/**
 * 模板落地页（docs/09 §4.1：大图预览 + 风格描述 + CTA）。
 *
 * render: 'static'——SSR 禁区（rendering.md §4.3）：模板数据走 Go Loader
 * props（集成阶段注册 '/templates/:id' 的 Paths+Loader，返回 { template }，
 * 未知 id 返回 renderx.ErrPageNotFound → 诚实 404）。Loader 未接线时回落
 * mock（room_shell_B），预渲染/集成后走真实数据，组件零改动。
 *
 * 2026-11-08 SEO 审计落地（语言裁决=全英文）：
 * - 词位：title 公式 `${name} — Free Printable Template`，name 即英文长尾词
 *   载体（§6.3：每模板 = 一条英文长尾词 landing page）。
 * - 内容加厚（审计 C 项）：How-to 三步 + 打印/导出段（§8.7 refill 入口 +
 *   §8.5 P3 效用文案）+ FAQ 三问（吃 PAA）+ FAQPage JSON-LD——薄页 → 支撑内容。
 * - 生成线第一版隐藏（2026-11-08 产品裁决：自定义素材暂不暴露），主 CTA =
 *   直开编辑器（/editor?template=<模板id>，2026-11-10 全站 id 化——原
 *   /editor?project= 模板 URL 直开退役，ADR：docs/adr-themes-db-2026-11-10.md；
 *   零等待零登录）；后端 generations API 保留不动、?task= 深链保留可兜底。
 *   原风格区块与「Generate with a custom style」次级 CTA 随入口一并移除；
 *   style-cards.ts 呈现层资产保留（与后端 style_cards.json 契约对齐，恢复
 *   入口时复用）。
 *
 * SEO（docs/09 §7）：useSEO 全套（og:image 用 1200×630 的 og.jpg）+
 * body 内联 JSON-LD（ImageObject + FAQPage）。
 *
 * 2026-11-14 SEO 工单4（docs/seo-page-plan-2026-11-14.md §3 工单4 + §2 双轨
 * 口径）：title 公式重排 + how-to 打印段——
 * - title 公式改为 `Printable Sticker Template — Free ${name}`（导出纯函数
 *   templateLandingTitle 供 web/tests/seo-titles.test.ts 钉契约）：搜索轨
 *   词形 "Printable Sticker Template" 占第 1–26 字符（≤30 达标），"Free"
 *   贴 free sticker templates 子词；scene 词面按双轨口径保留在品牌位——
 *   name 本身即社媒轨词形（DB themes 表 name 以 "… Sticker Scene" 收尾，
 *   如 "Warm Cabin Sticker Scene"），整句拼出
 *   "… — Free Warm Cabin Sticker Scene"。总长预算：常量前缀 34 字符 +
 *   name，现库最长 name 31 字符（Gingerbread House Sticker Scene）→ 65，
 *   name ≤36 字符都守得住 ≤70。原公式 `${name} — Free Printable Template`
 *   的搜索词形落在第 26 字符之后，整体重排不改 DB 数据（模板层改动）。
 * - H1 保持 = name（社媒轨词形锚 + DB 长尾词载体）；搜索轨占位交给 title
 *   + H1 上方新增 eyebrow 行（"Free printable sticker template — …"，页面
 *   首个可读句）+ 下方 How to print 段，双轨分工见 §2。
 * - 新增 "How to print this template" 三步段（打开编辑器 → 导出打印版 →
 *   打印机设置）：步骤事实严格守既有基线（导出坞 A4/A3 刀线 + 100mm 校验
 *   条；导出需免费账号——与 FAQ/CTA 注脚同口径）；内链 /editor?template=
 *   （主 CTA 同款深链）+ /templates + /online + 教程文 /blog/how-to-make-your-own-stickers
 *   （2026-11-17 回补；原注「不链教程页（并行工单在建）」已过期）。
 *
 * 2026-11-15 CTA 上提（用户反馈：主行动按钮埋在 1 H2 + 4 段正文之后）：
 * 主 CTA（Open in the editor — Free，/editor?template=<id>）复制到 lede
 * 之后、hero 图之前——首屏即见行动点，移动端不被 hero 大图挤掉；原位置
 * （What's inside 网格之后）按钮保留，长文首屏+文末双 CTA。useSEO/
 * JSON-LD/双轨词面不动。
 */

/**
 * P2-4（site-audit-2026-11-13）：贴纸预览网格的数据件——id/label/src 直取
 * project_doc assets[]（真实数据源，src 是绝对路径 /templates/<id>/pack/
 * piece-NN.webp，全部模板同构；label 即编辑器侧边栏同名）。只取渲染所需
 * 字段，doc 其余结构（scene/geometry）不进组件。
 */
interface StickerAsset {
  id: string;
  label?: string;
  src: string;
}

/**
 * 拉取模板 project_doc 的 assets[]——**兜底通道**（2026-11-13 起首选 SSR props）。
 *
 * 主通道：Go Loader（templateDetailLoader）把 project_doc.assets[] 投影进
 * props.assets，随预渲染 HTML 一起出——静态可爬、无 JS 也可见、无水合后跳变。
 * 本函数只在 props 缺席时（prerender 文件源不支持该扩展端口 / 旧 DTO / dev
 * vite 直开）兜底，复用既有公开端点 GET /api/v1/templates/<id>/project_doc。
 * 失败/结构不符 → 返回 []，网格整体不渲染（不阻塞页面主体）。
 */
async function fetchTemplateAssets(id: string): Promise<StickerAsset[]> {
  try {
    const res = await fetch(`/api/v1/templates/${encodeURIComponent(id)}/project_doc`);
    if (!res.ok) return [];
    const doc: unknown = await res.json();
    if (typeof doc !== 'object' || doc === null || !Array.isArray((doc as { assets?: unknown }).assets)) {
      return [];
    }
    const assets = (doc as { assets: unknown[] }).assets;
    const out: StickerAsset[] = [];
    for (const a of assets) {
      if (typeof a !== 'object' || a === null) continue;
      const rec = a as Record<string, unknown>;
      if (typeof rec.id !== 'string' || typeof rec.src !== 'string') continue;
      out.push({
        id: rec.id,
        label: typeof rec.label === 'string' && rec.label !== '' ? rec.label : undefined,
        // .png → .webp 迁移（themes 表里内置模板 project_doc 仍是 2026-11-11 前
        // 的 png 引用，伺服面只有 webp；见 normalizeTemplateSrc 头注）
        src: normalizeTemplateSrc(rec.src),
      });
    }
    return out;
  } catch {
    return [];
  }
}

/** 落地页支撑内容（审计 C 项加厚；通用结构，per-template 情绪导语走文案表）。 */
const HOW_TO_STEPS = [
  {
    n: '1',
    title: 'Open the template',
    desc: 'The room is drawn for you — two walls and a floor at a fixed isometric angle. No setup, no drawing skills.',
  },
  {
    n: '2',
    title: 'Place your stickers',
    desc: 'The included stickers fill your sidebar. Drag furniture onto the walls, rugs onto the floor — every piece snaps into perspective.',
  },
  {
    n: '3',
    title: 'Print or share',
    desc: 'Export print-ready pages with crop lines, a die-cut-ready asset ZIP, or share the finished scene as an image.',
  },
] as const;

/**
 * 2026-11-14 SEO 工单4 title 公式（搜索轨前置，见文件头 2026-11-14 条目）：
 * `Printable Sticker Template — Free ${name}`——搜索轨词形占第 1–26 字符，
 * scene 词面经 name（社媒轨词形，DB themes 表）保留在品牌位。导出纯函数：
 * web/tests/seo-titles.test.ts 用已知 DB name（最长 31 字符）钉 ≤70 预算与
 * 词形位置。name 语义来源 = DB themes 表（模板层不改 DB 数据）。
 */
export function templateLandingTitle(name: string): string {
  return `Printable Sticker Template — Free ${name}`;
}

const LANDING_FAQ = [
  {
    q: 'Is this template really free?',
    a: 'Yes — playing the template, its included stickers, and the editor is free with no sign-up. Your scene is saved in your own browser. Exporting your sticker pack requires a free account — it takes one click to sign up.',
  },
  {
    q: 'Can I print my scene?',
    a: 'Yes. Exports include print-ready pages with crop lines for A4 and A3 paper, plus a die-cut-ready asset ZIP.',
  },
  {
    q: 'What is 2.5D isometric?',
    a: 'A room drawn from a fixed isometric angle — it reads as three-dimensional while staying a flat, printable image. All stickers are pre-drawn at the same angle, so they snap into the scene.',
  },
] as const;

export function TemplateLandingPage({
  template,
  assets,
}: {
  template?: TemplateInfo | null;
  /** Loader 投影的贴纸清单（project_doc.assets[]，SSR 已就绪）。缺省 = 数据源
   *  不支持（prerender 文件源 / 旧 DTO）→ 回退客户端 fetch，见下方 state 注释。 */
  assets?: StickerAsset[];
}) {
  // Loader 显式 null（模板下架/查无此行）→ 诚实空态（P2 审计修复：原实现
  // `template ?? MOCK_TEMPLATES[0]` 把 null 也吞成兜底数据，URL 与内容不符，
  // 构成软 404）。
  //
  // undefined 的语义分两态（e2e T1 P1 修复：未知 id 的 404 页水合后被吞成
  // Warm Cabin——原实现 undefined 恒落 MOCK[0]，404 body 经水合「复活」成
  // 完整落地页）：
  //   - URL slug 命中 mock（dev-vite Loader 未接线 / 已知模板）→ mock 兜底；
  //   - URL slug 查无（生产 404 页水合，props 缺席）→ not-found 空态。
  // 服务端（无 window）保持旧行为：props 有值走 props，undefined 走 mock
  // （构建期 404 body 不经此分支——renderx 对 ErrPageNotFound 有自己的 body）。
  let slug: string | null = null;
  if (typeof window !== 'undefined') {
    const m = /\/templates\/([^/]+)$/.exec(window.location.pathname);
    slug = m ? decodeURIComponent(m[1]) : null;
  }
  let t: TemplateInfo | null | undefined = template;
  if (t === undefined) {
    t = (slug ? MOCK_TEMPLATES.find((m) => m.id === slug) : undefined) ?? (slug === null ? MOCK_TEMPLATES[0]! : null);
  }
  const description = t ? templateDescription(t) : '';
  // lede 内链（2026-11-17 手工族批次）：命中 LEDE_LINKS 时 lede 段按短语劈
  // 三段、短语渲染为站内锚（详见 ledeSegments 头注）；未命中 = null → 下方
  // 按纯文本字符串渲染，其余 5 套模板路径逐字节不变。SEO 元数据（title/
  // meta description/JSON-LD）继续吃 description 纯文本，词面零改动。
  const lede = t ? ledeSegments(t.id, description) : null;
  const ogImage = t ? `/templates/${t.id}/og.jpg` : '/templates/room_shell_B/og.jpg';

  // What's inside 贴纸网格数据（2026-11-13 用户裁决：必须**静态渲染**）。
  // 首选 Loader props.assets（Go 侧 project_doc.assets[] 投影，随 SSR 一起进
  // 首帧 HTML——爬虫/无 JS 环境也能看到 30 件）；props 缺席（prerender 文件源
  // 不支持该扩展端口 / 旧 DTO）才回退客户端 fetch，此时首帧无此节、水合后补。
  // 依赖 [slugKey]：t 可能为 null（空态早退在全部 hooks 之后——rules of
  // hooks），用字符串键做依赖；null/切换模板（CSR 同组件换 props）时重置。
  const slugKey = t ? t.id : '';
  const [stickers, setStickers] = useState<StickerAsset[]>(() =>
    (assets ?? []).map((a) => ({
      id: a.id,
      label: a.label,
      src: normalizeTemplateSrc(a.src),
    })),
  );
  useEffect(() => {
    if (!slugKey) return;
    // props 已给（SSR 静态）→ 不退化成客户端再拉一遍
    if (assets !== undefined && assets.length > 0) return;
    let cancelled = false;
    setStickers([]);
    fetchTemplateAssets(slugKey).then((list) => {
      if (!cancelled) setStickers(list);
    });
    return () => {
      cancelled = true;
    };
    // assets 是 SSR 常量，不进依赖（否则每次父渲染都重跑）
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [slugKey]);

  useSEO({
    // 2026-11-14 工单4：title 公式迁入 templateLandingTitle（搜索轨词形
    // "Printable Sticker Template" 前置至第 1–26 字符；scene 词面经 name
    // 保留在品牌位，双轨口径见文件头）。
    title: t ? templateLandingTitle(t.name) : `Template not found · ${SITE_NAME_EN}`,
    description: t
      ? templateMetaDescription(t)
      : 'This template does not exist or has been taken down — pick another from the template list.',
    canonical: t ? `/templates/${t.id}` : '/templates',
    ogSiteName: SITE_NAME_EN,
    ogLocale: 'en_US',
    ogImage,
    ogImageAlt: t ? `${t.name} — finished sticker scene with every sticker placed` : `${SITE_NAME_EN} template preview`,
    ogImageWidth: 1200,
    ogImageHeight: 630,
  });

  // 空态：Loader 显式给了 null。早退必须在全部 hooks 之后（rules of hooks）。
  if (!t) {
    return (
      <div>
        <SiteHeader />
        <main className="mx-auto max-w-4xl px-6 py-16">
          <p className="text-sm text-muted-foreground">
            <a href="/templates" className="hover:text-foreground hover:underline">
              ← All templates
            </a>
          </p>
          <h1 className="mt-2 text-4xl font-bold tracking-tight text-foreground">Template not found</h1>
          <p className="mt-4 text-lg text-muted-foreground">
            This template may have been taken down — pick another from the list.
          </p>
        </main>
        <SiteFooter />
      </div>
    );
  }

  // 逐模板补充段（2026-12-06 姜饼批）：只对登记过的模板渲染；未登记模板
  // 的 DOM 逐字节不变。
  const extraSection = TEMPLATE_EXTRA_SECTIONS[t.id];

  // 直开编辑器（主 CTA）：/editor?template=<id>——2026-11-10 全站 id 化，编辑
  // 壳解析成 /api/v1/templates/<id>/project_doc 直开（EditorPage 唯一 URL 语义
  // 层），预生成模板零等待零登录——SEO 审计 B 项对齐 §9「匿名即玩」。
  const editorUrl = `/editor?template=${encodeURIComponent(t.id)}`;

  return (
    <div>
      <SiteHeader />
      <main className="mx-auto max-w-4xl px-6 py-16">
      <p className="text-sm text-muted-foreground">
        <a href="/templates" className="hover:text-foreground hover:underline">
          ← All templates
        </a>
      </p>
      {/* 2026-11-14 工单4：搜索轨 eyebrow——页面首个可读句（§2 双轨口径
          "title/H1/首段"占位；H1 本体保持 = name，社媒轨词形锚不改）。 */}
      <p className="mt-4 text-sm font-semibold text-primary">
        Free printable sticker template — arrange it in your browser, print
        it at home
      </p>
      <h1 className="mt-2 text-4xl font-bold tracking-tight text-foreground">{t.name}</h1>
      {/* lede：命中内链映射 → 短语为真锚（nativity → 教程文）；否则纯文本
          （原路径，其他模板不受影响）。整体 class 契约不变。 */}
      {lede ? (
        <p className="mt-4 text-lg leading-7 text-muted-foreground">
          {lede.before}
          <a
            href={lede.href}
            className="font-semibold text-primary underline underline-offset-4 hover:opacity-90"
          >
            {lede.phrase}
          </a>
          {lede.after}
        </p>
      ) : (
        <p className="mt-4 text-lg leading-7 text-muted-foreground">{description}</p>
      )}

      {/* ---- 2026-11-15 CTA 上提（用户反馈：主行动按钮原先埋在 1 个 H2 +
          4 段正文之后，要滚过全部介绍才见主 CTA）——首屏即见行动点：位置 =
          lede（导语）之后、hero 图之前。与文末主 CTA 同款标记（同一
          editorUrl、同一 class 契约），双 CTA 符合长文惯例（首屏 + 文末
          收口）。移动端：CTA 在 eyebrow→H1→lede 之后即渲染，先于 hero 图
          （1280×960 大图）——首屏不被 hero 挤掉。 ---- */}
      <div className="mt-6">
        <a
          href={editorUrl}
          className="inline-flex items-center rounded-xl bg-primary px-8 py-3 text-base font-semibold text-primary-foreground shadow transition hover:opacity-90"
        >
          Open in the editor — Free
        </a>
        <p className="mt-2 text-sm text-muted-foreground">
          Instant, no sign-up to play, no waiting — the template loads as-is.
          Exporting your sticker pack takes a free account.
        </p>
      </div>

      {/* ---- 2026-11-13 v2 用户裁决：hero 要「完整造景」，不是平铺纸样 ----
          showcase = 房间装满家具的成品造景（人物/家具齐全，一眼看懂成品长什么样）；
          sheet 平铺纸样下移到 What you print（「造景 → 打印成纸」的因果叙事）。
          eager + fetchPriority 保 LCP（1280×960 WebP <250KB）。 */}
      <figure className="relative mt-8 overflow-hidden rounded-2xl border border-border">
        <img
          src={sceneUrl(t.id)}
          alt={`${t.name} — the finished isometric room scene with every sticker placed, furniture on the walls and floor`}
          width={1280}
          height={960}
          loading="eager"
          fetchPriority="high"
          className="w-full object-cover"
        />
        <span
          aria-hidden="true"
          className="absolute left-4 top-4 inline-flex items-center rounded-full bg-white/90 px-3 py-1 text-xs font-semibold text-foreground shadow"
        >
          Finished scene
        </span>
        <figcaption className="border-t border-border px-4 py-2 text-sm text-muted-foreground">
          A finished scene built from this template — every sticker placed on
          the walls and floor. This is what you get to print: the room backdrop
          plus the matching sticker sheet, cut out and assembled.
        </figcaption>
      </figure>

      {/* ---- P2-4（site-audit-2026-11-13）：What's inside 贴纸预览网格 ----
          原整页只 1 张 shell 图、30 件贴纸零视觉露出（转化缺口）。位置 =
          hero 图之后、主 CTA 之前（先看货再转化）。数据 = 客户端懒加载
          project_doc assets[]（真实 label/src，通道取舍见 fetchTemplateAssets
          头注）；SSR 首帧无此节——图片节是视觉补充，不伤 SEO（正文支撑
          内容均 SSR 内联）。网格 6 列（手机 3 列），img lazy + w/h 双带防
          CLS；assets 空（拉取失败/未来模板无 pack）整节不渲染，不占位不
          报错。张数随数据走（顺带解 P2-4 的 "30" 硬编码半题：本节计数用
          真实 assets.length，不写死数字）。 */}
      {stickers.length > 0 && (
        <section className="mt-8" aria-labelledby="whats-inside">
          <h2 id="whats-inside" className="text-2xl font-bold tracking-tight text-foreground">
            What&apos;s inside — {stickers.length} stickers
          </h2>
          <p className="mt-3 text-base leading-7 text-muted-foreground">
            Every piece below comes with the template and is already drawn at
            the room&apos;s angle — the same pack you get in the editor
            sidebar.
          </p>
          <ul className="mt-6 grid grid-cols-3 gap-4 sm:grid-cols-4 md:grid-cols-6">
            {stickers.map((s) => (
              <li key={s.id} className="flex flex-col items-center">
                <img
                  src={s.src}
                  alt={s.label ?? s.id}
                  width={128}
                  height={128}
                  loading="lazy"
                  className="h-24 w-24 object-contain"
                />
                {s.label && (
                  <span className="mt-1.5 text-center text-xs leading-4 text-muted-foreground">
                    {s.label}
                  </span>
                )}
              </li>
            ))}
          </ul>
        </section>
      )}

      {/* 文末主 CTA（2026-11-15 上提批保留：首屏已有同款入口，此处按长文
          惯例在正文收口处再给一次行动点）——真链接：预生成模板直开编辑器，
          零等待、零登录。标记与首屏 CTA 同款（editorUrl 同一深链）。 */}
      <div className="mt-8">
        <a
          href={editorUrl}
          className="inline-flex items-center rounded-xl bg-primary px-8 py-3 text-base font-semibold text-primary-foreground shadow transition hover:opacity-90"
        >
          Open in the editor — Free
        </a>
        <p className="mt-2 text-sm text-muted-foreground">
          Instant, no sign-up to play, no waiting — the template loads as-is.
          Exporting your sticker pack takes a free account.
        </p>
      </div>

      {/* ---- 2026-11-13 v2：裁纸张卖点 =「造景 → 纸样」对照 ----
          左：平铺纸样（真实 pack 合成，房间+贴纸+虚线）；右：成品造景缩略作为
          "照着这张纸摆出来就是这样"的答案。两图并置才讲清因果关系，单张纸样
          看不出"能造出什么"。 */}
      <section className="mt-10" aria-labelledby="what-you-print">
        <h2 id="what-you-print" className="text-2xl font-bold tracking-tight text-foreground">
          From this sheet to this scene
        </h2>
        <div className="mt-6 grid items-start gap-4 sm:grid-cols-2">
          <figure className="overflow-hidden rounded-2xl border border-border">
            <img
              src={exportPreviewUrl(t.id)}
              alt={`${t.name} — the editor's export preview: room render, bare backdrop and every sticker in a cut-ready grid with dashed cut lines`}
              width={900}
              height={1288}
              loading="lazy"
              className="w-full bg-white"
            />
            <figcaption className="border-t border-border px-4 py-2 text-xs text-muted-foreground">
              <strong className="text-foreground">1 · Print the sheet</strong> —
              this is the editor&apos;s export preview: room render, a bare
              backdrop, and every sticker laid out cut-ready.
            </figcaption>
          </figure>
          <figure className="overflow-hidden rounded-2xl border border-border">
            <img
              src={sceneUrl(t.id)}
              alt={`${t.name} finished scene — the same room once the printed stickers are cut out and placed`}
              width={1280}
              height={960}
              loading="lazy"
              className="w-full"
            />
            <figcaption className="border-t border-border px-4 py-2 text-xs text-muted-foreground">
              <strong className="text-foreground">2 · Cut & build</strong> —
              scissors are enough; the same scene with every sticker placed.
            </figcaption>
          </figure>
        </div>
        <div className="mt-6">
          <ul className="space-y-2 text-sm leading-6 text-muted-foreground">
            <li>
              <strong className="text-foreground">Print-ready pages</strong> — A4/A3
              layouts with crop marks, a 100 mm check strip, and a printer-ready PDF.
            </li>
            <li>
              <strong className="text-foreground">Home-print stickers</strong> — transparent
              margins and light-gray dashed cut guides, ready for scissors or a home cutter.
            </li>
            <li>
              <strong className="text-foreground">Factory option</strong> — clean
              transparent-margin sticker PNGs plus a PDF with CutContour vector cut
              lines that professional die-cut shops accept.
            </li>
          </ul>
          <p className="mt-4 text-xs leading-5 text-muted-foreground">
            A representative selection of the pack is shown; the full set prints
            the same way.
          </p>
        </div>
      </section>

      {/* ---- 加厚：How to use（三步） ---- */}
      <section className="mt-12" aria-labelledby="how-to">
        <h2 id="how-to" className="text-2xl font-bold tracking-tight text-foreground">
          From template to printable scene
        </h2>
        <ol className="mt-6 grid gap-5 sm:grid-cols-3">
          {HOW_TO_STEPS.map((s) => (
            <li key={s.n} className="rounded-xl border border-border p-5">
              <div
                aria-hidden="true"
                className="flex h-9 w-9 items-center justify-center rounded-full text-lg font-semibold text-primary-foreground"
                style={{ background: 'var(--mk-blue, #2563eb)' }}
              >
                {s.n}
              </div>
              <h3 className="mt-3 text-lg font-semibold text-foreground">{s.title}</h3>
              <p className="mt-2 text-sm leading-6 text-muted-foreground">{s.desc}</p>
            </li>
          ))}
        </ol>
      </section>

      {/* ---- 加厚：打印/导出段（§8.7 refill 入口 + §8.5 P3 效用） ---- */}
      <section className="mt-10" aria-labelledby="printing">
        <h2 id="printing" className="text-2xl font-bold tracking-tight text-foreground">
          Print at home, or send to a shop
        </h2>
        <p className="mt-3 text-base leading-7 text-muted-foreground">
          Every scene exports as print-ready pages with crop lines — ordinary
          scissors are enough. Already own a paper sticker scene book? Refill it
          from your own printer when the stickers run out. Creators: the same
          export hands you die-cut-ready files that professional shops accept
          as-is.
        </p>
      </section>

      {/* ---- 2026-11-14 SEO 工单4：How to print this template（吃 how-to
          长尾）。真实三步：打开编辑器 → 导出打印版 → 打印机设置。步骤事实
          守既有基线：导出坞出 A4/A3 刀线页 + 100mm 校验条（与上方卖点列表
          同源）；导出需免费账号（与 FAQ / 主 CTA 注脚同口径，不夸大）。
          内链：/editor?template=（主 CTA 同款深链）、/templates、/online、
          /blog/how-to-make-your-own-stickers（2026-11-17 回补——当初的
          「并行工单在建」已过期，教程文早已上线）。 ---- */}
      <section className="mt-10" aria-labelledby="how-to-print">
        <h2 id="how-to-print" className="text-2xl font-bold tracking-tight text-foreground">
          How to print this template
        </h2>
        <ol className="mt-6 list-decimal space-y-3 pl-5">
          <li className="text-base leading-7 text-muted-foreground">
            <strong className="text-foreground">Open the template.</strong>{' '}
            <a
              href={editorUrl}
              className="font-semibold text-primary underline underline-offset-4 hover:opacity-90"
            >
              Open {t.name} in the editor
            </a>{' '}
            — it loads straight in your browser, free, with no sign-up to play.
          </li>
          <li className="text-base leading-7 text-muted-foreground">
            <strong className="text-foreground">Export the print version.</strong>{' '}
            In the export dock, take the print-ready pages: A4 or A3 sheets
            with crop lines and a 100 mm check strip. Exporting takes a free
            account — one click to create.
          </li>
          <li className="text-base leading-7 text-muted-foreground">
            <strong className="text-foreground">Set the printer, then cut.</strong>{' '}
            Print at actual size (100%) — letting the printer &ldquo;fit to
            page&rdquo; throws every sticker off scale, which is what the
            check strip is for: measure it once with any ruler. Plain paper
            works; sticker paper makes assembly nicer. Cut along the crop
            lines with scissors.
          </li>
        </ol>
        <p className="mt-6 text-base leading-7 text-muted-foreground">
          Want a different room? Browse the other{' '}
          <a
            href="/templates"
            className="font-semibold text-primary underline underline-offset-4 hover:opacity-90"
          >
            printable sticker templates
          </a>
          , or build your own scene from the included sticker library in the{' '}
          <a
            href="/online"
            className="font-semibold text-primary underline underline-offset-4 hover:opacity-90"
          >
            online sticker maker
          </a>
          .
        </p>
        {/* 2026-11-17 回补：教程文 slug /blog/how-to-make-your-own-stickers 早已
            上线（当初的「并行工单在建，避免竞态断链」已过期）。这条边让所有
            模板详情页 → 教程文都有上下文锚，补上两篇文不对称的入链结构；
            教程文侧对应的出链在 Step 2 段（blog → 模板集合页 + 工具）. */}
        <p className="mt-3 text-base leading-7 text-muted-foreground">
          New to printing at home?{' '}
          <a
            href="/blog/how-to-make-your-own-stickers"
            className="font-semibold text-primary underline underline-offset-4 hover:opacity-90"
          >
            The sticker-making guide
          </a>{' '}
          covers paper choice, print settings and the four ways to cut — the
          details that apply to every template on this site.
        </p>
      </section>

      {/* ---- 逐模板补充段（2026-12-06）：承接模板特有的搜索意图（姜饼 →
          "gingerbread house decorating stickers"）。默认不渲染，只有
          TEMPLATE_EXTRA_SECTIONS 登记的模板才有这一节。 ---- */}
      {extraSection && (
        <section className="mt-10" aria-labelledby="template-extra">
          <h2 id="template-extra" className="text-2xl font-bold tracking-tight text-foreground">
            {extraSection.heading}
          </h2>
          <p className="mt-3 text-base leading-7 text-muted-foreground">
            {extraSection.body}
          </p>
          {extraSection.linkHref && extraSection.linkLabel && (
            <p className="mt-3 text-base leading-7 text-muted-foreground">
              <a
                href={extraSection.linkHref}
                className="font-semibold text-primary underline underline-offset-4 hover:opacity-90"
              >
                {extraSection.linkLabel}
              </a>{' '}
              in the gallery.
            </p>
          )}
        </section>
      )}

      {/* ---- 加厚：FAQ（吃 PAA；JSON-LD FAQPage 与此同源） ---- */}
      <section className="mt-10" aria-labelledby="template-faq">
        <h2 id="template-faq" className="text-2xl font-bold tracking-tight text-foreground">
          Frequently asked questions
        </h2>
        <div className="mt-4 space-y-3">
          {LANDING_FAQ.map((f) => (
            <details key={f.q} className="rounded-xl border border-border px-4 py-3">
              <summary className="cursor-pointer select-none text-sm font-medium text-foreground">
                {f.q}
              </summary>
              <p className="mt-2 text-sm leading-6 text-muted-foreground">{f.a}</p>
            </details>
          ))}
        </div>
      </section>

      {/* JSON-LD（§7.3）：head 栅栏禁 script，落地页结构化数据放 body 输出。 */}
      <script
        type="application/ld+json"
        dangerouslySetInnerHTML={{
          __html: jsonLd({
            '@context': 'https://schema.org',
            '@graph': [
              {
                '@type': 'ImageObject',
                name: `${t.name} — finished 2.5D sticker scene · ${SITE_NAME_EN}`,
                description,
                contentUrl: sceneUrl(t.id),
                thumbnailUrl: ogImage,
                width: 1280,
                height: 960,
                // scene.webp 为 WebP（P1-4：原误标 image/png）
                encodingFormat: 'image/webp',
                inLanguage: 'en',
              },
              {
                '@type': 'FAQPage',
                mainEntity: LANDING_FAQ.map((f) => ({
                  '@type': 'Question',
                  name: f.q,
                  acceptedAnswer: { '@type': 'Answer', text: f.a },
                })),
              },
            ],
          }),
        }}
      />
      </main>
      <SiteFooter />
    </div>
  );
}
