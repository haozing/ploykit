# 三主题模板美术设计与提示词分析（2026-11-09）

> ## ⚠️ 已冻结（2026-11-24）
>
> **本文的生成流程自 2026-11-24 起冻结，不再作为新素材生产的施工依据。**
> 新流程见 `docs/plan-sticker-asset-pipeline-2026-11-24.md`（A1 白模 → A2 风格底图 → A3 满摆场景 → B0 盘点 → B1 宫格 → C 切件 → D 图生 3D → E 渲染/拼图 → F 风格化 → G 资产库），工装与产物在 `tmp/pipeline-v2/`。
> 两套流程**不要混用**：S 步编号（S0/S2/S1/S3/D0）只属于本文；新流程一律用 A–G。
>
> | 本文内容 | 状态 |
> |---|---|
> | §1.2 生成流程分幕（S0 → S2 → S1 → S3 宫格 → D0） | **冻结**。只描述现有线上代码的行为，不代表新素材该这么做 |
> | §2 裁决 1–4（风格源/主题背景/人物政策/v1 演练） | 几何与提示词纪律部分仍有效；**流程部分冻结** |
> | §3 三主题 30 件清单、§4 人工演练执行顺序 | 历史记录。清单本身仍可作为物品描述词库参考 |
> | §5.4 流程与预算、§5.5 VLM 分级路由（1/2/4/6 宫格） | **冻结**。新流程 B1 固定 6 件/张，不做 VLM 分级路由。**但 §5.5 的起因——“人物/脸在 1/6 格必糊”——是实测教训，新流程尚未处理**（见新流程文档 §6 R12） |
> | §5.0 运行时依赖审计、§5.1 现状缺口、§5.2 prompt 措辞归属 | 历史记录 |
> | **§5.3 ThemePack 字段表** | **仍有效**，新流程产物最终仍装配成同一结构 |
> | **§5.6 用户自定义主题流** | **现行线上功能，不在冻结范围**（生产代码在跑） |
> | §5.7 包烘焙步骤 | **部分沿用**：alpha 清理、槽位映射、落 `pack/` 仍有效；但其中第 1 步“切件”走的是旧 `CutSheet` 分级路由，新流程改由 C/F2 完成 |
> | §6 开放问题、§7 下一步 | 已过时，以新流程文档为准 |
> | 裁决 5（存储边界） | 已被 `docs/adr-themes-db-2026-11-10.md` 取代 |
>
> **仍然有效、新流程沿用的三条**：几何不变量（七点透视、`room_shell_B` 白模壳、k=0.53 机位）；ThemePack schema（§5.3）；提示词纪律（贴纸文字层零调色板、风格由参考图承载、构造类风格会改比例）。
>
> **代码引用说明**：`internal/sticker`、`internal/pipeline`、`internal/theme` 仍按本文的 S 步流程运行，注释里的章节引用继续有效。这是**冻结**不是**废弃**——不改线上行为，只是不再往这条流程上加新东西。

> 5-agent 分析组产出合成（管线考古 / Nativity / Gingerbread / Dinosaur / 自动化架构）。
> 性质：**分析文档**——是下一阶段（生成执行）的施工依据，不是实现记录。
> 决策标记：✅ 已裁决 / ⏳ 待裁决（附建议）。
> SEO 数据基线：nativity sticker scene 140/月·KD 9；gingerbread house / dinosaur / christmas sticker scenes 各 20/月·KD≈0（docs/seo-sticker-maker-vs-3d-sticker-maker-2026-11-07.md §6.3 + 2026-11-09 Semrush 导出）。
> 2026-11-10 注记：裁决 5（存储边界）已被 docs/adr-themes-db-2026-11-10.md 取代——模板结构真源迁 DB；本文其余裁决（几何不变量/风格源/提示词纪律）不受影响。

## 0. 一页结论

- 管线执行侧（宫格生成/抠图/重roll/断点）已全自动；**主题内容生产侧（壳/背景/items）本次以人工演练固化流程**——核心产出是 ThemePack schema（§5）。
- **流程模型（v1.1 校准）**：七点透视线框 + 白模壳/白模角度裁切图 = 跨主题不变量（只管角度与平面，刻意无材质）；**每主题自动生成的背景图 = 唯一风格源**；物品宫格 = [白模角度图（形状源）, 主题背景图（风格源）] 双参考 i2i。七点坐标全主题继承同一组，逐主题标注无必要。默认尾巴（"warm brown and cream palette"）属于经典路径（无风格参考场景）的既有正确语境，与新主题流程无关；✅ 规则：贴纸提示词一律 Styled 尾、文字层零调色板（prompt.go:27-29 实测教训），调色由背景图承载。
- **壳的生成**：✅ 三主题统一 repaint room_shell_B 白膜壳（继承七点几何/开口/挂点，零重标定）；repaint 契约=只换颜色材质、结构不动。Nativity 的"山墙开口"设计已适配为"拱窗 repaint 成星空+伯利恒之星"。
- **人物政策（Nativity）**：✅ 路 C（人物入包+克制处理），前置 spike 闸门：先测一条 baby Jesus 单件 prompt（质量+模型内容过滤双验证，成本几毛钱），不过关切换已备好的路 B 清单（换 3 条描述词）。
- 成本预算：每主题 ≤18 次生图调用、≈$1-2、35-70 分钟（§5.4）。

## 1. 管线现状（蒸馏自 A1，行号证据见 agent 原报告）

### 1.1 资产解剖（一个模板 = 什么）

```
assets/templates/<id>/
├── template.json          # 5 sheets × 6 items = 30（3×2 宫格×5 张）；faces 三面校验用
├── project.template.json  # 编辑器 ProjectDoc 母版：壳图 crop + 七点透视几何（缺一拒注册）
├── shell.png              # 成品房壳 4:3（编辑器背景+预览+LCP）
├── shell_white.png        # 白膜壳（S0 repaint 的 i2i 底图；S2 的形状来源）
├── og.jpg                 # 分享卡
└── refs/                  # 白膜角度基准裁切（非 style 前缀）+ 验收成品贴纸（style_ 前缀）
```

### 1.2 生成流程分幕（styled 任务）

POST /api/v1/generations → worker 认领（15m 租约）→ **S0** 风格壳（白膜壳 repaint，宽松验收 4:3±5%，失败回退原壳）→ **S2** 风格样本（白膜物件 × 风格壳双参考，1:1 透明）→ **S1** LLM 规划（brief→30 件 desc_en，DeepSeek，失败回退静态清单）→ **S3 主链** 5 张宫格并行（BuildSheetPromptStyled + 朝向注入；抠图 CutSheet 件数校验→重roll→salvage）→ **单件补采**（缺槽逐件）→ **D0** 识图命名 → 汇编 ProjectDoc → 终态。断点续跑四层防重复计费。

