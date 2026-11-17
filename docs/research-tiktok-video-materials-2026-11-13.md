# TikTok 视频素材调研报告（2026-11-13）

> 调研方法：5 个并行 agent——① 产品视觉能力盘点（仓库深读）② TikTok 爆款规律（20 轮网络检索）③ 对标账号与缺口扫描（12 轮网络检索）④⑤ 创意发散「好玩+震撼」「治愈+美感」各 12 概念。本报告为交叉综合。
> 范围约定：只回答「什么样的视频是好的」，技术可行性仅作制作路线标注，不作筛选条件。

---

## 1. 核心结论（TL;DR）

1. **产品有一个全赛道无人占据的叙事资产：「线上设计 → 打印 → 剪出实体贴纸」的完整闭环。** 贴纸 TikTok 内容分裂为「卖贴纸的」（shop/restock/unboxing）和「教做贴纸的」（Cricut/Procreate 教程）两大阵营，中间的「场景化设计→实体化」形态空白。这是账号定位的根。
2. **贴纸品类有已验证的「母格式」可直接接入流量池**：sticker peeling ASMR（TikTok 有专门 Discover 聚合页）、#packorders 打包仪式、print-then-cut 教程、restock reveal。我们不需要发明格式，只需要用产品改写它们。
3. **2026 算法的关键杠杆是 loop rate（重播率）与完播**，权重已超粉丝数；硬数据：71% 用户前 3 秒决定去留、最优时长 21–34s、60%+ 用户开声（口播可做 SEO）。7–15s 无缝循环短条是最高杠杆的单品形态。
4. **产品自带的三个「视觉签名」应当贯穿所有视频**：伪 3D yaw 转头（全网竞品没有）、落件「啵」声（合成音效已内建）、吸附参考线亮起。这三个瞬间反复出现 = 账号级识别度。
5. **最大的时间窗口是 12 月**：Gingerbread + Nativity 两套主题天然适配 advent 倒计时连载格式（11 月底开跑），季节限定是 TikTok 算法最喜欢的「每日回访」结构。
6. **定位句建议**：「Don't buy stickers. Make them.」——同时踩中 journaling 社群的反 haul 情绪、「romanticize your life」美学叙事、以及 Cricut 用户的「免机器」痛点流量。

---

## 2. 产品弹药盘点：我们能产出什么画面

（详见 agent 盘点，关键 file:line 已核；这里只留结论）

### 2.1 十大上镜能力

| # | 能力 | 为什么上镜 |
|---|------|-----------|
| 1 | **AI 生成任务全程直播**（`?task=` 进度卡 → 货架热切换满屋贴纸，`EditorPage.tsx:50-58`） | 「一句话变一个房间」开箱叙事，进度条是天然分镜节奏器 |
| 2 | **触屏提起贴纸**（货架横滚→垂直提起幽灵跟手→落件啵声，`panel.ts:273,344-364`） | 提起-悬停-落下三段式自带 ASMR 感，手指出镜素材天然高完播 |
| 3 | **yaw 伪 3D 转头**（条带重投影实时侧转 ±20°，`yaw.ts`） | 「贴纸会转头」是全网竞品没有的差异化镜头 |
| 4 | **双击空白连出随机贴纸**（`main.ts:2806-2854`） | 魔性循环镜头，「乱堆→一键整理」反差脚本 |
| 5 | **一键导出 ZIP 开箱**（full/stickers/diecut-lines.pdf/print PDF 逐张翻，`export.ts`） | 「屏幕里的房间变成一打真贴纸」before/after |
| 6 | **die-cut 虚线刀线特写**（透明留白+虚线+工厂 CutContour PDF，`cutPdf.ts/contour.ts`） | 贴纸垂类的「工艺信任镜头」 |
| 7 | **四角钮 UI 动效**（腿部无限轻晃的蛋形按钮+按住连转，`sticker-ui.css:247-291`） | 按钮自己在动的录屏自带生命感 |
| 8 | **5 主题同几何变装**（`applyProject` 热切换，`main.ts:14-16`） | 「同一个房间换 5 种人生」卡点变装，5×30 张素材现成 |
| 9 | **货架 hover 晃动循环**（偶数卡反向 wiggle，`sticker-ui.css:66-103`） | 2 秒循环 GIF 级素材，封面/转场填充 |
| 10 | **数字→实体闭环**（print PDF 带 100mm 校准条+矢量格线 → 打印 → 剪 → 实物） | 「真的能打印」是最强转化钩子，校准条给足工艺可信度 |

