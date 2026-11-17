# GSC 第二轮数据复盘（Performance + Coverage 双导出，2026-11-16）

数据源：`Performance-on-Search-2026-11-15.zip`（Last 7 days）+ `Coverage-2026-11-15.zip`（All known pages）
对照基线：[seo-review-2026-11-14.md](seo-review-2026-11-14.md)（首份 24h 数据：13 展示 0 点击）

---

## 0. 最重要的发现不是数据里的，是数据外的

**分析 Coverage 报告时挖出全站级 P0：所有页面的 canonical 标签指向 `http://localhost:8080/...`。**

- 成因：历次部署构建都跑了 `make build`（默认 `PUBLIC_BASE_URL=http://localhost:8080`），而 Makefile 的 `release` 目标才强制传 www 域名——**我们从来没有用过 release**。canonical 绝对化写进产物时用的是 localhost。
- 实锤：Googlebot UA 抓 `/templates/room_shell_A` 得到 `<link href="http://localhost:8080/...">`（修复前），embed 产物直接 grep 同样确认。
- 后果：canonical 是 Google 收录判定的高权重信号——**指向不存在主机的页面会被拒收**。Coverage 报告"Crawled - currently not indexed: 2"大概率就是它；教程页上线三天不进索引的疑团也解了。
- **已修**：dev Postgres 重启 → 正确 base URL 重跑 prerender（21 页 SEO 体检绿）→ 部署 → Googlebot UA 实抓四页（/、模板×2、教程页）canonical 全为 `https://www.stickerscenemaker.com/...`，localhost 残留 0。
- 中途踩坑（记录）：vite build 会 `emptyOutDir` 清掉 `web/dist/prerender/`——**构建顺序必须 vite build 在前、prerender 在后**；第一轮重导时顺序反了导致线上短暂打了 CSR 空壳（~25 分钟），已纠正并重部署。
- **SEO 效果的 28 天计时以本修复为起点重新计算**——此前的展示数据全是"带病收录"状态下取得的。

## 1. Performance 数据（Last 7 days：11-11 ~ 11-13 有量）

| 日期 | 展示 | 平均排名 |
|---|---|---|
| 11-12 | 7 | 4.6 |
| 11-13 | 15 | **44.9** |
| 合计 | **22 / 0 点击** | — |

**正信号（对照 11-14 基线的真实进步）：**

1. **展示量 7 → 15（翻倍）**，且新页面开始进池：`/about`（pos 4）首次出现在页面榜——之前是 ploykit 残留页，11-13 审计后重写的内容开始被看见。
2. **首页从 1 展示 → 5 展示、pos 4.8**——品牌词+头部词开始给首页展示（上次只有 1 次品牌词）。
3. **`/templates` pos 3.8 稳定**（4.6→3.8），nativity 详情页 pos 3 稳定——长尾赛道持续站住。
4. **国家分散化**：8 国（US 12 + 土/澳/菲/智/印尼/牙买加/英 10）——上次 6 国。土耳其/澳/菲全是 pos 1-3（长尾词在这些地区直接第一）。
5. **Mobile 7/22 = 32%**（上次 2/13 = 15%）且 Mobile pos 18.4 **好于** Desktop 38.5——移动端表现实际更好，上次的小样本疑虑方向性缓解。

**不变项**：0 点击（pos 60-100 的头部词批次依然在深处试探）；查询词仍是 `sticker maker` 变体——新页面（教程/新模板）还没进查询榜，符合"收录尚未完成"的预期。

## 2. Coverage 数据（首次拿到的维度——价值最大）

| 项 | 值 | 判读 |
|---|---|---|
| Indexed | **16** | 20 个已知页面里 16 条已收录——对 7 天域名是好成绩 |
| Not indexed | 4 | 其中 2 = "Page with redirect"、2 = "Crawled - currently not indexed" |
| Critical issues | 2 项 | 见下 |
| 时间线 | 11-12 起才有分列数据 | 站太新，覆盖报告刚开始积累 |

**两个待办（不急，下次 GSC 操作顺带处理）：**
1. "Page with redirect ×2"：最可能是 `http→https` / `apex→www` 的 308/301 对（实抓确认 308+301 链存在）。Google 把跳转源算进"已知页面"——正常现象，跳转目标正确即无需动作。
2. "Crawled - currently not indexed ×2"：**修复 canonical 前抓的页面基本都会落在这个桶**（指向 localhost 的页面 Google 拒收）。修复已上线，等 Google 重抓即消化；GSC 里可对这 2 页点"验证修复"加速。

## 3. 结论与下一步

1. **收录侧的真实瓶颈（canonical）已移除**——这是比任何内容优化都重要的一步。
2. 修复后**重新请求索引**：教程页 + 6 个模板页各点一次"请求编入索引"（GSC 还登着，下次会话顺带做）；sitemap 不用重提（URL 集没变）。
3. **28 天计时重置**：canonical 修复（11-16）+ 内容上全量 = 新基线。下次复盘看 12 月中旬，重点：教程词排名、模板页从"未收录"桶出来的速度、Mobile 占比趋势。
4. GA4 与 GSC 双源已就位：GA4 看"人"，GSC 看"Google"——下次复盘两边对照（GA4 实时报告已在收数据）。

## 附：本次修的部署纪律缺口

`make build`（默认 localhost）与 `make release`（强制 www）的区分在 Makefile 里有、在部署 runbook 里没有。已按本次教训把 runbook 记忆更新（待补：部署链固定用 release 语义的手工命令行——本仓无 make，部署前显式 `PUBLIC_BASE_URL=https://www.stickerscenemaker.com` 走全链，且**部署前抽一页 Googlebot UA 验 canonical**作为固定验收步）。