### 1.3 跨主题不变量 vs 主题变量

| 不变量（管线写死，主题不碰） | 主题变量 |
|---|---|
| 五朝向词表+OrientationDesc（prompt.go:63-80） | items[] 描述词库（英文，材质+主体+with 细节） |
| 宫格 head/layout 措辞、3×2 结构 | 每张 sheets 的 refs（白膜裁切 + 风格贴纸） |
| Styled 尾巴结构（锚风格参考图） | shell.png / shell_white.png（v1=repaint 产物） |
| class 四词表、S0/S2/S1/D0 系统提示词 | 七点几何（v1 继承 room_shell_B） |
| 熔断预算公式、dedupeKey 断点语义 | 主题 brief / 调色板 / 材质词 / 模板名（SEO 词位） |

### 1.4 实测教训全集（写提示词前必读）

1. **负面词正向化**（prompt.go:4-7）："no touching" 类会被画出来 → 全部正面措辞；唯一例外 "no background, no shadow, no text" 是实测配方原文。
2. **文字调色板压参考图**（prompt.go:27-29 实测）：写死调色会在文字层压过风格样本 → styled 路径的由来。
3. **flat 类禁 S2 剪影**（prompt.go:179-181）：平面件会被带偏成正俯视投影。
4. **alpha 上限 254**（alpha/alpha.go）：不透明基准 ≥250 勿判 ==255。
5. **参考图 >512KB 自动降采样且 PNG→JPEG 丢 alpha**（pipeline.go:194-200）：透明白膜参考的实际影响未实测，注意。
6. **双参考顺序即语义**：前者形状基准、后者风格源。
7. hiapi = `gpt-image-2.5-flare`（t2i/i2i 由是否给参考图决定，i2i 支持多参考图）；pace 6s 全局限流；单次调用成本"几毛钱"，单任务 $0.1-0.5。

## 2. 跨主题架构裁决

> **v1.1 修订（2026-11-09，产品方校准）**：原裁决 1 把默认尾巴的调色板定性为"串味雷"、并要求"每主题先产 style_*.png 成品贴纸作风格参考"——**修正**。正确的流程模型：**七点透视线框 + 白模壳/白模角度裁切图 = 跨主题不变量**（只管角度与平面归属，白模刻意无材质所以不携带调色）；**每主题自动生成的背景图 = 唯一风格源**（调色/材质/画风）；**物品宫格 = [白模角度图（形状源）, 主题背景图（风格源）] 双参考 i2i 生成**。因此：① 新主题流程第一步就是生成自己的主题背景，styled 尾巴（调色锚定参考图）是该流程的默认形态而非"决策"；② 不需要预先生产 style_*.png 成品贴纸作风格参考——背景图直接承担；③ 默认尾巴（"warm brown and cream"）只属于经典路径（无风格参考场景）的既有正确语境，与新主题无关。仍然成立的纪律（缩小范围）：prompt.go:27-29 实测教训 = 贴纸提示词文字层不写调色板（调色由背景图承载）；主题背景自身的 t2i prompt 里写调色板是正确的（该步骤无参考图可锚）。原 fallback 文字尾巴降级归档为历史参考。S2'（白膜物件×主题壳→中间风格样本）步骤改为**可选 A/B**：默认直接用主题背景作第二参考（更简），效果不稳再启用中间样本。

### ✅ 裁决 1（v1.1 修订）：风格来源 = 主题背景图；贴纸提示词一律 Styled 尾、文字层零调色板
物品宫格与单件的参考组 = [白模角度裁切图, 主题背景图]；提示词用 `SheetTailStyled`/`PromptTailStyled` 原文（"exactly matching the style reference image"）。调色板只允许出现在**主题背景自己的生成 prompt** 里。fallback 文字尾巴（§3.1/3.2/3.3 各自备档）仅当背景生成失败且来不及重生成时经显式批准使用。

### ✅ 裁决 2（v1.2 修订）：主题背景 = t2i 直接生成；prompt = 固定结构槽 + 主题风格槽；七点全主题继承零标注
主题背景**不走 repaint**，直接 t2i 生成：提示词 = **固定结构段（跨主题逐字不变）** + **主题风格段（每主题唯一）**。结构段把房间钉在与 room_shell_B 同构的角盒上（两面墙+地板、无顶、左墙小窗+拱窗、等轴测视角），因此**同一组七点坐标全主题继承，逐主题标注无必要**；贴纸吸附的是线框平面而非像素，背景美术的轻微出入在容差内。白膜壳/白模角度裁切图的角色不变：只作**物品生成的形状/角度参考**（S2/宫格双参考的第一参考），与背景生成解耦。
**固定结构段（跨主题共用，逐字）**：
```
An open isometric room corner with two bare walls meeting at a corner and a wooden plank floor, with no ceiling and no windows or openings, shown in a flat isometric 3/4 view from above at 45 degrees. Cozy hand-drawn storybook illustration style, thick dark outlines, plain cream background around the room, walls and floor left completely clear and bare as an empty stage ready for stickers.
```
**结构 = 裸墙角盒，零窗零开口**（v1.3 修正，2026-11-09）：窗——含拱窗——全部属于 **wall_decor 贴纸**（用户可贴、可换位）。room_shell_B 壳图里的拱窗/小方窗是 v1 人工资产的遗留做法，新主题不效仿：主题氛围里的"窗外景"（星空/雪景/丛林）由主题化的窗贴纸承载（见 §3 各主题 wall_decor 清单）。
**主题风格段**（每主题唯一，接在结构段之前/后，v1.3 去窗化）：Nativity = 木质马厩棚架墙 + 夯土干草地（裸墙无窗；夜空与伯利恒之星走 wall_decor 贴纸）；Gingerbread = 姜饼砖墙糖霜勾缝 + 华夫饼干地板糖粉积雪（裸墙无窗；糖果窗走 wall_decor 贴纸）；Dino = 鼠尾草绿墙 + 上带 low-contrast 恐龙壁画 + 左墙脚印小径（裸墙无窗；fern 窗景走 wall_decor 贴纸）。完整拼接稿见 §3 各主题（原 repaint 稿的结构短语改挂本结构段）。
七点的唯一存在意义：编辑器投影平面 + 注册校验（projectdoc 拒收空缺）——继承即满足，无生产成本。

