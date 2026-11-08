import { useState } from 'react';
import { useSEO } from '@ploykit/hooks';
import { apiFetch, isApiError } from '@ploykit/client';
import { apiErrorMessage } from '@ploykit/ui';
import { useLocation, useNavigate } from '@tanstack/react-router';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { MOCK_TEMPLATES, templateDescription, type TemplateInfo } from '../lib/templates';
import {
  BRIEF_TEXT_LIMIT,
  CUSTOM_STYLE_ID,
  STYLE_CARDS,
  STYLE_TEXT_LIMIT,
} from '../lib/style-cards';

/**
 * 模板落地页（docs/09 §4.1：大图预览 + 风格描述 + 「立即创作」CTA）。
 *
 * render: 'static'——SSR 禁区（rendering.md §4.3）：模板数据走 Go Loader
 * props（集成阶段注册 '/templates/:id' 的 Paths+Loader，返回 { template }，
 * 未知 id 返回 renderx.ErrPageNotFound → 诚实 404）。Loader 未接线时回落
 * mock（room_shell_B），预渲染/集成后走真实数据，组件零改动。
 *
 * 选择风格（docs/10 v2 §4）：大图与 CTA 之间的风格区块——经典风格（默认，
 * 免费）+ 6 张预设卡（STYLE_CARDS，与 style_cards.json 的 id 对齐）+ 自定义
 * 输入（styleId="custom" 时 styleBrief 必填）+ 可折叠主题描述（brief）。
 * CTA 是水合后的客户端增强（BlogPost 同款模式）：POST /api/v1/generations
 * 拿 taskId → 跳 /editor?task={taskId}；请求体按 docs/10 v2 §6 透传
 * styleId/styleBrief/brief（空值不传）。SSR 阶段按钮只渲染不执行；
 * 401 时跳 /login（state.from 由 loginRedirectTarget 守卫回跳）。
 *
 * SEO（docs/09 §7）：useSEO 全套（og:image 用 1200×630 的 og.jpg）+
 * body 内联 JSON-LD ImageObject。
 */

