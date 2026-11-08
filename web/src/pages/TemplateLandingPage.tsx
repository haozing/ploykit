import { useState } from 'react';
import { useSEO } from '@ploykit/hooks';
import { apiFetch, isApiError } from '@ploykit/client';
import { apiErrorMessage } from '@ploykit/ui';
import { useLocation, useNavigate } from '@tanstack/react-router';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { MOCK_TEMPLATES, templateDescription, templateMetaDescription, type TemplateInfo } from '../lib/templates';
import { SITE_NAME_EN } from '../lib/site';
import {
  BRIEF_TEXT_LIMIT,
  CUSTOM_STYLE_ID,
  STYLE_CARDS,
  STYLE_TEXT_LIMIT,
} from '../lib/style-cards';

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
 *   §8.5 P3 效用文案）+ FAQ 四问（吃 PAA）+ FAQPage JSON-LD——薄页 → 支撑内容。
 * - CTA 双轨（审计 B 项，§9 MVP「预生成 + 匿名即玩」）：主 CTA = 真链接直开
 *   编辑器（/editor?project= 模板 URL，boot.ts 直开协议，零等待零登录）；
 *   生成流程降为次级（自定义风格需 1–2 分钟 + 首次使用需账号，诚实标注）。
 *
 * 选择风格（docs/10 v2 §4）：大图与 CTA 之间的风格区块——经典风格（默认，
 * 免费）+ 6 张预设卡（STYLE_CARDS，与 style_cards.json 的 id 对齐）+ 自定义
 * 输入（styleId="custom" 时 styleBrief 必填）+ 可折叠主题描述（brief）。
 * 生成按钮是水合后的客户端增强（BlogPost 同款模式）：POST /api/v1/generations
 * 拿 taskId → 跳 /editor?task={taskId}；请求体按 docs/10 v2 §6 透传
 * styleId/styleBrief/brief（空值不传）。SSR 阶段按钮只渲染不执行；
 * 401 时跳 /login（state.from 由 loginRedirectTarget 守卫回跳）。
 *
 * SEO（docs/09 §7）：useSEO 全套（og:image 用 1200×630 的 og.jpg）+
 * body 内联 JSON-LD（ImageObject + FAQPage）。
 */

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
    desc: 'The 30 included stickers fill your sidebar. Drag furniture onto the walls, rugs onto the floor — every piece snaps into perspective.',
  },
  {
    n: '3',
    title: 'Print or share',
    desc: 'Export print-ready pages with crop lines, a die-cut-ready asset ZIP, or share the finished scene as an image.',
  },
] as const;

const LANDING_FAQ = [
  {
    q: 'Is this template really free?',
    a: 'Yes — the template, its 30 stickers, and the editor are free with no sign-up. Your scene is saved in your own browser.',
  },
  {
    q: 'Can I print my scene?',
    a: 'Yes. Exports include print-ready pages with crop lines for A4 and A3 paper, plus a die-cut-ready asset ZIP.',
  },
  {
    q: 'What is 2.5D isometric?',
    a: 'A room drawn from a fixed isometric angle — it reads as three-dimensional while staying a flat, printable image. All stickers are pre-drawn at the same angle, so they snap into the scene.',
  },
  {
    q: 'Can I restyle the room?',
    a: 'Yes — pick one of the preset art styles or describe your own before generating. Custom styles take 1–2 minutes to generate.',
  },
] as const;