### ✅ 裁决 3：Nativity 人物政策 = 路 C（人物入包 + 克制处理）
- 依据：品类 SKU 全含 Holy Family（Etsy/Oriental Trading 实证），无人物=背景板；绘本厚墨线是 AI 人物容错最高的画风；风险缓解路径齐备。
- **Spike 闸门（第一笔生成执行）**：单测一条 baby-in-manger 单件 prompt（BuildSinglePromptStyled 语法），同时验证 ① 生成质量（手/脸/襁褓）② hiapi 模型侧宗教内容过滤行为。**不过关 → 切换路 B 清单**（换 3 条描述词：牧童→面包篮/干草捆/空 manger，30 分钟改完）。
- **✅ Spike 结果（2026-11-09 实测，tmp/spike_nativity.mjs，i2i + style_center.png 风格参考）**：**3/3 全过，闸门关闭**。baby Jesus（襁褓安睡+柔和光晕+手部被襁褓消解，2109KB）/ Mary（合掌姿势手部零穿帮，1856KB）/ Joseph（扶杖手简化圆润零穿帮，1410KB）——**模型对宗教人物 prompt 零拦截**；三张全部符合红线清单（庄重不滑稽/无十字架/襁褓安睡/软光环）；风格与 style_center.png DNA（厚墨线暖调）同族。生成条件贴近 Sheet4 单件通道（1:1 transparent + 单参考）。工程附注：undici/fetch 直连复现了通道挂死病灶（curl.go:3-6 同款），curl 子进程 + ×6 重试解决——**临时脚本也必须走 curl 通道**。
- 红线验收清单（量产时逐条过）：人物不滑稽化；无十字架/受难元素（选词层回避，不写负面词）；婴儿=襁褓安睡；光环=柔和光晕非实体圆盘；人物件走单件通道多 roll 选优。
- spike 留档：tmp/shots/spike-nativity-{baby-jesus,mary,joseph}.png（此三张可直接作 Sheet4 单件通道的 style/角色锚参考候选）。

### ✅ 裁决 4：v1 = 人工演练（提示词稿直出），v1.5 = ThemePack runner 固化
三主题先用 §3 的提示词稿在生成通道手工产出（每步人审），把"什么有效"练出来；然后 A5 的 ThemePack schema + cmd/themegen runner 把有效路径固化。**不先用 schema 硬跑**——schema 的字段设计要吃掉演练的教训，顺序不能反。

### ✅ 裁决 5：存储边界——文件 = 公共模板，数据库 = 用户私有主题
- **公共模板走 assets 文件**，四条理由：① 模板是文件束（壳图/白膜/refs/og 全是 PNG）的清单，JSON 跟资产走才内聚；② 双消费方（Go 注册表读盘 main.go:1305 + 浏览器 sync-templates 静态伺服）一条文件链路全通，进库需为浏览器另开公开只读 API；③ **构建期预渲染不依赖数据库**（2026-11-09 实测：Postgres 未启动时全链 build + 14 页 prerender 正常，模板来自文件注册表）——进库会把 make build 绑死在活库上；④ git 对低频内容运营动作 = PR 审查/diff/回滚，且 Registry.Reload() 热更钩子（templates.go:283-288）已支持文件方案不重启上架。
- **用户自定义主题进 DB**（终局场景无争议）：per-user 资产带 workspace 归属/配额/审批/生命周期，现有链路已这么存（generations/generation_sheets/generation_stickers 三表 + gen/{taskId}/ 对象存储）。
- **汇合点**：用户私有主题（库）→ 运营人审通过 → 晋升为 assets/theme_packs/ 文件 + PR → Registry.Reload 生效。公共=文件（部署资产），私有=库（用户资产），交界仅一个晋升动作。

## 3. 三主题设计（施工稿）

> 每主题：特色定位 → 调色板 → 背景生成 prompt → 30 件清单 → 提示词稿 → SEO 逐字稿 → 风险。30 件清单与提示词为**可直接执行**的完整稿。
> **v1.2 格式注记**：三主题的背景 prompt 以下仍以 repaint 形式保存（历史草稿），**执行时按裁决 2 转换为 t2i**：固定结构段（§2 逐字稿）+ 本主题风格段（从各 repaint 稿中提取材质/调色/母题描述，剔除 "Repaint this exact room... No new objects" 框架）。转换后主题风格段的约束力不变——结构由固定段钉住，风格段只管颜色材质母题。
> **v1.3 去窗化注记（2026-11-09）**：转换时同步执行——背景 prompt 剔除**全部窗/开口句**（裸墙角盒，见 §2 裁决 2 结构段）；窗景迁移为各主题 wall_decor 贴纸件（星空窗/糖果窗/fern 窗，清单已更新）。room_shell_B 壳图里烤死的拱窗/小方窗属 v1 遗留做法，不效仿。

### 3.1 Nativity Stable Sticker Scene

**特色锚**：木质马厩棚架 / manger / 伯利恒之星（长光芒，防五角星化）/ 牛+驴（以赛亚书传统）/ 绵羊 / 干草 / 油灯暖光 / 深夜蓝星空。情绪：**庄严温暖**（reverent warmth），不走卡通——人物"温和绘本"比例（3.5-4 头身、手部藏姿势：合掌/扶杖），动物允许略萌。
**调色板**：继承暖棕奶油 DNA；新增 deep midnight blue（星空）+ starlight gold（星光/灯火）两个点缀色。
**fallback 文字尾巴**（命名 SheetTailNativity，未批准不启用）：
```
cozy hand-drawn storybook illustration style, warm honey-brown wood, cream and golden straw palette with deep midnight blue and starlight gold accents, thick dark outlines, flat isometric 3/4 view from above at 45 degrees, each object fully visible in its own cell, no background, no shadow, no text
```
**shell repaint prompt**（repaint 契约内）：
```
Repaint this exact room as a humble wooden nativity stable interior: keep identical structure, camera view and dimensions, change only colors, materials and decorative finish. The walls become weathered vertical wooden planks framed by thick timber beams; both windows now open onto a deep midnight blue night sky scattered with tiny stars, and the arched window shows the bright Star of Bethlehem shining with long golden rays above the distant hills. The floor becomes tamped earth scattered with soft golden straw. Warm honey-brown wood, cream and golden straw tones with deep midnight blue and starlight gold accents, cozy hand-drawn storybook illustration style, thick dark outlines. No new objects.
```
**30 件清单**（路 C 主案；路 B 替换件见括注）：

