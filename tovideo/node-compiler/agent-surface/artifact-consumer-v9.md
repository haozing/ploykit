# Artifact consumer profile v9（reference-svg-v9@1）

> 面向外部宿主（ploykit / Go + 浏览器）的唯一消费规格。Artifact 是纯数据；宿主不得执行
> 产物里的任何逻辑，不得在渲染期重新测量文本、重新换行或重新求解布局。

## 0. 输入与版本

- `ArtifactBundle`（JSON，protocol 9）+ `NodePackageManifest`（manifestVersion 1）。
- `manifest.bundleHash` 认证整棵递归 Bundle；`manifest.bundleBytesSha256` 认证实际存储字节。
  两者不得互相冒充；校验失败即拒绝。宿主可按本规格的 canonical JSON（键排序、ECMAScript 数字/字符串编码）
  **重算 bundleHash** 并与 manifest/NodeRef 比对（ploykit Go 侧已实现并通过真实导出包对拍）。
- 宿主窗口 `[S,E)` 由宿主决定：`S = AtFrame` 或 `BeatFrame(AtBeat)`，`E = S + artifact.temporal.frameCount`。
  节点内部帧 `local = hostFrame - S`。

## 0.1 页面底色（`manifest.background`，必填）

`manifest.background` 是**导出方对「谁画页面底色」的显式表态**，取值二选一：

| 取值 | 含义 | consumer 行为 |
|---|---|---|
| `page` | 该节点是整页场景 | 把 `artifact.scene.style.background` 画成一张不透明的、铺满 `scene.viewport` 的矩形 |
| `transparent` | 该节点是宿主画布上的一层（角色、光柱、标题、角标…） | **永不**画自身的页面底色，无论 artifact 的 style 写了什么、宿主把它摆在哪 |

规则：

- 字段在 manifest 里**必填**，取值只能是这两个；缺失或其它取值一律拒绝（严格解码）。
- 宿主**不得**从摆放位置、元素尺寸或浏览器布局测量去推断它。早期宿主曾用「节点在 (0,0) 且外框≈画布」
  猜测节点是否拥有页面——挪开 1px 背景就静默消失、多个全屏节点各画一层不透明底。该推断已删除。
- `background` 只描述**根节点**。递归子节点（`children[i]`）永远是父画布上的一层，不画页面底色。
- `background: "page"` 而 `scene.style.background` 缺省/为空时不画底色（没有可画的颜色），不报错。
- 改 `background` 不改变 `bundleHash` / `bundleBytesSha256`：它是 manifest 侧的声明，不参与 bundle 的内容寻址。
  同一个 bundle 既可以当整页场景导出，也可以当一层导出。
- 导出方判定依据：节点的元素铺满它自己的 viewport 且它作为整页被放置 → `page`；节点会被摆在画布的局部位置 → `transparent`。

## 1. 时间与运动

- 帧域：`[0, frameCount - 1]`；窗口判定统一 `S <= hostFrame < E`。
- `motion.tracks`：`target = "<base>.<property>"`，`property` 属于
  `opacity/progress/translateX/translateY/scaleX/scaleY/rotation`。
- keys 严格递增；帧间线性插值；首键前与末键后 `hold`。
- 未声明属性使用默认值：opacity 1、progress 1、translate 0、scale 1、rotation 0。
- 变换顺序：`translate → rotate → scale`，原点为元素 frame 中心。

## 2. 元素

- `rect`：fill/stroke/strokeWidth/radius，frame 为节点局部坐标。
- `ellipse`：frame 内切椭圆。
- `text`：`lines[{text,width}]` 已定，**不重排**；基线
  `baseline = frame.y + 0.8 * fontSize + index * fontSize * lineHeight`；
  默认 `font-weight: 400`；`align` 决定 text-anchor。
  `fontFamily` 是**不透明 artifactFamily**（可能是 CSS 字体栈）；宿主可按显式绑定映射成
  自己的 concrete family，但不得重新测量/换行。
- `image`：`fit` 取 contain/cover/fill，居中映射；`src` 是宿主资产键，禁止外部 URL。
- `path`：points/closed/stroke/fill；长度按折线累加。
- `shape`：只消费已解析 `paths`，不解释 ShapeDefinition。

## 3. 关系

- `relations[].parts`：path / region / text；path 支持 dash（`strokePattern`）与
  `markerEnd`（arrow/none）。
- `draw progress`：轨道 `<relationId>.progress`，按路径弧长截取；缺省 1（完整画出）。
- 标签：`label.frame/lines/fontFamily/fontSize` 已定；显现阈值按 artifact 记录。

## 4. 递归实例

- `children[i]` 与 `artifact.scene.instances[i]` **顺序与数量一致**。
- 实例 frame 为子节点局部坐标原点；`frameOffset` 平移子边界事件。
- 父级 opacity 与子级 opacity 相乘；不得重排、不得拉伸（只允许原生尺寸或整数一致缩放）。
- 子节点的 named anchors（`boundary.anchors` 的任意键）与 standard anchors 同等消费。

