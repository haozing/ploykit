# 组件库（Component Library）

首批 21 个有源码、变体声明和**交付矩阵证据**的精品组件。**manifest 是契约**：`definitionRef` 指向真实注册的 Definition 并钉住当前版本（explainer-pack / 编译器默认集 / free-scene 冻结车道），source 文档的 `definitionRef` 与 manifest 一致、**原样可重编译**——`npx tsx scripts/verify-component-library.mts` 随时复核整张验收矩阵（交付审计 2026-12-04 P1-11 修复）。

## 结构

```
manifest.json          # 契约：21 条目（20 视觉组件 + chart@1 原生卡自身条目）（kind/source/viewports/styles/capabilities/publicEvents/examples）
styles/                # ink@1 / midnight@1（原生卡与自由视觉条目）+ ink@2 / midnight@2（node 条目，1080p 字阶）
                       #   （宿主侧 StyleProfile；node 编译期映射 editorial-clean@v1 / dark-studio@v1，见"字阶"）
native/                # 6 个 Go 原生模板卡（cover/listicle/feature/quote/endcard/chart；template.Apply 的 Card 输入；
                       #   每条目的 long-text 样例在 <name>.long.json；声明 portrait + landscape——同一模板
                       #   在宿主里换画布重排（native.go 的 canvasFor + layout.go 的 landscape()/vh()））
nodes/<name>/          # 12 个 Node 组件 source（ComponentSource 文档，definitionRef 带完整版本、原样可重编译；
                       #   long-text 压力样例在 source.long.json）
free-scene/<name>/     # 3 个自由视觉冻结源（character/stage/beat-indicator；sanitize 车道；
                       #   冻结车道按 viewBox 长宽比 fail-closed，逐比例供源：source.json=portrait、
                       #   source.landscape.json=landscape）
artifacts/             # 验收矩阵机器产物（每变体五件套 + 全部哈希，JSON 文本，入库）
reviews/               # 每条目一份评审记录（矩阵结果 + visualReview：reviewed-pass / reviewed-fail / stale / unreviewed）
visual-verdicts.json   # 视觉评审结论（入库）：每条目的 pass/fail、看了哪些材料、绑定到全部证据图的 sha256
final-e2e-report.json  # verify 汇总：矩阵通过率 + 视觉验收列（机器通过率不等于视觉验收）
final-performance-report.json  # 每变体真实编译耗时（本次运行实测）
```

## 验收矩阵（verify-component-library.mts）

每条目 × 声明的每个 example（default + long-text）× 声明的每个 viewport × 声明的每个 style（r3 起 native 也声明双画布，共 **146 个变体格**）：

- **node / free-scene**：全部走真实编译车道（`compileComponent`），source 原样编译、零改写；每变体持久化
  `artifacts/<definitionRef>/<viewport>-<style>[.long].json`（manifest/bundle/assets/review + sourceHash/styleHash/variantHash/bundleHash）；
- **native**：同样是真实矩阵——每格经 `example/cmd/app/nativematrix`（`go run -tags capx`，需要 Chrome）
  跑生产管线 `ComponentService.CreateVariant` → 原生编译 → 工件校验 → `GoReviewer` 证据（contact sheet / motion strip / key frames），
  评审器拍出的那组图就是该格的 golden。r3 T3-06 起 native 条目声明并实编 **portrait（1080×1920）与
  landscape（1920×1080）两块画布**：同一模板在宿主 `native.go` 的 `canvasFor` 里换画布，由 `layout.go` 的
  `landscape()/vh()/vhAt()` 重排（纵向节奏按 1920 的比例缩放、宽度由画布宽导出、feature 横版图左文右）；
- **证据集**：每个变体一组图（中间关键帧 + 首中末三张关键帧 + 5 帧运动条），像素渲到 `reports/component-library/<definitionRef>/`
  ——**本地产物，不入库**（reports/ 已 gitignore），但每张图的 sha256 写进入库的 artifact JSON：视觉结论绑定的是确切像素；
- **会让变体失败的检查**：真实编译失败、golden 没渲出来、中间关键帧全像素墨量为 0（空白帧）、原生格的自动评审 FAIL；
  运动条里是否真的动了如实记录；