### 2.2 明确短板（视频中的「动」要靠后期补）

- **场景本体零动画**：Canvas2D 是事件驱动按需渲染，无相机运镜/粒子/待机动画（植物摇曳、炉火跳动都没有）。所有概念里的「氛围动」（光影时段、贴纸雨、镜头推拉）需靠录屏节奏、CSS UI 动效或后期合成。
- 声音只有一个合成「啵」（`sounds.ts`），ASMR 层需实拍或后期音效库。
- gallery 成品只有 2 件（`web/public/assets/works/index.json`），「作品海」类概念需先批量生成。

### 2.3 可编程批量产画面的入口（已验证可跑）

- `web/scripts/reexport-works.mjs`：任意场景 JSON → 写 IndexedDB → 开 `/editor?doc=` → 从 #cv 抓高清成品图。**批量出图管线已验证**。
- `web/scripts/print-walkthrough.mjs`：无人值守开任意项目文档并触发导出拿产物。
- `applyProject` 热切换：一份脚本换 5 套主题批量录屏/截图。
- `?template=<id>` / `?doc=<id>` URL 直开，方便录屏定位。

---

## 3. 平台规律：什么样的视频才可能爆

### 3.1 爆款格式 taxonomy（节选，完整版见 agent 报告）

| 格式 | 情绪触发 | 时长/节奏 | 声音 | 钩子句式示例 |
|---|---|---|---|---|
| 制作过程 Timelapse | 代理满足 | 15–34s，压缩 5–20 倍，关键节点留真实速度 | ASMR 底+trend audio 卡点 | "Watch this blank page become a whole world" |
| 贴纸撕膜 ASMR | 感官愉悦+秩序感 | 7–15s 极短条，无缝循环 | 撕膜 crisp 声是主角，字幕 "sound ON" | "POV: the sticker peels off in one perfect piece" |
| Pack an order | 陪伴+被珍视 | 30–60s 多段快剪 | 胶带/纸折 ASMR+voiceover | "Packing an order for Sarah, who's been here since #3" |
| Before/After | 反差震撼 | 10–20s 一镜或硬切 | beat drop 卡 reveal | "From blank to bloom in 60 seconds" |
| 教程 How-to | 实用+收藏 | 30–60s+，步骤字幕 | 口播含 SEO 关键词 | "How to make stickers without any fancy machine" |
| Unboxing | 好奇+信任 | 20–45s，reveal 前悬念 | 拆包摩擦声，真实反应不消音 | "My sticker haul finally came" |
| Photo carousel | 收藏+评论 | 3–7 张 | 无声/极简 | "Save this for your next journaling night" |

### 3.2 硬数据

- 71% 用户前 3 秒决定去留（Animoto 2025-07）；强钩子保住 3 秒处 80–90% 留存。
- 最优时长 21–34s（Opus 2025-11）；总观看时长优先于单指标留存。
- 60%+ 用户开声 → 口播关键词可被 TikTok 搜索索引（TikTok SEO）。
- 2026 算法把 rewatch/loop rate 置于粉丝数之上；无缝循环双次观看=200% 观看时长。
- 治愈类心理机制三件套（可工程化）：Zeigarnik 未完成张力 → 完成瞬间奖励 → 可预测重复动作诱发 flow。公式=秩序预期+清脆声效+对称/完成+循环。
- 美感类语法：统一调色=「完整视觉世界」；柔焦慢镜/muted 粉彩/低对比/环境音/极简节奏；negative space 一屏一事。

### 3.3 四方向各自的关键规律

- **好玩**：贴纸拟人小剧场互动最高；微挑战极端句式（"$0 vs $1000 setup"）；评论区玩法前置（"which one are you?"）。
- **震撼**：before/after 是永动机格式；「物理化瞬间」（屏幕→打印机→剪刀）冲击力最强且我们独有；「零门槛做贴纸」是资本验证过的需求（Cricut 已推 AI 转 die-cut）。
- **治愈**：完成瞬间必须给足（最后一颗落位后停 1–2 秒）；代理满足机制白嫖法=把「整理/归位/贴满」当叙事骨架；循环设计优先。
- **美感**：宁少勿多；慢节奏即高完播；cottagecore/romanticize-your-life 2026 仍是主流叙事，Garden Cottage 主题可整体套入。