const SITE_NAME = '叠景贴纸';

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
    title: t ? `${t.name} · 2.5D 贴纸模板 — ${SITE_NAME}` : `模板不存在 · ${SITE_NAME}`,
    description: t ? description : '该模板不存在或已下架，请从模板列表重新选择。',
    canonical: t ? `/templates/${t.id}` : '/templates',
    ogSiteName: SITE_NAME,
    ogLocale: 'zh_CN',
    ogImage,
    ogImageAlt: t ? `${t.name}模板预览图` : `${SITE_NAME} 模板预览图`,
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
              ← 全部模板
            </a>
          </p>
          <h1 className="mt-2 text-4xl font-bold tracking-tight text-foreground">模板不存在</h1>
          <p className="mt-4 text-lg text-muted-foreground">
            该模板可能已下架，请从模板列表重新选择。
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
      setError('已选「自定义风格」，请先填写风格描述（1–200 字）。');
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
        // 与全站 from 约定一致：登录后回到本页，用户再点一次「立即创作」。
        await navigate({ to: '/login', state: { from: pathname } as never });
        return;
      }
      setError(apiErrorMessage(err, '任务创建失败，请稍后重试'));
    } finally {
      setStarting(false);
    }
  };

  return (
    <div>
      <SiteHeader />
      <main className="mx-auto max-w-4xl px-6 py-16">
      <p className="text-sm text-muted-foreground">
        <a href="/templates" className="hover:text-foreground hover:underline">
          ← 全部模板
        </a>
      </p>
      <h1 className="mt-2 text-4xl font-bold tracking-tight text-foreground">{t.name}</h1>
      <p className="mt-4 text-lg leading-7 text-muted-foreground">{description}</p>

      <figure className="mt-8 overflow-hidden rounded-2xl border border-border">
        <img
          src={t.previewUrl}
          alt={`${t.name}模板的 2.5D 等距房间大图：左墙、右墙与地板三面透视场景`}
          width={1152}
          height={864}
          className="w-full object-cover"
        />
        <figcaption className="border-t border-border px-4 py-2 text-sm text-muted-foreground">
          按类 5 张图纸 × 6 件，共 30 个贴纸槽位（靠立家具 / 墙面装饰 / 通用摆件 /
          地毯平铺），几何七点已实测标定。
        </figcaption>
      </figure>

      {/* 选择风格（docs/10 v2 §4）：radiogroup 单选卡片，默认经典风格。 */}
      <section className="mt-10" aria-label="选择风格">
        <h2 className="text-lg font-semibold tracking-tight text-foreground">选择风格</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          不选即经典模板风格（免费，零额外开销）；预设卡同样免费。风格决定背景与
          30 件贴纸的画风——背景与贴纸同一次任务生成，天生同族。
        </p>
        <div
          role="radiogroup"
          aria-label="风格卡"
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
              <span className="text-sm font-medium text-foreground">🏠 经典风格</span>
              <span className="rounded-full border border-border px-2 py-0.5 text-xs text-muted-foreground">
                免费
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
            <span className="text-sm font-medium text-foreground">自定义风格</span>
          </button>
        </div>

        {/* 自定义风格描述：仅 custom 卡选中时出现，≤200 字带计数。 */}
        {styleId === CUSTOM_STYLE_ID && (
          <div className="mt-4">
            <label
              htmlFor="style-brief"
              className="text-sm font-medium text-foreground"
            >
              风格描述（必填）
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
              placeholder="例：薄荷绿奶油色墙面、原木地板，手绘绘本质感，干净可爱…"
              className="mt-1.5 block w-full resize-y rounded-lg border border-input bg-transparent px-3 py-2 text-sm text-foreground outline-none transition placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50"
            />
            <p className="mt-1 text-xs text-muted-foreground">
              {styleBrief.length}/{STYLE_TEXT_LIMIT} · 描述越具体，画风越贴近预期；每次任务都会按它生成
            </p>
          </div>
        )}

        {/* 主题描述（brief）：可选折叠输入，留空 = 经典物品清单。 */}
        <details className="mt-5 rounded-xl border border-border px-4 py-3">
          <summary className="cursor-pointer select-none text-sm font-medium text-foreground">
            主题描述（可选）
          </summary>
          <textarea
            value={brief}
            maxLength={BRIEF_TEXT_LIMIT}
            onChange={(e) => setBrief(e.target.value)}
            rows={3}
            aria-label="主题描述"
            placeholder="例：太空主题儿童房，想要火箭、星球和小宇航员…"
            className="mt-3 block w-full resize-y rounded-lg border border-input bg-transparent px-3 py-2 text-sm text-foreground outline-none transition placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50"
          />
          <p className="mt-1 text-xs text-muted-foreground">
            {brief.length}/{BRIEF_TEXT_LIMIT} · 留空 = 经典物品清单；填写后 AI 将围绕主题规划 30 件物品
          </p>
        </details>
      </section>

      <div className="mt-8 flex flex-col items-start gap-3">
        <button
          type="button"
          onClick={() => void start()}
          disabled={starting}
          className="inline-flex items-center rounded-xl bg-primary px-8 py-3 text-base font-semibold text-primary-foreground shadow transition hover:opacity-90 disabled:opacity-60"
        >
          {starting ? '任务创建中…' : '立即创作'}
        </button>
        {error && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <p className="text-sm text-muted-foreground">
          点击后开始 AI 生成（约 1–2 分钟），完成后自动进入编辑器。
        </p>
      </div>

      {/* JSON-LD（§7.3）：head 栅栏禁 script，落地页 ImageObject 放 body 输出 */}
      <script
        type="application/ld+json"
        dangerouslySetInnerHTML={{
          __html: JSON.stringify({
            '@context': 'https://schema.org',
            '@type': 'ImageObject',
            name: `${t.name} · ${SITE_NAME} 2.5D 贴纸模板`,
            description,
            contentUrl: t.previewUrl,
            thumbnailUrl: ogImage,
            width: 1152,
            height: 864,
            encodingFormat: 'image/png',
            inLanguage: 'zh-CN',
          }),
        }}
      />
      </main>
      <SiteFooter />
    </div>
  );
}
