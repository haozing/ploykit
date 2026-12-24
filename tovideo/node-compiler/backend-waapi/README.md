# backend-waapi — Node Artifact 的第二个真实后端（DOM/SVG + Web Animations API）

把 `semantic-node-compiler` 的同一份 `NodeArtifact` / `ArtifactBundle` 交给一个
**与 Track A 完全不同的渲染栈**：

```text
NodeArtifact / ArtifactBundle (JSON)
        │  parseArtifact / parseBundle（../dist/artifacts.js）
        ▼
page.ts（浏览器内：DOM 绝对定位 + inline SVG + WAAPI keyframes）
        ▼  msedge headless（playwright-core, channel: 'msedge'）
暂停的 Animation 集合 ──► currentTime = frame / fps * 1000
        ▼  page.screenshot()
frame-####.png + semantic.json（DOM 几何 / computed opacity / 等效 progress）
        │
        ▼  compare.ts（pngjs 解码 + 协议期望重算）
report.json：像素差异（信息性）+ 语义断言（硬失败）
```

Track A 是 `renderer/`：Artifact → SVG → `@resvg/resvg-js` → PNG。
本包不复用它的任何代码：

- 只 import 公开产物入口 `../dist/artifacts.js`、`../dist/index.js`；
- **不 import** `../src/**`、`renderer/**`、`examples/**`；
- `renderer/out/**` 只作为**对比基准的 PNG + manifest** 被读取，不参与渲染。

## 它证明什么

1. **Artifact 协议是可移植的**：同一份 artifact 不需要编译器运行时、不需要
   `src/**`，可以被一个只认识协议字段的 DOM 后端逐帧重建。
2. **动画是真的 WAAPI**：每个 motion track 变成一条 `Animation`，
   `fill: "both"`、`easing: "linear"`、`pause()`，寻帧只改
   `animation.currentTime`。没有逐帧重排、没有 `setTimeout` 模拟。
   - `opacity` 直接动画元素/实例组 wrapper 的 `opacity`；
   - 同一 target 的 `translateX/translateY/scaleX/scaleY/rotation` 合并成一条
     paused transform 动画；wrapper 以自身中心为 CSS `transform-origin`，按
     `translate → rotate → scale` 与参考后端保持同一几何语义；
   - relation `progress` 动画 `stroke-dashoffset`，`stroke-dasharray` = 实际
     polyline 的 `getTotalLength()`，渲染的是真实描边几何。
3. **协议语义一致**：几何、每帧 opacity、relation progress、递归 bundle 的
   `translate(frame.x, frame.y)`、`frameOffset` 局部帧映射、进入前跳过、越界
   clamp、父实例 group opacity，全部与参考后端一致。语义断言是硬失败。
4. **像素可量化对比**：逐帧 MAE / max / `diff > 32` 占比；差异集中在字体
   fallback 和中文字形上，形状区域很小。逐帧重复渲染的截图与语义完全稳定。

## 不证明什么

- **不证明跨机器/跨浏览器像素一致**：字体栈、Edge 版本、resvg 版本、系统
  fontdb 都会改变像素；本报告只约束同一环境、同一依赖版本。
- **不证明字体一致**：artifact 里的 `fontFamily` 是
  `"Inter, system-ui, sans-serif"`。Edge 解析 `system-ui` 与中文 fallback
  得到的字形，与 resvg 的 fontdb fallback 不同；这正是像素差异的主要来源。
- **不支持 `image`、`line-boil`、`texture`**：这些能力缺失时后端在启动前
  **显式报错退出**，不会静默降级。`rough-path` 已在编译期烘焙进 points，
  后端只按点绘制。
- **不是 SPI `RenderBackend` / `AnimationSession` 实现**：这是 CLI 证明工具，
  没有实现 SPI 契约与一致性套件。
- **背景来自 Artifact**：页面使用 `artifact.scene.style.background`（v3）；像素对比时两边口径一致，不再需要假设白底
  合成后比较（见下）。
- **父实例 opacity 采用 group opacity**：与参考后端 `<g opacity>` 一致；
  协议未明确是 group compositing 还是逐子元素相乘。

## 浏览器与依赖

