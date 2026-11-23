# GSC 第四轮复盘：曝光连续四天归零（2026-11-22 导出）

数据源：`stickerscenemaker.com-Performance-on-Search-2026-11-22.zip`（Last 7 days = 11-14 ~ 11-20）
对照：[seo-review-2026-11-16.md](seo-review-2026-11-16.md)（canonical P0 修复）、[seo-review-2026-11-16-clicks.md](seo-review-2026-11-16-clicks.md)（首次点击破零）

---

## 0. 头条：曝光 11-17 起连续四天归零

7 天合计 **3 点击 / 35 曝光**；曝光走势 17 → 13 → 5 → **0,0,0,0**。
11-21/11-22 数据尚未就绪（GSC 滞后 2-3 天），恢复与否未知。

**性质判定：展示层压制，不是可用性事件，也不是掉收录。** 站点技术面实测全绿（§2）；Coverage 显示收录数 11-12 的 16 → 11-13 起 **27 并维持到 11-15**（§4）——曝光归零发生在收录数的历史最高点。排除宕机/noindex/robots/sitemap 404/cloaking 五类常见死因。

## 1. Performance 数据（11-14 ~ 11-20）

| 日期 | 点击 | 曝光 | 均排名 |
|---|---|---|---|
| 11-14 | 2 | 17 | 30.6 |
| 11-15 | 1 | 13 | 12.4 |
| 11-16 | 0 | 5 | 9.8 |
| 11-17 ~ 11-20 | 0 | 0 | — |

**页面层**（7 天累计）：`/templates` 9 曝光 pos 5.33（1 点击）；`/templates/room_shell_nativity` 5 曝光 pos 8.4（1 点击）；`/templates/room_shell_gingerbread` 2 曝光 50% CTR（1 点击）；`/online` 11 曝光 pos 52.09；首页 7 曝光 pos 5.57；`/blog/quickjs-inside` 1 曝光 pos 8。

**查询层**：仍全是 `sticker maker` 变体——`sticker maker online free`（pos 10）、`create sticker online`（22）、`ticker maker`（55）、`make sticker online`（84）、`sticker maker free online`（87）。教程/模板词未进榜。

**设备层**：Mobile 13 曝光 pos 7.31（2 点击）持续好于 Desktop 21 曝光 pos 29.76（1 点击）——移动端长尾优势延续（对照前两轮结论不变）。

## 2. 线上实测（2026-11-23，Googlebot UA 实抓）

排除了"站坏了"的全部常见解释：

| 检查项 | 结果 |
|---|---|
| sitemap 内 42 条 URL | **42/42 全部 200** |
| canonical | 全部自指 `https://www.stickerscenemaker.com/...`，localhost 残留 0（11-16 修复确认生效） |
| robots meta | 所有抽检页无 noindex |
| robots.txt | 正常放行，仅 Disallow `/api/ /uploads/ /app /account /settings /admin /dev/ /editor` |
| apex/http 跳转 | apex 301→www、http 308→https，链路正确 |
| 内容完整性 | 首页 825 词 / `/templates` 1271 词 / 模板详情 888 词，均为真 prerender（非 CSR 空壳） |
| cloaking 检查 | Googlebot UA 与 Chrome UA 抓 4 页逐字节一致（md5 完全相同），无差异化服务 |
| 服务进程 | `stickerscene.service` 自 11-18 17:14 起连跑，NRestarts=0；Caddy 自 10-17 未重启 |
| 5xx | 无成片错误；仅 11-17 17:57 三条 `/gallery/:id` 类路由模板路径的 500，量级可忽略 |

**非事故但需知会**：`/blog/quickjs-inside` 现为 404——11-18 僵尸页修复的预期结果（跨库串线定案，0b24b07），会在覆盖报告里作为 404 被消化。

## 3. 归零成因的三个候选（按概率排）

时间线与 11-16/11-17 的两批大动作高度重合：