- **视觉验收**（`visual-verdicts.json`）：条目只有在"有结论 **且** 每张当前证据图的 sha256 都在结论里"时才是 reviewed-pass，
  证据重渲后旧结论自动变 stale；`--strict` 在有任何条目不是 reviewed-pass 时非零退出。机器通过率从不等于视觉验收；
- **范围显式化**：计划基线 20 个组件；`chart@1` 是范围扩展，批准记录在 `manifest.json` 的 `scope.approvedExtensions`
  （2026-12-05 批准，带日期与依据）——持久有效；`--approve-scope <ref>` 只对单次运行生效。`--strict` 在存在未批准的范围扩展时同样非零退出。

- **输入契约**：node 条目的 `inputSchema` 是定义注册表的带类型投影（`schemas.json`，由
  `npx tsx scripts/export-input-schemas.mts` 导出；数组项类型/对象/必填/边界都在），verify 逐条目与活注册表比对——
  漂移即失败。Go 镜像（`go generate ./cmd/app/componentlibrary`）只嵌入这份导出，不再用“仅键名”的 schema；
  native 用 Go 侧声明的 wire schema，free-scene 用固定三元组（svg/frameCount/name）。
- **性能报告**（`final-performance-report.json`，schema @3）：三类成本分开记——参考渲染（resvg 帧）、
  预览证据（native Chrome 抓图的 `evidenceMs`）、完整 MP4（读 L3 验收批的真实出片报告）；每类带显式预算
  （`budgets`：完整 MP4 ≤250ms/帧，预览证据 ≤2000ms/图，参考渲染 ≤3000ms/帧；本机观测值随报告落盘）。

参数：`--only <ref 子串>`（可多次；只清理并重跑所选条目，其余条目的产物与两份汇总报告不动）、`--concurrency <n>`、
`--chrome <path>`、`--skip-golden`（不算验收运行）、`--strict`、`--approve-scope <ref>`（单次运行批准某个范围扩展）。

### 评审辅助图

每个条目两张评审图，由 `scripts/component-library-review-aids.mts` 从证据生成（生成时校验哈希，像素不是证据里记录的那份就拒绝）：

- `reports/component-library/<ref>/_montage.png`：每个变体的中间关键帧拼成一张；
- `reports/component-library/<ref>/_strips.png`：每个变体的 5 帧运动条（首帧→末帧）——静止图看不出"动画开始前就已经可见的元素"
  （numbered-steps 的四条孤立记号就是只在运动条首帧里现形的）。

验证脚本跑完会顺带生成这两张；也可以单独重建：

```bash
npx tsx scripts/component-library-review-aids.mts [--only <ref 子串>]...
```

### 记录视觉结论

看完一个条目的 `_montage.png` 与 `_strips.png`（必要时看全分辨率关键帧）后，在 `visual-verdicts.json` 的 `entries.<ref>` 写：
`decision`（pass/fail）、`reviewer`、`actor`、`note`（写清看了什么、结论依据）、`at`，以及 `evidence`——该条目**全部**证据图的
`"<example> <viewport> <style>/<name>": "<sha256>"`（取自 `artifacts/<ref>/*.json`）。少列一张，条目就是 stale 而不是 reviewed-pass。

## 使用

### 编译一个变体（Node 侧）

```bash
cd tovideo
npx tsx node-compiler/scripts/compile-component.mts \
  --source component-library/nodes/hero-title/source.json \
  --style  component-library/styles/midnight@2.json \
  --viewport 1080x1920 --fps 30 --out /tmp/hero-out
# 产出 source.json / manifest.json / bundle.json / assets.json / review.json 五件套
# source 的 definitionRef 已带完整版本（hero-title@3）——原样编译，无需改写
# node 组件用 ink@2 / midnight@2（1080p 字阶）；ink@1 / midnight@1 留给原生卡与自由视觉条目
```

### 导入 Go 宿主

编译五件套经 `POST /api/video/components/import`（单包）或逐件 ingest；变体落库为 draft，**经视觉评审通过**（`POST /api/video/component-variants/{id}/review`，
结论绑定证据摘要）后才 published，即可被 `video_embed_node` / SceneSpec 组件实例引用。编译本身永不发布。

### 原生组件

