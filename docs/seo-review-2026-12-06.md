# GSC 第五轮复盘（2026-12-05 导出）：收录冻结

数据源：
- `stickerscenemaker.com-Performance-on-Search-2026-12-05.zip`（Last 7 days = 2026-11-27 ~ 12-03）
- `stickerscenemaker.com-Coverage-2026-12-05.zip`（覆盖数据只到 2026-11-29，滞后约 6 天）

对照：[seo-review-2026-11-22.md](seo-review-2026-11-22.md)（曝光归零定案）；2026-12-04 付费线审计的渠道判断（memory: `monetization-line-and-offsite-audit-2026-12-04`）。

---

## 0. 一句话结论

**7 天 0 点击 / 12 曝光；收录数 26 冻结 13 天；11-17 之后上线的 15 个 gallery 详情页 + candy 模板全部停在「已发现未抓」。**

不是事故、不是 deindex、不是技术故障——是新域名在第 2~4 周进入**站点级抓取抑制**。12 月 Google 侧不会产流量；SEO 的正确动作是「止血 + 站外」，不是继续堆内容。

---

## 1. Performance：曝光继续衰减，蜜月排名退潮

### 1.1 逐日（11-27 ~ 12-03）

| 日期 | 点击 | 曝光 | 均排名 |
|---|---|---|---|
| 11-27 | 0 | 1 | 72 |
| 11-28 | 0 | 1 | 80 |
| 11-29 | 0 | 5 | 68.4 |
| 11-30 | 0 | 3 | 22 |
| 12-01 | 0 | 1 | 35 |
| 12-02 | 0 | 1 | 86 |
| 12-03 | 0 | 1 | 3 |
| **合计** | **0** | **12** | — |

样本极小，单日均排名无统计意义（11-30 的 22、12-03 的 3 都只由 1~3 次曝光贡献）；看趋势不看单日。

### 1.2 四份导出对照：点击归零，曝光逐窗衰减

| 导出 | 窗口 | 点击 | 曝光 | 日均曝光 |
|---|---|---|---|---|
| 11-13 | 24h（11-12） | 0 | 13 | 13 |
| 11-22 | 11-14 ~ 11-20 | 3 | 35 | 5.0 |
| 11-23 | 11-15 ~ 11-21 | 1 | 18 | 2.6 |
| **12-05** | **11-27 ~ 12-03** | **0** | **12** | **1.7** |

最后一个点击停在 11-15（nativity 模板页，美国用户）。之后 21 天零点击。

### 1.3 三个信号层各说明了什么

**页面层（7 天）**

| 页面 | 曝光 | 均排名 | 判读 |
|---|---|---|---|
| `/` | 4 | 48.75 | 11-22 时还是 pos 5.57 → 蜜月排名退潮 |
| `/templates` | 2 | 67 | 11-22 时 pos 5.33 → 同上 |
| `/templates/room_shell_gingerbread` | 2 | 58 | 唯一有明确意图词的承接页（见下） |
| `/blog/how-to-make-your-own-stickers` | 2 | 76 | 教程页，KGR 0.133 那个词仍未起量 |
| `/templates/room_shell_expedition` `/room_shell_B` | 1 / 1 | 2 / 3 | 位置极好但零需求长尾，不构成机会 |
| `/templates/room_shell_christmas` `/ocean` | 1 / 1 | 62 / 62 | 圣诞季已进窗口，但排名在 6 页外 |

**查询层**：只剩 4 条，且第一次出现「意图-页面」对得上的词——

- `gingerbread house decorating stickers`，pos 35，1 曝光 ← **本轮唯一有商业意图的信号**
- `sticker making` pos 72、`how to make sticker sheets` pos 80、`scenic sticker` pos 86 —— 宽词陪跑

**地理/设备层**：美国只剩 1 曝光（此前是主力），巴西/孟加拉各 2；Mobile 8 曝光 pos 65.6（11-22 时 Mobile pos 7.31 并有 2 点击）。说明此前的「模板词前排」是有限样本下的新域名蜜月位，现在退回到真实检索资格：深位、长尾、无点击。

> 口径提醒：Chart 12 条、Pages 14 条、Devices 13 条对不齐是 GSC 匿名化常态，**不要横向加总**（首轮复盘已记过）。

---

## 2. Coverage：这才是本轮真正的头条——收录冻结

### 2.1 读数（覆盖数据到 11-29）

| 日期 | Not indexed | Indexed |
|---|---|---|
| 11-12 | 4 | 16 |
| 11-13 ~ 11-15 | 6 | **27** |
| **11-16 ~ 11-29** | **21** | **26（冻结 13 天）** |