1. **canonical 大修后的重抓重评**：修复前 16 条"已收录"是 canonical 指向 localhost 的带病收录；修复后 Google 全站重抓、重新裁决，重评期整体退出展示。11-16 文档已预判"28 天计时重置"，当前走势与该预判一致。
2. **新域名一次性上量**：11-17 gallery 批上 15 件用户造景，站点从 ~25 页到 42 页接近翻倍，对 10 天域名是强触发信号，可能引发 site-level 质量压制。
3. **抓取窗口撞上空壳**：11-16 修复当天有约 25 分钟 CSR 空壳窗口，此后还有两次 deploy；若 Googlebot 恰好在此期间抓取，可能把页面判为软 404。

## 4. Coverage 11-22 定性：收录没掉，是展示被压

`stickerscenemaker.com-Coverage-2026-11-22` 读数（注意：**覆盖数据比 Performance 滞后得多**，11-22 导出只到 11-15）：

| 日期 | Not indexed | **Indexed** | 当天曝光 |
|---|---|---|---|
| 11-12 | 4 | 16 | 15 |
| 11-13 | 6 | **27** | 17 |
| 11-14 | 6 | **27** | 13 |
| 11-15 | 6 | **27** | 5 |

**问题桶变化**：

| Reason | 11-15 导出 | 11-22 导出 | 判读 |
|---|---|---|---|
| Page with redirect | 2 | 2 | apex/http 跳转对，无需动作 |
| Crawled - currently not indexed | **2** | **0** | canonical 修复起效，带病页转正 |
| Discovered - currently not indexed | — | 4 | 新发现页待抓（爬取队列正常） |

**结论：曝光归零不是 deindex。** 11-17 起零曝光时，站点收录处在历史最高（27 条已收录），"已抓未收"桶清零、只剩 4 条"已发现未抓"。页面在索引里但不进结果页 = 排名/站点级压制，与 §3 候选 1/2（重评 + 新域名上量）一致。

**盲点**：11-16 ~ 11-20 的收录状态本份看不到（覆盖数据滞后约 7 天）。**下一次取证 ~11-29 导出**，看 Indexed 是否维持 27 条左右——维持 = 纯展示压制，等自愈；掉到个位数 = 真 deindex，转重提索引流程。

## 5. 剩余待取证（两个面板）

| 要拿的数据 | 判读规则 |
|---|---|
| GSC「设置 → 手动操作」 | 有无 Manual action → 有则性质完全不同，优先处理 |
| GSC「设置 → 抓取统计」 | Googlebot 11-16~20 日抓取量是否断崖 → 判断是否站点级抓取问题 |

## 6. 行动纪律与内容管线

**纪律（重评期）**：不改 URL、不撤 gallery 页、不连续 deploy；内容批合并为单次部署（每次 deploy 都是重抓风险窗口）。

**内容备战（12 月 advent 窗口）**：按 [research-nativity-popsicle-cluster-2026-11-16.md](research-nativity-popsicle-cluster-2026-11-16.md) 执行——
- 动作 1（P1）：nativity 模板详情页补"手工 + printable template"段
- 动作 2（P2）：教程页补圣诞手工 FAQ / 内链
- 两批合并为一次部署，待 Coverage 定性后发

**Bing 侧（零代码）**：BMT 加站 + DNS TXT 验证（Spaceship 加记录即可，绕开框架）。注意框架的 `SITE_VERIFICATION_META` 设置目前只有设置页与存储、**无 head 渲染消费点**，走 DNS 验证不受影响。IndexNow key 已在生产 env。

## 7. 时间线

| 日期 | 事件 |
|---|---|
| 11-14 | 首次点击破零（2 点击 / 17 曝光，pos 30.6） |
| 11-16 | canonical localhost P0 修复上线（含 ~25 分钟 CSR 空壳窗口）；7 套新模板上线 |
| 11-17 | blog 渲染器 v2 + gallery 15 件用户造景上线（页面数 ~25→42）；曝光归零起点 |
| 11-18 | 僵尸页修复部署（0b24b07），服务此后再无重启 |
| 11-22 | 本导出时刻：7 天 3 点击 / 35 曝光 |
| 11-23 | 线上全绿实测（§2）；本复盘落盘 |