native/ 的 Card 直接喂 `scriptgen`（Compose 管线）——它们不是 NodePackage，走 Go 模板车道（T11 注册包装）。

## 验证

```bash
npx tsx scripts/verify-component-library.mts --chrome "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe"
# 全矩阵真实编译（node/free-scene 走 TS 编译器，native 走 Go 宿主真管线）+ 证据集渲染 + 像素检查
# + 机器产物入库 + 评审辅助图 + 两份汇总报告；结束打印矩阵摘要与视觉验收计数
# 任何真实编译/证据失败都如实列入失败清单并以非零码退出；--strict 再要求全部条目 reviewed-pass
npx tsx scripts/component-library-review-aids.mts   # 只重建评审辅助图（从已入库证据，校验哈希）
```

Go 侧另有一道快速守卫：`example/cmd/app/componentlibrary` 的 `TestNativeExamplesCompile` 把每个原生条目声明的样例（含 long-text）
真编译一遍（`go test ./cmd/app/...` 即跑，不需要 Chrome）——quote 的 long-text 样例曾超出模板容量而无人发现，
因为此前矩阵对 native 条目只做契约核对。

## 视觉验收现状（2026-12-05 r3 复审后）

机器矩阵 **146/146** 通过（native 44 含双画布 / node+free-scene 102）；视觉验收 **21 通过 / 0 未通过 / 0 stale / 0 未评审**，
`--strict`（完整重渲一轮）退出码 0，证据哈希与结论跨重渲逐字节一致。逐条依据见 `visual-verdicts.json` 的 note。

首轮完整评审（同日早些时候）是 10 通过 / 11 未通过：node 条目在 `scale: 1.0` 下字号 16–24px，手机上不可读。
整改即上面的「字阶」：node 条目改用 `ink@2` / `midnight@2`。重跑矩阵后——

- 12 个 node 条目与自由视觉三个条目的证据与既有结论一致（重渲哈希不变）；
- **原生六卡在 r3 重新评审**：T3-05 起 profile token（字重/行高/背景色）进入原生产物，T3-06 新增 landscape 格，
  证据整体变化。逐条目看了 `_montage` + `_strips`，横版另看全分辨率关键帧（montage 的横版格是顶对齐裁切，
  不能当构图依据）；listicle 的分隔线紧贴标题问题已在本轮修掉并复看。

| 结论 | 条目 | 依据 |
|---|---|---|
| 通过 | cover@1、listicle@1、feature@1、chart@1、quote@1、endcard@1 | 原生六卡（r3 复审）：portrait 与 landscape 均无裁切/重叠/孤行；横版重排保持安全边距，feature 无图样例垂直居中、chart 柱区随画布高度缩放、endcard CTA 居中；listicle 标题与分隔线留出 24px（本轮修复）。首轮评审修掉的真缺陷：模板换行把 em dash 当半宽导致首行溢出被二次折行、endcard CTA 文案贴色块左缘、quote 的 long-text 样例超出模板容量 |
| 通过 | character@1、stage@1、beat-indicator@1 | 自由视觉无文字，像素未变 |
| 通过 | sparkline@1 | 2px 折线，无文字：像素与首轮（ink@1 时）逐字节相同，只是样式键改名 |
| 通过 | hero-title@3、section-title@3、question-hook@2、concept-card@2、claim-evidence@2、comparison@3、metric-card@7、flow-diagram@3、numbered-steps@2、key-message@4、bar-chart@2 | 字号 96/64/48/40/32px，在 1080p 画布上可读；无裁切/重叠/孤字行；每个条目的运动条首帧为空（没有元素先于它的容器出现） |

### 复审中抓到并修掉的问题

首轮评审的运动条只看了一部分，下面这些在中间关键帧上看不出来，只在运动条首帧或全分辨率下现形：

- **元素先于容器出现**（5 个定义）：模板里没被任何动效点名的元素按协议默认值从第 0 帧起完全可见——
  question-hook 的问题下划线、claim-evidence 的声明下划线与来源分隔线、comparison 的两栏标题/分隔线/全部要点、
  flow-diagram 的四个标签与三条连接线、key-message 的说明文字。现在它们各随所属元素入场（连接线在上游卡片入场后 `draw`）。
  `explainer-pack/tests/motion-coverage.test.ts` 对库的全部 node 源做静态 + 编译产物两层检查，整类问题不会再漏。