**问题桶**：`Page with redirect` 3（apex/http 跳转，无需动作）、`Discovered - currently not indexed` **18**、`Crawled - currently not indexed` **0**。

### 2.2 两个事实拼在一起

1. **收录池自 11-16 起完全没动**：26 条 ≈ 11-17 之前的页面集合（13 个旧模板 + 2 篇博客 + 11 个静态页）。
2. **11-17 之后上线的页面一条都没被爬**：15 个 gallery 详情页 + 11-27 上架的 candy 模板，数量与时间都和「18 条已发现未抓」高度吻合（导出不带 URL 清单，无法逐条点名，但误差不超过 2~3 条）。

sitemap 同期从 20 条涨到 43 条。**站点页面翻倍，Google 的已处理集合原地不动。**

关键细节：`Crawled - currently not indexed` = 0。意思是 Google **连抓都没抓**，不是抓了嫌质量差。所以这不是内容质量问题，是抓取调度/站点优先级问题。

### 2.3 为什么断点是 11-17

11-16 当天两个动作叠加：canonical 大修（全站重评）+ 7 套新模板上线；11-17 又把 15 个 gallery 页一次性上线（页面数 ~25 → 42）。对 10 天龄域名，这是典型的「站点级重评 + 上量触发抑制」组合。11-22 复盘列的三个候选里，候选 1（重评）+ 候选 2（一次上量）现在被证明是同一件事的两面。

---

## 3. 技术面排除（今天实测，全部通过）

| 检查项 | 结果 |
|---|---|
| sitemap 43 条 URL，Googlebot UA 实抓 | **43/43 = 200** |
| canonical（candy / gallery 抽检） | 自指 `https://www.stickerscenemaker.com/...` |
| robots meta / X-Robots-Tag | 无 noindex |
| robots.txt | 放行 `/gallery` `/templates`；只挡 `/editor` `/api` 等应用路由 |
| cloaking | Googlebot vs Chrome UA 两页 md5 逐字节一致 |
| 服务器位置 | Ashburn, Virginia（美东），Googlebot 无跨境抓取惩罚 |
| TTFB | 从中国测 1.1~1.4s（RTT 主导）；美东本机视角远低于此，不构成抓取瓶颈 |
| GA4 | 今天已修（a41c293，`push(arguments)`），此前全站无行为数据 |

结论：**没有可修的 bug。** 剩下的只有域名信任和抓取需求，这两样都不在代码里。

---

## 4. 结构判断：on-page 已经没有剩余空间

抽检三个季节模板页，全部已经是目标形态：

- title：`Printable Sticker Template — Free Nativity Stable Sticker Scene`（搜索轨词形前置）
- 正文 1000+ 词，已有 `What's inside` / `From this sheet to this scene` / `How to print this template` / `FAQ` 四段
- 姜饼页同样结构，且 `printable` 出现 5 次

**这说明 11-14 页面计划（工单 1~4）该做的都做了，页面本身不是瓶颈。** 继续给模板页加字、改 title 的边际收益趋近于零——Google 连新页面都不抓，更不会因为一段新 FAQ 就把已冻结的排名抬起来。

---

## 5. 下一步计划

### Phase 0（今天，用户 10 分钟，决定性质）

GSC 后台两个面板，11-22 就列为待取证，至今没补：

1. **设置 → 手动操作**：有 manual action → 性质完全不同，停一切 SEO 动作先处理；无 → 维持「等自愈」判断。
2. **设置 → 抓取统计**：看 11-16~12-05 Googlebot 日抓取量是否断崖。若 11-17 后抓取量接近 0，则 §2.3 的「站点级抑制」实锤。

### Phase 1（本周，合并 1 次部署）

原则：**12 月只改已收录页，不加新 URL。** 新页面只会继续堆进「发现未抓」队列。

