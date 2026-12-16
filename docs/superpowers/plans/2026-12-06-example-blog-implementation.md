# example AI 博客实施计划 v4（AI 写稿 + 标签归档 + 301 + 多语言）

> **For agentic workers:** 按任务顺序执行，逐项勾选 checkbox；每个任务独立提交、独立验证。
> v1（人写博客）、v2（AI-first 无标签/301/多语言）、v3（审计前版本）作废，本文件为唯一实施规格。

**Goal:** 在 `example` 内交付一套 AI-first 多语言博客：

- AI 通过 `POST /api/blog/ingest` 提交 **Markdown + YAML front matter**（或 JSON）生成草稿；
- 平台管理员在 `/admin/blog` **审阅**（渲染预览 + 少量 Markdown 修改）后发布；
- 访客在默认语言 `/blog`、`/blog/page/:n`、`/blog/:slug`、`/blog/tag/:tag`，以及其他语言 `/blog/lang/:lang/...` 看到 renderx SSR 页面；
- 标签归档、多语言 hreflang/语言切换、slug 301 全部可用；
- 发布后**本实例**缓存立即失效，其他实例与 CDN 按 `Cache-Control` 在 60s 内收敛；sitemap 更新、IndexNow 可选推送。

**Architecture:** 博客域全部留在 `example`（`module myproduct`），不改框架迁移 001–999。`blog_post` 是唯一真源；正文存 Markdown，读取时 Go 侧渲染 + 白名单清洗；公开页走 renderx Paths/Loader；CSR 站内导航由 `PropsHandler` + `createPropsLoader()` 供数。**没有富文本编辑器、没有媒体库、没有分类 CRUD**——AI 写 MD、asset API 放图、tags/lang/redirect_from 走 front matter，人只审阅。

**唯一新增的核心能力（两处，均通用、非博客域）：**

1. `platform/renderx`：`HandlerDeps.LangFor` / `Service.LangFor` / `PrerenderDeps.LangFor`——按路径覆盖 `<html lang>`（否则多语言页的 `<html lang>` 永远是站点默认语言，SEO 错误）。缓存键仍是 `path × buildID`，所以所有语言必须走不同路径（本计划已满足），不引入语言维度缓存键。
2. `packages/ui`：`AdminShell.extraNav`——产品在管理台侧栏加自己的入口（`label` 为 i18n key，`labelText` 为字面量）。

---

## v4 修订摘要（相对 v3 的审计修正）

| 审计项 | v3 问题 | v4 修法 |
|---|---|---|
| ingest/assets 授权 | “PAT `blog:write` / 平台管理员；非 PAT 才查管理员”，而 `CredentialScope` 的 `nil` scope 代表 unrestricted，任何登录用户可创建无 scope PAT 绕过 | 所有来源先判 `p.IsPlatformAdmin`；`RequireScope` 只作第二道收窄；可选 `BLOG_INGEST_USER_IDS` allowlist；`source` 用 `pat:<PATID>` |
| `status` 默认值 | `DEFAULT 'published'`，漏写 status 直接上线 | `DEFAULT 'draft'`，存量行显式 UPDATE 为 published，默认保持 draft |
| props 上限 | 正文允许 256KB，列表/详情可能把 `content` 塞进 props，`MaxPropsBytes=512KB` 必炸 | `PostCard` / `PostDetail` 分离；列表永不 SELECT 正文；正文 64KB；写入时 HTML 超 448KB 返回 413 |
| 端点数量 | 计划写 11 条，实际 12 条 | 12 条；`routes_contract_test.go` 194 → 206；`mountProductionRoutes` 补 blog 挂载 |
| 301 完整性 | `ON CONFLICT` 可抢占他人 301；只挡已发布占用者，会 301 到 draft | `redirect_from` 归属冲突 409；任何 status 占用都跳过；下架/删除清理 |
| sitemap 草稿 | `Paths` 若复用 `blog.List`，草稿进 sitemap | `Paths` 只用 `PublishedSlugs` / `PublishedTagSlugs`；加 sitemap 不含草稿的测试 |
| `lang` 规范化 | `zh-CN` / `zh-cn` 会变成两个语言 | 入库前统一 `language[-REGION]`；DB CHECK 钉死；`BLOG_DEFAULT_LANG` 启动时规范化 |
| 站点语言 | `Lang: BLOG_DEFAULT_LANG` 会把全站 `<html lang>` 改成博客默认语言 | `SITE_LANG` 与 `BLOG_DEFAULT_LANG` 分离；`LangFor`：`/blog/**` → `BLOG_DEFAULT_LANG`，其余 → `SITE_LANG` |
| head 粘性 | 只处理了 `robots`；`og:image`/`keywords`/`alternate`/`document.lang` 会粘上一页 | `useBlogHead` 统一完整 head；`AlternateLinks` 带 `data-blog-seo` 并 unmount 清理；`document.lang` 清理回 `SITE_LANG` |
| 多实例失效 | 写成“发布后缓存立即失效” | 改为“本实例立即、其他实例 ≤60s”；`OnChanged` 必须 commit 后触发；旧 slug / 旧 translation_key 也失效 |
| IndexNow 客户端 | `indexNowEgress` 只在 `devOn` 内创建 | 装配期单独创建 `blogIndexNowEgress`，`PUBLIC_BASE_URL` + `INDEXNOW_KEY` 非空才启用 |
| 种子回填 | `ON CONFLICT DO NOTHING` 无法给存量两篇补 tags/SEO | `DO UPDATE ... WHERE source='seed' AND tags='{}'` |
| 注册漂移 | `cmd/app` 与 `cmd/render` 各写一遍 8 条路由 | 抽 `blog.RegisterSSR(...)`，两处共用；加 Loader 存在性测试 |
| 可发现性 | `Reconcile` 不校验 Loader，漏注册是静默空页 | 产品测试对 8 条 pattern 逐个 `LookupLoader` 断言非 nil |

---

## 0. 核心变化（相对人写/无 i18n 方案）

| 点 | 方案 |
|---|---|
| AI 写稿 | ingest API 收 Markdown + front matter；人只审阅/发布 |
| 富文本/媒体库 | **不做 UI**；asset API + Markdown 引用 |
| 标签 | front matter `tags`（ASCII slug 规则）→ `text[]` → 徽标 + `/blog/tag/:tag` 归档页（按语言） |
| 多语言 | `lang` + `translation_key`；默认语言无前缀，其他语言 `/blog/lang/:lang/...`；hreflang + `x-default` + 语言切换；per-page `<html lang>` |
| 301 | 发布后 slug 可在管理台修改；旧 slug 进 `blog_redirect` 表，`/blog/`/`/blog/lang/` 精确路径中间件 301；AI front matter 可带 `redirect_from`，但不得抢占他文已声明的旧 slug |
| 用户角色 | 审阅队列：预览 + 少量 Markdown 修改 + 发布/下架/删除；不是编辑器产品 |
| 授权 | ingest/assets 对所有来源要求 `IsPlatformAdmin`；PAT 的 `blog:write` 只收窄、不授权 |

---

## 1. 范围

### P0（本批）

| 能力 | 形态 |
|---|---|
| **AI 摄取** | `POST /api/blog/ingest`：`text/markdown`（front matter）或 JSON；**平台管理员（PAT 继承管理员位）**；`(source, external_id, lang)` 幂等；`content_hash` 无变化不写库；**只产出 draft** |
| **资产** | `POST /api/blog/assets`（管理员 PAT）与 `POST /api/admin/blog/upload`（管理员会话）；`storagex`；返回 `/uploads/blog/assets/...` |
| **数据** | `blog_post`：`id` PK、`(lang, slug)` 唯一、status、SEO、`tags text[]`、`lang`、`translation_key`、`source`、`external_id`、`content_hash`、`redirect_from text[]`、封面 URL、时间戳；`blog_redirect(lang, from_slug, to_slug)` |
| **多语言** | 默认语言（`BLOG_DEFAULT_LANG`）无前缀；其他语言 `/blog/lang/:lang` 及三个子路由；hreflang/`x-default`；语言切换；每页 `<html lang>`；sitemap 全语言 |
| **标签归档** | `/blog/tag/:tag`（按语言）；Paths 只枚举 ≥2 篇的标签；运行时任意标签页 200（0 篇 404）；<2 篇 `noindex, follow`；sitemap 只收 ≥2 |
| **301** | 发布后 slug 可改；旧 slug → `blog_redirect`；精确路径中间件 301；AI `redirect_from` 在发布时同步，冲突 409；下架删除指向该文的跳转，重新发布恢复；新文占用旧 slug 时删跳转（活页优先） |
| **审阅台** | `/admin/blog` 列表（status/lang 筛选）+ `/admin/blog/new` + `/admin/blog/edit/:lang/:slug`：渲染预览 + Markdown 文本域 + 元数据小改 + 发布/下架/删除；`redirect_from`/`translation_key` 字段 |
| **公开面** | 默认与语言前缀共 8 条路由（见 §4）；标签徽标；语言切换 |
| **SEO** | `useBlogHead` 完整 head、hreflang、JSON-LD、canonical、og、sitemap lastmod、robots |
| **发布回路** | 发布/更新/下架/删除 →（commit 后）`renderx.Invalidate`（含旧 slug 与翻译组）+ 可选 IndexNow |
| **测试** | front matter、ingest 幂等/冲突、清洗、store、HTTP、loader/sitemap、hreflang、301、标签、前端、长文 props、手工走查 |