---

## 4. 市场缺口：差异化在哪

1. **「场景化设计→打印」闭环内容全赛道空白**——两大阵营（卖货/教工具）之间没人做，产品形态即内容定义者。
2. **「免机器」直接收割 Cricut 痛点流量**——Reddit 痛点高度集中：print-then-cut 校准偏移、glossy 传感器误读、手剪不干净。我们自动生成对齐裁切线=删除最大痛点。标题语法对标："Perfect stickers every time"。
3. **承接 Shuffles 遗民**——Pinterest Shuffles 2024 底停运，Reddit 求替代帖持续活跃。我们的拖拽/缩放/旋转与 Shuffles 同构，且多「主题场景背景」和「可打印」两层。
4. **Toca Boca 纸玩偶屋的合法化升级**——该形态已验证（Etsy 卖 PDF、YouTube 免费模板），供给全是灰色地带且不可定制。我们的主题房间+摆放=可定制的合法版，伪 3D 是纸模做不到的立体感。
5. **「数字 restock」语法无人使用**——restock/reveal 是实体贴纸赛道反复验证的爆款，数字模板上新在市场上是静默的。把每套主题发布包装成一次 restock = 用实体爆款语法做数字产品。

**需求信号组合判断**：成套主题美学 + 免抠免排版 + 免机器 + 打印对齐——没人同时满足，恰是产品四要素。

---

## 5. 概念库：48 个镜头级概念

> 完整分镜（秒级节拍+声音设计+转化钩子）由两个创意 agent 产出，此处保留核心。每条格式：**内核** → 关键镜头 → 声音 → 爆点机制；制作路线标注：〔录〕=产品录屏可出 /〔批〕=程序化批量+后期 /〔拍〕=需实拍 /〔后〕=重后期合成。

### 5.1 好玩（12）

1. **F1 评论区点单机 · You Pick, I Place**〔录〕——每条视频放置内容=上条评论区点赞最高编号。钩子：`Comment a number 1-30. No skipping the ugly ones.` 永动系列引擎，评论区变游戏服务器。
2. **F2 恐龙砸场 · He Ruined 3 Hours**〔录〕——误触多选拖飞全部贴纸，Ctrl+Z 连击救回，故意留一个贴错天花板的 stool。灾难+修复双高潮。钩子：`3 hours. one sneeze.`
3. **F3 贴纸帝国 · Day 47 of My Sticker Empire**〔后〕——模拟经营 UI 叠加：接单、+coins 飘字、repaint 当科技树解锁。让非手工受众秒懂。钩子：`I opened a sticker shop. Day 47.`
4. **F4 贴纸合成大西瓜 · Gacha Physics**〔后〕——相同贴纸相撞升级，终极合成 mural；跨主题彩蛋（两个 legendary 合出 nativity 婴儿）。钩子：`I invented gacha physics.`
5. **F5 拟人短剧 · POV: You're the Last Sticker in the Pack**〔拍/后〕——最后一张贴纸第一视角，三连试位被拒，最终与 mural 恐龙对视。金句：`every sticker finds its wall.`
6. **F6 3AM 装修怪谈**〔后〕——夜里房间自己变满，夜视监控抓现行是 bench dino。恐怖语法×萌物反差。钩子：`someone keeps decorating my room at 3am.`
7. **F7 This or That 房间对战 · Two Rooms Enter**〔录/批〕——两主题各建到 80%，评论区票选谁完工。阵营站队最低成本高产量互动。
8. **F8 找茬 10 秒挑战 · I Hid 5 Things**〔批〕——完成态房间藏 5 处违和细节，10 秒倒计时。强拉完播+复播双指标。
9. **F9 挑剔客户打包 · Packing an Order for Mr. Dino**〔拍〕——picky 打包 ASMR×「客户是房间里那只恐龙」剧情层，交付时数字房间 yaw 验收。钩子：`he's very picky.`
10. **F10 贴纸品鉴大会 · Rating Every Sticker Like a Sommelier**〔录〕——30 张 0.3s 一张金句锐评轰炸，最差奖颁给 stool。争吵即流量。
11. **F11 价格竞猜 · Etsy Sells This for $12**〔拍〕——屏幕房间 vs 实体剪好贴纸同框，成本暴击。转化特化弹。钩子：`guess what this cost me.`
12. **F12 盗梦预告片 · The Lava Lamp Job**〔后〕——Ocean's Eleven 式劫案戏仿，30 张贴纸分配 heist 角色。金句 twist：`the lamp stole you.`