| Sheet 1 wall_left_furniture (billboard/wall_left) | Sheet 2 wall_right_furniture (billboard/wall_right) |
|---|---|
| wooden hay rack filled with fresh straw | wooden work table with clay jugs |
| rustic water trough on wooden stand | antique wooden spinning wheel |
| wooden storage chest with metal bands | rustic cabinet with two woven doors |
| long wooden bench with plank seat（路B→stack of golden hay bales） | wooden barrel with wooden lid |
| wooden ladder with evenly spaced rungs | three-legged milking stool |
| neat stack of split firewood | three small gift chests with lids（Magi 三礼） |

| Sheet 3 wall_decor (wall_decor/wall_left) | Sheet 4 free_standing (billboard/center) |
|---|---|
| radiant Star of Bethlehem with long golden rays | young woman Mary kneeling in a blue robe with white veil, hands gently folded（路B→woven basket with bread loaves） |
| arched stable window opening onto a deep midnight blue night sky with tiny stars | bearded Joseph standing in a brown robe, one hand resting on a wooden staff（路B→stack of golden hay bales） |
| woven straw wreath with red ribbon | newborn baby Jesus lying in a wooden manger filled with fresh straw, swaddled snugly in a white cloth, sleeping peacefully（路B→empty wooden manger with neatly folded straw bed） |
| dried palm branch arrangement | fluffy white lamb sitting on small hay patch |
| clay oil lamp wall sconce with small flame | gray donkey standing with gentle eyes |
| hanging oil lantern with warm glow | brown ox standing with curved horns |

| Sheet 5 rug_floor (rug_floor/flat_top，全 S1 禁 S2) |
|---|
| bed of soft golden hay ／ round woven straw mat ／ fringed wool blanket lying flat ／ scattered straw patch with tiny star shapes ／ striped floor cloth in earth tones ／ round braided rug in muted blue and cream |

**提示词稿**（组装序 = items 清单 + SheetTailStyled 原文 + 排版段 + OrientationDesc + wall_decor 附加句 "Each object is drawn as hanging on the left wall."）——Sheet 3 wall_decor 完整逐字稿：
```
Create a sticker sheet containing 6 separate objects, in this order: radiant Star of Bethlehem with long golden rays, hanging oil lantern with warm glow, woven straw wreath with red ribbon, dried palm branch arrangement, clay oil lamp wall sconce with small flame, hanging bunch of dried herbs. cozy hand-drawn storybook illustration style, color palette, materials and line quality exactly matching the style reference image, thick dark outlines, flat isometric 3/4 view from above at 45 degrees, each object fully visible in its own cell, no background, no shadow, no text. Arrange the objects in a 3 by 2 grid reading left to right and top to bottom, evenly spaced with generous clear space around every object, each object fully separated from its neighbors and shown from the front, on a plain transparent background. Viewed from the front-right, showing its right side face and top face, with isometric 30 degree edge angles. Each object is drawn as hanging on the left wall.
```
单件示例（spike 用，即裁决 3 的测试 prompt）：
```
Create a single newborn baby Jesus lying in a wooden manger filled with fresh straw, swaddled snugly in a white cloth, sleeping peacefully sticker element, Viewed in a balanced three-quarter isometric view from above, showing its front face, one side face and the top face in equal measure, with isometric 30 degree edge angles., cozy hand-drawn storybook illustration style, color palette, materials and line quality exactly matching the style reference image, thick dark outlines, flat isometric 3/4 view from above at 45 degrees, single object centered, no background, no shadow, no text.
```
执行建议：Sheet 4（含 3 人物件）整张走单件通道（6 次 BuildSinglePromptStyled）逐件多 roll，不进宫格主链。
**SEO**：name=`Nativity Stable Sticker Scene`；title（58 字符）`Nativity Sticker Scene — Free Printable Christmas Template`；description（159）`Make a nativity sticker scene free online — 2.5D stable with 30 storybook stickers: manger, Star of Bethlehem, Holy Family, animals. Print at home, no sign-up.`；落地页含 "A Nativity Scene Without Popsicle Sticks" 截流节（≈900/月信息意图，语气温和不贬手工）。
**风险**：人脸/手（单件通道+藏手姿势+多roll）；模型内容过滤未知（spike 验证）；干草纹理厚墨线下易糊（S1+风格卡锚定）；manger+baby 复合件预留 3-roll。

### 3.2 Gingerbread House Sticker Scene

**特色锚（一眼姜饼符号，按优先级）**：P0 = piped royal icing 挤糖霜（scallop/dots/icicles）+ 烤姜饼干材质（matte 颗粒 vs glossy 糖霜对比）+ candy canes（拱门/手柄/椅腿）+ gumdrops（坐墩/门钮）+ peppermint swirl（地毯/挂钟）；P1 = 迷你姜饼人、糖霜雪、琥珀硬糖透光窗；P2 = pretzel（窗框杆/椅腿）、marshmallow、wafer 板材。
**调色板**：姜饼棕继承现有暖棕 DNA，材质语义替换（木纹→烤饼干颗粒、漆面→糖霜光泽）；糖霜白压深半档（#F2EFE6）保抠图分离度。**厚墨线 DNA 原样保留**。
**方向裁决**（A3）：内部糖果厨房（方向 A），非外壳 diorama——faces 槽位语义零改动；烟囱/屋顶瓦纹符号下沉为单件，preview 图可另配外壳 hero（⏳ 待裁视觉资产预算）。
**shell repaint prompt**：
```
Repaint this exact room as the interior of a gingerbread house: keep identical structure, camera view and dimensions, change only colors, materials and decorative finish. The walls become warm brown baked gingerbread bricks with white royal icing mortar lines and small piped icing icicles along the top edges. The left window is framed with pretzel rods with translucent amber hard candy panes looking onto a snowy winter village; the arched window is framed with candy canes with translucent peppermint panes showing a snowy forest. The floor becomes large square graham cracker tiles in warm caramel tones with fine white icing seams and a light dusting of powdered sugar snow gathered in the corners. Warm gingerbread brown and cream white palette with soft mint red and green candy accents, cozy hand-drawn storybook illustration style, thick dark outlines. No new objects.
```
**30 件清单**（全 30 条 + S2/S1 策略标注）：
- wall_left_furniture（S2 大件）：gingerbread brick oven with white icing mortar lines ／ tall gingerbread cupboard with candy cane handles ／ gingerbread bench with marshmallow cushion ／ wafer cookie wardrobe with piped icing trim ／ chocolate bar side cabinet with gumdrop knobs ／ round gumdrop stool with sugar dusted top
- wall_right_furniture（S2）：gingerbread writing desk with scalloped icing trim ／ low candy jar cupboard with round gumdrop knobs ／ waffle cookie nightstand with one drawer ／ pretzel rod chair with twisted armrests ／ shortbread pantry cupboard with piped icing edges ／ peppermint candy side table with candy stick legs
- wall_decor（S1 禁 S2）：candy cane framed oval mirror ／ gingerbread man wall plaque with icing bow ／ peppermint swirl wall clock ／ wreath of gumdrops and holly leaves ／ arched gingerbread window with peppermint candy panes and a snowy forest view ／ garland of gumdrops and candy dots
- free_standing：gingerbread man cookie with icing buttons and a smile ／ teapot with a candy cane handle ／ hot cocoa pot with marshmallows ／ glass jar filled with gumdrops ／ peppermint lollipop in a small pot ／ stack of frosted sugar cookies
- rug_floor（S1）：round peppermint swirl rug ／ braided licorice rope rug ／ chocolate bar patchwork rug ／ icing snow doormat with a piped border ／ wafer cookie checkered rug ／ round rug with a gumdrop dot pattern