- **孤字成行**：字阶放大后每行字数变少，hero-title 的长标题末行只剩"号"、concept-card 的示例行只剩"合"。
  测量层折行加入"孤字不成行"（见 `measurement-resvg/README.md` 的折行规则）。
- **claim-evidence 的对勾与证据文字脱节**：对勾按比例行居中，落在单行证据下方约 150px。改为以文字块为中心（启用测量反馈）。
- **bar-chart 的标签带写死 18px caption**：字号放大后数值与类目标签被带子裁掉。标签带与逐字符预留改为跟随 caption 角色。
- **question-hook 在 ×2 字阶下截断**：比例带装不下压力样例。截断反馈轮按真实字高重排，角色阶梯只退到卡片装得下为止。
- **key-message 的适配阶梯在库样式下永远对不上测量**：它用写死的手写风字号判断测量是否可用。pack 改用编译器交给模板的角色表
  （`explainer-pack/src/fit.ts`）。

### 如实记录的限制

- `bar-chart@2` 的 long-text 样例（12 根柱）里"十一月 / 十二月"省略成"十…"：32px caption 下每根柱约 89px，只放得下 2 个汉字；
  12 × 3 字 × 32px = 1152px 超过 1080px 画布，物理上放不下。模板契约本就是"窄柱截断类目标签"（带省略号，不是静默裁切）。
  要完整标签就减少类目、缩短标签或降低 scale。默认 4 柱样例不受影响。
- question-hook 默认样例（单行问题）的下划线位于 46% 比例带的底部，卡片下半是空的——模板既有版式，与字阶无关。
- `feature@1` 横版的“图左文右”分支由几何测试覆盖，但库内样例不带 `imageKey`，因此没有该分支的像素证据（矩阵不为测试虚构素材）。

## 原生车道的 token 消费与双画布（r3 T3-05 / T3-06）

原生编译不再只认 `style.name`：它把 profile 的 visual/typography/layout token 合成到内置主题上
（`Theme.OverlayTokens`：背景/文字/强调/次要色、字阶、字重、行高），再逐元素落到
`ApplyNativeTextStyle`（字重/行高只写未显式设置的字段；字体族刻意不动——宽度模型按主题字体链标定）。
合成结果过 `template.Validate`（对比度、FontScale ∈ [0.5,2.0]）和模板安全边距检查；不可渲染的组合直接拒绝，
不会静默回退。像素证据：`native_style_tokens_render_test.go`（真实 Chrome 读角像素/下划线/标题墨量，字重与字阶各测一次）。

同一模板同时服务两块画布：竖版 1080×1920 原样；横版 1920×1080 由 `native.go` 的 `canvasFor` 换画布、
`layout.go` 的 `landscape()/vh()/vhAt()` 重排——纵向节奏按 1920 的比例缩放（顶部锚点不低于安全边距）、
宽度由画布宽导出、feature 横版改图左文右。任何其他视口仍显式拒绝（形状只有两块画布）。

## 风格映射

| 库内风格 | 用于 | 编译期 StyleRef（真实注册名） |
|---|---|---|
| ink@1（`typography.scale` 1.0） | 原生六卡、自由视觉条目 | `StyleProfile.Node` 仍映射 editorial-clean@v1，但这两类条目不走 node 车道 |
| midnight@1（`typography.scale` 1.0） | 原生六卡 | 同上，映射 dark-studio@v1 |
| ink@2（`typography.scale` 2.0） | node 条目 | editorial-clean@v1 |
| midnight@2（`typography.scale` 2.0） | node 条目 | dark-studio@v1 |

`StyleProfile.Node` 是显式映射（Task 9 语义）——宿主风格名与编译器风格名**不强行同名**。

### 字阶（node 条目的 `typography.scale = 2.0`）

`ink@2` / `midnight@2` 与 `ink@1` / `midnight@1` 是同一套视觉 token，只差 `typography.scale`（2.0 对 1.0）。为什么同一外观要分两个 profile：