### 明确不做

- 富文本 WYSIWYG、媒体库 UI、分类、评论、RSS、搜索、修订历史、差异视图、定时发布
- AI 直接发布（本批一律 draft；P1 加 `blog:publish` + `publish:true`）
- MCP 工具（P1；REST 已足够 agent 调用）
- 每语言独立部署（本批单部署多语言；若改独立部署可去掉 `LangFor` 与语言路由，见 §9）
- 中文标签/非 ASCII 标签（标签必须是 ASCII slug；中文可用英文标签）
- 多语言 logo/title 等站点级文案（UI chrome 仍是 `SITE_LANG`）
- 多实例缓存广播（本批用短 `Cache-Control` 收敛；共享失效总线是 P2）

---

## 2. 数据模型（迁移 1016）

文件：`example/cmd/app/migrations/1016_blog_i18n.up.sql` / `.down.sql`

```sql
-- up（按顺序执行，避免多动作 ALTER 的歧义）
ALTER TABLE blog_post ADD COLUMN id bigint GENERATED ALWAYS AS IDENTITY;
ALTER TABLE blog_post ADD COLUMN status          text        NOT NULL DEFAULT 'draft';
ALTER TABLE blog_post ADD COLUMN seo_title       text        NOT NULL DEFAULT '';
ALTER TABLE blog_post ADD COLUMN keywords        text        NOT NULL DEFAULT '';
ALTER TABLE blog_post ADD COLUMN description     text        NOT NULL DEFAULT '';
ALTER TABLE blog_post ADD COLUMN cover_url       text        NOT NULL DEFAULT '';
ALTER TABLE blog_post ADD COLUMN tags            text[]      NOT NULL DEFAULT '{}';
ALTER TABLE blog_post ADD COLUMN body_format     text        NOT NULL DEFAULT 'markdown';
ALTER TABLE blog_post ADD COLUMN lang            text        NOT NULL DEFAULT 'zh-CN';
ALTER TABLE blog_post ADD COLUMN translation_key text        NOT NULL DEFAULT '';
ALTER TABLE blog_post ADD COLUMN source          text        NOT NULL DEFAULT '';
ALTER TABLE blog_post ADD COLUMN external_id     text        NOT NULL DEFAULT '';
ALTER TABLE blog_post ADD COLUMN content_hash    text        NOT NULL DEFAULT '';
ALTER TABLE blog_post ADD COLUMN redirect_from   text[]      NOT NULL DEFAULT '{}';
ALTER TABLE blog_post ADD COLUMN updated_at      timestamptz NOT NULL DEFAULT now();
ALTER TABLE blog_post ADD COLUMN published_at    timestamptz;

-- 存量行：v3 之前只有 published 语义；显式回填，再把默认值落回 draft
UPDATE blog_post SET status = 'published';
ALTER TABLE blog_post ALTER COLUMN status SET DEFAULT 'draft';

-- 存量行 lang 取示例默认；之后强制由应用显式传入（无 DB 默认，避免 env 与 schema 漂移）
UPDATE blog_post SET lang = 'zh-CN' WHERE lang = '';
ALTER TABLE blog_post ALTER COLUMN lang DROP DEFAULT;

UPDATE blog_post SET published_at = created_at WHERE published_at IS NULL;
UPDATE blog_post SET description = excerpt WHERE description = '' AND excerpt <> '';
-- 让种子回填的 WHERE source='seed' 能命中存量两篇（否则 source='' 永远不回填 tags/SEO）
UPDATE blog_post SET source = 'seed'
WHERE source = '' AND slug IN ('hello-renderx', 'quickjs-inside');

-- slug PK → id PK + (lang, slug) 唯一（多语言同 slug 必须能共存）
ALTER TABLE blog_post DROP CONSTRAINT blog_post_pkey;
ALTER TABLE blog_post ADD CONSTRAINT blog_post_pkey PRIMARY KEY (id);
ALTER TABLE blog_post ADD CONSTRAINT blog_post_lang_slug_key UNIQUE (lang, slug);

ALTER TABLE blog_post
  ADD CONSTRAINT blog_post_status_check CHECK (status IN ('draft', 'published')),
  ADD CONSTRAINT blog_post_lang_check CHECK (lang ~ '^[a-z]{2,8}(-[A-Z]{2,8})?$'),
  ADD CONSTRAINT blog_post_slug_check CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND char_length(slug) <= 120),
  ADD CONSTRAINT blog_post_body_format_check CHECK (body_format IN ('markdown', 'html')),
  ADD CONSTRAINT blog_post_tags_check CHECK (cardinality(tags) <= 8),
  ADD CONSTRAINT blog_post_redirect_check CHECK (cardinality(redirect_from) <= 16),
  ADD CONSTRAINT blog_post_external_check CHECK (char_length(external_id) <= 128),
  ADD CONSTRAINT blog_post_translation_check CHECK (char_length(translation_key) <= 128);

CREATE INDEX blog_post_public_idx ON blog_post (lang, status, published_at DESC);
CREATE INDEX blog_post_tags_idx   ON blog_post USING GIN (tags);
-- 多 agent 幂等：source 是 principal 的稳定标识（pat:<PATID> / admin:<userID>），
-- 不并入 source 时两个 agent 用同一个 external_id 会互相覆盖草稿。
CREATE UNIQUE INDEX blog_post_external_uidx
  ON blog_post (source, external_id, lang) WHERE external_id <> '';
CREATE UNIQUE INDEX blog_post_translation_uidx
  ON blog_post (translation_key, lang) WHERE translation_key <> '';

CREATE TABLE blog_redirect (
  lang       text NOT NULL,
  from_slug  text NOT NULL,
  to_slug    text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (lang, from_slug),
  CONSTRAINT blog_redirect_lang_check CHECK (lang ~ '^[a-z]{2,8}(-[A-Z]{2,8})?$'),
  CONSTRAINT blog_redirect_from_check CHECK (from_slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND char_length(from_slug) <= 120),
  CONSTRAINT blog_redirect_to_check CHECK (to_slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND char_length(to_slug) <= 120)
);
CREATE INDEX blog_redirect_to_idx ON blog_redirect (lang, to_slug);
```

```sql
-- down（注意：若已存在跨语言同 slug 数据，恢复 slug PK 会失败——down 仅用于单语言数据/回滚演练）
DROP TABLE IF EXISTS blog_redirect;
DROP INDEX IF EXISTS blog_post_translation_uidx;
DROP INDEX IF EXISTS blog_post_external_uidx;
DROP INDEX IF EXISTS blog_post_tags_idx;
DROP INDEX IF EXISTS blog_post_public_idx;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_translation_check;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_external_check;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_redirect_check;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_tags_check;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_body_format_check;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_slug_check;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_lang_check;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_status_check;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_lang_slug_key;
ALTER TABLE blog_post DROP CONSTRAINT IF EXISTS blog_post_pkey;
ALTER TABLE blog_post ADD CONSTRAINT blog_post_pkey PRIMARY KEY (slug);
ALTER TABLE blog_post
  DROP COLUMN IF EXISTS published_at,
  DROP COLUMN IF EXISTS updated_at,
  DROP COLUMN IF EXISTS redirect_from,
  DROP COLUMN IF EXISTS content_hash,
  DROP COLUMN IF EXISTS external_id,
  DROP COLUMN IF EXISTS source,
  DROP COLUMN IF EXISTS translation_key,
  DROP COLUMN IF EXISTS lang,
  DROP COLUMN IF EXISTS body_format,
  DROP COLUMN IF EXISTS tags,
  DROP COLUMN IF EXISTS cover_url,
  DROP COLUMN IF EXISTS description,
  DROP COLUMN IF EXISTS keywords,
  DROP COLUMN IF EXISTS seo_title,
  DROP COLUMN IF EXISTS status,
  DROP COLUMN IF EXISTS id;
```

字段语义：