| 项 | 值 |
| --- | --- |
| 浏览器 | Microsoft Edge **157.0.4341.60**（系统安装，`msedge` 在 PATH） |
| 驱动 | `playwright-core` 1.65.1，`chromium.launch({ channel: 'msedge' })` |
| 不下载 Chromium | `playwright-core` 不自带浏览器；只用系统 msedge |
| Node | v22.19.0 |
| PNG 解码 | `pngjs` 7.0.0 |
| page.ts 转译 | `esbuild` 0.28.2（`format: esm`，注入为 inline module） |
| 开发依赖 | `tsx`、`typescript`、`@types/node`、`@types/pngjs` |

如果 `channel: 'msedge'` 启动失败，`render.ts` 会回退到
`chromium.launch({ executablePath })`（通过 `where msedge` / 常见安装路径 /
`--browser-path` 定位）。本机不需要这个回退；也没有走到手写最小 CDP 的地步。

```bash
cd backend-waapi
npm install
npm run typecheck
```

前置条件：仓库根目录已 `npm run build`（`dist/**` 是最新的），且
`renderer/out/artifact`、`renderer/out/composition-bundle` 已由 Track A 生成。

## 协议版本

消费 **Artifact Protocol v3**：track 必须声明 `easing`（当前只支持 `linear`）；页面背景取自 `scene.style.background`；`validateArtifact` 会拒绝非法 track target。遇到未知 easing 时后端抛错，不做静默降级。

## 用法

### 渲染

```bash
# 必需示例 1：叶子 Artifact；采样首/1/4/中/3/4/末 + 动画中间帧
npm run render -- \
  --artifact ../examples/out/artifact.json \
  --out out/artifact \
  --frames 0,5,7,12,14,22,45,68,89 \
  --repeat 2

# 必需示例 2：递归 Bundle；覆盖子节点入场、父帧映射、draw progress
npm run render -- \
  --artifact ../examples/out/composition-bundle.json \
  --out out/composition-bundle \
  --frames 0,5,7,12,18,19,24,30,31,60,90,119 \
  --repeat 2
```

参数：

| 参数 | 说明 |
| --- | --- |
| `--artifact, -a <file>` | 叶子 `NodeArtifact` 或递归 `ArtifactBundle` JSON，严格校验 |
| `--out, -o <dir>` | 输出目录 |
| `--frames <csv>` | 采样帧；缺省 `首 / 1/4 / 中 / 3/4 / 末`（按 `frameCount` 比例做 round-half-even 后 clamp 到末帧；N=90 时即 `0,22,45,68,89`） |
| `--repeat <n>` | 每帧重复渲染 n 次；n>1 时写 `repeat/` 与 `stability.json` |
| `--channel <name>` | Playwright channel，默认 `msedge` |
| `--browser-path <exe>` | channel 失败时的 msedge 可执行文件 |
| `--headed` | 显示浏览器窗口（默认 headless） |

`--repeat 2` 不是把同一张图复制两次：每个采样帧先 seek 到另一个采样帧，再
seek 回来，等两帧 rAF 后重新截图并重新 `inspect()`，然后逐像素比较 PNG、
逐字段比较 semantic JSON。

### 对比

```bash
npm run compare -- \
  --waapi out/artifact \
  --track-a ../renderer/out/artifact \
  --artifact ../examples/out/artifact.json

npm run compare -- \
  --waapi out/composition-bundle \
  --track-a ../renderer/out/composition-bundle \
  --artifact ../examples/out/composition-bundle.json
```

`--track-a` 缺省按 `manifest.inputKind` 选择
`../renderer/out/artifact` 或 `../renderer/out/composition-bundle`；
`--artifact` 缺省取 WAAPI manifest 记录的 `inputPath`；`--out` 缺省
`<waapi>/report.json`。

### 自检

```bash
npm run selftest
```

等价于对 `examples/out/artifact.json` 渲染 `0,22,45,68,89` 五帧（`--repeat 2`）
并与 Track A 对比。依赖 `renderer/out/artifact` 存在。

## 输出结构

```text
out/<name>/
├── frame-0000.png ... frame-####.png   # 采样帧
├── semantic.json                      # 每帧 DOM 几何 / opacity / progress
├── manifest.json                      # 输入 hash / 采样帧 / 浏览器版本 / hash
├── stability.json                     # 仅 --repeat > 1
├── repeat/frame-####.png              # 第二次截图
└── report.json                        # 仅 compare 生成
```

`manifest.json` 关键字段：