- 原生模板的基准字号（30–110px）本就是 1080×1920 画布上的尺寸——所以原生卡用 1.0。注意 r3 T3-05 之前原生车道只按
  `style.name` 取内置主题的 FontScale、**不读** profile 的 token；现在 profile 的 `typography.scale` 会合成进主题
  （1.0 时像素与旧产物一致，非 1 时按渲染尺寸重新测量折行）；
- node Style 的基准字阶（display / title / body / label / caption = 48 / 32 / 24 / 20 / 16px）是 540p 设计网格上的尺寸，而库变体是
  1080p 画布（竖 1080×1920、横 1920×1080），1080 / 540 = 2——所以 node 条目用 2.0：缩放后 96 / 64 / 48 / 40 / 32px，
  落在原生六卡已通过视觉验收的 30–110px 区间。`scale: 1.0` 时的 16–24px 在手机上不可读，这正是首次视觉评审 11 个 node 条目未通过的原因。

token 变了就是另一个 StyleProfile（profile 哈希含 `typography.scale`），所以用版本号区分，而不是给同一个 `ink@1` 换值——
那会把已经通过验收的原生卡一起放大。

机制（2026-12-05 决策）：node 车道把 `typography.scale` 作为 `NodeContext.typeScale` 交给编译器，在 Style 展开**之后、
测量之前**乘到全部文字角色上，折行、布局、产物都按缩放后的度量重算。原生车道在同一轮审计里补齐了 token 消费（见下节）。
token 参与 styleHash，所以改字阶产生的是新变体，不是对旧产物做缩放（组件永不缩放嵌入：布局只定位节点）。
未声明（或为 1）的 profile 编译结果逐字节不变。

连带修正的三个模板（定框逻辑都对"装得下"的输入保持原输出；复审中另外修掉的动效与对齐问题见「视觉验收现状」）：

- `bar-chart`（编译器默认集）：标签带与逐字符预留跟随 caption 角色——≤ 18px 时保持参考值 24px / 18px，更大时取整行行高与实际 em；
- `question-hook`：比例带截断文字时，在截断反馈那一轮按真实字高重新分配卡片空间，角色阶梯 display → title → body /
  body → caption 只退到卡片装得下为止；最小组合仍装不下就照 `overflow: reject` 拒绝（报的是哪段文字放不下，不是框越界）；
- pack 的适配阶梯（key-message）：改用编译器每轮交给模板的角色表（`textStyles`）定框，不再写死某一套字阶
  ——旧实现用 `measured.fontSize` 对比手写风参考尺寸，在库样式下永远对不上。

## 与 plan 清单的差异（mapping 列全记录）

- plan 的 bar-chart/sparkline 是**编译器默认集真身**（`bar-chart@2` / `sparkline@1`）——直接用。bar-chart 条目为
  kind=node，走编译器车道全矩阵真实编译（P1-11 修复：原声明 kind=native 却指向 nodes/bar-chart，被 native 分支跳过）。
- plan 的 comparison-split→`comparison@3`、flow-node→`flow-diagram@3`、protocol-node→`numbered-steps@2`、capability-card→`key-message@4`（最近邻映射，无虚构；另引入 metric-card@7，属明确范围变更）。
- **Definition 版本钉进 manifest 与 source**（verify 三方核对：source = manifest = 注册表现版本）——版本演进时三处一起改，
  verify 会拒绝任何漂移；名字仍是稳定契约。这是 P1-11 的修复语义：交付矩阵钉住"验证时的真实版本"。
- free-scene 条目逐比例供源（冻结车道的 fail-closed 宽容比约束）；Go 原生模板按“同形状的两块画布”供版——竖版
  1080×1920 原样，横版 1920×1080 由同一模板在宿主 native.go 里换画布重排（`layout.go` 的 `landscape()`/`vh()`：纵向节奏按
  1920 的比例缩放、宽度由画布宽导出、feature 横版改图左文右），所以原生条目声明 portrait + landscape。
  （r3 T3-06：此前的 portrait-only 声明是能力缺口，不是产品边界。）
- `chart@1` 是计划基线之外的范围扩展条目，2026-12-05 批准（`manifest.json` 的 `scope.approvedExtensions`）；
  库规模记为 20 基线 + 1 已批扩展 = 21，基线数字不回改。