**提示词纪律**：Tail 一字不改走 Styled 原文；材质词只住在逐件 item 描述（对比结构："rough baked gingerbread cookie body with glossy piped royal icing trim"）；**前提 = style refs 先行且逐张确认"matte 饼干 vs 亮糖霜"对比成立后才开宫格量产**（材质第一载体是参考图）。
单件示例（姜饼人）：
```
Create a single gingerbread man cookie sticker element with white icing buttons, an icing bow tie and a smiling face, Viewed in a balanced three-quarter isometric view from above, showing its front face, one side face and the top face in equal measure, with isometric 30 degree edge angles., cozy hand-drawn storybook illustration style, color palette, materials and line quality exactly matching the style reference image, thick dark outlines, flat isometric 3/4 view from above at 45 degrees, single object centered, no background, no shadow, no text.
```
**SEO**：name=`Gingerbread House Sticker Scene`（id: gingerbread_house）；title（55）`Gingerbread House Sticker Scene – Free Christmas Stickers`；description（150）`Build a cozy gingerbread house sticker scene online — free Christmas sticker scenes with a candy kitchen, gingerbread family and printable PDF export.`；落地页角度 = "decorate without the mess" 家庭活动 + 打印桥 refill。
**风险**：糖霜白×奶油底分离度（厚墨线兜底+压深半档）；小糖果件模切轮廓复杂度（避免超细悬挑描述）；**style refs 材质不对则整套带偏**（先行逐张检查）；薄片件（cookie/wafer）厚度管理（兜底 wall_back 朝向或补 "thin flat baked cookie"）。

### 3.3 Dino Kids Room Sticker Scene

**方向裁决**（A4）：恐龙 = 房间里的玩具/道具（方向 A），房间仍是房间；主题识别三层承担 = sage green 墙色（零成本主题色）+ 壳内上带 low-contrast 壁画带（smiling brontosaurus + fern，A/B 两版实测后定稿）+ 贴纸包恐龙本体。**friendly-first 铁律**：全正面词（chubby/smiling/rounded/baby/stubby legs），牙齿爪子永不进描述词，禁一切否定式。
**调色板**：暖木棕+奶油继承；新增 sage green（墙面主色，2025 dino 房第一信号）/moss/sand/sky/lava orange（继承篮中橙毛线球既有色）。
**shell repaint prompt**：
```
Repaint this exact room as a children's dinosaur theme room: keep identical structure, camera view and dimensions, change only colors, materials and decorative finish. The walls become soft sage green, and the upper band of the arched wall carries a gentle painted mural of a smiling chubby brontosaurus among simple fern leaves under a soft sky, painted in low contrast so the wall below stays open and calm. A playful trail of small green dinosaur footprints walks along the bottom edge of the left wall toward the corner. The windows keep their warm wood frames and now show green fern hills and a soft blue sky outside. Warm oak plank floor with warm wood baseboards, soft sage green, sand and warm wood palette with sky blue and lava orange accents, cozy hand-drawn storybook illustration style, thick dark outlines. No new objects.
```
**30 件清单**（dino 直选 16 + 氛围 14 ≈ 53% 恐龙密度；S2/S1 标注）：
- wall_left_furniture（S2）：wooden bed with dinosaur footprint quilt ／ low bookshelf filled with dinosaur picture books ／ tall wardrobe with painted fern leaves ／ rounded egg chair in sage green fabric ／ wooden toy chest with a brontosaurus cutout ／ wooden bench with a plush dinosaur cushion
- wall_right_furniture（S2）：wooden writing desk with a dinosaur drawing ／ low cupboard with sage green doors ／ small nightstand with an egg-shaped knob ／ wooden chair with a plush stegosaurus cushion ／ open toy shelf with wooden dinosaur figures ／ wooden stool with carved dino feet
- wall_decor（S1）：framed painting of friendly dinosaurs ／ round wall clock with a green dino face ／ hanging pterodactyl mobile with felt wings ／ wall decal trail of green dinosaur footprints ／ small wall shelf with three dino eggs ／ arched window with a green fern hills view in a warm wood frame
- free_standing（明星 sheet）：chubby plush brontosaurus with a smiling face（吉祥物 C 位）／ hatching dinosaur egg lamp with a baby dino（slim_hanging→S1+TopViewBoost）／ small volcano lava lamp with orange bubbles ／ potted fern plant in a terracotta pot ／ woven basket with wooden dinosaur toys ／ stack of dinosaur picture books
- rug_floor（S1）：round woven rug with a dinosaur footprint border ／ giant footprint shaped rug in moss green ／ round plush shag rug in sage green ／ play mat with a prehistoric jungle and volcano print ／ oval rug with a fern leaf pattern ／ checkered rug in sage and sand tones

friendly 自检：30 条零 teeth/claws/roar/scary/否定式；lava lamp 用 "orange bubbles" 不用光效词（防与 no shadow 打架）。
**SEO**：name=`Dino Kids Room Sticker Scene`（词根 dinosaur sticker scene 入 title）；title（45）`Dinosaur Sticker Scene – Free Dino Room Maker`；description（144）`Design a cozy dinosaur kids room with friendly dino stickers, then print your scene at home. Free online maker, no app, print-and-play craft for kids.`；落地页：What's inside（顺手做恐龙名字认知卖点）/ Dino party 角度 / Parents corner（print-and-play、mess-free、贴纸无限量 vs 实体书贴完即弃）+ 安全剪刀口径。
**风险**：跨件恐龙形象一致性（产品语义解法：道具恐龙本就是"不同的玩具"，允许形异；吉祥物 plush 与壳内壁画用固定描述短语锁定）；可爱化失败（人工看图抽查，重点蛋中 baby dino 位）；pterodactyl 等轴测冲突（mobile 垂挂形态化解，兜底 framed print）。