### 5.2 震撼（12）

1. **W1 贴纸雨 · Built by Gravity**〔后〕——30 张贴纸坠落即自动吸附入位，落地音阶化（30 张=完整琶音）。乐高广告式自动装配。钩子：`30 stickers. zero hands.`
2. **W2 三层嵌套变焦 · This Is a Sticker. Keep Watching.**〔后〕——瞳孔→贴纸→房间→A4 纸→真实书桌→城市连续 zoom out，反向急冲回瞳孔闭环。尺度奇观=产品灵魂一句话。
3. **W3 纸会站起来 · This Page Is About to Stand Up**〔拍/后〕——print sheet 沿折线折起成 3D 房间盒，贴纸从纸面剥落飞入。pop-up 魔法外化核心卖点。
4. **W4 集体转头 · They're About to Hear You**〔后〕——30 张贴纸同一帧 yaw 同步转头，恐怖片语法×萌物，静音一拍制造生理瞬间。**账号级视觉签名候选**。
5. **W5 会呼吸的房间 · The Room That Breathes**〔后〕——dolly zoom 全程透视畸变，最后「钻到纸背」揭示是打印纸。钩子：`this room is breathing.`
6. **W6 子弹时间 · Caught Mid-Place**〔后〕——贴纸脱手瞬间冻结，360° 环绕等距盒，背面拍到「片场」（线框+参考线悬浮）。
7. **W7 五房街区 · This Is One Room**〔批〕——房间→五主题街区（150 贴纸渐次点灯）→其实是一张巨大 print sheet→收进你的屏幕。三级尺度反转。
8. **W8 时间倒流 · I May Have Overdone It**〔录/后〕——贴纸过载爆炸→倒流回完美→倒流成空盒→2 倍速重演。倒放音轨是记忆点。
9. **W9 巨人之手 · Today, a God Visits**〔拍/后〕——盒内仰拍巨手放置家具，巨物压迫×萌物对冲。金句：`to them, it's a room. to you, it's Tuesday.`
10. **W10 五重人生 · Same Room, Five Lives**〔录/批〕——同一布局每 2s repaint 换风格皮肤，藏一只「换物种」彩蛋。钩子：`one room. five vibes. zero dollars.`
11. **W11 完美的边缘 · This Edge Cost $0**〔拍〕——极限微距：虚线边缘像素、墨水渗入纸纤维、剪刀沿裁切线分离。双流量密码（解压×省钱）。
12. **W12 全装速通 · Sticker Room Speedrun (any%)**〔录〕——计时器+split+PB 弹窗+undo 神速救回。晒 PB 是天然 UGC 引擎。

### 5.3 治愈（12）

1. **治愈1 从屏幕到书架 · Screen to Shelf**〔拍〕——38s 完整闭环：剪下第一刀→闪回编辑器→慢剪堆叠→贴纸立成 diorama→推上书架台灯点亮→屏幕实物分屏。**旗舰概念**。钩子：`I made this sticker on my phone.`
2. **治愈2 最后一张，灯灭 · Last Piece, Lights Off**〔录〕——指尖悬最后一张→吸附→拉远→入夜只余炉火。`goodnight, little room.` 睡前时段投放。
3. **治愈3 54 个空位 · 54 Empty Slots**〔录〕——restock 音阶化：每张吸附声升半音，18+18+18 逐墙推进。钩子：`restocking my tiny cabin — 54 slots`。
4. **治愈4 雨夜，陪它盖房子 · Rainy Night Build**〔拍/录〕——10:47pm 雨夜双层画面，慢节奏摆 6-8 张，静态 8 秒收尾。lofi girl 式陪伴格式。钩子：`10:47pm. raining. can't sleep.`
5. **治愈5 把歪的全部摆正 · Straightening Everything**〔录〕——所有贴纸歪着，逐件 ±15° 步进回正。3am 内耗自嘲入口。`okay. now I can think.`
6. **治愈6 嗒、嗒、嗒 · Tap. Tap. Tap.**〔录〕——吸附声做打击乐混音（kick/snare 分层），mukbang 节奏组，音乐=贴纸声本身。
7. **治愈7 哄兔子睡觉 · Putting the Bunny to Bed**〔录〕——yaw 三步转向床头像帮它躺好，八音盒+上发条声。拟人照料触发养育本能。
8. **治愈8 雪落姜饼屋 · Snow Falls on Gingerbread**〔拍/后〕——边下雪边布置，冷暖对撞（雪冷蓝×炉火暖橙）。季节限定。
9. **治愈9 一束花的时间 · In the Time of One Bouquet**〔录〕——build-a-bouquet 语法平移：先高后低、先主后次，结尾缎带把房间「系」起。
10. **治愈10 通勤最后五分钟 · The Last Five Minutes of My Commute**〔拍〕——地铁上拇指拖拽，吸附稳稳落位，最后一张与列车减速同步。`arrived. so did the room.`
11. **治愈11 心跳摆满 · Furnish to a Heartbeat**〔后〕——每次心跳一亮多一张，60→90bpm 渐速再归平静。生理节律同步锁定。
12. **治愈12 剪 · Scissors Only**〔拍〕——纯剪刀 ASMR 零解说，第一张真实速度后加速，结尾钩子：`tomorrow they go into the cabin.`（连载）

