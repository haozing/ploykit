# renderer — Node Artifact 真实渲染后端

把 `semantic-node-compiler` 的编译产物变成真实视频的参考后端：

```text
NodeArtifact / ArtifactBundle (JSON)
        │  parseArtifact / parseBundle（dist/artifacts.js）
        ▼
   svg.ts（协议消费：轨道采样 / hold / draw / line boil / 递归子节点）
        ▼
   SVG 文档（每帧）
        ▼  @resvg/resvg-js（原生 Rust SVG 光栅化）
   RGBA 像素 ──► frame-0000.png ... frame-NNNN.png
        │            │
        │            └──► manifest.json（SVG hash + raw RGBA SHA-256）
        ▼
   ffmpeg/libx264 ──► out.mp4
```

它是**独立包**：只 import 编译产物的公开入口：

- `../dist/artifacts.js`：`parseArtifact` / `parseBundle` / `artifactHash` / `bundleHash`
- `../dist/index.js`：`rationalToNumber` 与 Artifact 协议类型
- `../dist/algorithms.js`：`boilPolyline` / `seedFrom`（纯算法工具）

不 import `../src/**`，也不 import `../examples/svg-adapter.ts`。

## 依赖与环境

- Node.js >= 22（本仓库在 v22.19.0 验证）
- `npm install`（本目录内独立安装）：`@resvg/resvg-js`、`tsx`、`typescript`、`@types/node`
- `ffmpeg` 在 PATH 上（仅 `--video` 需要；本机验证使用带 libx264 的 ffmpeg）

```bash
# 先在编译器根目录把 dist 构建到最新（renderer 运行时只读 dist）
cd .. && npm run build && cd renderer

npm install
npm run typecheck
```

## 协议版本

本渲染器消费 **Artifact Protocol v3**：

- 每个 `MotionTrack` 必须声明 `easing`，当前只支持 `linear`；遇到未知曲线显式失败。
- 页面背景来自 `scene.style.background`；子 bundle 不重复绘制。
- `validateArtifact` 会拒绝 target 指向不存在对象或属性类型不匹配的 track。

## 用法

```bash
# 单节点 Artifact -> PNG 序列 + manifest
npm run render -- --artifact ../examples/out/artifact.json --out out/artifact

# 递归 Bundle -> PNG 序列 + manifest + MP4
npm run render -- --artifact ../examples/out/composition-bundle.json --out out/composition-bundle --video

# 等价于 --video 的快捷 script
npm run video -- --artifact ../examples/out/artifact.json --out out/artifact

# 确定性检查：同一输入渲染两次，逐帧比较 raw RGBA / SVG / manifest
npm run check -- --artifact ../examples/out/artifact.json

# 真实测量器自检：编译期换行 vs 最终光栅化的 ink 宽度
npm run measure:check
npm run check -- --artifact ../examples/out/composition-hand-drawn-bundle.json --out out/check-hand-drawn
```

CLI 参数：

| 参数 | 说明 |
| --- | --- |
| `--artifact, -a <file>` | 叶子 `NodeArtifact` JSON 或递归 `ArtifactBundle` JSON（自动识别并严格校验） |
| `--out, -o <dir>` | 输出目录；写入 `frame-####.png`、`manifest.json`、可选 `out.mp4` |
| `--fps <n>` | 输出帧率覆盖；缺省使用 `artifact.temporal.frameRate`（视频缺省也用该值） |
| `--video` | 用 PNG 序列编码 `out.mp4` |
| `--help, -h` | 帮助 |

帧范围固定为 `0 .. frameCount-1`，文件名 `frame-0000.png` 起 4 位补零。

## 输出

```text
out/<name>/
├── frame-0000.png ... frame-####.png
├── manifest.json
└── out.mp4            # 仅 --video
```

`manifest.json`（无时间戳、无输出路径，可逐字节比较）：

```json
{
  "renderer": "@semantic-node-compiler/renderer@0.1.0",
  "inputKind": "artifact",
  "artifactHash": "d4cd1a36...",
  "bundleHash": null,
  "frameCount": 90,
  "viewport": { "width": 960, "height": 540 },
  "fps": 30,
  "frameRate": { "numerator": 30, "denominator": 1 },
  "frames": [
    {
      "frame": 0,
      "svgSha256": "5e40ddf4...",
      "rgbaSha256": "11283ef7...",
      "width": 960,
      "height": 540,
      "pngBytes": 3184
    }
  ]
}
```

- `svgSha256`：该帧 SVG 文本（UTF-8）的 SHA-256。
- `rgbaSha256`：resvg 输出的 **raw RGBA** 像素缓冲区的 SHA-256，是确定性的判定依据。
- `pngBytes`：PNG 字节数，仅信息性字段；PNG/MP4 编码字节不作为确定性依据。

## 渲染器实现的协议规则