```json
{
  "renderer": "@semantic-node-compiler/backend-waapi@0.1.0",
  "inputKind": "artifact",
  "inputPath": "D:\\code\\tovideo\\node-compiler\\examples\\out\\artifact.json",
  "artifactHash": "d4cd1a36...",
  "bundleHash": null,
  "frameCount": 90,
  "viewport": { "width": 960, "height": 540 },
  "fps": 30,
  "frameRate": { "numerator": 30, "denominator": 1 },
  "sampledFrames": [0, 5, 7, 12, 14, 22, 45, 68, 89],
  "browser": {
    "channel": "msedge",
    "launchMode": "channel:msedge",
    "version": "157.0.4341.60",
    "headless": true
  },
  "waapi": { "animations": 6, "paused": 6, "fill": "both" },
  "frames": [
    {
      "frame": 0,
      "file": "frame-0000.png",
      "width": 960,
      "height": 540,
      "sha256": "...",
      "rgbaSha256": "..."
    }
  ]
}
```

`semantic.json` 中每个可见 node 记录：元素 `frame` 与测量 `rect`（node 局部
坐标）、`computed opacity`；relation 的 `length / dashArray / dashOffset /
progress`；带 label 的 relation 额外记录 `label.frame`（DOM 测量）与
`label.visible`；instance 的 `frame / rect / opacity / frameOffset / localFrame /
rendered`；以及当前帧所有动画的 `count / paused`。

`stability.json` 逐帧记录 `bytesEqual / pixelsEqual / diffPixels / maxDiff /
semanticEqual`，并给出三个汇总布尔值。

## DOM 映射规则

| Artifact | 浏览器实现 |
| --- | --- |
| 根容器 `scene.viewport` | `<div id="stage">` 内的 root div，960×540，背景取自 `scene.style.background`，`overflow:hidden` |
| `rect` | 绝对定位 `div`：`left/top/width/height = frame`、`background = fill`、`border-radius = style.radius` |
| `ellipse` | 绝对定位 `div`，`border-radius: 50%` |
| rect/ellipse stroke | 子 div 向外扩 `strokeWidth/2`，自身 `border-width = strokeWidth`、`border-radius = radius + strokeWidth/2`。这样描边带正好跨在 frame 边缘上（`-w/2 .. +w/2`），与 SVG 居中描边一致；Chromium 会把普通 border/负 offset outline 吸附到边框内侧，导致整条边偏移约 1px，因此没有采用 |
| `text` | 绝对定位 wrapper（border box = frame）+ inline SVG `<text>`；`lines[]` 逐行渲染，`baseline = fontSize*0.8 + i*fontSize*lineHeight`，`font-family/font-size/text-anchor` 全部来自 artifact |
| open `path` | wrapper（frame，供几何断言）+ inline SVG `<polyline>`，`stroke-linecap/linejoin: round` |
| closed `path` | inline SVG `<polygon>`，`fill` 来自 artifact；有 stroke 时加 `stroke/stroke-width` |
| `relation` | node 级 inline SVG `<polyline>`；`stroke-dasharray = getTotalLength()`，`progress` 动画 `stroke-dashoffset = length*(1-progress)` |
| `relation` label | 绝对定位 wrapper（border box = `label.frame`）+ inline SVG，每个 `lines[]` 行一个 `<text>`，基线公式与 `text` 相同；只有当 `progress * relation.length >= label.anchorLength` 时可见，否则 `visibility:hidden` |
| 递归 bundle | `div` wrapper 绝对定位到 `instance.frame`，父 `instance.opacity` 轨道动画 wrapper 的 `opacity`；子节点渲染在 `(0,0)`，局部帧 = `parentFrame - frameOffset`，越界 clamp 到子节点末帧，`localFrame < 0` 时整组 `visibility:hidden`（参考后端是不绘制） |

## WAAPI 实现细节

`page.ts` 的 `animateTrack()`：

```ts
const keyframes = entries.map(([offset, value]) => ({ offset, [property]: mapValue(value) }));
const animation = target.animate(keyframes, {
  duration: (frameCount / fps) * 1000,
  fill: 'both',
  easing: 'linear',
});
animation.pause();
```

- **keyframe offset = key.frame / frameCount**，duration = `frameCount / fps * 1000`，
  所以 `currentTime = frame / fps * 1000` 正好落在协议插值位置。
- **hold 语义显式物化**：首 key 晚于 0 时补一个 offset 0（首值），末 key 早于
  frameCount 时补一个 offset 1（末值），再配合 `fill: "both"`；不依赖浏览器对
  隐式 keyframe 的实现差异。