| 列 | 语义 |
|---|---|
| `id` | 代理主键；对外仍用 `(lang, slug)` 寻址 |
| `slug` | `(lang, slug)` 唯一；ASCII 小写 slug，`^[a-z0-9]+(-[a-z0-9]+)*$`，≤120；发布后可改（触发 301） |
| `status` | `draft` / `published`；**默认 draft**，发布是显式动作 |
| `content` | 正文源；`body_format=markdown`（默认）/ `html`（导入） |
| `tags` | ASCII slug 标签（`^[a-z0-9]+(-[a-z0-9]+)*$`，≤30，≤8 个） |
| `lang` | BCP47-ish，已规范化（`en`、`zh-CN`）；无 DB 默认，应用显式传入；默认路由语言由 `BLOG_DEFAULT_LANG` 决定 |
| `translation_key` | 同组译文键；`(translation_key, lang)` 唯一（非空时） |
| `source` | 摄取 principal 派生：`pat:<PATID>` / `admin:<userID>` / `seed`；管理台只读 |
| `external_id` | AI 幂等键；`(source, external_id, lang)` 唯一 |
| `content_hash` | 元数据+正文 SHA256；无变化不写库 |
| `redirect_from` | 该文曾经/声明要 301 的旧 slug；发布时同步进 `blog_redirect`；≤16 条 |
| `cover_url` | `/uploads/blog/assets/...` 或 `https://...`；空=无封面 |
| `published_at` | 首次发布 now；下架保留 |
| `updated_at` | 每次写入 now；sitemap lastmod |

种子：两篇示例文补 `status='published'`、`published_at`、`tags`（ASCII）、`seo_title`、`description`、`source='seed'`：

```sql
INSERT INTO blog_post (..., status, published_at, source, lang)
VALUES (..., 'published', now(), 'seed', 'zh-CN')
ON CONFLICT (lang, slug) DO UPDATE
  SET tags = EXCLUDED.tags,
      seo_title = EXCLUDED.seo_title,
      description = EXCLUDED.description,
      cover_url = EXCLUDED.cover_url
  WHERE blog_post.source = 'seed' AND blog_post.tags = '{}'
    AND blog_post.seo_title = '' AND blog_post.cover_url = '';
```

`ON CONFLICT DO UPDATE ... WHERE` 只回填“仍是种子且没被管理台改过 tags/SEO/封面”的行；管理台编辑过的文章不会被每次启动回滚。

---

## 3. AI 摄取契约

### 3.1 端点

```
POST /api/blog/ingest
Content-Type: text/markdown | text/plain | application/json
Authorization: Bearer <PAT>
```

- Markdown/文本：`---` YAML front matter + 正文；JSON：`{"front": {...}, "content": "..."}`。
- **授权（v4 修正，顺序固定）：**
  1. `webx.P` 已认证（否则 401）。
  2. **`p.IsPlatformAdmin` 必须为 true**（PAT principal 继承用户的管理员位，见 `identity/adapters/pgrepo/pats.go:65`）。不满足 → 403。
  3. 若 `p.Source == webx.SourcePAT`，再要求 `p.Scope.Allows("blog:write")`，作为第二道收窄；**`Scope == nil` 代表 unrestricted，不能当成“无权限”**。真正的边界是第 2 条。
  4. 可选 `BLOG_INGEST_USER_IDS`（逗号分隔的 user id）：允许非管理员的服务账号；默认空 = 只有平台管理员。
  - 不把 `RequireScope` 放在装配层；放进 `MountIngest`，避免新挂载点漏套。
- 正文 ≤64KB；资产单独端点。**写入时**渲染并检查 `len(content_html) <= 448KB`，超限 413 `E_CONTENT_TOO_LARGE`（见 §4）；loader 不做 413 映射。
- 审计：`blog.post.ingest.create/update`；`source = "pat:"+p.PATID`（PAT）或 `"admin:"+p.UserID`（会话）；`source` 不读 front matter（防冒充）。

### 3.2 front matter

```markdown
---
title: "How to Choose Bead Sizes"
slug: "how-to-choose-bead-sizes"          # 必填；可省略时由 title Slugify（非 ASCII 会失败）
excerpt: "A practical sizing guide..."
tags: ["guides", "sizing"]                 # ASCII slug；数组或逗号串；≤8
seo_title: "Bead Sizing Guide"
keywords: "bead size, wrist size"
description: "How to measure..."
cover: "/uploads/blog/assets/cover.jpg"    # 或 https://...；空=无封面
lang: "en"                                 # 缺省 BLOG_DEFAULT_LANG（启动时规范化）
translation_key: "bead-sizing"             # 可选；同组译文
external_id: "agent-x/topic-42-en"         # 强烈建议；按 (source, external_id, lang) 幂等
redirect_from: ["old-bead-sizing"]         # 可选；≤16；发布时 301
---

## Heading

Markdown body...
```

- `source` 不读 front matter（防冒充）。
- unknown 字段忽略；缺 closing `---`、非法 YAML → 400。
- tags 规范化：trim、lowercase、空格→`-`、去非法字符、去重；结果为空 → 400（要求 ASCII slug）。
- `lang` 规范化：语言小写、地区大写（`zh-cn` → `zh-CN`）；格式 `^[a-z]{2,8}(-[A-Z]{2,8})?$`；缺省取 `BLOG_DEFAULT_LANG`（同样规范化）。
- `slug` / `redirect_from` 每项：`^[a-z0-9]+(-[a-z0-9]+)*$`，≤120；保留 slug `page`/`tag`/`lang` 禁止使用（避免与路由前缀冲突）。
- `redirect_from` ≤16 条，不能等于当前 slug；**任何一项若已被另一篇文章的 `redirect_from` 声明，或目标 `(lang, slug)` 已被任何 status 的文章占用 → 409 `E_REDIRECT_CONFLICT`**，要求人工处理，不做静默覆盖。
- `cover` front matter 映射到 `cover_url`；只接受 `/uploads/` 或 `https://`（CSP `img-src` 不含 `http:`）。
- `external_id` ≤128；`translation_key` ≤128；`content` ≤64KB；其余字段长度同 §8。

### 3.3 摄取算法

1. 解析 + 校验 + 规范化；`content_hash = SHA256(canonical metadata + "\n" + body)`。
2. 若 `external_id` 非空，按 `(source, external_id, lang)` 查：
   - 不存在 → 插入 draft（`(lang, slug)` 撞车 → 409）。
   - 存在且 hash 相同 → `200 {unchanged:true}`（不写库、不失效）。
   - 存在且 `status='published'` 且内容不同 → **409 `E_ALREADY_PUBLISHED`**（先下架或管理台改）。
   - 存在且 draft → 更新（draft 可改 slug；`(lang, slug)` 撞他篇 → 409；`translation_key` 撞同语言 → 409）。
3. 若 `external_id` 为空：只创建；`(lang, slug)` 已存在 → 409（要求用 external_id 更新）。
4. 草稿不触发公开缓存失效；发布由审阅台负责。

响应：`{"post": {...}, "created": true, "updated": false, "unchanged": false}`。

### 3.4 资产

```
POST /api/blog/assets         (管理员 PAT，scope blog:write 作为第二道)
POST /api/admin/blog/upload   (管理员会话)
```

- ≤3MB；`http.DetectContentType` 只允许 jpeg/png/webp/gif（拒绝 svg）。
- key `blog/assets/<uuid>.<ext>`；`storagex.Put`；返回 `{key,url,size}`。
- 上传共享 `uploadAsset`；`BodyLimitExcept` 单层 + handler 3MB，不叠第二层 `BodyLimit`。

---

## 4. 公开路由（8 条）

| 默认语言（`BLOG_DEFAULT_LANG`） | 其他语言 |
|---|---|
| `/blog` | `/blog/lang/:lang` |
| `/blog/page/:n` | `/blog/lang/:lang/page/:n` |
| `/blog/:slug` | `/blog/lang/:lang/:slug` |
| `/blog/tag/:tag` | `/blog/lang/:lang/tag/:tag` |

- 非默认语言的 `lang` 必须是已发布的非默认语言；`/blog/lang/:default/...` 一律 404（避免同内容双 URL）。
- 列表分页 12（Go 单一常量）。
- 标签是 ASCII slug，直接进路径；`renderx.ValidParamValue` 允许 a-z/0-9/-/_，天然合法。
- `/blog/page/1` 与 `/blog/lang/:lang/page/1` → 301 到索引页；`n < 1`、`n > totalPages`、`n` 非数字 → `ErrPageNotFound`。
- **props 投影（v4 修正）：**
  - `PostCard`：`{slug, title, excerpt, tags, cover_url, published_at, lang}`；列表/标签/管理列表**只用它，永不 SELECT `content` / `content_html`**。
  - `PostDetail`：`PostCard` + `{content_html, seo_title, keywords, description, updated_at}`；**不含原始 `content`，也不含 `source`/`external_id`**（这两个只在管理端 `AdminPost` 返回，避免公开 props 泄露 principal 标识）。
  - 详情 props：`{post: PostDetail, ogImage, siteURL, lang, defaultLang, alternates}`；
  - 列表 props：`{posts: PostCard[], page, totalPages, siteURL, lang, defaultLang, languages}`；
  - 标签 props：`{tag, posts: PostCard[], count, siteURL, lang, defaultLang, languages}`。