| # | 动作 | 落点 | 预期 |
|---|---|---|---|
| 1 | sitemap 移出 `/login` `/register` | `cmd/app/renderx.go:145` 的 `SitemapOptions.Filter` | 去掉工具页的索引噪音，43 → 41 |
| 2 | 模板路由补 `lastmod` | 同处 `Lastmod` 回调；数据源 `themes.updated_at`（`internal/theme/model.go:63`，DB 真时间戳，不是编造） | 让 Google 有理由重抓 14 个模板页 |
| 3 | 修已收录页的过期文案 | `/about`「five built-in themes」→ 实际 14；`/pricing`「AI scene generation: 5 free per month」（入口 11-11 已下线）；`/docs`「30 AI-designed stickers」核对 | 已收录页的质量信号 + 转化可信度（与 12-04 审计同批） |
| 4 | 姜饼页补「decorating」意图段 | `room_shell_gingerbread` 加一节 `Decorating a gingerbread house with stickers`，内链到 gingerbread gallery | 承接本轮唯一真实词信号（pos 35） |
| 5 | 部署后手动 Request Indexing | 10 个 URL，分 2 天（每天 ≤5~8）：candy、nativity、gingerbread、christmas、`/gallery`、3 个 gallery 详情（christmas-tree-room / gingerbread-kitchen-scene / nativity-stable-scene）、2 篇博客 | 对抗抓取冻结的唯一直接杠杆；对未收录页是真提交，对已收录页是逼重抓 |

部署纪律：一次发完，发完至少 3~4 周不再部署（每次 deploy 都是重抓风险窗口）。

### Phase 2（本周~下周，SEO 真正的缺口在站外）

这个站目前**几乎没有外部引用**。新域名没有链接和品牌搜索，Google 就没有理由给抓取预算——这是 12 月唯一能改变曲线的输入，但不在站内。

已有资产可以直接用：

- **26 条成片**：挑 5 条发 YouTube/TikTok，标题与描述链到对应模板页（不是导流去首页）。
- **Pinterest**：建 3 个板（Nativity / Gingerbread / Kids Rooms），15~20 张图钉，全部指向模板页或 printable 教程页。Pinterest 的图钉落地页权重低但引流真实，且能给域名带来持续的外部提及。
- **Bing**：BMT 加站 + DNS TXT 验证（Spaceship 加记录，零代码）；IndexNow key 已在生产 env，确认 `/<key>.txt` 可访问即可。这次 `site:` 查询被 cn.bing 劫持无法验证收录，不作为结论。

### Phase 3（1 月初再取证，按规则分支）

~2027-01-05 再导 GSC（Performance + Coverage），按两条硬规则走：

| 读数 | 判读 | 动作 |
|---|---|---|
| Indexed ≥ 35 且曝光回升 | 抑制解除，进入正常爬坡 | 恢复内容节奏（新模板/博客按周更）+ 继续外链 |
| Indexed 仍 ≈26 且曝光 <5/天 | 站点级抑制未解除 | 升级站点质量行动：15 个 gallery 详情 `noindex,follow` + 移出 sitemap，把 41 条收缩到 ~26 条，集中权重在 14 模板 + 2 博客 + 3 核心页；同时核查 manual action |

**KPI 重置**（重要）：

- 12 月不设流量 KPI（新域名 27 天，Google 侧不可能有量）。只考核：技术卫生 100%、索引请求完成、外链 ≥5。
- 1 月中：Indexed ≥ 35。
- 2 月底：非品牌曝光 ≥ 50/天、首个非品牌点击。
- GA4 从 12-06 起才有数据，1 月初看「进站 → 开编辑器 → 导出」漏斗，现在不下结论。

---

## 6. 需要拍板的三个点

1. **接受「12 月 Google 不产流量」**，把内容/运营人力切到 Pinterest / YouTube / 小红书（与 12-04 审计的 70/30 渠道判断一致）。SEO 这边只做 Phase 1 的卫生批。
2. **gallery 15 页现在不动**（推荐）。它们未收录，不占现有流量；1 月仍冻结再降级。现在就 noindex 属于对未知的过度反应。
3. **pricing 过期承诺与 about/docs 陈旧数字本批一起修**（零风险，且是已收录页）。

---

## 7. 时间线

| 日期 | 事件 |
|---|---|
| 11-09 | 域名注册 |
| 11-16 | canonical 修复 + 7 套新模板；收录 27 → 26，从此冻结 |
| 11-17 | 15 个 gallery 页上线；曝光归零起点；抓取抑制开始 |
| 11-23 | gallery 内容加深批（3d09438）——**未被 Google 抓取过** |
| 11-27 | candy 模板上架（17 件）——未被抓取 |
| 12-05 | 本导出：7 天 0 点击 / 12 曝光 |
| 12-06 | GA4 修复上线；本复盘落盘 |

---

## 附：本轮新增的两个可执行结论

1. **「11-17 之后的内容全部没进索引」意味着 11-23 的 gallery 加深批、candy 上架、以及后续任何新页，对 Google 都是零存在。** 在抑制解除前，SEO 内容生产应暂停；产品侧上新（素材管线）不受影响，但不要为 SEO 建新 URL。
2. **榜单上唯一可打的词是 `gingerbread house decorating stickers`（pos 35）**——姜饼/圣诞季 12 月中前还有最后一波，改已收录页 + Request Indexing 是本周性价比最高的单点动作。