export function TemplateLandingPage({ template }: { template?: TemplateInfo | null }) {
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const [starting, setStarting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // 风格选择：null = 经典模板风格（默认，POST 不带 styleId/styleBrief）；
  // 'custom' = 自定义（styleBrief 必填，前端先拦空文本）；其余 = 预设卡 id。
  const [styleId, setStyleId] = useState<string | null>(null);
  const [styleBrief, setStyleBrief] = useState('');
  // 主题描述（brief，可选 ≤200 字，留空 = 经典物品清单）。
  const [brief, setBrief] = useState('');

  // Loader 显式 null（模板下架/查无此行）→ 诚实空态（P2 审计修复：原实现
  // `template ?? MOCK_TEMPLATES[0]` 把 null 也吞成兜底数据，URL 与内容不符，
  // 构成软 404）；undefined（Loader 未接线的开发期）→ mock 兜底。
  const t = template === undefined ? MOCK_TEMPLATES[0]! : template;
  const description = t ? templateDescription(t) : '';
  const ogImage = t ? `/templates/${t.id}/og.jpg` : '/templates/room_shell_B/og.jpg';

  useSEO({
    title: t ? `${t.name} — Free Printable Template · ${SITE_NAME_EN}` : `Template not found · ${SITE_NAME_EN}`,
    description: t
      ? templateMetaDescription(t)
      : 'This template does not exist or has been taken down — pick another from the template list.',
    canonical: t ? `/templates/${t.id}` : '/templates',
    ogSiteName: SITE_NAME_EN,
    ogLocale: 'en_US',
    ogImage,
    ogImageAlt: t ? `${t.name} — 2.5D sticker scene template preview` : `${SITE_NAME_EN} template preview`,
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

  const start = async () => {
    // 自定义风格的前端预检：styleId="custom" 时 styleBrief 必填（docs/10 v2 §4），
    // 空文本直接拦下，不发无效请求。
    if (styleId === CUSTOM_STYLE_ID && styleBrief.trim() === '') {
      setError('Custom style needs a description (1–200 characters).');
      return;
    }
    setStarting(true);
    setError(null);
    try {
      // 契约见 docs/09 §6 + docs/10 v2 §6：POST /api/v1/generations → 202 { taskId }
      // styleId = 预设卡 id 或 "custom"；styleBrief = 自定义风格文本（custom 必填）；
      // brief = 内容主题（可选 ≤200 字）。三者都为空 = 经典模板风格（免费零开销）；
      // 空值一律不传（不发送 styleId: undefined）。
      const body: {
        templateId: string;
        styleId?: string;
        styleBrief?: string;
        brief?: string;
      } = { templateId: t.id };
      if (styleId !== null && styleId !== CUSTOM_STYLE_ID) body.styleId = styleId;
      if (styleId === CUSTOM_STYLE_ID) {
        body.styleId = CUSTOM_STYLE_ID;
        body.styleBrief = styleBrief.trim();
      }
      const briefTrimmed = brief.trim();
      if (briefTrimmed) body.brief = briefTrimmed;
      const res = await apiFetch<{ taskId: string }>('/api/v1/generations', {
        method: 'POST',
        body,
      });
      await navigate({ to: '/editor', search: { task: res.taskId } });
    } catch (err: unknown) {
      if (isApiError(err, 'E_UNAUTHENTICATED')) {
        // 与全站 from 约定一致：登录后回到本页，用户再点一次生成按钮。
        await navigate({ to: '/login', state: { from: pathname } as never });
        return;
      }
      setError(apiErrorMessage(err, 'Could not start the task — please try again.'));
    } finally {
      setStarting(false);
    }
  };

  // 直开编辑器（主 CTA）：?project= 模板 URL（boot.ts 直开协议），预生成模板
  // 零等待零登录——SEO 审计 B 项对齐 §9「匿名即玩」。
  const editorUrl = `/editor?project=${encodeURIComponent(`/templates/${t.id}/project.template.json`)}`;

  return (
    <div>
      <SiteHeader />
      <main className="mx-auto max-w-4xl px-6 py-16">
      <p className="text-sm text-muted-foreground">
        <a href="/templates" className="hover:text-foreground hover:underline">
          ← All templates
        </a>
      </p>
      <h1 className="mt-2 text-4xl font-bold tracking-tight text-foreground">{t.name}</h1>
      <p className="mt-4 text-lg leading-7 text-muted-foreground">{description}</p>

      <figure className="mt-8 overflow-hidden rounded-2xl border border-border">
        <img
          src={t.previewUrl}
          alt={`${t.name} — 2.5D isometric room with left wall, right wall and floor in perspective`}
          width={1152}
          height={864}
          className="w-full object-cover"
        />
        <figcaption className="border-t border-border px-4 py-2 text-sm text-muted-foreground">
          Two walls and a floor in fixed isometric perspective. The template ships
          with 30 ready-made stickers across five themed sheets — furniture for
          the walls, rugs for the floor.
        </figcaption>
      </figure>

      {/* 主 CTA（真链接）：预生成模板直开编辑器——零等待、零登录。 */}
      <div className="mt-8">
        <a
          href={editorUrl}
          className="inline-flex items-center rounded-xl bg-primary px-8 py-3 text-base font-semibold text-primary-foreground shadow transition hover:opacity-90"
        >
          Open in the editor — Free
        </a>
        <p className="mt-2 text-sm text-muted-foreground">
          Instant, no sign-up, no waiting — the template loads as-is.
        </p>
      </div>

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

      {/* 选择风格（docs/10 v2 §4）：radiogroup 单选卡片，默认经典风格。
          次级转化：自定义画风需走生成管线（1–2 分钟）。 */}
      <section className="mt-12" aria-label="Choose an art style">
        <h2 className="text-lg font-semibold tracking-tight text-foreground">Choose an art style</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          The classic template style opens instantly in the editor. Want a
          different look? Preset styles are free too — they restyle the room and
          its 30 stickers in one generated pass.
        </p>
        <div
          role="radiogroup"
          aria-label="Style cards"
          className="mt-4 grid grid-cols-2 gap-3 sm:grid-cols-4"
        >
          {/* 经典风格卡（默认选中）：免费徽标明示。 */}
          <button
            type="button"
            role="radio"
            aria-checked={styleId === null}
            onClick={() => {
              setStyleId(null);
              setError(null);
            }}
            className={
              'flex flex-col items-start gap-2 rounded-xl border px-3 py-3 text-left transition ' +
              (styleId === null
                ? 'border-primary bg-accent/50 ring-2 ring-primary/30'
                : 'border-border hover:border-primary/60')
            }
          >
            <span
              aria-hidden="true"
              className="h-9 w-full rounded-md border border-dashed border-border bg-muted"
            />
            <span className="flex w-full items-center justify-between gap-2">
              <span className="text-sm font-medium text-foreground">🏠 Classic</span>
              <span className="rounded-full border border-border px-2 py-0.5 text-xs text-muted-foreground">
                Free
              </span>
            </span>
          </button>
          {/* 6 张预设卡：id 与 assets/templates/style_cards.json 对齐（style-cards.ts）。 */}
          {STYLE_CARDS.map((card) => (
            <button
              key={card.id}
              type="button"
              role="radio"
              aria-checked={styleId === card.id}
              onClick={() => {
                setStyleId(card.id);
                setError(null);
              }}
              className={
                'flex flex-col items-start gap-2 rounded-xl border px-3 py-3 text-left transition ' +
                (styleId === card.id
                  ? 'border-primary bg-accent/50 ring-2 ring-primary/30'
                  : 'border-border hover:border-primary/60')
              }
            >
              <span
                aria-hidden="true"
                className="h-9 w-full rounded-md"
                style={{
                  background: `linear-gradient(135deg, ${card.swatch[0]}, ${card.swatch[1]})`,
                }}
              />
              <span className="text-sm font-medium text-foreground">
                {card.emoji} {card.label}
              </span>
            </button>
          ))}
          {/* 自定义卡：选中后展开风格描述输入（styleId="custom"，styleBrief 必填）。 */}
          <button
            type="button"
            role="radio"
            aria-checked={styleId === CUSTOM_STYLE_ID}
            onClick={() => {
              setStyleId(CUSTOM_STYLE_ID);
              setError(null);
            }}
            className={
              'flex flex-col items-start gap-2 rounded-xl border px-3 py-3 text-left transition ' +
              (styleId === CUSTOM_STYLE_ID
                ? 'border-primary bg-accent/50 ring-2 ring-primary/30'
                : 'border-border hover:border-primary/60')
            }
          >
            <span
              aria-hidden="true"
              className="flex h-9 w-full items-center justify-center rounded-md border border-dashed border-border text-lg"
            >
              ✏️
            </span>
            <span className="text-sm font-medium text-foreground">Custom style</span>
          </button>
        </div>

        {/* 自定义风格描述：仅 custom 卡选中时出现，≤200 字带计数。 */}
        {styleId === CUSTOM_STYLE_ID && (
          <div className="mt-4">
            <label
              htmlFor="style-brief"
              className="text-sm font-medium text-foreground"
            >
              Style description (required)
            </label>
            <textarea
              id="style-brief"
              value={styleBrief}
              maxLength={STYLE_TEXT_LIMIT}
              onChange={(e) => {
                setStyleBrief(e.target.value);
                setError(null);
              }}
              rows={3}
              placeholder="e.g. mint-and-cream walls, light wood floor, storybook watercolor…"
              className="mt-1.5 block w-full resize-y rounded-lg border border-input bg-transparent px-3 py-2 text-sm text-foreground outline-none transition placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50"
            />
            <p className="mt-1 text-xs text-muted-foreground">
              {styleBrief.length}/{STYLE_TEXT_LIMIT} · The more specific, the closer the match — every generation follows it
            </p>
          </div>
        )}

        {/* 主题描述（brief）：可选折叠输入，留空 = 经典物品清单。 */}
        <details className="mt-5 rounded-xl border border-border px-4 py-3">
          <summary className="cursor-pointer select-none text-sm font-medium text-foreground">
            Theme description (optional)
          </summary>
          <textarea
            value={brief}
            maxLength={BRIEF_TEXT_LIMIT}
            onChange={(e) => setBrief(e.target.value)}
            rows={3}
            aria-label="Theme description"
            placeholder="e.g. a space-themed kids room with rockets, planets and a little astronaut…"
            className="mt-3 block w-full resize-y rounded-lg border border-input bg-transparent px-3 py-2 text-sm text-foreground outline-none transition placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50"
          />
          <p className="mt-1 text-xs text-muted-foreground">
            {brief.length}/{BRIEF_TEXT_LIMIT} · Leave empty for the classic item list; describe a theme and AI plans 30 items around it
          </p>
        </details>
      </section>

      {/* 次级 CTA：生成（自定义画风走管线，1–2 分钟 + 首次需账号）。 */}
      <div className="mt-8 flex flex-col items-start gap-3">
        <button
          type="button"
          onClick={() => void start()}
          disabled={starting}
          className="inline-flex items-center rounded-xl border border-primary px-6 py-2.5 text-sm font-semibold text-primary transition hover:bg-primary/5 disabled:opacity-60"
        >
          {starting ? 'Starting…' : 'Generate with a custom style'}
        </button>
        {error && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <p className="text-sm text-muted-foreground">
          Restyles the room and its 30 stickers in one pass — takes 1–2 minutes,
          and needs a free account on first use.
        </p>
      </div>

      {/* JSON-LD（§7.3）：head 栅栏禁 script，落地页结构化数据放 body 输出。 */}
      <script
        type="application/ld+json"
        dangerouslySetInnerHTML={{
          __html: JSON.stringify({
            '@context': 'https://schema.org',
            '@graph': [
              {
                '@type': 'ImageObject',
                name: `${t.name} — ${SITE_NAME_EN} 2.5D sticker scene template`,
                description,
                contentUrl: t.previewUrl,
                thumbnailUrl: ogImage,
                width: 1152,
                height: 864,
                encodingFormat: 'image/png',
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