- budget：`MaxPropsBytes = 512<<10`（`platform/renderx/renderx.go:28`）。正文上限 64KB；**写入时**（ingest / 管理保存）渲染并计算 `len(content_html)`，超过 **448KB**（给 JSON 转义/metadata 留余量）返回 413 `E_CONTENT_TOO_LARGE`，不落库。loader 不做 413 映射（renderx 只把 `ErrPageNotFound` 映射 404，其它 loader 错误走 500）；若历史数据超限，loader 记录 `Warn` 并按 500 处理，靠 CI 扫描/重存修复。
- `alternates`：按 `translation_key` 查全部已发布译文，构造 `{lang,url}`；另加 `{lang:"x-default", url:默认语言版本}`（若存在）。
- `languages`：已发布语言列表（默认 + 其他），供语言切换。

### 路径助手（Go 与 TS 各一份）

```
DetailPath(lang, slug) → default ? "/blog/"+slug : "/blog/lang/"+lang+"/"+slug
IndexPath(lang)        → default ? "/blog"      : "/blog/lang/"+lang
PagePath(lang, n)      → default ? "/blog/page/"+n : "/blog/lang/"+lang+"/page/"+n
TagPath(lang, tag)     → default ? "/blog/tag/"+tag : "/blog/lang/"+lang+"/tag/"+tag
```

---

## 5. 多语言（P0）

### 5.1 模型

- `lang` 每篇一个；`translation_key` 分组；`(translation_key, lang)` 唯一（非空）。
- 默认语言由 `BLOG_DEFAULT_LANG`（env）决定；示例默认 `zh-CN`。**启动时规范化**，并在 README 写清“首次部署后不要改默认语言；改默认语言需要数据迁移”。
- 站点 chrome 语言由 `SITE_LANG`（env，默认 `zh-CN`）决定；`BLOG_DEFAULT_LANG` 只决定博客默认语言与无前缀路由。两者可以不同，但默认建议相同。**默认语言博客页（`/blog`、`/blog/:slug` 等无前缀路径）的 `<html lang>` 必须是 `BLOG_DEFAULT_LANG`，不是 `SITE_LANG`**；`LangFor` 按“是否博客路径”分流。
- 同一 slug 可存在于不同语言（`(lang, slug)` 唯一），URL 不同。

### 5.2 `<html lang>`：renderx `LangFor`（核心小改）

现状 `HandlerDeps.Lang` 是全局，`RenderDocument`/`RenderOnce` 取它；多语言页必须按路径覆盖。

改动：

- `HandlerDeps.LangFor func(pathname string) string`（可选；nil = 用 `Lang`）。
- `handler.ServeHTTP` 渲染/缓存 miss 时：`lang := deps.Lang; if deps.LangFor != nil { lang = deps.LangFor(path) }`，传给 `RenderOnce`。
- `Service.LangFor` + `invalidate.go` 的 `Refresh` 同款覆盖（否则 Refresh 重渲染会用错 lang）。
- `PrerenderDeps.LangFor`（`cmd/render` 预热时用）。
- `dev.go` 同款（可选；nil = 现状）。
- 测试：LangFor 覆盖 / 默认不变 / Refresh / Prerender；文档 `docs/rendering.md` 记边界（LangFor 只写 `<html lang>`，缓存键仍是 path）。
- 客户端 SPA 导航：页面在 `useLayoutEffect` 设 `document.documentElement.lang = lang`，**并在 cleanup 里恢复 `SITE_LANG`**，避免从 `/blog/lang/en` 导航到 `/admin` 后 `<html lang>` 仍是 `en`。

示例装配：

```go
func langForPath(path string) string {
    // /blog/lang/<lang>/... → <lang>（已规范化）
    if rest, ok := strings.CutPrefix(path, "/blog/lang/"); ok {
        if lang, _, _ := strings.Cut(rest, "/"); ValidateLang(lang) {
            return lang
        }
    }
    // 默认语言博客页（含 /blog、/blog/:slug、/blog/page/:n、/blog/tag/:tag）→ BLOG_DEFAULT_LANG
    if path == "/blog" || strings.HasPrefix(path, "/blog/") {
        return defaultLang
    }
    // 其余站点页面 → SITE_LANG
    return siteLang
}
renderx.HandlerDeps{ ..., Lang: siteLang, LangFor: langForPath }
```

`platform-api-index.md` 的 `HandlerDeps` 字段表同步加 `LangFor`。

### 5.3 hreflang / canonical / og / head 状态

`useSEO` 的语义是**粘性**的：不传 `robots`/`og:image`/`og:locale`/`keywords` 时，上一页的值会保留（`packages/runtime/src/browser.ts` 的 meta 按 name/property upsert，`upsertOther` 只追加）。因此：

- **每个博客页面都必须显式声明完整 head**。`pages/blog-seo.tsx` 提供 `useBlogHead(input)`，统一输出：
  - `title`、`description`、`canonical`、`robots`（`index, follow` 或 `noindex, follow`）
  - `og:type`、`og:locale`、`og:site_name`、`og:url`、`og:image`（文章封面或站点默认 `/og-default.png`；有 `siteURL` 时绝对化为 `siteURL+cover_url`）
  - `keywords`（无关键词时传空字符串，覆盖上一页的值）
  - 文章页额外：`article:published_time`、`article:modified_time`
- `alternates` 逐条 `link rel="alternate" hreflang="..." href="siteURL+path"`，带 `data-blog-seo="alternate"` 和 `data-blog-page="<当前 pathname>"`。**`emitDirective` 负责 SSR 输出**（否则服务端 HTML 没有 hreflang）；`AlternateLinks` 用 `useLayoutEffect` 做清理：移除 `data-blog-page` 不等于当前 pathname 的旧 alternate（处理 SPA 导航累积），unmount 时移除当前 pathname 的全部 alternate。**不能“先移除全部再依赖 render 期输出”**——effect 晚于 render，会把刚发出的新 link 一起删掉。无 `siteURL`（`PUBLIC_BASE_URL` 未配）时省略 hreflang（hreflang 必须是绝对 URL；renderx 只绝对化 canonical/og，不会处理 hreflang）。
- 非文章页：`useLayoutEffect` 移除 `meta[property^="article:"]`（`upsertOther` 只增不删，文章页的 `article:published_time` 会粘到列表页）；文章页显式重发。
- `og:locale` 用规范化后的 `lang` 映射（`en`→`en_US`，`zh-CN`→`zh_CN`，其余 `-`→`_`）。
- 标签页：canonical 自指；`<2` 篇 `robots: noindex, follow`；`>=2` 篇 `index, follow`。
- `document.documentElement.lang` 由 `useBlogHead` 统一设置并 cleanup 回 `SITE_LANG`。
- JSON-LD 放正文（`script type="application/ld+json"`）；`renderx` 的 `denyTags` 只拦 head directive，不拦 React body。序列化必须转义 `</script>`、`<!--`、U+2028/2029。

### 5.4 IndexNow / sitemap

- sitemap 含所有语言的详情/列表/分页/标签（标签 ≥2），**只含 published**；`/blog/page/1` 不进 sitemap（canonical 到索引页）。
- IndexNow 推详情 + 该语言首页 + 标签页；发布译文时同时推 `alternates` 其他语言详情（hreflang 变化）。
- `egressx` 客户端在装配期单独创建（`PUBLIC_BASE_URL` + `INDEXNOW_KEY` 非空才启用）；**不能复用 `if devOn` 里的 `indexNowEgress`**（`main.go:855` 只在 dev 面创建）。`/{key}.txt` 已由 `renderx.go:66` 挂载。

---

## 6. 标签归档（P0）

- 标签规则：ASCII slug（`^[a-z0-9]+(-[a-z0-9]+)*$`，≤30，≤8/篇）；front matter 自动规范化。
- 归档页 `/blog/tag/:tag` 与 `/blog/lang/:lang/tag/:tag`：
  - 查询该语言、该标签的已发布文章（≤200）；0 篇 → `ErrPageNotFound`。
  - `count < 2` → `useBlogHead({robots:'noindex, follow'})`；`>=2` → `'index, follow'`。
  - 页面：标题 `Tag: <tag>`、文章卡列表、语言切换/返回博客。
- `Paths` 只枚举该标签在该语言 ≥2 篇的标签（sitemap/预渲染）；运行时任意标签页仍可访问。
- 标签徽标：详情/列表卡片上链到 `TagPath(lang, tag)`；无标签归档的薄页策略见上。
- sitemap lastmod：该语言该标签下 `max(updated_at)`。

查询：

```sql
-- 归档列表（GIN 可命中 @>；= ANY 不一定走索引）
SELECT ... FROM blog_post
WHERE lang=$1 AND status='published' AND tags @> ARRAY[$2]
ORDER BY published_at DESC NULLS LAST LIMIT 200;
-- Paths 标签（≥2）
SELECT tag FROM blog_post, unnest(tags) AS tag
WHERE lang=$1 AND status='published'
GROUP BY tag HAVING count(*) >= 2;
```

---

## 7. 301 跳转（P0）

### 7.1 表与同步

`blog_redirect(lang, from_slug, to_slug, created_at)`，PK `(lang, from_slug)`，`(lang, to_slug)` 索引。
`blog_post.redirect_from text[]` 是“该文声明/曾经用过的旧 slug”真源。