- `seek(frame)` 只做 `animation.currentTime = localFrame / fps * 1000`；所有动画
  始终保持 `paused`。`inspect()` 报告每个动画的 `playState`，比较器断言全部
  paused。
- relation progress 的值映射为 `length * (1 - progress)` 的 dash offset；
  `progress <= 0` 时额外把 `stroke-opacity` 设为 0，避免 round cap 在零长度
  dash 上留下圆点（参考后端直接不绘制）。
- relation label 不新增 Animation：`seek()` 时读取当前等效 progress，按
  `progress * relation.length >= label.anchorLength` 切换 label wrapper 的
  `visibility`；没有 progress 轨道视为 1。`inspect()` 报告 `label.frame` 与
  `label.visible`，与参考 SVG 后端的揭示规则一致。
- 子节点动画用**局部帧** seek（`frameOffset` 已扣除并 clamp），父节点 wrapper
  的 opacity 动画仍用父 localFrame。

## 对比方法

### 硬断言（失败退出码非 0）

对每个采样帧、每个递归 node：

| 断言 | 容差 |
| --- | --- |
| 元素 `getBoundingClientRect` vs artifact `element.frame`（x/y/width/height） | ≤ 1 px |
| 元素 computed opacity vs 轨道 hold/线性插值期望 | ≤ 1e-6 |
| relation 等效 progress（`1 - dashOffset/length`） vs 轨道期望 | ≤ 1e-3 |
| relation label 的 DOM rect vs `label.frame`；`visible` vs `progress * relation.length >= anchorLength` | ≤ 1 px / 精确 |
| instance wrapper rect vs `instance.frame` | ≤ 1 px |
| instance wrapper computed opacity vs 父轨道期望 | ≤ 1e-6 |
| instance `localFrame = parentLocalFrame - frameOffset`、`rendered = localFrame >= 0` | 精确 |
| 子节点 localFrame clamp、node 集合、元素/关系/实例 id 集合 | 精确 |
| WAAPI 动画数 = 全部 node 的轨道数，且全部 paused | 精确 |

比较器还会校验：WAAPI manifest 与 Track A manifest 的 `artifactHash` /
`bundleHash` / `frameCount` / `fps` 一致；否则拒绝比较。

### 像素（只报告，不硬失败）

- 协议 v3 起两边都使用 `artifact.scene.style.background`，PNG 都是不透明背景；对比代码仍保留“合成到白”的兼容路径。
  因此两边都先按 `rgb*a + 255*(1-a)` 合成到白色，再比较 RGB。
  这是唯一公平的像素口径，也避免把背景差异误判成渲染错误。
- 指标：逐帧 **MAE**（RGB 三通道平均绝对误差，0–255）、**max**（单像素最大
  通道差）、**diff > 32 的像素数与占比**；另外给出
  `changed`（任意差异）和 diff bbox。
- 区域归因：按 artifact 的 text 元素 frame（含递归子节点绝对坐标）统计
  `text>32` 与 `outside>32`，用于说明差异是否集中在字形。
- 像素差异**从不**改变退出码；只有语义/结构/文件缺失失败。

## 本次实测结果

环境：Windows 10.0.26200 / Node v22.19.0 / Edge 157.0.4341.60 /
playwright-core 1.65.1 / Track A resvg。

### 示例 1：`examples/out/artifact.json`（90 帧 @ 30fps）

命令：

```bash
npm run render -- --artifact ../examples/out/artifact.json --out out/artifact \
  --frames 0,5,7,12,14,22,45,68,89 --repeat 2
npm run compare -- --waapi out/artifact --track-a ../renderer/out/artifact \
  --artifact ../examples/out/artifact.json
```

| frame | MAE | max | >32 px | >32% | text>32% | outside>32% |
| --- | --- | --- | --- | --- | --- | --- |
| 0 | 0.0000 | 0 | 0 | 0.0000% | 0.0000% | 0.0000% |
| 5 | 1.5626 | 93.114 | 10309 | 1.9886% | 23.6437% | 0.2511% |
| 7 | 1.9909 | 131 | 12179 | 2.3493% | 27.4120% | 0.3384% |
| 12 | 2.9947 | 224 | 14113 | 2.7224% | 31.9231% | 0.3795% |
| 14 | 2.9947 | 224 | 14113 | 2.7224% | 31.9231% | 0.3795% |
| 22 | 2.9947 | 224 | 14113 | 2.7224% | 31.9231% | 0.3795% |
| 45 | 2.9947 | 224 | 14113 | 2.7224% | 31.9231% | 0.3795% |
| 68 | 2.9947 | 224 | 14113 | 2.7224% | 31.9231% | 0.3795% |
| 89 | 2.9947 | 224 | 14113 | 2.7224% | 31.9231% | 0.3795% |
| **summary** | **2.3913** | **224** | — | **2.2969%** | **26.9549%** | **0.3185%** |