---

## 8. 执行记录（2026-12-06，代码已落地、未部署）

Phase 1 五项全部实现并做了本地验证：

| 项 | 落点 | 验证结果 |
|---|---|---|
| sitemap 移出 `/login` `/register` | `cmd/app/renderx.go` `sitemapPathFilter` | 本地起服实抓：41 条 URL，login/register 已消失 |
| 模板路由补 `lastmod` | `cmd/app/renderx.go` `sitemapLastmod` + `themes.updated_at` | 17 条 lastmod（14 模板 + 3 blog）；candy=11-27、christmas=11-14、A/B=11-11 |
| `/about` `/docs` 陈旧数字 | `web/src/pages/StaticPages.tsx` | prerender 产物无 "five built-in themes"，含 "every theme" / "pre-cut stickers" |
| `/pricing` 过期 AI 承诺 | `web/src/pages/PricingPage.tsx` | prerender 产物无 "AI scene generation"；FAQ 换成"模板是否全免费" |
| 姜饼 decorating 段 | `web/src/lib/templates.ts` + `TemplateLandingPage.tsx` | prerender `room_shell_gingerbread.html` 含新 H2 与 gallery 内链 |
| 卡片件数不再硬编码 30 | `TemplatePickPage.tsx` + `TEMPLATE_STICKER_COUNTS` | candy 显示 17，其余 30 |

**验证口径**：`go build ./...` 通过；`go test ./cmd/app/... ./internal/theme/...` 全绿；`tsc --noEmit` 通过；定向 vitest 87 tests 全绿、完整 `vitest run` exit 0；vite build + prerender 43 页，SEO 体检 `missing_description=0 / missing_canonical=0 / duplicate_canonical=0`。

构建产物已用 `PUBLIC_BASE_URL=https://www.stickerscenemaker.com` 重建（不重蹈 11-16 的 localhost canonical P0）。

**已部署（2026-12-06 10:19）**：commit `93e3bac`；二进制 151M / md5 `7397e51c…`，gzip 后 109M → split 10 片 → 三路并行上传；服务器侧「逐片 md5 -c → 重组后整包 md5 → gunzip -t → 解压后 bin md5」四段对账全过，`fuser` 无写持有者，原子 `mv` + `systemctl restart`。启动日志 `seeds=14`、`listening 127.0.0.1:8070`，healthz 200。

**线上验收**：sitemap **41 条**（login/register 已消失）、**17 条 lastmod**（14 模板 + 3 blog）；姜饼页新 H2 与 gallery 内链在线；about/pricing/docs 文案已换；canonical 绝对自指；`/login` `/register` 仍 200；未知模板 404；blog 2 篇、gallery 15 件、模板 14 套均在产物里（无空数据回落）。

**仅剩 GSC Request Indexing（人工，见 §9）。**

---

## 9. 部署后 GSC 操作清单（人工，2026-12-07 起）

GSC 配额约 10 条/天，分两天点；顺序 = 未收录 > 本轮改过 > 有词信号。

**Day 1（10 条，钱页/季节页/未收录）**

1. `https://www.stickerscenemaker.com/templates/room_shell_gingerbread`（pos 35 词 + 今天改了内容）
2. `https://www.stickerscenemaker.com/templates/room_shell_nativity`（唯一历史点击）
3. `https://www.stickerscenemaker.com/templates/room_shell_christmas`（季节）
4. `https://www.stickerscenemaker.com/templates/room_shell_candy`（新页，未收录）
5. `https://www.stickerscenemaker.com/gallery`（hub，链 15 个详情）
6. `https://www.stickerscenemaker.com/gallery/christmas-tree-room`
7. `https://www.stickerscenemaker.com/gallery/gingerbread-kitchen-scene`
8. `https://www.stickerscenemaker.com/gallery/nativity-stable-scene`
9. `https://www.stickerscenemaker.com/blog/how-to-make-your-own-stickers`（KGR 0.133 教程）
10. `https://www.stickerscenemaker.com/blog/popsicle-stick-nativity-scene`

**Day 2（5 条，本轮改过的静态页 + 两个承接口）**

11. `/about`、`/pricing`、`/docs`（文案已改，逼重抓）
12. `/templates`（集合页）
13. `/online`（`create a sticker` 承接页）

**同日补两个面板**：设置 → 手动操作（有无 manual action）；设置 → 抓取统计（11-16 后 Googlebot 日抓取量）。