同步规则（发布/保存时，事务内）：

1. `DELETE FROM blog_redirect WHERE lang=$1 AND (from_slug=$slug OR to_slug=$slug)`：当前 slug 作为 live 页优先，清掉以它为源的跳转；清掉指向它的旧表项后重建。
2. 对 `redirect_from` 每项：
   - 若等于当前 slug / 非法 slug / **任何 status** 的文章占用了该 `(lang, slug)` → 跳过（活页优先；draft 占用也必须跳过，否则 301 到 404）。
   - **归属冲突检查**：`SELECT 1 FROM blog_post WHERE lang=$1 AND $2 = ANY(redirect_from) AND slug <> $3`。命中 → **409 `E_REDIRECT_CONFLICT`**，不执行 upsert；AI 摄取在插入前就做同一检查并 409，管理台保存时返回 409 让管理员处理。
   - `INSERT ... ON CONFLICT (lang, from_slug) DO UPDATE SET to_slug=EXCLUDED.to_slug`（仅在上一步没有冲突时）。
3. 未发布（draft）不写 `blog_redirect`（否则 301 到 404）。

生命周期：

- **管理台修改已发布文章的 slug**：把旧 slug 追加进 `redirect_from`（≤16），更新行 + 同步表；旧 URL 301 到新 URL。
- **AI `redirect_from`**：存入行；发布时同步。
- **下架**：删除 `to_slug=该 slug` 的跳转（避免 301→404）；`redirect_from` 保留。
- **重新发布**：按 `redirect_from` 重建跳转。
- **删除文章**：删除 `from_slug=该 slug` 与 `to_slug=该 slug` 的跳转。
- **新建/改 slug 占用旧 slug**：删除 `(lang, newSlug)` 跳转（活页优先，否则中间件会遮蔽新文）。

### 7.2 中间件

在 renderx 兜底之前，挂在 `renderOK` 分支（`main.go:1687` 对应的位置），降级分支（`main.go:1691`）不挂：

```go
mux.Handle("/", trafficMW(blogRedirectMW(pool, defaultLang,
    spaCsp(webx.Gzip(renderH)))))
```

（v3 里的 `wrapHTML` 并不存在；实际链是 `trafficMW(spaCsp(webx.Gzip(renderH)))`。放在 `trafficMW` 内是为了让 301 也进流量计数；不想要计数可把 `blogRedirectMW` 放到 `trafficMW` 外，但不能省 `spaCsp`/`Gzip`。）

- 仅 GET/HEAD；只匹配“详情形状”的路径：
  - `/blog/<slug>`（1 段；排除 `page`/`tag`/`lang`）
  - `/blog/lang/<lang>/<slug>`（`/blog/lang/` 后恰好 2 段；排除 `page`/`tag`）
  - `/blog/page/1`、`/blog/lang/<lang>/page/1` → 301 到 `IndexPath(lang)`
- 非默认语言前缀先校验：`lang` 不是已发布的非默认语言 → `next`（交给 renderx 404），不要 301 到不存在的语言。
- 查 `blog_redirect(lang, slug)`；命中 → `301` 到 `DetailPath(lang, to_slug)`，保留原 query，`Cache-Control: public, max-age=300`；未命中 → `next`。
- DB 错误 → 记日志并 `next`（fail-open），不要让博客详情页因跳转表故障 500。
- 非博客路径快速 `next`（前缀判断，零 DB 查询）。
- renderx 未启用时不挂跳转（避免 301 到不存在的页面）。

### 7.3 URL 规则

- 旧 slug 本身是 ASCII；`DetailPath` 直接拼。
- 跳转不跨语言：`(lang, from_slug)` 只指向同 `lang` 的新 slug。
- 单跳；A→B、B→C 由浏览器连续跟随；不写递归解析（P2）。

---

## 8. 管理与审阅 API

全部 `adminhttp.PlatformAdminGuard()`；`/api/` 全局链（CSRF/限流/BodyLimit）。**共 12 条**。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/admin/blog/config` | `{defaultLang, languages}`（UI 新建/筛选的语言列表） |
| GET | `/api/admin/blog/posts?status=&lang=&page=&size=` | 列表（不带正文；`lang` 缺省=全部） |
| POST | `/api/admin/blog/posts` | 人工新建 draft；body 含 `lang` |
| GET | `/api/admin/blog/posts/{slug}?lang=` | 详情 + `translations`（同 translation_key）+ `content`（编辑用） |
| PUT | `/api/admin/blog/posts/{slug}?lang=` | 保存；draft/published 均可改 slug（published 自动 301）；`lang` 不可改 |
| POST | `/api/admin/blog/posts/{slug}/publish?lang=` | 发布 |
| POST | `/api/admin/blog/posts/{slug}/unpublish?lang=` | 下架 |
| DELETE | `/api/admin/blog/posts/{slug}?lang=` | 硬删除 + 跳转清理 |
| POST | `/api/admin/blog/preview` | `{content,body_format}` → `{html}` |
| POST | `/api/admin/blog/upload` | 资产上传 |
| POST | `/api/blog/ingest` | AI 摄取（管理员 PAT） |
| POST | `/api/blog/assets` | AI 资产（管理员 PAT） |

`lang` query 约定：

- 列表：缺省 = 全部。
- 详情/保存/发布/下架/删除：缺省时若该 slug 只匹配到 1 行则用它；匹配到多行 → 400 `E_LANG_REQUIRED`；UI 始终显式传。
- 创建：`lang` 在 body 必填（规范化后入库）。

`PostInput`：`{title,slug,excerpt,content,tags[],seo_title,keywords,description,cover_url,translation_key,redirect_from[],body_format}`；`lang` 只在创建时传。

校验：title 1–200；slug 规则且 ≤120、非保留字（`page`/`tag`/`lang`）；excerpt ≤300；seo_title ≤80；keywords ≤200；description ≤250；content ≤64KB；tags ≤8/≤30 ASCII slug；lang 规则；cover_url `/uploads/` 或 `https://`；redirect_from ≤16，每项 slug 规则且不等于当前 slug，归属冲突 → 409 `E_REDIRECT_CONFLICT`。

审计：`blog.post.create/update/publish/unpublish/delete`；资源 `blog_post`，ID=`lang/slug`。

发布/更新/下架/删除后，**事务 commit 之后**调用：

```go
OnChanged(lang, slug, oldSlug, oldTranslationKey, kind)
```

- `renderx.Invalidate("/blog/:slug", Params{"slug":slug})`（默认语言）
- 或 `renderx.Invalidate("/blog/lang/:lang/:slug", Params{"lang":lang,"slug":slug})`
- 旧 slug 非空时同样失效旧路径（`DetailPath(lang, oldSlug)`）。
- 翻译组：新 `translation_key` 与旧 `translation_key` 的全部译文都失效（hreflang 变化）。
- IndexNow 异步（`PUBLIC_BASE_URL`/`INDEXNOW_KEY` 非空，注入的 `blogIndexNowEgress`）。
- 草稿保存不失效公开缓存。

**失效语义（写进 README）：** `renderx.Invalidate` 只清当前进程缓存；多实例/边缘按 `Cache-Control: max-age=60, stale-while-revalidate=300` 收敛。不要说“全站立即失效”。

---

## 9. 审阅台（管理 UI）

- `/admin/blog`：状态 tabs（Drafts / Published / All）+ 语言筛选；列：标题、slug、lang、状态、tags、source、更新时间；行内预览/编辑。
- `/admin/blog/new`：兜底手动新建；lang 选择（`config.languages`，默认 `config.defaultLang`）。
- `/admin/blog/edit/:lang/:slug`：
  - 顶部状态 badge；`external_id`/`source`/`content_hash` 只读。
  - **左 Markdown 文本域 / 右渲染预览**（`POST /api/admin/blog/preview`，`.blog-article` 样式）。
  - 元数据：title、slug（改已发布时提示“旧 URL 将 301”）、excerpt、tags（逗号）、cover（URL + 上传）、seo_title/keywords/description、翻译组 `translation_key`、`redirect_from`（逗号）。
  - 译文列表：同 `translation_key` 的各语言状态 + 链接。
  - 按钮：保存、发布、下架、删除（二次确认）。
- 无分类/标签 CRUD；无媒体库；无富文本。
- `AdminShell` 增加可选 `extraNav`：
  ```ts
  interface AdminNavItem {
    to: string
    label?: string      // i18n key，经 t() 解析
    labelText?: string  // 字面量，优先于 label，不过 t()
    icon: ReactNode
  }
  ```
  侧栏出现“博客”；不传 = 现状。
- `packages/ui/src/index.ts` 导出 `AdminNavItem`。

---

## 10. 文件布局