语义：**351/351 PASS**（waapi 18、structure 99、geometry 180、opacity 45、
progress 9；geometry 最大误差 0.009375 px，opacity 3e-7，progress 0）。

关键中间值（来自 `semantic.json`）：

- frame 5：5 个元素 opacity = **0.416667**（期望 5/12 = 0.4166666…，误差 3e-7）；
- frame 7：opacity = **0.583333**（期望 7/12 = 0.5833333…）；
- frame 12：全部 opacity = 1；frame 14：`flow.progress = 0.5`（12→16 的一半）；
- frame 0：全部 opacity 0、progress 0；与 Track A 的透明帧合成白底后像素差为 0。

### 示例 2：`examples/out/composition-bundle.json`（120 帧 / 2 个递归子节点）

```bash
npm run render -- --artifact ../examples/out/composition-bundle.json \
  --out out/composition-bundle --frames 0,5,7,12,18,19,24,30,31,60,90,119 --repeat 2
npm run compare -- --waapi out/composition-bundle \
  --track-a ../renderer/out/composition-bundle \
  --artifact ../examples/out/composition-bundle.json
```

| frame | MAE | max | >32 px | >32% | text>32% | outside>32% |
| --- | --- | --- | --- | --- | --- | --- |
| 0 | 0.0000 | 0 | 0 | 0.0000% | 0.0000% | 0.0000% |
| 5 | 0.5602 | 93 | 3700 | 0.7137% | 6.1170% | 0.0343% |
| 7 | 0.7862 | 131 | 4265 | 0.8227% | 7.0600% | 0.0384% |
| 12 | 1.3450 | 224 | 4756 | 0.9174% | 3.9341% | 0.0497% |
| 18 | 1.9654 | 224 | 8441 | 1.6283% | 7.0142% | 0.0790% |
| 19 | 2.0691 | 224 | 8734 | 1.6848% | 7.2612% | 0.0807% |
| 24 | 2.5831 | 224 | 9151 | 1.7652% | 7.5996% | 0.0869% |
| 30 | 2.5832 | 224 | 9151 | 1.7652% | 7.5996% | 0.0869% |
| 31 | 2.5833 | 224 | 9151 | 1.7652% | 7.5996% | 0.0869% |
| 60 | 2.5833 | 224 | 9151 | 1.7652% | 7.5996% | 0.0869% |
| 90 | 2.5833 | 224 | 9151 | 1.7652% | 7.5996% | 0.0869% |
| 119 | 2.5833 | 224 | 9151 | 1.7652% | 7.5996% | 0.0869% |
| **summary** | **1.8521** | **224** | — | **1.3632%** | **6.7044%** | **0.0655%** |

语义：**654/654 PASS**（waapi 24、structure 240、progress 12、
instance-geometry 96、instance-opacity 24、instance-mapping 48、geometry 168、
opacity 42；progress 最大误差 4e-7，opacity 3e-7，其余 0）。

递归证据：

- frame 0：`card-b` 的 `localFrame = -12`、`rendered=false`（未进入）；
  `card-a` 已渲染但子元素 opacity=0。
- frame 5：`card-a` 局部帧 5，panel/title opacity=**0.416667**（5/12）；
  frame 7 为 **0.583333**（7/12）。
- frame 12：`card-b` 进入（localFrame=0，opacity=0）；`card-a` 已 clamp 到 23。
- frame 18：`card-b` localFrame=6，panel/title opacity=**0.5**；
  frame 19 localFrame=7，opacity=**0.583333**。
- frame 30：`flow.progress = 0.5454541666…`（24→35 的 6/11）；
  frame 31 = 0.6363633333…（7/11）。
- 所有采样帧 instance rect 与 `instance.frame` 完全一致，wrapper opacity
  与期望完全一致；parent 24/60/119 → child 23（clamp 生效）。

### 稳定性（`--repeat 2`）

两个示例的每个采样帧：

