# 作者观察契约：两套观察，不能混

日期：2026-11-20

## 为什么要分

把“使用期看整体”和“扩展期看细节”合成一个工具，会逼设计 Agent 去调它不该调的细节，侵蚀扩展与作者的边界。两套观察的消费者、问题、粒度、失败处理都不同。

## 模式 A：authoring-review（使用期，粗）

- 消费者：设计 Agent / 人。
- 问题：整体画面成立吗？节奏对吗？重点清楚吗？
- 输入：Node Intent + Node Context。
- 输出：
  - 关键帧拼图（`enter.start` / `enter.end` / `emphasis` / `complete` / 最后一帧，缺失时回退）；
  - 运动条（`enter` 窗口均匀 8–12 帧）；
  - 粗检查：整体溢出、文本块重叠、安全区（可选）、对比度、意图覆盖；
  - 结论：`PASS / WARN / FAIL`。
- 信息预算（硬约束）：
  - 不给逐像素 diff；
  - 不给 anchor 精确坐标；
  - 不给“往左移 3px / 字号减 2”这类调参建议；
  - 只回答“整体行不行”。
- 发现细节问题：记为 `EXTENSION_DEFECT`，路由给扩展作者；使用期不改 Intent 去补偿。
- 禁止：读取或渲染扩展内部 fixture；判断字距、线帽、圆角一致性等细节。

## 模式 B：extension-conformance（扩展期，细 + 边界）

- 消费者：扩展作者（人/Agent）。
- 问题：这个原语的契约、几何、边界、确定性成立吗？
- 输入：Node Definition / Shape / 算法实现。
- fixture 矩阵：
  - 尺寸：`small` / `medium` / `large`；
  - 视口：16:9 / 9:16 / 1:1；
  - 文案：短 / 长 / CJK / Latin；
  - 输入：合法 / 缺省 / 非法 / 极端值。
- 断言：
  1. 定义声明的 anchors/events 与 Artifact 实际发布的一致；`enter` 必须存在，未声明的不能泄漏；
  2. 所有 element 的 frame 落在节点 viewport 内，或命中显式声明的 overflow 规则；
  3. 文本行数与 frame 的关系成立，不出现静默裁切；
  4. 同输入两次编译产物 deep-equal（确定性）；
  5. 非法输入返回诊断，不崩溃、不产半成品；
  6. `requirements` 只包含真实需要的 capability；
  7. 不声明宿主级语义（transition/narration/audio），不 import 编译器内部。
- 输出：
  - `conformance.json`：逐条 PASS/FAIL + 证据；
  - `preview.svg`：每个尺寸/视口一个 panel，标注 bounds/anchors；
  - `golden/*.json`：归一化几何/时间摘要，可读 diff；
  - 边界报告：`{ declared, observed, contained, maxOverflowPx, imports, requirements }`。
- 禁止：判断整段视频的叙事、构图、节奏；那是模式 A 的事。

## 边界报告的三层含义

| 边界 | 检查 |
| --- | --- |
| 公开节点边界 | 声明 vs 实际 anchors/events；未声明不泄漏；`enter` 存在 |
| 几何边界 | bbox containment、文本溢出、极端宽高仍有限 |
| 代码/责任边界 | 只访问允许的注册表/上下文；不 import 内部或宿主概念 |

## 文件所有权（并行 lane）

| Lane | 目录 | 允许修改 |
| --- | --- | --- |
| A | `authoring-review/` | 仅此目录 |
| B | `extension-conformance/` | 仅此目录 |
| C | `spikes/hypit-adapter-spike/` | 仅此目录，且不得修改 `hypit/` |

所有 lane 共享约束：

- 只通过 `semantic-node-compiler` 的公开入口消费核心；不得相对导入 `node-compiler/src`；
- 不修改现有包、脚本、报告；
- 默认确定性，不调用网络、不调用 LLM；
- 新包用 `private: true` + `file:../node-compiler` 依赖。

## MCP 暴露（只暴露模式 A）

### `review_intent`（模式 A，唯一进入 Agent 工具面的观察）

- 输入：`{ intent, context, safeZone? }`
- 输出：
  - `text`：`{ summary, checks, diagnostics, frames, artifactSummary }`
  - `image`：contact sheet（PNG）
  - `image`：motion strip（PNG）
- 不返回：逐像素 diff、anchor 坐标、调参建议。

### 模式 B 不进入 MCP

`extension-conformance` 是**扩展作者的工具**，通过 CLI / 测试套件在扩展仓库或 CI 里运行，不作为 Agent 工具暴露。理由：

- 如果设计 Agent 能直接跑/读 conformance 细节，它会开始用扩展级指标反推设计，边界再次被侵蚀；
- 扩展作者需要的是完整的 fixture、黄金产物和边界报告，这些是开发期产物，不是每次设计都要看的；
- 设计 Agent 最多看到一个只读结论：该 definition 已通过 conformance（由注册表/CI 提供），不看到内部指标。

### 接线约束

- `review_intent` 由 **`authoring-review` 自己的 MCP server** 提供（`authoring-review/mcp/server.mjs`），不塞进 `node-compiler/agent-surface`；
- 原因：`node-compiler` 必须保持独立仓库可构建，不能依赖兄弟目录；Agent 配置两个 MCP server 即可；
- `authoring-review` 的 MCP server 只 import 自己的 built `dist/index.js` 与 MCP SDK；
- `extension-conformance` 保持 CLI/测试工具形态，不增加 MCP 依赖；
- MCP 工具失败返回结构化 `isError`，不让进程崩溃。

## 验收

- A：CLI 能对内置示例 Intent 产出 `contact-sheet.png`、`motion-strip.png`、`review.json`；≥6 用例。
- B：CLI 能对 `card` 与 `bar-chart` 产出 `conformance.json`、`preview.svg`、`golden/`；≥8 用例。
- C：产出 Hypit 接入报告 + 组件骨架 + 明确未决问题；不跑 Hypit 构建。