```
example/internal/blog/
  blog.go          // 类型（PostCard/PostDetail/AdminPost）+ SQL
  ingest.go        // front matter/JSON 解析 + hash + 摄取算法
  validate.go      // slug/tags/lang/SEO/redirect_from 校验 + Slugify + Path helpers
  render.go        // Markdown → HTML + SanitizeHTML
  props.go         // loader 投影（PostCard/PostDetail，含 lang/defaultLang/alternates/languages）
  http.go          // MountIngest + MountAdmin + assets（授权在 MountIngest 内）
  redirect.go      // LookupRedirect + SyncRedirects + blogRedirectMW
  registry.go      // RegisterSSR(registerPaths, registerLoader, getDB, defaultLang)：8 条 Paths/Loader，cmd/app 与 cmd/render 共用（getDB 兼容 cmd/render 的懒连接）
  seed.go
  *_test.go
```

```
example/web/src/
  lib/blog.ts                    // 类型/归一/path helpers/formatBlogDate/ogLocale
  lib/blogArticleStyles.ts
  pages/BlogIndex.tsx            // /blog + /blog/page/:n + /blog/lang/:lang(+page)
  pages/BlogPost.tsx             // 两种语言详情；保留收藏岛
  pages/BlogTag.tsx              // 两种语言标签归档
  pages/blog-seo.tsx             // useBlogHead / JsonLd / BlogPosting / Breadcrumb / AlternateLinks
  pages/admin/BlogAdmin.tsx
  routes-admin.tsx / routes-table.tsx
```

```
packages/ui/src/pages/admin/AdminShell.tsx   // extraNav + labelText
packages/ui/src/index.ts                     // AdminNavItem 导出
```

```
platform/renderx/
  handler.go / renderx.go / invalidate.go / prerender.go / dev.go  // LangFor
  *_test.go
```

```
example/cmd/app/renderx.go                  // LangFor + 8 路由（走 blog.RegisterSSR）+ sitemap Lastmod
example/cmd/render/main.go                  // 构建期同款 blog.RegisterSSR + LangFor
example/cmd/app/main.go                     // seed/MountIngest/MountAdmin/BodyLimit/Timeouts/OnChanged/redirect MW/IndexNow
example/cmd/app/routes_contract_test.go     // 194 → 206 + 两个 blog Mount
example/README.md                           // AI ingest 契约 + 多语言/标签/301 + 失效语义
docs/openapi.yaml / tools/check_api.py / docs/platform-api-index.md
```

---

## 11. 任务清单

### Task 0 — 分支与基线

- [ ] 从 `master` 建 `feat/example-ai-blog` 工作树；不混入 `video-component-remediation` 未提交内容。
- [ ] 基线：`make verify`、`make verify-ui`、`cd example && go build ./... && go test -short ./...`。
- [ ] 确认 example DB 端口 5437（`make -C example db-up`）。

### Task 1 — 迁移 1016 + 种子

- [ ] 写 `1016_blog_i18n.up.sql` / `.down.sql`（§2）：`status DEFAULT 'draft'` + 存量 UPDATE published + 默认落回 draft；`lang` 无 DB 默认；slug/lang/body_format/tags/redirect_from/external/translation CHECK；`(source, external_id, lang)` 唯一；`blog_redirect` + `(lang, to_slug)` 索引。
- [ ] `seed.go`：两篇示例文补 status/published_at/tags/SEO/`source='seed'`；`ON CONFLICT (lang, slug) DO UPDATE ... WHERE source='seed' AND tags='{}' AND seo_title='' AND cover_url=''`。
- [ ] 启动验证迁移；`psql` 检查 PK/唯一索引/GIN/redirect 表；存量行 id/lang/published_at/status。
- [ ] 短车道 + DB 车道种子幂等；`\d blog_post` 确认 `status` 默认是 `draft`、`lang` 没有默认。

**Acceptance:** 迁移可 up；重复启动种子幂等且不回滚管理台编辑；`(lang, slug)` 可插两条同 slug 不同 lang；新插入不带 status 时落 draft；down 在单语言数据上可执行。

### Task 2 — front matter / 校验 / hash

- [ ] `ingest.go`：`ParseIngest(contentType, body)`；BOM/CRLF；第一对 `---`；非法 YAML/缺 closing 400；unknown 字段忽略。
- [ ] `validate.go`：`ValidateFront`（title/slug/excerpt/SEO/tags/lang/redirect_from/cover/长度/保留 slug）；`Slugify`（ASCII）；`NormalizeTags`；`NormalizeLang`；`ValidateLang`；`ValidateRedirectFrom`（≤16、归属冲突）。
- [ ] `CanonicalHash`：字段排序 + body SHA256；字段顺序无关。
- [ ] `ingest_test.go`：无 front matter/缺 closing/CRLF/非法 YAML/tags 字符串与数组/中文 title 无 slug/非法 cover（http 拒绝）/非法 tag/非法 lang/`zh-cn` 规范化/redirect_from 等于当前 slug/redirect_from 超 16/保留 slug/hash 稳定。
- [ ] `example/README.md` 写 front matter 全字段 + curl。

**Acceptance:** 纯函数测试全绿；非法输入 400 语义；hash 字段顺序无关；`zh-cn` → `zh-CN`。

### Task 3 — store + ingest + tags + translations

- [ ] `blog.go`：
  - 类型：`PostCard` / `PostDetail` / `AdminPost`；列表查询只 SELECT 卡片列。
  - 公开读（全部按 `lang` 过滤）：`ListPublishedPage`（返回 `[]PostCard`）、`BySlugPublished`（`PostDetail`）、`PublishedSlugs`、`PublishedLanguages`、`PublishedTagSlugs(lang,min=2)`、`ListPublishedByTag`（`[]PostCard`）、`CountPublishedByTag`、`MaxPublishedUpdated`、`PostUpdated`、`TagUpdated`、`Translations(translationKey)`。
  - 管理写：`AdminList`、`AdminGet`（含 `content`）、`Create`（显式 `status='draft'`、`source="admin:"+p.UserID`、`published_at` 仅发布时写）、`Update`（含 slug 变更 + redirect_from；不改 `source`）、`Publish`、`Unpublish`、`Delete`。
  - `IngestUpsert`：§3.3 四分支，按 `(source, external_id, lang)`；`E_ALREADY_PUBLISHED` / `E_REDIRECT_CONFLICT` sentinel。
  - 所有写 `updated_at=now()`；publish `COALESCE(published_at, now())`；`23505` 映射。
  - `ORDER BY published_at DESC NULLS LAST`。
- [ ] `redirect.go`：`LookupRedirect`、`SyncRedirects`（发布/下架/删除/改 slug 的生命周期；任何 status 占用都跳过；归属冲突 409）。
- [ ] `store_test.go`（DB gated）：
  - 同 slug 不同 lang 可共存；`(source, external_id, lang)` 幂等；hash unchanged；
  - published 不同 hash → `E_ALREADY_PUBLISHED`；draft 改 slug；`translation_key` 撞同语言；
  - 标签过滤/计数；`PublishedTagSlugs` 只 ≥2；译文组查询；`PostCard` 查询不返回 content；
  - slug 变更 → 旧 slug 301 记录、`redirect_from` 追加；下架删跳转、重发布恢复；新文占用旧 slug 删跳转；删除清理；
  - redirect_from 归属冲突 → 409；目标被 draft 占用 → 跳过（不产生 301）。
- [ ] `blog_test.go`：纯函数校验/路径助手。

**Acceptance:** DB 车道全绿；ingest 四分支、标签、译文、跳转生命周期、draft 占用、归属冲突都有测试。

### Task 4 — Markdown 渲染 + 清洗

- [ ] `example/go.mod` 加 `github.com/yuin/goldmark`、`golang.org/x/net`；`go mod tidy`。
- [ ] `render.go`：goldmark（Table/Strikethrough/Linkify；不启 raw HTML）+ `SanitizeHTML`（allowlist：p/h1-h4/ul/ol/li/a/img/table/pre/code/blockquote/strong/em/br/hr/figure/figcaption/del；去 script/style/iframe/object/embed/form；URL 只放行 http/https/mailto/相对；正文不放行 data:；target 补 rel）。
- [ ] `render_test.go`：XSS 向量 + GFM 表格/列表/代码 + 空正文/非法 body_format + 64KB 边界。
- [ ] goldmark 实例包级复用。

**Acceptance:** XSS 向量无 `script/on*/javascript:`；合法结构保留；64KB 正文渲染后 HTML 在 448KB 预算内；超出在保存/摄取时 413，不落库。

### Task 5 — HTTP：ingest / assets / admin

- [ ] `http.go`：
  - `MountIngest`：`webx.P` + **所有来源 `p.IsPlatformAdmin`** + PAT `Scope.Allows("blog:write")`（第二道）+ 可选 `BLOG_INGEST_USER_IDS`；`POST /api/blog/ingest`、`POST /api/blog/assets`（同授权；3MB；类型白名单）。
  - `MountAdmin`：§8 全部路由（含 `config` 返回 `{defaultLang, languages}`）；guard 缺失 panic；预览/上传/发布/下架/删除/审计；上传共享 `uploadAsset`。
  - `lang` query 解析：列表缺省全部；详情/写缺省时唯一匹配才用，多个 → 400 `E_LANG_REQUIRED`。
  - 写入前渲染并检查 `len(content_html) <= 448KB`，超限 413 `E_CONTENT_TOO_LARGE`（ingest 与 admin create/update 共用）。
