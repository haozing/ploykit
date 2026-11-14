# 关键词落地计划：四步验证裁定的页面工单（2026-11-14）

数据源：banmabot 笔记库《Agent 执行卡：关键词四步验证》（v1.3，含四族意图构成比基线）+ 《词库总表（Agent 产出）》（今日 9 行裁定）
上游：`docs/seo-review-2026-11-14.md`（GSC 首轮复盘）· `docs/seo-sticker-maker-vs-3d-sticker-maker-2026-11-07.md`（词库裁定）
方法：Semrush RPC（`ideas.GetKeywords`，US 库）+ Google Trends 内部 API（261 周精确周值）+ 带引号 SERP / allintitle（真实导航，单查询 + ≥3s 隔断）

---

## 0. 结论先行：页面优先级

| # | 页面 | 目标词（量/KD/KGR） | 动作 |
|---|---|---|---|
| 1 | **教程页（新建）** | `how to make your own stickers` 2900/KD32/**KGR 0.133** | 新建真教程，工具作 CTA |
| 2 | **工具页承接** | `create a sticker` 2400/KD33/**KGR 0.146**（五年 100% 周有量） | /online 正文新增"做单张贴纸"段 |
| 3 | **模板集合页** | `sticker template` 1300/KD20/KGR 0.317（100% 周有量） | /templates 词面+资产改造 |
| 4 | 模板详情页词形 | 见 §2 双轨口径 | title 重排 + 正文补 how-to 段 |
| 5 | `online sticker maker` | 1000/KD14/**KGR 分母敏感**（SR 0.371 / TR推算 1.69） | 只做 title 对齐（零成本），内容投入等量级裁定 |

**全局修正**：早上 GSC 复盘里"扩模板页是最高 ROI"的说法要修正为——**模板照做，但搜索落词从 `[主题] sticker scene`（零需求词形，两词实测 0 关键词）迁到 `sticker template / printable` 侧**；scene 词面保留给品牌与社媒（见 §2）。

---

## 1. 裁定依据（今日实测，全量数据见笔记库总表）

| 词 | SR 量 | KD | Trends 5年 | allintitle | KGR | SERP 前 10 性质 | 裁定 |
|---|---|---|---|---|---|---|---|
| how to make your own stickers | 2900 | 32 | 222/261 周（85%） | 385 | **0.133** | **纯 UGC**：reddit / instructables / youtube / tiktok / quora，零商业站 | 做·教程 |
| create a sticker | 2400 | 33 | **261/261（100%）** | 351 | **0.146** | 工具站（makestickers/canva）+ apple/instagram 帮助页 | 做·工具 |
| sticker template | 1300 | 20 | **261/261（100%）** | 412 | 0.317 | 印刷模板商盘：avery / onlinelabels / magnific / mycreativeshop | 做·模板 |
| online sticker maker | 1000 | 14 | 100/261（38%，断续尖峰） | 371 | **0.371 / 1.69** | 工具盘：canva / kapwing / picsart / capcut / stickeryou | 待量级裁定 |
| sticker sheet template | 210 | 35 | **13/261（5%）** | — | — | 市集盘 | 毙 |
| [主题] sticker scene（christmas/dino 实测） | **0** | — | christmas 形 6/261 | — | — | — | 搜索毙；**产品照做**（§2） |

两个方法层结论（已写入执行卡 §8/§9，此处只留对页面决策有用的）：

1. **Semrush 低估是按词而异的**：`sticker maker` 头部 33100 与 11-07 词库文档一致，`sticker scene` 差 71 倍。所以每个词族都要双源验，不能拿单源当真值。
2. **词族意图构成比是第一道筛子**：`sticker maker` 族 72% 工具意图 vs `sticker scene` 族 2%。选主词先看词族构成，再看量级。

---

## 2. 用户裁决：`[主题] sticker scene` 照做 —— 双轨口径

**裁决**：scene 词形虽然搜索端无需求，模板主题页**照做**，目的有二：丰富主题库（产品资产）+ 社媒分享落点（TikTok/IG 闭环叙事，见 `docs/research-tiktok-video-materials-2026-11-13.md`）。

**因此每张模板详情页有两个 ROI 口径，考核指标不同：**

| 轨道 | 词面 | 成功指标 |
|---|---|---|
| 社媒轨 | `[主题] Sticker Scene`（品牌叙事，与产品同名） | 社媒点击 → 模板页 → 编辑器打开率 |
| 搜索轨 | `printable sticker template` / `printable sticker`（有需求词形） | GSC 展示/点击、模板词族排名 |

**执行含义**：scene 词面继续出现在品牌句与社媒文案里，但 **title/H1/首段必须让搜索轨词形占位**——预期是"搜索流量来自 template/printable 词形，scene 词形靠社媒带"。今后审计这类页面时，不要因为"scene 词零搜索量"判页面无用（那是社媒轨页面，不是搜索轨页面）。

---

## 3. 工单

### 工单 1：教程页（新建，P1 优先）

- **目标词**：`how to make your own stickers`（2900/KD32/KGR 0.133）；次词 `how to make a sticker`（5400/KD32）、`diy stickers`（2400/KD41）
- **落点**：`/blog/how-to-make-your-own-stickers`（`render:'static'`，走 `routes-table.tsx:241` 现有 `/blog/:slug`）
- **内容要求**（SERP 全是 UGC/视频，页面要靠**结构化深度**赢）：
  - 真教程：材料清单（喷墨/激光打印机、贴纸纸类型对照表、剪刀 vs Cricut 裁切对比）→ 分步（选图 → 排版 → 打印 → 裁切）→ 常见翻车点 → FAQ
  - 1500+ 词、每步一图；**工具 CTA 挂在"排版"步骤**（自然植入，不做营销落地页——这个盘奖励真内容）
- **前置依赖（不做就是孤儿页）**：
  - 现状**没有 `/blog` 索引路由**（`routes-table.tsx` 仅 `/blog/:slug`，实抓确认全站 0 处内链指向 /blog）
  - 必须补其一：`/blog` 索引页，或首页/docs footer 挂教程链接
  - 内容真源注意：blog 走 DB `blog_post`（种子 `internal/blog/blog.go:52`，`ON CONFLICT DO NOTHING`）——新教程文是英文长文，先定内容管理路径（DB 直插 / 管理端 / 扩种子机制），**不要**塞进现有中文 demo 种子切片
  - 顺手项：两篇中文 demo 文（`/blog/hello-renderx`、`/blog/quickjs-inside`，59 词孤儿页）按 GSC 复盘 P0 下架，与本文同批

### 工单 2：/online 承接 `create a sticker`（P1）

- **目标词**：`create a sticker`（2400/KD33/KGR 0.146/常青 100%）
- **落点**：`web/src/pages/OnlinePage.tsx`（title 现为 `Online Sticker Maker — Free, No Sign-up`，:63；不动）
- **改法**：正文新增一节"Create a single sticker or a full scene"——覆盖"做单张贴纸"意图（SERP 里 apple/instagram 帮助页占位说明这层意图真实存在），并把 die-cut 单张导出路径写清楚
- **不做**：不为它新开路由；`sticker maker online` 头部词定位不变

### 工单 3：/templates 词面 + 资产改造（P1）

- **目标词**：`sticker template`（1300/KD20/0.317）+ 子词族：`sticker templates` 880/KD23、`circle/round/square sticker template` 170–210/KD21–29、`free sticker templates` 140/KD21
- **落点**：`web/src/pages/TemplatePickPage.tsx:214`（title 现为 `Free Printable Sticker Scene Templates · Sticker Scene Maker`）
- **改法**：
  - title/H1 词面前置：`Sticker Templates — Free Printable Scenes · Sticker Scene Maker` 方向（把 `sticker templates` 放进 title 前 30 字符）
  - **必须给真资产**：SERP 是 Avery/onlinelabels 类"可打印模板"盘——页面要有可下载/可打印产物（现有 print-sheet 导出物即可复用），不能只是卡片列表
- **依赖**：print-sheet 导出物公开 URL 化（或页内即时渲染）

### 工单 4：模板详情页双轨词形（P2，随新主题批量做）

- **落点**：`web/src/pages/TemplateLandingPage.tsx:179`，title 公式现为 `` `${name} — Free Printable Template · ${SITE_NAME_EN}` ``
- **改法**：title 重排为 `[主题] Printable Sticker Template — Free [主题] Sticker Scene · …`（搜索轨词形进前 30 字符，scene 词面保留在品牌位）；正文补一段 "How to print this template"（吃 how-to 长尾，与工单 1 互链）
- **新主题的选题依据**：**不再按 `[主题] sticker scene` 搜索量选题**（该词形无需求），改按：社媒内容储备（TikTok 调研的 48 概念）× 主题库丰富度 × 圣诞等季节的内容时效。搜索指标对这些页面**不做考核**（社媒轨）

### 工单 5：`online sticker maker`（P3，等裁定）

- title 已天然含该词（OnlinePage.tsx:63），**零成本已对齐**
- KGR 分母敏感：SR 1000 → 0.371（中等）；Trends 比例推算 ≈220/mo → 1.69（放弃）。需求形态断续（38% 周）
- **等第三票**：Google Keyword Planner（需 Ads 账号）或 Semrush Keyword Overview 人工核对后，再决定是否投入内容

---

## 4. 执行顺序与依赖

```
P1 批次（先做，互相独立）：
  工单 1 教程页  ──依赖──> /blog 索引或内链入口 + blog 内容路径决策 + 中文 demo 文下架
  工单 2 /online 段落 ──无依赖，最小改动
  工单 3 /templates 词面+资产 ──依赖──> print-sheet 资产公开化
P2 批次：
  工单 4 模板详情页 title 公式改 ──依赖──> 工单 3 定词面公式后套用
P3：
  工单 5 等 Keyword Planner 第三票
```

**验证口径**：发版后 28 天看 GSC——工单 1/2/3 的目标词展示从 0 起爬；模板详情页只看社媒轨指标，搜索展示涨跌不作为该轨依据。

---

## 5. 附：方法与坑（防重蹈）

- **别并发**：2026-11-14 在单脚本里 10 查询 1.1s 连发 fetch，触发 Google `/sorry` 整段封禁，当轮数据全废。查询一律真实导航 + ≥3s 隔断、每批 ≤5、遇 `/sorry` 停工回报（执行卡铁律 2/4）。
- **量级双源**：Semrush exact volume 对部分词低估 71 倍（按词而异），Trends 对标法只给数量级；分歧 >5x 一律标"待人工裁定"，仲裁渠道 Google Keyword Planner。
- **工具产出**：Semrush RPC 参数与 Trends API 调用序列已固化在笔记库《Agent 执行卡：关键词四步验证》§2/§3，跨站复用。