## 4. 三主题共性的执行顺序（v1 人工演练）

1. **Spike ✅（2026-11-09 完成）**：Nativity 人物 3/3 全过、零拦截——人物政策定稿路 C（结果见裁决 3）。
2. **主题背景生成**（t2i 直接生成）：固定结构段 + 各主题风格段（§3）→ **P1 去底**（边界 flood-fill 双产物：同框版 + 紧裁切版，见 §5.4）→ 人工验收（材质/调色对比在此图上确认——它是唯一风格源；结构必须落在与 room_shell_B 同构的角盒上，七点才继承有效）。
3. **宫格量产 ✅（2026-11-09 Nativity 完成，分级路由首次实战）**：Sheet1/2/3/5 走 L6 宫格（3×2）4 次、Sheet4 动物走 L2 双拼（2×1）+L1 单件共 2 次、圣家庭 3 件复用 spike 图 0 次 = **6 次调用全部一发命中、零重 roll**（累计计费 12 次：spike 3 + 背景 3 + 量产 6）。参考组 = [白模角度裁切图（继承 room_shell_B），主题背景 ref1024（>512KB 降采样 JPEG q85，复刻管线规则）]。L2 半幅画布质量实测显著优于 L6 格（羊/驴毛发纹理完整保留）——分级路由价值直接可见。产物：tmp/shots/nat-sheet*.png；已知瑕疵：边缘红色次透明描边（alpha 预处理 crush≤64 清理对象）、梯子横档残渣，均属下游处理范畴。S2' 中间风格样本默认跳过、效果不稳再 A/B 启用。Gingerbread/Dino 宫格待跑（各 ~6-8 次）。
4. **人工验收**：负面红线清单逐条过（Nativity §3.1 风险节 / Dino friendly 抽查）。
5. **落库上架**：template.json/project.template.json（七点直接继承 room_shell_B，零标注）/og → sync-templates → 落地页（§3 SEO 逐字稿）→ `make build`。
6. **记录账单**：每主题真实调用数/时长/成本钉进本文档（补 §5.4 估算）。

## 5. 全自动 ThemePack 管线（v1.5，演练后固化）

### 5.0 运行时依赖审计（2026-11-09，回答"演练脚本是否污染部署"）

**结论：ThemePack 管线 = 纯 Go 单二进制，运行时零 Python/Node 依赖。**演练期 tmp/ 下的 .py/.mjs 全部是一次性脚手架（untracked），逐项对账：

