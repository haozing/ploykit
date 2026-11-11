# 编辑器触摸交互与图片加载调研报告（10-agent 汇编）

日期：2026-11-11 · 范围：web/src/editor/（vanilla TS Canvas2D）
方法：10 个并行只读 agent，结论均带 file:line 证据（本档为汇编裁决版）
背景基线：HEAD = e956646（画布重标定，宽恒 960 每文档房间等比）+ 55e6256（部署加固）

**落地状态（同日实施）**：
- 快赢批 ✅ commit `de81c28`：①返回首页钮 ②/templates+ /sprites 7天TTL ③死重4.3MB（shell_white×2/​_contact_sheet/favicon 512→64）④卡片 lazy+decoding、壳图 onerror+失败即落定、setRoomShell 同 src 热换参。
- 触摸/手势批 ✅ commit `d4b9088`：⑤clampViewPan ⑥连放全下线+触屏双tap随机加件同禁+落点换算视口感知修复 ⑦货架纵向 grid+卡片 pan-y+长按提起拖放 ⑧空白短拖 pan+长按移动背景（blit 偏移通道+同src热换参+单级 undo toast）+contextmenu 拦截。
- **剩余清单批 ✅ commit `ff591c0`（三 agent 并行）**：textures 按需加载重构（initSprites 纯注册+ensureSprite 单张拉取/单张 trimSprite=同步批冻结根治/decode() 优先轨；场景子集 ensure+导出 gate 收窄；货架 IO 300px 近视口加载；新增 8 测）、触摸目标 6 处补齐、工具条 coarse 让位（gap 24dpX/48 中心距/删除钮移尾）、横屏矮窗分档、mini 去重 -501KB、gesture.json 7 死引用清（审计"demo.json 死引用"实为 gesture.json 误记，demo 44/44 对账全绿）。
- **全量部署 ✅ 2026-11-11 11:30**：五 commit 上线（de81c28/d4b9088/af11699/5694c79/ff591c0），生产 DB 已重种子（webp src），二进制 134→91MB。线上验证：模板页 embed 层+webp 引用 ✓、shell.webp 200+7 天 TTL ✓、旧 .png 404 ✓、壳页 no-cache ✓、哈希链全 200 ✓、healthz ✓。
- **审计清单至此清零**（唯一留档待办：gen 产物有损 WebP=wasm-libwebp 小项目，见 §2.5 裁决）。
- 性能批（WebP 主菜）✅ commit `af11699`：内置模板 180 张 PNG→WebP q80（**46.06→5.58MB，-87.9%**，public 50→7.2MB）+ normalizeProject 旧档 .png→.webp 迁移 + Go 生图管线 webp 兼容（i2i 参考/解码器注册）+ **自定义主题产物缓存 60s→24h**（重开编辑器免重拉 7MB）。**用户「创建时直接转换」裁决**：服务端有损编码被 CGO=0 封死，纯 Go 仅 nativewebp 无损 VP8L（~-20%，性价比不足未采）；彻底方案=wasm-libwebp（wazero 已在库内被 blog 使用，后续小项目）。⚠️ 部署需生产 DB 重种子。
- 验证：web 全量 413 测（+5 钳制）+ Go 20 包全绿 + tsc 零错。
- ~~剩余未做~~ → 已全部由 `ff591c0` 承接（见上）；留档待办仅 gen 产物有损 WebP（wasm-libwebp 小项目，可选）。

---

## 一、返回首页按钮（S，0.5 天内含自测）

**现状**：撤销/重做是 React 骨架硬编码（EditorPage.tsx:258-275 `#statusbar` 内）+ vanilla 壳按 id 绑事件（main.ts:3236）。编辑器**没有任何退出/返回交互**，也无 beforeunload；离开兜底已有两条（pagehide flushNow main.ts:1382-1384 + SPA 卸载 flush EditorPage.tsx:245-253）。

**结论**：本地 IndexedDB 自动保存（草稿门+500ms debounce），三种进入模式（?template=/?task=/?doc=）返回均无丢失风险 → **不需要确认弹窗**。