### 5.4 美感（12）

1. **美感1 同一房间的一天 · One Room, One Day**〔后〕——6:12am→正午→黄昏→夜的色温推移，影子沿三面转动，叠化回清晨无缝循环。loopable 旗舰。
2. **美感2 全绿 · Going Monochrome: Green**〔录〕——单色系浅→中→深梯度落位，房间嵌在同色背景像色卡一格。天然系列化（全蓝/全陶土）。
3. **美感3 小屋遇上霓虹 · Cottagecore × Neon**〔后〕——分屏镜像摆件→中缝渗色→全屏互切。`which one would you live in?` 评论分裂器。
4. **美感4 微缩美术馆 · The Miniature Wing**〔后〕——museum spotlight+展签文案（`Warm Cabin, 2026. mixed media (30 stickers).`），结尾揭示展厅=五套主题一排。玩物升格。
5. **美感5 翻页配色师 · The Colorist's Flip Deck**〔拍/录〕——实体色卡翻页决定配色，撤下用倒放呈现。评论区点色。
6. **美感6 镜像施工 · Symmetry, Then Soul**〔录〕——对称段节拍器点击，破格瞬间音乐才第一次进入。完成-破格双峰值。
7. **美感7 三件就够 · Three Is Enough**〔录〕——留白 70%，三件成三角构图。信息过载 feed 里的减法异类。`#threeisenough` UGC。
8. **美感8 从纸面到立体 · Flat Lay, Standing Room**〔拍/后〕——30 张贴纸色相环 flat lay→一镜转场旋转成立体房间盒。技术奇观 hook。
9. **美感9 冬与夏之间 · Between Winter and Summer**〔拍/后〕——diptych 双季节同步摆件，绕盒一周季节互换，双声道硬分离（耳机党彩蛋）。
10. **美感10 画廊夜场 · Gallery at Night**〔后〕——Ken Burns+三层视差，默片级克制，深夜时段收藏型内容。
11. **美感11 一排小世界 · A Row of Little Worlds**〔后〕——走廊+五扇门五种色温声景，与五套主题结构严丝合缝。`which door do you open first?`
12. **美感12 圣诞倒计时 24 格 · 24 Doors of Gingerbread**〔录/后〕——每日一贴纸 advent 连载，Day 24 星星升顶灯串齐亮。**12 月流量窗口**，`see you next year — or start yours today.`

---

## 6. 综合推荐：TOP 12 与账号级架构

### 6.1 TOP 12（按「视频好不好」综合排序：产品独特性×平台验证×系列潜力）