## 5. 边界与事件

- `boundary.anchors`：point（named 与 standard 并存）；
- `boundary.events`：窗口 map；`enter` 必在；`complete` 是独立事件，不等于末帧；
- `capabilities.required` 是宿主必须提供的渲染能力（见 §6；宿主逐个校验，不支持的明确拒绝）。
- `capabilities` 的形状是 `{ "required": Capability[], "optional": Capability[] }`；`Capability` 的取值域由
  node-compiler 的 `contract/vocabulary.ts#CAPABILITIES` 给出（封闭词表）。

## 6. 能力校验与必须拒绝（profile v1）

宿主加载器（ploykit Go）在哈希/结构校验之后，对**根 artifact 与每个递归子 artifact** 的
`capabilities.required` 逐个核对下面的表。`capabilities.optional` 目前没有任何 fixture 使用，宿主不据此放行或拒绝。

| 能力 | 宿主（`reference-svg-v9@1`） | 依据 |
|---|---|---|
| `rect` / `ellipse` | 支持 | §2：`drawElement` 的 rect/ellipse 分支 |
| `text` / `text-metrics` | 支持 | §2：`drawText`，按已定 `lines` 直出，不重排不重测 |
| `image` | 支持 | §2：`<image preserveAspectRatio="xMidYMid meet">`（即 contain；artifact 的 `fit` 字段宿主不读） |
| `svg-path` / `stroke-draw` | 支持 | §2 `path`/`shape`、§3 关系：按折线直出，按弧长截取 draw progress |
| `affine-transform` | 支持 | §1：`translate → rotate → scale`，原点为元素 frame 中心 |
| `rough-path` | 支持 | 粗糙几何由编译器**预先烘进** points；宿主只是照画折线 |
| `line-boil` | **显式降级（static-fallback）** | 见下 |
| `video-frame-sampling` | **拒绝** | 宿主没有视频元素绘制分支 |
| `video-playback` | **拒绝** | 宿主没有视频元素绘制分支 |
| 词表外的任何值 | **拒绝** | 封闭词表 |

### 6.1 `line-boil`：宿主是静态降级，不是支持

参考后端（`node-compiler/renderer`）实现了 `boil-polyline@v1`：按 `scene.style.lineBoil`（algorithm / amplitude / cadence）
逐帧抖动折线顶点，所以 golden 里的线条是沸腾的。**宿主 consumer 没有实现任何沸腾算法，画的是静态折线。**

宿主接受 `line-boil` 仅当同时满足：

1. `scene.style.lineBoil` 存在且 `algorithm === "boil-polyline@v1"`（compiler 的 hand-drawn 系样式在声明该能力时一并写入）；
2. 该 artifact 属于 hand-drawn 样式的 `static-fallback` 降级规则
   （`solver/style/hand-drawn.ts`：*Without line-boil the backend keeps the static rough path, which is still deterministic*）。

满足时加载器**接受**该包，但在结果里如实上报 `degraded: ["line-boil"]`——这是一次有记录的降级，不是支持。
声明了 `line-boil` 却没有配套的 `scene.style.lineBoil`（无法确认降级来源）→ 拒绝。

**已知后果（未关闭）**：hand-drawn 节点在宿主里的线条不沸腾，与参考 golden 存在逐帧像素差；现有像素门禁用
MAE 阈值吸收了这部分差异。这是宿主能力的真实缺口，不是加载器应当静默吞掉的东西。

### 6.2 必须拒绝（profile v1）

- `video-frame-sampling`、`video-playback`：稳定错误 `unsupported capability "<name>"`，不得静默忽略。
- `capabilities.required` 里出现封闭词表以外的值、或 `capabilities` 不是 `{required, optional}` 形状：拒绝。
- 未知字段、未知 easing、缺失资产、hash 不符、字体缺失、帧率不匹配：失败关闭。
- `manifest.requirements` 与 `artifact.requirements` 不一致：拒绝（宿主只比对两者相等，不单独解释 requirements）。

## 7. Golden 与容差

- 硬契约是**语义 JSON**（`consumer-vectors` 的 tracks/elements/instances/relations 状态），不是像素。
- 建议容差：progress 1e-9；opacity 1e-6；geometry ≤0.02–0.05px；transform 1e-6（同栈）。
- 像素：同光栅器（resvg 家族）重复渲染可做字节断言；跨 resvg/capx 差异只记录。

## 8. 确定性

- 渲染期不得访问网络、读取系统时间、使用随机数或重新请求数据。
- 同一 bundle + 同一帧，任意 seek 顺序必须得到同一状态；宿主不得在节点内部保存逐帧隐性状态。
- **浏览器集成注意**：截帧管线（capx）可能直接调用 `window.__timelines[...].pause(t,false)` 而不经过 `player.seek`；
  消费器必须挂 timeline `onUpdate` 取得当前帧。只有节点、没有宿主动画的时间线时长为 0，`pause(t)` 会被 GSAP 钳到 0，
  因此节点窗口必须保留 visibility set 作为时长锚点。