- 第二次截图与第一次 **PNG 字节完全相同**；
- 逐像素 `diffPixels = 0`、`maxDiff = 0`；
- 两次 `inspect()` 的 JSON **完全相同**（semanticEqual=true）。

也就是说，在本环境下暂停 WAAPI + `currentTime` seek + 两帧 rAF 的截图是
字节级稳定的；没有出现需要解释的浏览器截图抖动。

### 差异原因

1. **字体 fallback（主导）**：artifact 的
   `"Inter, system-ui, sans-serif"` 在 Edge 下解析为 Segoe UI / 系统中文字体，
   resvg 的 fontdb 走另一套 fallback。中文字形轮廓和 advance 不同，导致
   text 区域 `>32` 占 6%–32%，`max=224` 也来自字形边缘。
   示例的文本行宽来自编译期 Fake MeasurementProvider，真实字体下字形还可能
   略超出 artifact 记录的 text frame，因此少量字形像素落在 `outside` 桶里。
2. **形状描边/圆角抗锯齿**：outside `>32` 仅 0.03%–0.38%。逐行统计显示主要
   集中在卡片上下边缘与圆角、以及合成用例的椭圆/折线边缘。实现上用
   “外扩 `w/2` 的 border ring” 复刻 SVG 居中描边；普通 CSS border/outline
   会被 Chromium 吸附到内侧并让整条边差 1px，已排除。
3. **背景口径**：两边都使用 Artifact 声明的背景；对比代码仍合成到白色以兼容历史输出。
   frame 0 全部元素 opacity 0，因此差值为 0，反过来验证了合成口径本身。

## 补充验证（非必需输入）

额外用合成输入验证了本包未在官方示例中出现的代码路径（生成物在
`out/synthetic/`，被 `.gitignore` 忽略）：

1. 在 `examples/out/artifact.json` 上追加 `ellipse`、开放 `path`
   （polyline）、闭合 `path`（polygon）：Track A + WAAPI 对比
   **285/285 语义 PASS**，MAE 2.1580，outside `>32` 0.2945%。第 0 帧无
   opacity 动画的静态椭圆/折线造成 20 个像素 `>32`（max 36），属于边缘
   AA，不是几何偏差。
2. 在 `composition-bundle.json` 的父 artifact 上追加
   `card-a.opacity` / `card-b.opacity` 父实例轨道：**436/436 语义 PASS**
   （instance-opacity 16/16），MAE 1.7086，outside `>32` 0.0609%。
   这验证了父 group opacity 与子节点内部 opacity 的乘性叠加和 Track A
   的 `<g opacity>` 一致。

## 给主进程的接线建议（未修改根 `package.json`）

根目录不需要新增依赖；本包自带 `package.json` / `package-lock.json`。
建议由主进程确认后加：

```json
{
  "scripts": {
    "waapi:install": "npm --prefix backend-waapi install",
    "waapi:typecheck": "npm --prefix backend-waapi run typecheck",
    "waapi:render:artifact": "npm --prefix backend-waapi run render -- --artifact ../examples/out/artifact.json --out out/artifact --frames 0,5,7,12,14,22,45,68,89 --repeat 2",
    "waapi:compare:artifact": "npm --prefix backend-waapi run compare -- --waapi out/artifact --track-a ../renderer/out/artifact --artifact ../examples/out/artifact.json",
    "waapi:render:bundle": "npm --prefix backend-waapi run render -- --artifact ../examples/out/composition-bundle.json --out out/composition-bundle --frames 0,5,7,12,18,19,24,30,31,60,90,119 --repeat 2",
    "waapi:compare:bundle": "npm --prefix backend-waapi run compare -- --waapi out/composition-bundle --track-a ../renderer/out/composition-bundle --artifact ../examples/out/composition-bundle.json",
    "waapi:selftest": "npm --prefix backend-waapi run selftest",
    "verify:waapi": "npm run build && npm --prefix backend-waapi run typecheck && npm --prefix backend-waapi run selftest"
  }
}
```

前置条件：

- `npm --prefix backend-waapi install`；
- 系统安装 Microsoft Edge（本环境 157.0.4341.60），不需要 `playwright install`；
- `renderer/out/artifact` 与 `renderer/out/composition-bundle` 已由 Track A
  生成（`npm run render:artifact` / `npm run render:bundle`）。

注意：`npm --prefix backend-waapi` 会把脚本的 cwd 设为 `backend-waapi/`，
所以上面的 `../examples/...`、`../renderer/...`、`out/...` 都相对该目录解析。