**方案**：`#btn-undo` 左侧加 `<button class="round-btn" id="btn-home" title="返回首页">⌂</button>`（与 ↩/↪ 同族 glyph，自动继承 coarse 44px 热区）；跳转用 TanStack `useNavigate({to:'/'})`（TaskProgressCard.tsx:70 先例；不用 history.back——深链新标签会退出站点）。**vanilla 壳零改码**，仅 EditorPage.tsx +6~10 行。

**风险**：360px 机型状态栏逼近容量极限（估算 ≈354/360px）——<480px 档顺手把 #doc-label max-width 收至 ~80px 作保险。

---

## 二、图片加载优化

### 2.1 体积审计（agent#2 + #10）

- 盘点总量 **57.19MB / 238 文件**；编辑器单次会话（模板路线）**6.8–9.4MB**：shell.png 1.3–1.6MB + 30 张 pack 共 5.4–8.1MB（单张 150–420KB）。
- **根因是格式不是分辨率**：照片级插画存无损 PNG。ffmpeg libwebp q80 全量实测：assets/templates 182 张 PNG **47.78MB → 5MB（省 88.8%）**，alpha 保留。
- shell 分辨率合理（源/设计比 0.99–1.18×），pack 中宽 >420px 者有 1.2–2.5× 富余（wpx=200，dpr=2 基线 420px 够）。
- **死重 ≈5.6MB 零风险可删**：public 下 shell_white×2（3.85MB，编辑器不加载）+ sprites/gen/_contact_sheet.png（0.48MB 无引用）+ sprites/room_shell_B.png（1.23MB 疑似散落副本，删前确认）+ mini 3 张字节级重复（0.49MB）。另 demo.json 引用 7 个不存在的 gg*.png（被降级剔除）。
- favicon 512×512→48px 省 130KB。

### 2.2 HTTP 缓存（agent#10，重大发现）

`/templates/*` 静态图**零缓存信号**（实测响应头无 Cache-Control/ETag/Last-Modified）：vite manifest 不含 public 文件 → AssetCacheManifest 直通；go:embed modtime 零值 → FileServer 不发 Last-Modified。**浏览器回访每次整量重拉 50MB**。首页 hero 还 eager+fetchPriority。

**P0 一行修复**：frontend.go 加 `webx.CachePrefixTTL([]string{"/templates/"}, 7*24*time.Hour)`（ploykit 现成框架件，语义即为此设计；勿 immutable）。优于 Caddy 补头（补不了验证器且有部署漂移）。

### 2.3 加载管线（agent#3）

三通道（sprite 批/壳图/面板 img）全部渐进式、**不阻塞首帧**（既定设计契约，勿破坏）。三处真慢点：
1. **trimSprite 同步批**：44 张全分辨率 getImageData+逐像素扫描背靠背跑一个任务（textures.ts:151-163）——加载尾期主线程冻结主因。改逐张进串行队列或 1/4 降采样求 bbox（A，高收益中风险）。
2. **货架卡片拿全尺寸原图当缩略图**（panel.ts:154，无 loading/decoding）+ 全量烘焙不看视口。改：卡片加 `loading="lazy" decoding="async"`（分钟级）+ IO 视口感知烘焙（B）。
3. **壳图无 onerror 无重试**（renderer.ts:315-325），失败永远透明底；roomShellReady 用 50ms 轮询且失败傻等 10s（D，低风险）。
其余：无 img.decode()（E 顺手加）；无跨会话图片缓存；`?task=` 等待期 demo 预载 44 张会被任务产物清光重拉（F，产品裁决）。

### 2.4 移动端「一排排动态加载」（agent#4 + #9）

**关键事实：移动端现状根本没有「一排排」——是横向单排 scroller**（<720px `#asset-grid` flex 横滚，editor-page.css:228-241，390px 屏可见 3.5 卡/共 30 张要横滚 8.6 屏）。用户诉求落点两步：
1. **CSS 改纵向 grid**（3 列同桌面；overflow 轴反转；删 scroll-snap；收在 719.98 MQ 内，桌面零改动）——详见 agent#9 §5 七条清单。
2. **前置必修（高严重度）**：`.asset-card touch-action:none`（sticker-ui.css:145-148）+ 6px 拖拽阈值（panel.ts:228）→ 触屏扫货架只能从 10px 缝隙起手，且 swipe 会被判定拖出落件。纵向 grid 下必须 coarse 放开 touch-action（pan-y）+ 触屏停用拖出通道。
3. 懒加载主菜是 **initSprites 拆按需加载**（textures.ts:167-197 注册+ensureSprite(id)，场景已有物品优先，重设计 texturesReady 语义与 main.ts:2913 顺序约束，P1 天级）；仅给面板 img 加 lazy **省不了一个字节**（initSprites 照样全量拉）。备选：构建期 174px WebP 小图变体（半天，回摆「离线产物退役」裁决需产品点头）。
4. 首屏收益：全量直出 5.6–8.4MB → 懒加载后移动端可见 4 张 ≈0.8–1.5MB（配小图变体再降一个量级）。