1. **Motion Track hold**：`frame <= 首 key` 取首值，`frame >= 末 key` 取末值，中间线性插值；缺省 opacity/progress 为 1，transform 缺省 translate=0、scale=1、rotation=0。transform track 以元素 frame 中心为原点，固定按 `translate → rotate → scale` 合成；静态 frame 不随帧重排。
2. **relation draw progress**：先按 `relation.id.progress` 采样，再按弧长截断 polyline；`progress <= 0` 不画。
3. **relation label 的揭示规则**：只有 `progress * relation.length >= label.anchorLength` 时才绘制标签；没有 `relationId.progress` 轨道视为 `progress = 1`。标签逐行使用与 `text` 相同的基线公式 `frame.y + fontSize*0.8 + i*fontSize*lineHeight`，水平位置由 `label.align` 映射（start→`text-anchor="start"`、center→`middle`、end→`end`），颜色直接取 `label.fill`。标签不会先于连线出现。
4. **元素类型**：`rect`（含 radius）、`ellipse`、`text`（使用 Artifact 已测量的 `lines`）、`image`（无资产解析器时为占位框）、`path`（closed 用 polygon，open 用 polyline）。
5. **hand-drawn**：`roughPath` 已在编译期烘焙进 points，渲染器不重复粗糙化；每帧按 `scene.style.lineBoil` + `seedFrom(scene.style.seed, elementId|relationId)` 调用 `boilPolyline`，端点不动。
6. **递归 Bundle**：按 `scene.instances[i]` 与 `children[i]` 一一对应；子节点用 `translate(instance.frame.x, instance.frame.y)` 偏移；`frameOffset` 映射局部帧，超出子节点范围后 hold 最后一帧；父级 `instance.opacity` 轨道作用于整个子组（group opacity）。
7. **capability gate**：渲染前递归收集 `artifact.requirements`；如果出现渲染器未声明的能力，直接失败，绝不静默降级。支持：`rect` / `ellipse` / `text` / `image` / `svg-path` / `text-metrics` / `rough-path` / `stroke-draw` / `line-boil` / `video-frame-sampling` / `affine-transform`。
8. **视频**：协议 v3 起 `scene.style.background` 是 Artifact 自己声明的 `#rrggbb`，PNG 帧自带不透明背景；H.264/yuv420p 不需要额外透明合成，仍用 `pad` 保证奇数尺寸能被 libx264 接受。

## 真实测量器（measurement.ts）

`createResvgMeasurementProvider()` 实现 SPI 的 `MeasurementProvider`，用**同一个 resvg 光栅化引擎**测文本：

- 行宽 = 该行渲染后的 ink 宽度（像素），与后端绘制时一致；
- 高度 = `行数 × fontSize × lineHeight`，与两个后端的基线公式一致；
- 换行使用**前缀哨兵**批量测宽：一次光栅化 `"prefix + x"` 序列，行宽取 `W[end] - W[start]`，避免逐候选行加载系统字体；
- `identity()` 的 `fontFingerprint` 由系统字体目录的“文件名 + size”元数据 + resvg 版本派生（不是字体内容哈希，见局限）；
- `measure:check` 会独立光栅化 Artifact 的每一行，断言发布宽度与像素 ink 宽度一致，并检查 provenance 的 measurement 身份。

```bash
npm run measure:check
# identity: resvg-measurement@1
# max line width delta: 0
# TEXT_TRUNCATED diagnostics (fatal): 0
# TEXT_OVERFLOW_RECORDED diagnostics (warning ledger): 0
# RESULT: PASS
```

它证明“编译期换行 == 渲染期换行”在本机同一字体集下成立；不证明跨机器/跨字体版本一致，也不覆盖字重/基线（Artifact 未携带）。生产 provider 应从真实字体文件/引擎版本派生 fingerprint，并与最终光栅化保持一致。

## 确定性检查（check.ts）

对同一输入在两个目录各渲染一次，逐帧比较：

- raw RGBA SHA-256（主要判据）
- 每帧 SVG SHA-256
- `manifest.json` 字节（不含任何输出路径，所以可以直接比较）
- PNG 字节（信息性；不同也不判失败）

任一不一致退出码为 1。`--out` 指定检查根目录，实际输出到 `<base>/run-a` 与 `<base>/run-b`。

## 本次验证记录

环境：Windows 10.0.26200 / Node v22.19.0 / @resvg/resvg-js 2.6.x / ffmpeg N-117763。

| 输入 | 帧数 | 结果 | 产物 |
| --- | --- | --- | --- |
| `examples/out/artifact.json` | 90 | `check` PASS：manifest / SVG / raw RGBA 全一致 | `out/artifact/out.mp4`（45,155 B，3.000 s，h264 yuv420p 960x540 30fps） |
| `examples/out/composition-bundle.json` | 120 （2 个递归子节点） | 渲染成功 | `out/composition-bundle/out.mp4`（25,802 B，4.000 s，h264 yuv420p 960x540 30fps） |
| `examples/out/composition-hand-drawn-bundle.json` | 120 | `check` PASS：含逐帧 line-boil 的 raw RGBA 全一致 | `out/check-hand-drawn/` |