| 排名 | 概念 | 方向 | 一句话理由 | 制作路线 |
|---|---|---|---|---|
| 1 | 治愈1 Screen to Shelf | 治愈 | 全赛道空白的闭环叙事，账号定位的定海神针 | 实拍一次，可拆 3-4 条 |
| 2 | F1 评论区点单机 | 好玩 | 唯一无限连载引擎，评论区=游戏服务器，冷启动最强 | 录屏+剪辑 |
| 3 | W4 集体转头 | 震撼 | 产品独有 yaw 的极限演出，可复用为账号视觉签名 | 录屏+后期（拍一次多次复用） |
| 4 | 治愈3 54 Empty Slots | 治愈 | 音阶化 restock，loop rate 杠杆最大，纯录屏零成本 | 录屏 |
| 5 | W1 贴纸雨 | 震撼 | 乐高广告验证的自动装配+音阶彩蛋 | 后期合成 |
| 6 | 美感12 Advent 倒计时 | 美感 | 12 月窗口紧迫（Gingerbread+Nativity 现成），每日回访结构 | 录屏批量化 |
| 7 | F2 恐龙砸场 | 好玩 | 灾难+救回双高潮，50 层 undo 是真实卖点 | 录屏 |
| 8 | 美感1 One Room, One Day | 美感 | 无缝循环吃算法时长红利，品牌美学定调 | 后期调色 |
| 9 | F11 价格竞猜 $0 | 好玩 | 转化特化：直连 bio 的点击率弹 | 实拍（与 #1 共用物料） |
| 10 | W10 五重人生 | 震撼 | 一条视频展示 5 套主题资产广度 | 录屏快切/批量 |
| 11 | 治愈4 Rainy Night Build | 治愈 | lofi 陪伴格式，收藏当白噪音，长尾最稳 | 实拍+录屏 |
| 12 | W3 纸会站起来 | 震撼 | pop-up 魔法外化 print 卖点，实拍一次喂 4 条 | 实拍+后期 |

落选说明（并非不好，而是优先级）：F8 找茬是完播机器但独立 IP 感弱，适合做穿插；W2 嵌套变焦与 W6 子弹时间制作成本最重，放在账号起势后；治愈2/5/6 是标准循环条库存，随时可量产填充日历。

### 6.2 账号级架构建议

- **定位句**：`Don't buy stickers. Make them.` —— 反 haul 情绪 + romanticize-your-life 美学 + 免机器痛点，三线合一。
- **视觉签名三件套**（每条视频至少出现一个）：yaw 集体转头 / 落件「啵」声 / 吸附参考线亮起。
- **系列骨架**：1 个永动引擎（F1 点单机）+ 2 个治愈支柱（54 slots、Rainy Night）+ 1 个旗舰闭环（Screen to Shelf）+ 1 个季节限定（Advent，11 月底开跑）。特别篇（震撼类）每周插一期。
- **节奏**：主力 21–34s；每周穿插 1–2 条 7–15s 无缝循环条（治愈2/5/6 类库存）；收藏型内容（5 套主题一览、打印参数教程）走 carousel。
- **SEO 关键词族**（口播+字幕+标题+标签四位置统一）：`how to make stickers` / `DIY die-cut stickers` / `stickers for journaling` / `print then cut without cricut` / `sticker printing at home`。
- **转化链路**：评论区话术（投票/点单/竞猜）→ bio link → /templates 或 gallery remix 直开编辑器。⚠️ 注意：「free, no sign-up」话术需先与站点实际行为核对——site-audit（docs/site-audit-7pages-2026-11-13.md）曾发现 /pricing 存在 "no account" 虚假宣称 P0，视频 CTA 不得重蹈。

### 6.3 物料复用经济

一次实拍（打印→剪→组装 diorama→桌面摆拍）可同时喂饱：治愈1、治愈12、F9 打包、F11 竞猜、W3 纸站起、W11 边缘——**一个拍摄日≈6 条视频的实体素材**。数字侧用 reexport-works.mjs + applyProject 批量出 5 套主题的全套成品图，供变装/街区/找茬/画廊类概念使用。

---

## 7. 短板与补足清单

| 缺口 | 影响 | 补足方式 |
|---|---|---|
| 场景无相机/光影/粒子动画 | TOP 12 中 5 个概念需后期 | 静帧序列+AE/CapCut 运镜；或先录真实操作再补氛围层 |
| 音效只有落件「啵」 | ASMR 层缺失 | 实拍收音（打印/剪刀/撕膜）+音效库 |
| gallery 成品仅 2 件 | 「作品海」类概念（画廊/街区）单薄 | reexport-works 管线批量生成 20+ 成品入库 |
| 话术合规 | "no sign-up" 若与实际不符=虚假宣称 | 上线前核对注册墙实际行为 |

---

## 8. 二轮修订：全自动生产约束（2026-11-13 补）

> 约束升级：视频必须**全自动批量产出**——无人工拍摄、无人工剪辑/后期。本节推翻 §6 中依赖实拍与人手的部分，两轮 agent 核查支撑（代码可行性核查 + 媒体栈调研）。

### 8.1 管线可行性裁决：完全可行，且有一条零改码路径