### 2.5 WebP 管线方案（agent#10）

| 方案 | 收益 | 改动面 | 风险 |
|---|---|---|---|
| **a 源头直换**（推荐 P1） | -88.8%，**单二进制瘦身 ~45MB** | 182 文件+template.json src+sync 白名单+前端 2 硬编码+**themes 表删行重种**+style.go 补 `_ "golang.org/x/image/webp"`（否则 S0 验收 decode_failed） | 一次性链路 |
| c 构建变体+Caddy 协商 | 伺服收益同 a 但**二进制不瘦**（PNG 仍 embed） | repo 代码零改；协商逻辑漂移在部署配置 | 兜底选 |
| b `<picture>`/运行时探测 | canvas `new Image()` 用不了 picture；目标浏览器全支持 WebP，fallback 永不触发 | — | 不推荐 |

兼容底线：vite 默认 target ≈ Safari 14+，**WebP 直换零风险**；AVIF 不做（Safari 16+）。WebP 勿进 precompress 白名单（br 压已压缩格式更大，实测 -0.0%）。gen sprite（uploads/gen）运行期转不可行（CGO=0 封死编码器），仅离线 bake 阶段可转。

---

## 三、触摸放大背景被容器切断（agent#5，机制唯一确定）

**真凶：canvas 位图矩形即硬裁切边界**。架构铁律（renderer.ts:81-86）：CSS 尺寸恒 fit、zoom 只改 ctx.setTransform——位图矩形就是裁切线。重标定后 zoom=1 房间恰好铺满画布边到边 → 任何 zoom>1 或 pan≠0 越界即裁；#stage padding 归零后位图边界裸露成「四周容器」。「有时切」= 视口状态跨手势持久且 **pan 完全不钳制**（clampZoom 只管 zoom ∈[0.25,4]）。

次级混淆源：viewport meta 未禁页面缩放（有意保留），画布外起手的 pinch 走浏览器整页缩放，观感也是「被框切」。

**方案 B（推荐）**：`applyViewport`（main.ts:1435）单点钳制——新纯函数 `clampView(base,zoomK,panX,panY,cw,ch)` 钳 pan 到内容覆盖视口；wheel/pinch/panDrag 三条输入路径全覆盖。可选 ZOOM_MIN 提到 1。完全遵守「只改 view 值」铁律，引擎零感知。补 `web/tests/editor/zoom-view.test.ts` 钳制用例。
方案 A（画布升级为 stage 窗口+超界延展绘制）视觉自由但弱化「画布=文档边界」语义，与 e956646 刚定稿的语义有张力，不做。

---

## 四、触摸屏禁「无限添加」（agent#7）

**「无限添加」= tap-to-place 连放（placeMode）**，触屏专属：点卡片进放置态（panel.ts:361 → main.ts:2715-2723），之后每次 tap 画布落一件无上限（main.ts:3060-3062）。与「选中物品」无关（浮动工具条无复制钮、无 Ctrl+D——排查过全部候选）。

**最小改法**：`onCardTap`（main.ts:2715）改 no-op——面板只发意图、壳裁决（panel.ts:5-6 头注铁律），placeMode 恒 null 后下游全部自然失效，**桌面零变化**（桌面本不走此函数）。

**「只保留拖一个放一个」在触摸上成立**：拖拽是 Pointer Events 自实现（panel.ts:8-9 明写「不用 HTML5 DnD——触屏没有 DnD」），非 HTML5 DnD，iOS 可用。