补充证据：

- `out/artifact/manifest.json` 与更早一次独立进程渲染的 `out/check/run-a/manifest.json` 逐字节相同。
- 单帧渲染耗时约 0.4–0.55 s（960×540，含系统字体加载）；90 帧约 50 s，120 帧约 49–57 s。
- MP4 经 `ffprobe` 校验：`nb_frames` 与 `frameCount` 一致，`r_frame_rate=30/1`，时长 = 帧数 / 30。
- 额外用合成 Artifact（在示例结构上追加 `ellipse`、`image` 占位、开放 `path`、闭合 `path` 各一个）验证了全部元素类型的 SVG 输出与光栅化（临时文件已删除，未进入交付物）。

## 它证明了什么

- 编译产物是**可被独立后端消费**的：不需要 `src/**`，不需要编译器运行时，不需要 DOM。
- Artifact 的 motion / temporal / scene / bundle 信息足以逐帧重建动画，包括递归子节点、父实例透明度、draw 进度与 hand-drawn line boil。
- 同一 Artifact 的帧像素可复现：两次独立渲染的 raw RGBA 逐帧 SHA-256 完全一致。
- 可以产出可播放的 H.264 MP4。

## 局限与不证明的内容

- **不证明 WAAPI/AnimationBackend 一致**：这是一条 SVG 光栅化路径，不是 WAAPI 后端；SPI 的动画会话一致性不在本检查范围内。
- **PNG/MP4 字节不是确定性依据**：判据是 raw RGBA 帧像素；编码器版本/参数变化会改变字节，但不影响本结论。
- **文本字体**：resvg 使用系统字体与 fallback。Artifact 里的行宽来自编译器注入的 MeasurementProvider；示例使用的是 Fake 测量器，因此真实字体下的换行/宽度可能和编译期不同（本仓库的示例卡片标题就出现了换行差异）。生产环境必须注入与最终光栅化一致的测量器。
- **image**：Artifact 只记录 `assetId` / `mimeType` / `hash` / 内在尺寸，没有 URL 或图片字节；CLI 没有资产映射，因此一律画占位框。`fit` 仅在调用方提供 `resolveAsset` 时映射为 `preserveAspectRatio`（contain/cover/fill），渲染器本身不做裁剪计算。
- **跨机器不承诺像素一致**：字体、fontconfig/fontdb、SVG 光栅化库版本变化都可能改变像素；本结论限定在同一环境、同一依赖版本。
- **line boil 的跨后端一致性**：Artifact 只携带参数与种子，没有声明算法 id/版本；本渲染器复用了 `dist/algorithms` 的 `boilPolyline` / `seedFrom`，其他后端必须采用同一算法才可能得到相同像素。
- **不是 SPI RenderBackend 实现**：本包是 CLI 证明工具，不做 `AnimationSession` / `RenderBackend` 接口与一致性套件；capability 检查是显式失败，但不是完整 SPI 契约。
- **背景**：页面底色来自 `artifact.scene.style.background`（v3），不是后端硬编码；需要透明通道时把 `background` 设为 `false` 并自行处理 alpha。
- **父实例 opacity**：按 group opacity 实现（与参考适配器一致）；协议未明确是 group compositing 还是逐子元素相乘。
- **帧号约定**：本渲染器把 `frameCount` 当作数量，渲染 `0..frameCount-1`；`examples/svg-adapter.ts` 的 clamp 到 `frameCount`（多一帧）属于参考实现的宽松处理，本实现不复刻。

## 给主进程的接线建议（未修改根 package.json）

根目录不需要新增依赖；renderer 自带 `package.json` / `package-lock.json`。建议在根 `package.json` 增加（需主进程确认后接线）：

```json
{
  "scripts": {
    "render:artifact": "npm --prefix renderer run render -- --artifact examples/out/artifact.json --out renderer/out/artifact",
    "render:bundle": "npm --prefix renderer run video -- --artifact examples/out/composition-bundle.json --out renderer/out/composition-bundle",
    "check:render": "npm --prefix renderer run check -- --artifact examples/out/artifact.json",
    "verify:render": "npm run build && npm --prefix renderer run typecheck && npm --prefix renderer run check -- --artifact examples/out/artifact.json"
  }
}
```

前置条件：`npm --prefix renderer install` 一次；`--video` 需要 PATH 上有 ffmpeg（含 libx264）。CI 若不预装 ffmpeg，可只跑 `render` / `check`，确定性结论不依赖视频编码。
