# 七页生产审计报告（虚构文案 / SEO / 样式）

日期：2026-11-13 · 方法：7 agent 并行（每页一个），生产 HTML + 源码双侧取证 · 只审计未改码

---

## P0 — 必须立即修（虚假宣称 / 品牌断裂）

| # | 页面 | 问题 | 证据 |
|---|---|---|---|
| P0-1 | **/about + /docs 整页** | 两页是 **ploykit 模板残留**（MyProduct 任务管理产品）：教注册→工作区→邀请→建任务，品牌名 "MyProduct"（title/og:site_name/版权共 20+ 处），hello@example.com 占位邮箱。首页 footer 直链可达 | StaticPages.tsx:69-188；生产 /docs /about 实抓 |
| P0-2 | **/pricing FAQ + meta** | "full export bundle, **with no account required**"——实际导出被登录软门拦截（EditorPage onExportGate 弹 SignInModal）。**虚假宣称，消费者保护风险** | PricingPage.tsx:54,70,102 vs EditorPage.tsx:239-244 |
| P0-3 | **/gallery 详情** | "opens **this exact arrangement** — every sticker already placed"——CTA 实际链到 /editor?template=room_shell_B **空房间**（0 摆放件），非作品本体 | GalleryDetailPage.tsx:174-177 vs 生产 API project_doc items=0 |

## P1 — 高优先（夸大 / 元数据错误 / 功能矛盾）

| # | 页面 | 问题 |
|---|---|---|
| P1-1 | /gallery | 主图 `object-cover` 裁掉 **44%** 源图（1280×1201 强裁 16:9），与 alt "full view" / 图注 "Full scene render" 矛盾；img width/height 属性也写错 1280×720 |
| P1-2 | /gallery | JSON-LD 全部相对 URL（contentUrl/item）+ encodingFormat 错标 png（实际 webp）+ 尺寸声明失实——结构化数据大概率失效 |
| P1-3 | 全站 | **og:url / og:image 用 non-www**，canonical/sitemap 用 www（301 归一）——规范身份分裂 + 分享图多一跳 301（ploykit useSEO 框架欠账，全站性） |
| P1-4 | /templates/:id | JSON-LD `encodingFormat: 'image/png'` 错标（shell 实为 webp）；无 Product/ProductGroup 结构化数据 |
| P1-5 | /docs | "sign in with a third-party provider"——生产无任何 OAuth 按钮（env 未配 + UI 未传）= **虚构**；"share a join code"——全库 0 处实现 = **虚构**；"assign owners / priorities / due dates"——Task 无这些字段 = **虚构**；"export data from Settings→Profile"——无导出功能 = **虚构** |
| P1-6 | /about | "zero JavaScript" 不实（页面带 module script）；提到 /blog 但 /blog 是 404；"reach us in your workspace" 与 "no sign-up" 心智矛盾 |
| P1-7 | /templates/:id + /gallery | FAQ/文案说 "no sign-up" 但**导出需注册**（同 P0-2，dino 页与 pricing 页都有此矛盾） |
| P1-8 | /register /login | title 仍是中文 "创建账号 · MyProduct"（og:locale zh_CN）——英文站用户从 docs/登录门点过去穿帮 |

## P2 — 中优先（改进项）

| # | 页面 | 问题 |
|---|---|---|
| P2-1 | 全站 | canonical 相对路径 + JSON-LD url/@id 相对路径（谷歌要求绝对 URL）——框架欠账 |
| P2-2 | /gallery | "printed and photographed" 措辞夸大（作品是数字渲染，无实物打印记录）；"0 remixes" 占位自贬；尺寸表四格逐字同文 thin content；emoji 违反站内自家规范 |
| P2-3 | /templates | 卡片描述 5 张同一条公式（零信息增量）；"Garden Cottage" 排第一但 "the original Warm Cabin" 称号给第二——观感冲突 |
| P2-4 | /templates/:id | **30 件贴纸零视觉露出**（整页只 1 张 shell 图，转化缺口）；"30" 硬编码于多处（任一模板张数变化即集体撒谎）；缺兄弟模板内链 |
| P2-5 | /pricing | "Unlimited play — no caps" 未披露 AI 生成 5 次/月配额（后端 tasks_monthly/generations_monthly=5，Dashboard 会显示与宣称冲突的数字）——**需后端确认生产 plan 值** |
| P2-6 | /pricing | "Export trio" 两项名字几乎相同（die-cut sticker sheet PNG · sticker-sheet PNG）；Coming soon 徽标 lg 四列压标题；md 区间单列浪费 |
| P2-7 | /templates | 卡名 truncate 截断关键词；筛选 chips 高 29px 低于 44px 触控基线 |
| P2-8 | /docs | 权限节语义反转（翻译事故："not hidden, you simply do not have the permission" 前后矛盾）；通知类型 API 返回中文标签会透出英文站 |
| P2-9 | /about | 术语零产品词汇（全页无 sticker/scene/print）；两套视觉系统（shadcn token vs mk-*）；页脚三套导航不一致 |

## 好消息（诚实声明到位的）

- 首页正文质量高：打印规格（A4/A3/100mm 校验条/300-600mm）、免费、无注册、本地自动保存、CutContour 刀模 PDF 逐条与源码对得上
- Honest note（自定义提示词 future update）、FAQ "Can I use my own photos? Not yet"、"Paid extras not for sale yet" 都是教科书级诚实声明
- 定价页无假价格、Coming soon 卡如实 aria-disabled、无水印宣称与代码一致
- /templates 零 P0/P1 SEO 问题；/gallery 无 "community creations" 冒充

## 全站系统性问题（跨页根因）

1. **导出登录门未在任何营销文案披露**（P0-2/P1-7 同根因）——"no sign-up" 与 "export requires account" 的边界要在 FAQ 统一说明
2. **og:url non-www + canonical 相对路径**（P1-3/P2-1）——ploykit useSEO 框架欠账，一处修全站受益
3. **StaticPages.tsx 两页需整页重写**（P0-1/P1-5/P1-6/P2-8/P2-9 同根因）——不是翻译问题，是"从未为贴纸产品写过"
4. **/register /login 中文 title**（P1-8）——routes-register.tsx 漏改

## 修复优先级建议

1. **立即**：P0-2 pricing FAQ 文案（10 分钟，法律风险）；P1-8 register/login title（5 分钟）
2. **本批**：P0-3 gallery remix 文案（改措辞或接 works project_doc）；P1-1 gallery 裁切（aspect 改或换 16:9 图源）
3. **整批**：StaticPages 两页重写（About/Docs 换贴纸产品内容，_mk-* 主题对齐）
4. **框架批**：og:url/canonical 绝对化 + www 统一（ploykit useSEO）
5. **可选**：模板页贴纸预览网格、RegisterOverlay 体验打磨