**⚠️ 连带必修（既有 bug，本次升级为主要落件通道后必须修）**：面板落点换算 `clientToDesign`（panel.ts:239-245）**不含 zoomK/panX/panY**——pinch/滚轮缩放后拖放落点与手指错位（触屏和桌面都中招）。修法：main 向 panel 注入换算回调（保持「view 数据不外泄面板」纪律 panel.ts:236-238）。

**待产品裁决**：双 tap 空白随机加件（main.ts:2704,2742）是否同禁（严格「只留拖放」应同禁）。死代码清理：placeHint/.is-placing/exitPlaceMode 各通道。

---

## 五、按住背景拖拽移动（agent#8）

**关键前提**：重标定后 background 矩形={0,0,960,H} 与画布完全重合 → 「按住背景」≡「按住空白」（hit-test 只遍历 items，背景不可选中）。Scene 不含 background（constraints/types.ts:224-235）→ 引擎零校验、undo 栈不含背景。

两语义：
| | 语义一：pan 视口 | 语义二：移动背景对象（字面意图） |
|---|---|---|
| 改动面 | **极小**：pointerdown touch 分支 hitId===null 时起 pan（复用 panDrag 槽 main.ts:491 + 三条收尾路径 :3134/:3148/:3206 全现成），≤8px 仍是 tap；pan 不入 undo（惯例） | 中大：偏移通道绕 shellBlitCache 缓存键、落库路径、undo 缺口、对齐断裂 |
| 风险 | 近零 | decal 贴面物与房间脱钩悬空（faces 七点对齐是不变量）、keyout 抠底失效（边框环采样 export.ts:1046）、拖拽期逐帧重烘全幅壳图（renderer.ts:405 最大单帧成本）、undo 栈形状变更（契约级） |

**推荐分层手势**（两者不冲突可共存）：空白**短拖=pan**（语义一，免费补充）+ **长按 ≥350–500ms（slop 10px）=进入背景拖拽**（语义二）。长按挂 main.ts:3114 `'single'` 分支（宿主侧，因是否成立取决于 hitTestItem），纯逻辑抽 touch-gestures.ts 保单测；五处取消点缺一即状态串台（move 超阈值/pinch-start/pointercancel/exitPlaceMode/触发时清 tapDown+lastTap）。Android 需补 contextmenu preventDefault（现无监听）。

---

## 裁决记录（2026-11-11 用户拍板）

1. **双 tap 空白随机加件：触屏同禁**（桌面 dblclick 随机加件保留——用户诉求均限定「触摸屏时」，桌面行为不动）。
2. **背景移动的 undo：不进主撤销栈**——做独立单级撤销（拖拽落定后 toast「背景已移动·撤销」，仅记住上一次位置）。
3. 连带设计（为实现一致性推定，随批可审）：触屏「移动端一排排」落地为纵向 grid + 卡片 **pan-y 可滚** + **长按 ~400ms 提起拖放**（长按提起是纵向滚动与拖出画布手势冲突的唯一解——拖向画布=垂直方向=与滚动同轴，方向/时间二选一，取时间）；与画布手势「长按背景=移动背景」形成统一心智：**长按=进入特殊模式**。

## 六、综合执行建议

| 批次 | 项 | 量级 |
|---|---|---|
| **快赢批**（1 天内） | 返回首页按钮（一）/ 缓存头一行（2.2）/ 死重清理 5.6MB + favicon（2.1）/ 卡片 img lazy+decoding（2.3）/ 壳图 onerror（2.3-D） | 各 S |
| **触摸批**（2-4 天） | 裁切钳制 clampView（三）/ 禁连放 + clientToDesign 换算修复（四）/ 货架纵向 grid + touch-action 修复（2.4）/ 触摸目标 6 处补齐 + 浮动工具条 coarse 优化（agent#9 §2/§5） | 各 M |
| **性能批**（3-5 天） | WebP 产线化（2.5-a，含 DB 重种）/ initSprites 按需化 + IO 逐排（2.4-P1）/ trimSprite 出同步批 + decode()（2.3-A/E） | 各 M-L |
| **手势批**（2-4 天，含产品裁决） | 分层手势：空白短拖 pan + 长按移动背景（五）/ 双 tap 随机加件是否同禁（四） | M |
| **不做** | AVIF（Safari 16+ 基线外）/ 方案 b picture（兼容面全支持 WebP）/ 页面级禁缩放（可访问性，既有决策） | — |