- **渲染栈天生适合逐帧驱动**：`loadScene → runPipeline → drawFrame` 是确定性纯函数管线（`run.ts:17-18` 明文承诺「无随机源、无时钟、两次调用逐位一致」）；`drawFrame` 零 rAF/定时器/时钟依赖，同步即时重绘——`__lsRenderCount` 同步自增，evaluate 返回时像素已落。
- **离屏任意分辨率渲染是一等公民**：`full.png`（export.ts:249）与 `captureThumb`（main.ts:1076-1103）已证明「自选尺寸离屏 canvas + 干净 extras + 自定 view + drawFrame」这条路。1080×1920≈2.07M px 远低于 16.7M px 面积上限。
- **逐帧驱动必须走「模块直驱」，不能用 applyProject**：后者每调一次清空全部贴图缓存（initSprites 重入语义），会闪色块。直驱链：改 scene JSON → `loadScene` → `deriveFaces` → `runPipeline` → `drawFrame`（export.ts:243-247 已有「无编辑器实例跑一帧」的现成调用）。**编辑器零改码**。
- **9:16 合成**：B 画布 fillRect 底色 + 居中 drawImage（~20 行，captureThumb 同构）；full.png 透明底正好把底色决定权交给合成层。ffmpeg pad 滤镜作备选。
- **音效可离线合成**：OfflineAudioContext 无用户手势要求；参数化「啵」ladder 需新写合成函数（现有 playStickerPop 参数写死；噪声换 seeded LCG 保确定性）。

**新建组件清单**（合计 ~400 行，编辑器零侵入）：

| 组件 | 行数 | 说明 |
|---|---|---|
| headless 帧驱动脚本 | 150-250 | 复用 reexport-works.mjs 基建（vite + playwright-core + 本机 Chromium） |
| 9:16 合成器 | ~20 | 页面内 B 画布 |
| 确定性纹理门 | ~30 | awaitSprites + roomShellReady + assertSceneTexturesLoaded + 等 aspectPx 校正尾落定 |
| 参数化音效合成 | ~60 | OfflineAudioContext pop（freq/duration/gain 入参）→ WAV encode |
| ffmpeg 组装 + ASS 字幕 | ~80 | 帧序列 + 音轨 + karaoke 字幕 |
| （可选）EditorApi.applyFrame | 40-60 | 仅当需要与屏幕交互管线共享状态时 |

**吞吐**：30s@15fps≈450 帧≈1-2 分钟/条（1080×1920 PNG 传输 50-150ms/帧）；逐帧动画 12-15fps 足够，支持夜间批量（日产 5-10 条无压力）。

### 8.2 概念重分级

- **产线 A：纯 harness 全自动（≈$0/条，可量产 15+ 个概念）**：54 slots 音阶 restock、贴纸雨（JS 物理模拟）、集体转头（yaw 插值）、砸场+undo（散场+倒放）、Last Piece Lights Off（压暗层）、摆正 Straightening、Tap 三连、时间倒流、速通 Speedrun、找茬、全绿 Monochrome、五重人生（applyProject 镜头间换主题）、This or That、画廊 Ken Burns、One Room One Day（时序调色版）、雪/雨粒子叠层、advent 倒计时。
- **产线 B：harness + 图生视频微动增强（≈$1/条）**：真实的炉火闪烁/光影推移/植物轻摇——i2v 只处理「氛围微动」5s 镜头，主体运动仍由引擎逐帧出。
- **出局（全自动线）**：物理闭环系列（Screen to Shelf、Scissors Only、F9 打包、F11 竞猜、W3 纸站起来、W9 巨人之手——需真人手/打印机）与 3D 运镜类（W6 子弹时间 orbit、W5 dolly zoom——等距几何不支持透视变化）。
- **闭环叙事的全自动替代**：「数字导出开箱」——导出坞 ZIP 内容逐张翻（full.png / sticker_sheet / die-cut 刀线稿 / print PDF 页）全部程序化渲染产出，是物理 unboxing 的等价物；W11「完美的边缘」存活为数字微距版（导出 PNG 虚线边缘极限 zoom）。**决策点：物理实拍是否保留为「季度特辑」的人工例外（一条拍摄日喂 6 条），还是彻底放弃实体证据链——待拍板。**

### 8.3 修订版 TOP10（全自动线）