- [ ] `http_test.go`：非管理员会话 403；**非管理员 PAT（含无 scope PAT）403**；管理员 PAT 200；admin guard；ingest 400/409/unchanged；上传 400/413；预览；lang query 缺省/歧义。
- [ ] 审计 action 断言（可选 fake recorder）。

**Acceptance:** handler 测试全绿；契约与 §3/§8 一致；授权测试覆盖“无 scope PAT 不能写”。

### Task 6 — renderx `LangFor`（核心小改）

- [ ] `HandlerDeps.LangFor`、`Service.LangFor`、`PrerenderDeps.LangFor`、`dev.go`（可选）。
- [ ] `handler.ServeHTTP` 渲染/缓存 miss 用 `LangFor(path)`；`Refresh` 用 `Service.LangFor`；`Prerender` 用 `PrerenderDeps.LangFor`。
- [ ] 测试：LangFor 覆盖/默认不变/Refresh/Prerender；`ViteBuildID`/`OutputVersion` 是否需要 bump（renderer 输出未变，通常不需要；按现有测试口径决定）。
- [ ] `docs/rendering.md` 记录能力与边界（nil=现状；缓存键仍是 path，语言必须走不同路径）。
- [ ] `docs/platform-api-index.md` 的 `HandlerDeps` 字段表加 `LangFor`。

**Acceptance:** `go test ./platform/renderx` 全绿；example 未设 LangFor 时输出字节不变。

### Task 7 — 装配：8 路由 + sitemap + 发布回路

#### 7.1 `renderx.go`

- [ ] `siteLang := env("SITE_LANG", "zh-CN")`；`defaultLang := NormalizeLang(env("BLOG_DEFAULT_LANG", siteLang))`；`Lang: siteLang`、`LangFor: langForPath`（`/blog/lang/<lang>/...` → `<lang>`；`/blog` 与 `/blog/**` → `defaultLang`；其余 → `siteLang`）、`CacheControl: "public, max-age=60, stale-while-revalidate=300"`。
- [ ] `blog.RegisterSSR(renderx.RegisterPaths, renderx.RegisterLoader, func(context.Context) (*pgxpool.Pool, error) { return pool, nil }, defaultLang)` 注册 8 条 Paths/Loader（与 `cmd/render` 共用；签名用 `func(string, renderx.PathsFn)` / `func(string, renderx.LoaderFn)`，让 package 级函数与 `*renderx.Registry` 的方法都能传入；**getDB 而不是裸 pool**，因为 `cmd/render` 的 `db(ctx)` 是懒连接，不能在建 registry 时强制 `DATABASE_URL`）：
  - 默认：`/blog`、`/blog/page/:n`、`/blog/:slug`、`/blog/tag/:tag`
  - 其他：`/blog/lang/:lang`、`/blog/lang/:lang/page/:n`、`/blog/lang/:lang/:slug`、`/blog/lang/:lang/tag/:tag`
  - 非默认 `lang` 校验：必须是已发布语言；default lang 的 lang 前缀路由 → `ErrPageNotFound`。
  - 标签页 0 篇 → 404；<2 篇仍 200（前端 noindex）。
  - **所有 Paths 只用 `PublishedSlugs` / `PublishedTagSlugs` / `PublishedLanguages`**；Loader 只用 `BySlugPublished` / `ListPublishedPage` / `ListPublishedByTag`。禁止再调用无 lang 的 `blog.BySlug`/`blog.List`。
- [ ] `/blog/page/1` 与语言版由 `blogRedirectMW` 301（§7.2；Loader 不能 301）；Loader 对 `n` 非法/越界返回 `ErrPageNotFound`。
- [ ] `RegisterDep`：
  - `"/"`, `"/blog"`, `"/blog/page/:n"`, `"/blog/tag/:tag"` → `"/blog/:slug"`
  - `"/blog/lang/:lang"`, `"/blog/lang/:lang/page/:n"`, `"/blog/lang/:lang/tag/:tag"` → `"/blog/lang/:lang/:slug"`
- [ ] sitemap `Lastmod`：
  - 默认/语言详情 → `PostUpdated(lang, slug)`
  - 列表/分页 → `MaxPublishedUpdated(lang)`；`page` 从 2 开始枚举（page/1 canonical 到索引，不进 sitemap）
  - 标签 → `TagUpdated(lang, tag)`
  - 失败日志降级纯 loc。
- [ ] props 用 §4 的 `PostCard` / `PostDetail`；详情 loader 若发现 `len(content_html) > 448<<10`，记录 `Warn` 并继续（renderx 会 500）；写入路径已在 Task 5 拦截 413。

#### 7.2 `main.go`

- [ ] `blog.MountIngest` + `blog.MountAdmin`（uploadsStore 创建后）；授权在 `MountIngest` 内。
- [ ] BodyLimit：`/api/blog/assets`、`/api/admin/blog/upload` 加入现有 `BodyLimitExcept` 单层前缀。
- [ ] Timeouts：两个上传前缀 30s 档。
- [ ] `OnChanged`：**事务 commit 后**触发；按 lang/slug/oldSlug/oldTranslationKey 失效；IndexNow 异步。
- [ ] `blogIndexNowEgress`：装配期单独创建（`PUBLIC_BASE_URL` + `INDEXNOW_KEY` 非空才启用），注入 `blog.Deps`；不复用 `devOn` 内的 `indexNowEgress`。
- [ ] `mux.Handle("/", trafficMW(blogRedirectMW(pool, defaultLang, spaCsp(webx.Gzip(renderH)))))`，只在 `renderOK` 分支（`main.go:1687`），降级分支保持 `main.go:1691` 不变。

#### 7.3 `cmd/render/main.go`

- [ ] `blog.RegisterSSR(reg.RegisterPaths, reg.RegisterLoader, db, defaultLang)` 同款 8 条（`db` 是 `cmd/render` 已有的懒连接函数）；`PrerenderDeps.LangFor: langForPath`；不注册 Dep。
- [ ] `--warm` 默认不预热博客；**不要**把 `/blog*` 加进 `--warm`（embed 快照 + 重启会复活下架内容）。
- [ ] `auditSEO` 覆盖：CI 用种子库跑一次 `--warm=/blog,/blog/page/:n,/blog/:slug,/blog/tag/:tag,/blog/lang/:lang,...` 做体检，但生产构建不带 warm。
- [ ] 测试：8 条 pattern 逐个 `renderx.LookupLoader` 非 nil（防止 Reconcile 不校验 Loader 导致静默空页）。

**Acceptance:** `go build ./...`；启动无 Reconcile 漂移；默认/语言主页/详情/标签 SSR 有内容；sitemap 全语言且不含草稿；`/blog/page/1` 301；长文详情不 500；本实例发布后下一次请求即新 HTML；README 写清多实例 60s 收敛。

### Task 8 — 公开前端（8 路由 + hreflang + 标签）

- [ ] `lib/blog.ts`：类型（含 `PostCard`/`PostDetail`/lang/defaultLang/alternates/languages/tags）+ path helpers + `formatBlogDate`（UTC）+ `ogLocale`。
- [ ] `lib/blogArticleStyles.ts`。
- [ ] `pages/blog-seo.tsx`：`useBlogHead`（完整 head + document.lang 设置/清理 + 非文章页移除 `article:*`）、`JsonLd`、`BlogPostingJsonLd`、`BreadcrumbJsonLd`、`AlternateLinks`（`data-blog-seo="alternate"` + `data-blog-page` + 按 pageKey 清理）。
- [ ] `BlogIndex.tsx`：默认/语言/分页复用；卡片（封面/标题/摘要/tags 徽标/日期）；分页路径；canonical；语言切换（`languages`）；`useBlogHead`。
- [ ] `BlogPost.tsx`：`content_html` + `.blog-article`；封面；tags 徽标；语言切换（`alternates`）；canonical/og:locale/og:type article/og:image；keywords；JSON-LD + hreflang；保留收藏岛；`useBlogHead`。
- [ ] `BlogTag.tsx`：标签归档；`robots` 显式（<2 noindex、≥2 index）；空态；返回博客；`languages` 切换。
- [ ] `routes-table.tsx`：8 条 static 路由，**同步导入**（SSR 沙箱不 pump promise）。
- [ ] `lib/blog.test.ts`：path helpers/日期/归一/ogLocale。
- [ ] `cd example/web && npm run check && npm run test`。

**Acceptance:** 默认/语言首页与详情正确；`<html lang>` 正确且导航离开后恢复 `SITE_LANG`；hreflang/x-default 出现且不累积；标签页 <2 noindex、≥2 index；从标签页导航到文章页不残留 noindex/旧 og:image/keywords；站内导航不空白；分页互异。