| 管线步骤 | 演练脚手架 | 生产 Go 归属 | 状态 |
|---|---|---|---|
| hiapi 提交/轮询/下载 | tmp/spike_nativity.mjs、gen_bg*.mjs（Node） | `internal/providers/hiapi/client.go`（现成，含 curl 降级与 ×6 重试） | ✓ 已有 |
| **P1 去底** | tmp/detrim.py（Python） | **`internal/pipeline/detrim`（已落位）**：同框版+紧裁切版双产物 + 不透明 bbox；单测 2 例（合成图边界断言 + 全外底 fail-fast）；真实图与 Python 演练稿逐像素一致（cleared=431287、bbox 吻合） | ✅ 本次补齐 |
| 宫格/单件生成 | 同上 Node 稿 | hiapi client + engine.go | ✓ 已有 |
| QA G1/G2/G3/G7 | — | cutout.go / alpha.go | ✓ 已有 |
| QA G4/G6/G8（VLM 判分） | — | llm.go（DeepSeek Go 客户端） | ✓ 已有 |
| QA G5 调色板提取 | — | 新增 Go median-cut（纯 image 包） | v1.5 任务 |
| og/preview 合成 | — | Go image/draw（文字渲染需嵌字体，v1.5 注意项） | v1.5 任务 |
| 模板资产流转 | — | tools/sync-templates.mjs（Node，**构建期既有依赖**，与 vite 同级；运行时二进制零依赖） | ✓ 既有 |
| QA 截图 | tmp/*_shots.py、prod_shots.py | 测试工具，不进产品 | 不适用 |

唯一悬置项：演练脚本本身留在 tmp/ 作过程记录（untracked），不进版本库。

### 5.1 现状缺口（A5 盘点结论）
执行侧（用户任务）已全自动；**主题内容生产侧全人工**：template.json 手写 / 壳与白膜是管线外一次性资产 / 风格参考图与七点手工标定 / og 手工 / draft→上架人工。全自动缺口 = 一个 theme runner 编排层。

### 5.2 prompt.go 措辞归属梳理（v1.1 重新定性）
- `PromptTail`/`SheetTail`（:17-25）写死 "warm brown and cream palette" + storybook 画风——**重新定性：这不是雷，是经典路径（无风格参考场景）的既有正确配方**，保留原样服务 Warm Cabin 默认语境。ThemePack runner 的规则只有一条：主题管线的宫格/单件一律 Styled 尾 + 主题背景图作风格源（`style_phrase`/调色板文字不进贴纸 prompt；背景图自身的 t2i prompt 才带调色板）。runner 固定时把这条编成流程常量即可，无需改动 prompt.go。
- `plan.go:40` S1 系统提示词写死"室内/房间"措辞 → `scene_domain` 字段（Dinosaur 丛林场景验证需要）。
- `plan.go:161-169` rug 软校验词表 → ThemePack 可扩展平铺词。
- 保留不变量：五朝向语法、宫格结构措辞、class 四词表、双参考顺序、熔断公式。

### 5.3 ThemePack v1 字段表（要点；全表见 A5 报告）
- `meta`：id/name(=SEO 词位)/slug/keywords/seasonal（窗口字段）/status(draft|review|published)
- `style`：style_phrase/palette.text+hex[]（hex 由首轮产物自动回填，消双轨漂移）/materials[]/shell_repaint_prompt/reference_strategy(v1=white_shell_repaint)
- `shell`：base_template(v1 恒 room_shell_B)/scene_domain
- `props`：sheets[]×{id,label,class,orientation,count=6,items[],plan_hint} + characters_policy(none/animals/stylized_human+review)
- `export`：og/preview/faq
- 不变量不进 schema：5×6 结构、3×2 宫格、五朝向、双参考顺序、正面措辞纪律、熔断公式 2N。

### 5.4 流程与预算
ThemePack → schema 校验（0 调用）→ S0' 背景生成（1+1）→ **P1 去底（本地零调用）** → S2' 风格样本（可选 A/B，1+1）→ S3' 5 宫格并行（5+5）→ 单件补采（≤4）→ **QA 门禁阵** → 装配（七点继承 + crop 自动推导 + template.json 自动编译）→ og/preview 本地合成 → sync → draft/review/published。

**P1 去底（2026-11-09 nativity 实测通过）**：边界 flood-fill 把奶油外底转 alpha=0（房间厚墨线轮廓 = 防渗漏堤坝）+ alpha 羽化。产出双版：**同框版**（画布原尺寸，编辑器场景背景——crop 矩形从不透明 bbox 自动推导，替代 v1 手调 crop[93.6,24,…]）+ **紧裁切版**（+12px pad，营销位：/templates 卡片、homepage hero、preview）。QA：四角 alpha=0、主体 alpha=255、墨线轮廓完整无侵蚀。实测：清除 27% 画布面积、轮廓零渗漏（tmp/shots/bg-nativity-transparent.png / -tight.png）。另注：t2i 输出 1448×1086 满幅构图（非 room_shell_B 的留白框法）——crop 自动推导为此必备。
**熔断线 = 18 次调用/主题**（与 TotalCallCap 同纪律）；≈$1-2、35-70 分钟。
**QA 门禁**：便宜先行（G1 件数✓已有/G2 透明度/G3 轮廓闭合/G7 尺寸比例——本地零调用）→ 贵门禁对通过件跑（G4 朝向 VLM 判分/G5 调色板 CIEDE2000/G6 风格相似度/G8 内容安全词表+VLM 抽检/G9 壳几何）；失败件集中一轮补采，仍挂进人审队列（partial 语义已有）。

### 5.5 生成编排：VLM 分级路由 1/2/4/6（v1.5 runner 核心设计，2026-11-09 定稿）

**问题**：宫格（1 次骗 6 件）对家具完美、对人物是灾难（脸在 1/6 格必糊）；全单件（30 次）破预算。二选一都是错的——**质量需求是逐件连续的，不该被"宫格 vs 单件"二元决**。

**机制：VLM 事前路由 + 确定性钳制 + 批处理组装**（替代事后门禁升级方案——事后 VLM 检测微妙缺陷不可靠，预防优于检测）：

1. **定级**：挂在 S1 规划（ChatJSON 输出 schema 扩 `level` 字段，零额外调用；styled 模式附主题背景图辅助判）。系统提示词钉版判据：
   - **L1**（独占整幅 1:1，100% 画布）：人物/角色（脸+手命门）、复合叙事件（manger+baby）
   - **L2**（2 拼 1×2，50%）：有表情的生物、精细材质主角件
   - **L4**（4 拼 2×2，25%）：标准家具道具
   - **L6**（6 拼 3×2，~17%）：平铺/简单件
2. **确定性钳制（纯 Go validator，防 VLM 误判）**：`characters_policy=stylized_human` 且含角色语义 → 钳 L1（下限，只升不降）；`class=rug_floor` → 钳 L6（flat 件禁 S2 同源逻辑，简单件不配大画布）；`class=wall_decor` → 默认 L6（cabin 30 件同槽位宫格实证），VLM 判高细节可降 L4。VLM 管细分，钳制兜底线。
3. **批处理组装（确定性）**：按 level 分组 → 每组 ceil(n/level) 次调用 → prompt = 子清单 + `BuildSheetPromptStyled`（layout 常量表：1→单件、2→1×2、4→2×2、6→3×2，现 sheetGrid 函数扩两档）→ CutSheet(expected=子清单数)，槽位按清单序回填。
4. **预算前置**：总调用数 = Σceil(n_i/level_i)，规划后即精确可知（优于事后门禁方案的成本不可预知）。
5. **失败升级**：质检保留可靠检测（件数/几何/透明度），**放弃不可靠的 VLM 事后缺陷检测**；确有问题的件 → 升一级重采（L6→L4→L2→L1 单向升级，机器 = 现有 topUpSingles 扩触发原因）。v1 角色件终审人审兜底。
6. **成本算例（Nativity Sheet 4）**：Mary/Joseph/baby 各 L1 + 羊/驴/牛各 L2 → 3 单件 + 2 次双拼 = 5 次（全单件 6、全宫格 1 必翻车）；全主题 ≈9-10 次，与原方案同量级但质量逐件定制。

**Schema 影响**：ThemePack `items[]` 从 string 升级为 `{desc_en, label_zh, level?}` 对象（level 缺省 = VLM 规划时定级 + 钳制）；编译回 template.json 时仍输出 string[]（level 是 runner 内部字段）。**工程面**：layout 常量表扩两档（Go）、CutSheet expected 参数化（已有）、钳制 validator（新 ~50 行）、S1 schema 扩字段（系统提示词改版）——全部纯 Go，零新依赖。

### 5.6 用户自定义主题流（终局）
一句话主题 → LLM 生成 ThemePack 草稿（照 plan.go buildSheetPlan 模式：钉版系统提示词+校验+重试≤2）→ 三层滥用过滤（生成时词表禁 IP/名人/NSFW → 生图前 items 复检 → 生图后 G8 VLM 抽检）→ 管线 → 门禁 → **v1：公共库人审上架、用户自用产物即时全自动交付** → v1.5 抽审 10% → v2 全自动。

### 5.7 包烘焙步骤（2026-11-10 增补：宫格量产之后、装配之前的必经一步）

**故障背景**：五套已上架模板（room_shell_A/B/nativity/gingerbread/dino）的 project.template.json `assets=[]`（编辑器空货架）——量产宫格的切件只躺在 tmp/ 演练目录里，编辑器面板无包可贴（"模板编辑器贴纸包缺失"）。**自动化若照 §5.4 流程止步于"装配"，用户自定义主题也会复现本故障**：生成的贴纸在对象存储/文件系统里、编辑器货架却是空的。故把「切件 → alpha 清理 → 映射 items → 产 pack/ → 写 doc assets[]」钉为 runner 必经步骤——这是"自动化会不会也有这些问题"的正面回答：**会，除非补上本节**。

**流程位次**（插在 §5.4 的 S3'/单件补采之后、"装配"之前；全程本地零生图调用）：

1. **切件**：`CutSheet(expected=清单数)` 对分级路由全部产物执行（L6/L4/L2/L1 一视同仁；L1 单件先 trim-to-bbox）。件数不符走 salvage 契约（合法件随 ErrCountMismatch 一并返回）+ 缺槽补采，不整张丢弃。
2. **alpha 清理**：crush≤64→0 + max 归一化在切件前管线内完成（红色次透明描边属 crush 覆盖面，a≤64 清零）；切件后逐件查三类残留——①**碎片件**（近半透明、面积过小仍被 BFS 记为独立件：nativity sheet3 实测 5 件干草色残渣件，按面积/不透明占比剔除）；②**全不透明件**（L1 单件带回无 alpha 满幅图：nativity ox、gb sheet5 先例 → detrim 去底补救或重 roll）；③**粘连件**（相邻件接触成单连通域：dino sheet1/2/5 实测连通域 5/5/3 而占格 6/6 → 分格预切或重 roll）。
3. **槽位映射**：切件序 = 连通域阅读序，**不保证等于 items 清单序**——模型未按序就位（gingerbread sheet1/2 的 #1↔#2 相邻互换实证）。每张产 contact sheet 人审对图；相邻互换改映射不改图。映射基准 = template.json sheets[] 逐字清单（sheet.ID × 阅读序）。
4. **产 pack/**：`assets/templates/<id>/pack/{sheet.ID}-{idx:02d}.png`（idx=清单序 01-06）。命名与生成管线 stickerKey 同构：`gen/{taskID}/stickers/{face}-{idx:02d}.png`（internal/sticker/orchestrator.go:523），face = 图纸化契约的 sheet.ID（generation_sheets.face 同源）。
5. **写 doc assets[]**：project.template.json 的 `assets` 从 `[]` 烘焙为 30 条。字段形状（id `{sheet.ID}-{idx:02d}` / renderMode 按 class：billboard 类 → billboard、rug_floor → decal+w/h+mountType / anchor [0.5,1] 缺省 / wpx 48-200 估计 / wall_decor 中文 label「墙饰·」前缀 / src=pack 相对路径）——**以 E1 诊断报告为准，本节只钉流程位次与命名形状**，字段细则待 E1 定稿后回填。
6. **同步白名单**：tools/sync-templates.mjs 的 SERVE_DIRS 现仅 `['refs']`——pack/ 烘焙后须扩进白名单再走 build，否则 public 侧拿不到贴纸（同型故障换一处复发）。

**五套家底盘点（2026-11-10，Agent E2 实测）**：

| 模板 | 切件现状 | 缺口/瑕疵 |
|---|---|---|
| room_shell_nativity | 27 件已切（tmp/cutnativity-go/out：4 张宫格 24 + 羊驴 L2 双拼 2 + ox L1 1）+ spike 3 件（Mary/Joseph/baby 满幅 1:1 待 trim） | sheet3 混入 5 件碎片残渣（剔除即净 6 件）；ox 全不透明（RGB 无 alpha）待去底或重 roll |
| room_shell_gingerbread | 30 件全切（tmp/shots/gb-cuts，7 张件数全部命中） | sheet1/2 槽位 #1↔#2 相邻互换待映射修正；sheet5 原图不透明白底已 detrim 补救后验收 |
| room_shell_dino | **0 件（切件待做）**；宫格原图 7 张已齐（tmp/shots/dino-sheet1/2/3/5 L6 + sheet4 mascot L1 / egg-lamp L2 / batch L4） | 占格验证 7/7 全过（2026-11-10 复测）；粘连（sheet1/2/5）与碎裂（sheet3 raw=9）在切件步处理 |
| room_shell_A (cottage) | 8 批次宫格齐（sheet1-a/b、2-a/b、3、4-a/b、5；3 批有 -clean 清修变体），CutSheet 验收 8/8 全过（30 件 bbox 已打印） | 逐件 PNG 未落盘（tmp/cutsheet_check harness 只断言不写盘）——烘焙时重跑切件落 pack/ |
| room_shell_B | **0 件切件**；refs/ 仅 5 张 style_* 成品贴纸（style_center/rug_floor/wall_decor/wall_left/wall_right） | **缺 25 件**；补齐案 = B 自己 refs 走 5 张 L6 宫格（预算 5-6 次调用），参考组=[白膜裁切, shell.png ref1024 缩样]，items 用 B template.json 逐字清单——脚本草案 tmp/make_b_ref1024.py + tmp/gen_B_sheets.mjs（curl 通道纪律照 tmp/gen_nativity_sheets.mjs） |

## 6. 开放问题清单（提请裁决）

| # | 问题 | 建议 |
|---|---|---|
| 1 | Nativity 人物政策最终确认（路 C + spike 闸门） | ✅ 建议照准，spike 不达标自动降路 B |
| 2 | Nativity 30 件装不下完整阵容（shepherd/Magi/camel/angel 缺位） | 维持 30 首包；第二包 "Nativity Journey"（Magi 主题）进第三批词单 |
| 3 | 姜饼屋外壳 hero preview 图是否另做 | 做 shells 本体先行；preview hero 作为增强项不阻塞上线 |
| 4 | Dino 壁画带 A/B 实测 | shell 产两版实测后定稿 |
| 5 | fallback 文字调色板尾巴的启用审批制 | ✅ 维持：显式批准才可用 |
| 6 | 模板 id 命名规约（nativity_stable_shell / room_shell_nativity / gingerbread_house） | 统一 `{theme}_house`? → 建议统一 `room_shell_<theme>` 族（对齐 room_shell_B 前缀族），协调方定 |
| 7 | 老管线单件策略库（BuildPrompt/S2/S3/TopViewBoost 无生产消费者）去留 | 留作配方库 + 注释标明；不在本轮动 |
| 8 | mount_points.json 注释失实 / docs/09、docs/10 悬空引用 | 演练时顺手修正注释；关键配方段落归档进 docs/ |
| 9 | 跨主题演练的真实成本/时长基线 | 执行顺序第 7 步回填本文档 |
| 10 | Trends 峰值实测（nativity/gingerbread 发布日期钉定） | banmabot 跑 §7.4 链路，赶窗口 |

## 7. 下一步（建议执行序）

1. Spike：Nativity 人物件单测（裁决 3 闸门）+ banmabot 跑 Trends 峰值（开放问题 10）——**并行，今天可做**
2. 三主题风格参考图生产 + 人工验收（裁决 1 配套前提）
3. 三主题 shell repaint + 验收
4. 宫格量产（按 §4 顺序）+ 红线人工验收
5. 落库 + 落地页 + build 上架（Nativity/Gingerbread 赶 12 月窗口）
6. 演练复盘 → ThemePack schema v1.5 固化（cmd/themegen runner）→ 用第四个主题验证 runner → 用户自定义主题内测