| 排名 | 概念 | 产线 | 说明 |
|---|---|---|---|
| 1 | 治愈3 54 Empty Slots | A | 音阶 restock，loop 王者，纯引擎逐帧 |
| 2 | W1 贴纸雨 | A | 物理模拟+落地琶音彩蛋 |
| 3 | W4 集体转头 | A | 账号级签名镜头，yaw 插值一次出 |
| 4 | 治愈2 Last Piece, Lights Off | A | 完成瞬间+入夜压暗，睡前时段 |
| 5 | F2 砸场 + Ctrl+Z | A | 50 层 undo 卖点具象化，倒放救回 |
| 6 | W10 五重人生 | A | 5 主题变装（镜头间 applyProject，合法用法） |
| 7 | 美感1 One Room, One Day | A/B | 调色版全自动；i2v 版光影更真 |
| 8 | W12 速通 any% | A | 晒 PB 的 UGC 引擎 |
| 9 | 美感12 Advent 倒计时 | A 主体 | 日更 harness，12 月窗口 |
| 10 | F1 评论区点单机 | A | 渲染全自动；评论区编号人工贴入是唯一人工步 |

### 8.4 媒体栈选型与单条成本

| 层 | 推荐 | 备选 | 单条成本 |
|---|---|---|---|
| 图生视频微动 | PixVerse（2D 扁平插画风格保持最佳） | Kling 3.0（运动质量最高，需 style-lock prompt） | $0.2-0.5/5s，重生成预算 1.3x |
| TTS 口播 | gpt-4o-mini-tts | ElevenLabs（自然度天花板，贵 4-10x） | $0.004/条；多数概念文字驱动可不用 |
| BGM | Pixabay（免费商用） | Epidemic Sound $16.99/mo（覆盖 TikTok 变现+safelisting） | $0 |
| 字幕 | ffmpeg + ASS karaoke（libass） | 动效标题直接画进帧（引擎逐帧出图，不受 ASS 表达力限制） | $0 |
| 渲染编排 | 自研 harness（不引入 Remotion/Shotstack——已有等价覆盖，引入=重写） | — | ~$0 |
| 发布 | TikTok Content Posting API 草稿模式先行，过 audit 后 direct post | — | $0 |

- **合规注意**：商业账号 BGM 硬约束 = Commercial Music Library；Suno 授权链不干净（2026-07 德国法院侵权裁定+UMG 诉讼未决）不推荐；AI 配音/生成内容需开 TikTok「AI-generated content」披露开关。
- **成本汇总**：A 线 ≈$0.005/条（月产 60 条 ≈$0.3）；B 线 ≈$1.0-1.65/条（月产 60 条 $60-100）。**B 线成本主导全在 i2v——选型杠杆是一次通过率（风格漂移重试），建议 PixVerse vs Kling 各 $15 额度对同组静帧 A/B。**

### 8.5 执行顺序建议

1. 建 harness 最小闭环（帧驱动+9:16 合成+ffmpeg，~300 行）→ 用「54 Empty Slots」出第一条样片验证吞吐与确定性
2. 参数化音效 ladder + ASS 字幕 → A 线 3-5 个概念投产，形成日更库存
3. i2v A/B 测试（PixVerse vs Kling，同组场景静帧）→ 决定 B 线是否开
4. TikTok Content Posting API 草稿模式接通（并行提交 audit）
5. 拍板：物理实拍保留为季度特辑人工例外，还是彻底数字线

---

## 附录：关键来源（节选）

平台规律：teleprompter.com/blog/tiktok-3-second-rule · darkroomagency.com/observatory/how-tiktok-algorithm-works-in-2026 · sproutsocial.com/insights/tiktok-seo · tokportal.com/learn/tiktok-carousel-posts-complete-guide-to-photo-mode · ads.tiktok.com/business/en-US/blog/tiktok-short-video-best-practice · tiktok.com/discover/sticker-peeling-close-up · tiktok.com/tag/packingorders · psychology/wired.com oddly-satisfying 系列文
赛道扫描：tiktok.com/tag/stickerbusiness · colormecrafty.net/print-then-cut-stickers-cricut · reddit.com/r/cricut（校准痛点帖）· reddit.com/r/Pinterest（Shuffles 替代帖）· cbc.ca/arts（junk journal 入主流）· midwestdesignmag.com（2026 cottagecore 预测）· Etsy Toca Boca 纸玩偶屋 PDF 市场