### Task 9 — 审阅台

- [ ] `packages/ui`：`AdminShell` 加 `extraNav?: AdminNavItem[]`（`label?` i18n key、`labelText?` 字面量）；导出类型；不传=现状；`make verify-ui`。
- [ ] `example/web/src/pages/admin/BlogAdmin.tsx`：
  - 列表（status/lang 筛选、行内预览/编辑）；新建（`config.languages` 选择，默认 `config.defaultLang`）；编辑（Markdown + 预览 + 元数据 + tags + cover 上传 + translation_key/redirect_from + 译文列表）。
  - slug 改已发布提示 301；redirect_from 冲突展示 409 文案；发布/下架/删除；预览 `POST /api/admin/blog/preview`。
- [ ] `routes-admin.tsx`：`adminPage` 传 `extraNav`；导出页面。
- [ ] `routes-table.tsx`：`/admin/blog`、`/admin/blog/new`、`/admin/blog/edit/:lang/:slug`（CSR 懒加载）。

**Acceptance:** 管理员审阅 AI 草稿、改几行、发布；改已发布 slug 后旧 URL 301；redirect_from 冲突给 409 提示；非管理员 403；语言/标签/译文可见。

### Task 10 — 契约、类型、文档、验证

- [ ] `tools/check_api.py`：`SCAN_FILES` 加 `example/internal/blog/*.go`；docstring 同步。
- [ ] `docs/openapi.yaml`：**12 条端点**（§8），含 `lang` query；`python tools/check_api.py` 零漂移。
- [ ] `example/cmd/app/routes_contract_test.go`：`expectedRouteCount` **194 → 206**；`mountProductionRoutes` 补 `blog.MountIngest` / `blog.MountAdmin`（guard 传 `passthrough`；Mount 必须对 nil pool 安全，只闭包不解引用）。
- [ ] `docs/platform-api-index.md`：`HandlerDeps` 字段表加 `LangFor`。
- [ ] `packages/client`：`npm --prefix packages/client run gen:types` + `verify:types`。
- [ ] `docs/rendering.md`：`LangFor` + 单语言缓存边界 + 发布 hook 更新。
- [ ] `example/README.md`：front matter（lang/tags/translation_key/redirect_from）、curl、工作流、标签 URL 规则、301 行为、**多实例 60s 收敛**、`BLOG_DEFAULT_LANG` 首次部署后不要改。
- [ ] 全量验证：`make verify`、`make verify-ui`、`cd example && go build -tags capx ./cmd/app && go build ./cmd/render`、`make -C example db-up && make -C example test-db`、`cd example/web && npm run check && npm run test`。
- [ ] 手工走查：
  1. curl 投一篇默认语言 front matter → draft；预览 → 发布。
  2. curl 投同 `external_id` + `lang=en` 的译文（同 `translation_key`）→ 另一语言 draft；发布。
  3. `/blog`、`/blog/lang/en`、两种详情、标签页、第 2 页、`/blog/page/1`（301）、sitemap、`<html lang>`、hreflang/x-default、语言切换。
  4. 同 external_id 重投相同内容 → unchanged；改内容重投已发布 → 409；下架后更新再发布。
  5. 管理台改已发布 slug → 旧 URL 301 到新 URL；`redirect_from` front matter 发布后 301；新建同 slug 文 → 跳转被清除；redirect_from 抢他文旧 slug → 409。
  6. 标签 <2 篇页 noindex；≥2 篇进 sitemap；草稿不进 sitemap。
  7. 非 PAT/非管理员 ingest → 403；**非管理员 PAT（含无 scope）→ 403**；asset 上传 → Markdown 引用可访问。
  8. 投一篇接近 64KB 的长文 → 详情正常、列表不 500；超过 448KB HTML 预算 → 413。
  9. 从 `<2` 标签页 SPA 导航到文章页 → `robots`/`og:image`/`keywords` 不残留；从 `/blog/lang/en` 导航到 `/admin` → `<html lang>` 回 `SITE_LANG`。

**Definition of Done:** 全部勾选；每任务独立 commit；无构建产物/日志入库。

---

## 12. 风险

| 风险 | 对策 |
|---|---|
| ingest 授权被 PAT 绕过 | 所有来源 `IsPlatformAdmin`；`RequireScope` 只作第二道；可选 allowlist；测试覆盖“无 scope PAT 403” |
| `status` fail-open | 默认 `draft`；存量显式 `published`；发布是显式动作 |
| props 超 512KB | `PostCard`/`PostDetail` 分离；列表不 SELECT 正文；正文 64KB；写入时 HTML >448KB 返回 413 |
| 路由契约数量漂移 | 12 条；`expectedRouteCount` 194→206；`mountProductionRoutes` 补两个 Mount |
| 301 抢占 / 指向 404 | `redirect_from` 归属冲突 409；任何 status 占用都跳过；下架/删除清理 |
| sitemap 漏草稿 | `Paths` 只用 `PublishedSlugs`/`PublishedTagSlugs`；sitemap 测试断言不含 draft |
| 多语言 `<html lang>` 错误 | `LangFor` + `SITE_LANG`/`BLOG_DEFAULT_LANG` 分离；客户端 cleanup 回 `SITE_LANG` |
| head 粘性 | `useBlogHead` 完整 head；`AlternateLinks` 带 `data-blog-seo` 清理；每个页面显式 `robots`/`og:image`/`keywords` |
| 多实例缓存 | 本实例立即；其他实例/边缘 ≤60s；`OnChanged` commit 后触发；README 写清 |
| 标签不是 ASCII | front matter 规范化 + 400；文档写清“标签必须英文 slug” |
| 标签薄页 | Paths 只 ≥2；运行时 <2 页 `noindex, follow`（显式传，防 sticky） |
| 301 遮蔽活页 | 新建/改 slug/发布时删 `(lang, slug)` 跳转；`redirect_from` 遇活页跳过 |
| 多语言 hreflang 漂移 | 发布译文时失效新旧翻译组；`alternates` 由 `translation_key` 查询；`AlternateLinks` 清理 |
| AI front matter 漂移 | 单一 parser + 字段级 400 + README 示例 + curl |
| AI 重复投递抖动 | `(source, external_id, lang)` + `content_hash`；unchanged 不写库/不失效 |
| AI 改已发布内容 | 409 `E_ALREADY_PUBLISHED`；下架→更新→人工发布 |
| Markdown 注入 | goldmark 不启 raw HTML + `SanitizeHTML`；XSS 测试是合并门槛 |
| 上传绕过 1MB | `BodyLimitExcept` 单层 + handler 3MB；不叠第二层 |
| 上传吃 5s 超时 | Timeouts 30s 档 |
| 构建期漏注册 → 空壳 | `blog.RegisterSSR` 两处共用；8 条 Loader 存在性测试；`make build` 后检查无 `prerender/blog*` |
| `--warm` 重启复活下架内容 | 生产构建不 warm 博客；README 写清 embed 快照语义 |
| IndexNow 生产不可用 | 单独 `blogIndexNowEgress`，不在 `devOn` 内；`/{key}.txt` 已在 renderx.go 挂载 |
| `cover_url` http 被 CSP 拦 | 只接受 `https://` 或 `/uploads/` |
| 种子不回填 tags/SEO | `ON CONFLICT DO UPDATE ... WHERE source='seed' AND tags='{}' AND seo_title='' AND cover_url=''` |
| `LangFor` 影响既有产品 | 可选字段，nil=现状；renderx 测试钉默认输出字节不变 |
| AdminShell 改动 | 可选 prop；`labelText` 字面量；`verify-ui`；单独 commit |

回滚：1016 down（单语言数据）；移除 8 路由/挂载/中间件；`LangFor`/`extraNav` 均为可选，回滚零影响。

---

## 13. 预估

| 任务 | 预估 |
|---|---|
| 0–1 迁移/种子（含 id PK 切换、约束、回填） | 1.5 天 |
| 2 front matter/校验/hash（含规范化、长度、保留 slug） | 1.5 天 |
| 3 store/ingest/tags/translations/redirects（含 PostCard/PostDetail、归属冲突） | 3 天 |
| 4 渲染/清洗（含 64KB/448KB 预算） | 1 天 |
| 5 HTTP ingest/assets/admin（含授权矩阵测试） | 2 天 |
| 6 renderx `LangFor` + `SITE_LANG` + 测试 | 1 天 |
| 7 8 路由/装配/sitemap/失效回路/IndexNow/redirect MW | 2.5 天 |
| 8 公开前端（i18n/hreflang/head 清理/标签） | 2.5 天 |
| 9 审阅台 | 2 天 |
| 10 契约/文档/验证（含 194→206、openapi 12） | 1.5 天 |
| **合计** | **18–20 天** |

如果放弃“单部署多语言”、改每语言独立部署，可去掉 `LangFor` 与 4 条语言路由，节省约 3–4 天；但 hreflang 需跨部署配置，本计划不采用。
