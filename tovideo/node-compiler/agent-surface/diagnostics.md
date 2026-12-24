# 诊断码目录（semantic-node-compiler v2）

本目录由 `src/**` 的 `code: '...'`、`error('...')`、`throw new XxxError('...')` 与 provider outcome 选项逐条核对生成。**诊断码是稳定契约**：Agent 应按 code 做分支，不要匹配 message。

## 0. 先读：诊断的形状与定位约定

```ts
interface Diagnostic {
  code: string;          // 稳定错误码，本目录的主键
  phase: 'intent' | 'definition' | 'layout' | 'boundary' | 'context'
       | 'spatial' | 'temporal' | 'motion' | 'capability' | 'backend';
  severity: 'error' | 'warning' | 'info';
  path: string;          // 节点局部 JSON 路径，如 $.children[0].fill
  ref?: string;          // 相关 id（元素/关系/动效）
  message: string;       // 面向调用方的说明
  detail?: string;       // 面向开发者的细节（允许字段、期望值、候选数等）
  degraded?: boolean;    // 软降级：ok:true 但语义已变化
}
```

编译结果：

```ts
type CompileResult =
  | { ok: true;  artifact: NodeArtifact; children: ArtifactBundle[]; diagnostics: Diagnostic[] }
  | { ok: false; errors: Diagnostic[]; diagnostics: Diagnostic[] };
```

规则：

- `ok:false` 时 `errors` 只含 severity=`error` 的诊断；**硬错误绝不返回半成品 artifact**。
- `ok:true` 仍可能带 `warning` / `info`（如 `MOTION_COMPRESSED`、`SPATIAL_ANCHOR_AUTO`）；`degraded:true` 表示发生了明确、可接受的降级。
- **严格全函数模式**（`defaults.strictTotality`，Task 11）：`TEXT_TRUNCATED` / `LAYOUT_MEASUREMENT_UNCONVERGED` / `LAYOUT_CHILD_OUTSIDE_CONTAINER` / `MOTION_ENVELOPE_CLIPPED` 这四类"计算失败"型降级转为 **error**（不返回 artifact）；语义折衷类（`SIZE_CLAMPED`、`PLACEMENT_DEGRADED`、`RELATION_LABEL_*`、`MOTION_COMPRESSED` 等）在所有模式下保持 warning。`TEXT_TRUNCATED` 在测量/布局重测收敛后仍是 error，严格模式只是继续把它列为 blocker；`TEXT_OVERFLOW_RECORDED` 是"记账"级 warning，**不在** blocker 清单里（任何模式都不拦）。清单单一来源：`src/compiler/defaults.ts` 的 `STRICT_TOTALITY_BLOCKERS`。
- `path` 是**节点局部**路径：父节点编译子节点失败时，编译器会在子诊断路径前加 `$.children[<index>]`。
- 文本溢出诊断（`TEXT_TRUNCATED` / `TEXT_OVERFLOW_RECORDED`）的 `detail` 是空格分隔的 `key=value`，可稳定解析：`axis=width|height`、`needed`、`available`、`lines`；宽度轴另有 `lineCountChanged=true|false`，高度轴另有 `inkBottom` 与 `glyphClipped=true|false`。两者都带 `previousCode=TEXT_OVERFLOW`，便于从旧码迁移的工具做映射；**代码分支请用新 code，不要匹配 detail**。
- 同一码可能出现在多个阶段（例如 `DUPLICATE_ID` 在 intent 与 spatial 各查一次）。本目录按阶段分组，并在备注中说明重复来源。
- `INTENT_*` 全部来自结构校验，phase 恒为 `intent`（即使码名听起来属于 layout）。
- 以 `ARTIFACT_*` 开头的码来自 `artifacts.js` 的 ABI 校验/存储，不在 `compile()` 主流程内；`validate_artifact` MCP 工具会原样返回，phase 默认 `boundary`。

---

## 1. phase: intent（结构校验，不可信输入的入口）

| code | 级别 | 触发条件 | path 形态 | 修复建议 |
| --- | --- | --- | --- | --- |
| `INTENT_TYPE` | error | 字段类型不符：应为 object/array/string/有限数/安全整数/boolean/paint 字符串 | `$.children[0].size`、`$.layout.mode`、`$.timeline.instants[0].at` | 按 schema 修正类型；帧数必须是安全整数，尺寸/坐标必须是有限数 |
| `INTENT_REQUIRED` | error | 缺少必填字段（`specVersion`、`nodeId`、child 的 `id`/`type`、text 的 `text`、image 的 `asset`、path 的 `points`、relation 的 `id/type/from/to`、endpoint 的 `ref`、motion 的 `preset/target`、window 的 `id`、instant 的 `id/at`、extent 的 `id/frameRate/frameCount`） | `$.children[0].type`、`$.relations[0].from.ref` | 补字段；不要把必填值写成 `null` |
| `INTENT_UNKNOWN_FIELD` | error | 出现闭集之外的字段（根、layout、child、place、offset、relation、endpoint、motion、timeline、window、instant、extent、frame、duration、temporal object 全部 strict） | `$.children[0].border`、`$.layout.flex` | 删除字段或改用已支持字段；`detail` 会列出允许字段 |
| `INTENT_EMPTY` | error | 要求非空的字符串为空/全空白；或 `target`/`refs`/`after`/`with` 数组为空 | `$.nodeId`、`$.motions[0].target`、`$.timeline.windows[0].from` | 给出非空值；空数组改为省略该字段 |
| `INTENT_ENUM` | error | 结构枚举值非法：layout mode/direction/align/justify、layout/group 的 `gap`/`padding` 间距档位（tight/normal/loose）、`radius` 角色（none/card/pill）、`strokeWidth` 角色（hairline/regular/bold）、role、textStyle、text align、fit、relation endpoint anchor、avoid、end.op、timeline.quantize | `$.layout.mode`、`$.layout.gap`、`$.children[1].radius` | 使用 `detail` 中列出的值；`draw` 只能用于 relation，`fade-in` 只能用于元素。size 刻度、placement anchor、relation type 与 motion preset 是 Catalog 语义值，见 `INTENT_SEMANTIC_UNKNOWN` |
| `INTENT_SEMANTIC_UNKNOWN` | error | 语义值未被所选 Algorithm Set 的 Catalog 发布：motion `preset`、relation `type`、size 刻度（`small`/`medium`/`large`；`auto`/`fill` 是结构关键字）、placement `at` anchor。允许值来自 `compiler.describeCapabilities(algorithmSetVersion).entries`，按 family 去重；`detail` 形如 `Allowed <family>: a, b, c`。motion/relation 家族没有选中实现时保留协议词表，由后续能力阶段报 `ALGORITHM_NOT_SELECTED` | `$.motions[0].preset`、`$.relations[0].type`、`$.children[0].size`、`$.children[1].place.at` | 先调用 MCP `describe_capabilities` 或 `compiler.describeCapabilities(set)` 查询当前目录，再使用 `detail` 中 `Allowed <family>` 列出的值；风格名与定义名仍分别报 `STYLE_NOT_REGISTERED` / `DEFINITION_NOT_FOUND` |
| `INTENT_RANGE` | error | 数值越界：frame 宽高必须 >0 且 ≤16384；size 数值 >0 且 ≤16384；`strokeWidth` 0<w≤64；`radius` 0..4096；`gap/padding/inset` 0..4096；path 至少 2 个点；`maxFrames >= minFrames` | `$.children[0].frame.height`、`$.motions[0].maxFrames` | 收敛数值；布局溢出优先用 `fill`/`auto`，不要靠缩小到 0 |
| `INTENT_PAINT_INVALID` | error | paint 既不是颜色 token（`text/stroke/accent/surface/background/muted`），也不是严格 `#rrggbb`。`linear-gradient(...)`、`url(...)`、`var(...)`、`rgb(...)`、3 位 hex 一律拒绝 | `$.children[0].fill`、`$.relations[0].stroke` | 改用 token 或 6 位十六进制；真实渐变属于后端样式，不是意图语言 |
| `INTENT_UNSUPPORTED_VERSION` | error | `specVersion` 不是 `"4"` | `$.specVersion` | 写 `"4"`；版本升级是破坏性变更 |
| `INTENT_NON_SERIALIZABLE` | error | intent 含 function/undefined/NaN/Infinity/bigint/类实例/环/非 plain object；根 inputs 与 node-instance inputs 同样受限 | `$.inputs`、`$.children[0].inputs.obj` | 只传纯 JSON；先 `JSON.parse(JSON.stringify(...))` 自检 |
| `INVALID_TEMPORAL_REF` | error | 时间引用既不是非负整数、`"start"`、点分字符串（1–2 段，如 `intro.end`）、`{op,refs}`，也不是 `{base,offsetFrames}`。**裸窗口/instant 名（如 `"mid"`）会被拒绝** | `$.timeline.windows[0].from`、`$.motions[0].after[0]` | 用数字帧、`"start"`、`X.start`/`X.end` 或受限对象；需要 instant 时用 `{base:"intro.start",offsetFrames:9}` 这类写法 |
| `TEMPORAL_REF_TOO_DEEP` | error | 时间引用嵌套超过 32 层 | `$.timeline.end.refs[0]` | 拆成命名 window/instant，避免深层 `op`/`base` 嵌套 |
| `INVALID_DURATION` | error | duration 对象不是 `frames/seconds/extent/motion` 中恰好一个（0 个、2 个及以上） | `$.timeline.windows[0].for`、`$.motions[0].duration` | 只保留一个时长来源；秒用 `{numerator,denominator}` 且 numerator≥0、denominator>0 |
| `INVALID_RATIONAL` | error | `seconds` 不是合法有理数（numerator/denominator 非安全整数或 denominator≤0） | `$.timeline.windows[0].for.seconds`、`$.motions[0].duration.seconds` | 用安全整数分子与非零正分母 |
| `LAYOUT_FIELD_NOT_APPLICABLE` | error | ① 非 flow 布局出现 `direction/align/justify`；② free 布局的子项出现 `size` 或 `place` | `$.layout.align`、`$.children[0].size` | ① 仅 flow 用这三个字段；② free 用 `frame`，flow/overlay 用 `size/place` |
| `UNSUPPORTED_CHILD_KIND` | error | `children[i].type` 不在 `rect/ellipse/text/image/path/node-instance/group` | `$.children[0].type` | 改用支持的元素类型；自定义组件请走 `node-instance` |
| `PATH_LAYOUT_FORBIDDEN` | error | `path` 子项出现 `size`/`place`/`frame`（任何布局模式） | `$.children[2]` | path 是自定位几何，点坐标即节点坐标；删除布局字段 |
| `LAYOUT_FRAME_REQUIRED` | error | free 布局下非 path 子项未给 `frame` | `$.children[0].frame` | 给每个非 path 子项显式 frame（含 node-instance） |
| `LAYOUT_FRAME_NOT_ALLOWED` | error | flow/overlay（或省略 layout）下子项出现 `frame` | `$.children[0].frame` | 删除 frame，改用 `size`/`place`；free 是唯一像素逃生门 |
| `TEMPORAL_WINDOW_ARITY` | error | window 未恰好声明 `from/until/for` 中的两个（0、1、3 个都不行） | `$.timeline.windows[0]` | 从三种组合中选一种：`from+until`、`from+for`、`until+for` |
| `MOTION_AMBIGUOUS_TIMING` | error | ① 同一 motion 同时有 `after` 与 `with`；② motion 有 `window` 且同时有 `after/with/duration` | `$.motions[0]` | ① 二选一；② 显式 window 时不要再写时长/相对时序 |
| `DUPLICATE_ID` | error | child id 重复；relation id 重复；relation id 与 child id 冲突 | `$.children[3].id`、`$.relations[1].id` | 全节点 id 唯一（元素、关系、实例共享命名空间） |
| `DUPLICATE_EVENT` | error | 多个 motion 发布同一 `target.enter`（例如两个 `fade-in` 都指向同一元素） | `$.motions[1].target[0]` | 合并 target 数组，或改用不同 preset/目标 |
| `DUPLICATE_TEMPORAL_ID` | error | window/instant id 重复；`motion.<id>` 合成窗口与显式窗口撞名；保留 id `instance.<id>.enter.start/end` 与 instant 撞名 | `$.timeline.instants[1].id`、`$.motions[0]` | 改名；不要占用 `motion.*` 与 `instance.*.enter.*` 前缀 |
| `UNKNOWN_REFERENCE` | error | relation 端点不存在；motion target 不存在；motion.window 未声明；时间引用未知；`for.extent`/`for.motion` 未知 | `$.relations[0].from.ref`、`$.motions[0].after[0]`、`$.timeline.windows[0].for.extent` | 检查 id 拼写与声明顺序；引用只能指向本节点内已声明的对象 |
| `MOTION_TARGET_KIND` | error | `draw` 指向非 relation；`fade-in` 指向非元素（例如直接指向 relation） | `$.motions[0].target[0]` | `draw` → relation id；`fade-in` → 元素/实例 id |
| `TEXT_EMPTY` | **warning** | text 内容 trim 后为空 | `$.children[1].text` | 补内容；空文本不阻断编译，但与图元语义不符 |
| `PLACEMENT_REF_UNKNOWN` | error | `place.within` 指向不存在的兄弟 | `$.children[2].place.within` | 先声明目标兄弟，再引用；不能用自身或子节点 |
| `PLACEMENT_ORDER_INVALID` | error | `place.within`/`place.between` 指向**更晚**声明的兄弟 | `$.children[2].place.within` | 把容器移到使用者之前；目标是“更早的兄弟/祖先容器” |
| `PLACE_BETWEEN_REQUIRES_FLOW` | error | `place.between` 出现在 overlay/free 布局 | `$.children[2].place.between` | `between` 只表达 flow 间隙；改用 `within` + `at` 或显式 frame |
| `PLACE_TARGET_AMBIGUOUS` | error | 同一 `place` 同时写了 `within` 与 `between` | `$.children[2].place` | 二选一 |
| `PLACE_BETWEEN_INVALID` | error | `between` 不是恰好两个不同引用 | `$.children[2].place.between` | 写 `between: ["a", "b"]`，且 a≠b |
| `PLACE_BETWEEN_ANCHOR_INVALID` | error | `between` 搭配的 `at` 不是 center/start/end | `$.children[2].place.at` | 间隙内定位只允许 center/start/end |
| `PLACE_BETWEEN_CROSS_CONTAINER` | error | `between` 的两个端点不在同一容器 | `$.children[2].place.between[0]` | 两端必须是当前容器的直接 flow 兄弟 |
| `PLACE_BETWEEN_ENDPOINT_NOT_FLOW` | error | `between` 端点是 path 或已用 `place` 脱离 flow | `$.children[2].place.between[0]` | 端点必须是参与 flow 的元素/实例/group |
| `PLACE_BETWEEN_NOT_ADJACENT` | error | `between` 两端之间存在其他 flow 子项 | `$.children[2].place.between` | 只允许相邻兄弟；先移除/调整中间项 |
| `RELATION_LABEL_INVALID` | error | relation label 为空、超过 32 字符或含换行 | `$.relations[0].label.text` | 用一行短标注；长文案放进节点或组件 |
| `GROUP_MODE_UNSUPPORTED` | error | group 的 `layout.mode` 不是 `flow` | `$.children[0].layout.mode` | v4 group 只支持 flow；overlay/free 请用 node-instance 组件 |
| `GROUP_DEPTH_EXCEEDED` | error | group 嵌套超过 8 层 | `$.children[0].children[0]...` | 压平容器层级，或把子树封装成 node-instance |
| `PATH_IN_GROUP_UNSUPPORTED` | error | group 内出现 `path` | `$.children[0].children[1]` | path 是节点坐标自定位几何；移到根级或改用组件模板 |
| `RELATION_ENDPOINT_GROUP` | error | relation 端点指向 group | `$.relations[0].from.ref` | 连接 group 的子元素，不要连接容器本身 |
| `INTENT_ID_RESERVED` | error | id 以 `@` 或 `$` 开头 | `$.children[0].id` | 换成普通字母/数字/短横线 id；这两个前缀保留给内部测量键与路径 |
| `INTENT_TOO_LARGE` | error | 所有容器合计 children 超过 512 | `$.children` | 拆分节点或封装成组件；容器不是无限展开的语法 |

> 说明：`PATH_LAYOUT_FORBIDDEN` / `LAYOUT_FRAME_REQUIRED` / `LAYOUT_FRAME_NOT_ALLOWED` 的 phase 仍是 `intent`，因为它们来自结构校验。

---

## 2. phase: definition（节点定义与黑盒子组件）

| code | 级别 | 触发条件 | path 形态 | 修复建议 |
| --- | --- | --- | --- | --- |
| `DEFINITION_NOT_FOUND` | error | 根 `definition` 或 `node-instance.definition` 未注册 | `$.definition`、`$.children[0].definition` | 使用已注册名（内置：`freeform`、`card`）；省略根 definition 默认 `freeform` |
| `DEFINITION_NOT_INSTANTIABLE` | error | 把没有 `template` 的定义当作黑盒子实例（如 `freeform`） | `$.children[0].definition` | 换成可实例化定义（内置 `card`）；或在宿主注册带 template 的定义 |
| `DEFINITION_UNKNOWN_INPUT` | error | `inputs` 出现定义未声明的键（含嵌套对象的未声明字段） | `$.inputs.foo`、`$.inputs.operations[0].target.extra` | 删除或改用定义声明的输入；`card` 只接受 `title`、`accent` |
| `DEFINITION_MISSING_INPUT` | error | 定义声明 `required:true` 的输入（或嵌套字段）缺失 | `$.children[0].inputs`、`$.inputs.operations[0].target.y` | 补必填输入（`card.title` 必填） |
| `DEFINITION_INPUT_TYPE` | error | 输入类型与定义声明不符（标量/数组/对象） | `$.children[0].inputs.accent`、`$.inputs.operations[0].kind` | 传正确类型，不要用数字冒充字符串 |
| `DEFINITION_INPUT_ENUM` | error | 输入值不在定义 enum 中 | `$.children[0].inputs.mode` | 用允许值 |
| `DEFINITION_INPUT_RANGE` | error | 输入数值低于 `minimum` 或高于 `maximum`，或字符串超长 | `$.children[0].inputs.level` | 收敛到区间内 |
| `DEFINITION_INPUT_VERSION` | error | 定义声明了递归对象/嵌套数组（v6 结构化输入），但 Intent `specVersion` 不是 `"6"` | `$.inputs.operations` | 改用 `specVersion:"6"`；v5 语言不接受结构化 Props |
| `SLOT_REQUIRES_V6` | error | `node-instance.slots` 出现在 v5 Intent 中 | `$.children[0].slots` | 改用 `specVersion:"6"`；Slots 是 v6 语言面 |
| `SLOT_MISSING` | error | 受信模板声明了 `type:"slot"` 占位，但父实例没有提供同名内容 | `$.children[0].children[1]` | 在父 `node-instance.slots` 中补齐该名称的 NodeIntent |
| `SLOT_UNUSED` | error | 父实例提供了槽内容，但模板从未使用该名称 | `$.slots.extra` | 删除多余槽内容，或让模板声明对应占位 |
| `DEFINITION_INSTANCES_NOT_ACCEPTED` | error | 当前根定义 `accepts.instances=false`，但 children 含 `node-instance` | `$.children[0]` | 去掉嵌套实例，或换允许 instances 的定义（`freeform` 允许） |
| `DEFINITION_CHILD_NOT_ACCEPTED` | error | 元素 kind 不被定义接受（如 `card` 只接受 rect/text） | `$.children[1].type` | 换元素类型或换定义 |
| `DEFINITION_RELATION_NOT_ACCEPTED` | error | 定义不接受 `connect` 关系（`card` 不允许 relations） | `$.relations[0].type` | 删除关系或换定义 |
| `DEFINITION_MOTION_NOT_ACCEPTED` | error | 定义不接受该 preset（`card` 只接受 `fade-in`） | `$.motions[0].preset` | 换 preset 或换定义 |
| `DEFINITION_CYCLE` | error | 定义递归包含自身（模板再次实例化同一 `name@version`） | `$.children[0]` | 打断递归；需要复用请拆成不同定义 |
| `NODE_DEPTH_EXCEEDED` | error | 黑盒子嵌套深度达到上限 8 | `$.children[0]` | 扁平化结构；深层组合拆成多个节点分别发布 |
| `DEFINITION_TEMPLATE_FAILED` | error | 定义模板函数抛错（通常由坏 inputs 触发） | `$.children[0]` | 修正 inputs；模板作者需把失败转成稳定诊断 |
| `DEFINITION_INPUT_ARITY` | error | 数组输入的项数不在 `minItems..maxItems` 内 | `$.inputs.<key>`、`$.children[<i>].inputs.<key>` | 调整数组长度；数组上限由定义声明且 ≤256 |
| `DEFINITION_INPUT_MISMATCH` | error | 定义模板发现两个输入不一致（如 bar-chart 的 labels 与 values 长度不同） | `$.children[<i>]` | 让输入长度一致 |
| `DEFINITION_VIEWPORT_TOO_SMALL` | error | 定义模板发现父容器分配的画布放不下内容（如 24 根柱子 + 标签） | `$.children[<i>]` | 加大 instance size 或减少数据量 |
| `TEXT_MEASURE_RETRY_EXHAUSTED` | **warning** (degraded) | 根定义模板第一次展开后因 `TEXT_TRUNCATED` 失败，编译器带测量快照重展开一次仍失败；第二次错误按原样返回，本 warning 的 `detail` 保留 `first=` 与 `retry=` 两次的 `code@path` | `$.template` | 模板应按 `measurements.naturalWidth + wrapSlack` 与 `measurements.height` 调整 frame；仍不够时缩短文本、降低 `textStyle` 或加大视口 |

---

## 2A. 扩展层诊断码（phase=definition；不是核心目录的一部分）

本节的码**不由 `semantic-node-compiler` 核心**发出，而由 `node-pack-sdk` 的声明式组件解释器（`node-pack-sdk/src/declarative/`）与 MCP 的 `register_component` 工具发出。pack-sdk 是核心之上的扩展层，不能改核心的 `diagnostics-catalogue`，所以这些码：

- 用独立的 `DECLARATION_*` 命名空间，与核心码不重叠；
- 形状沿用核心 `Diagnostic`（`code / phase / severity / path / message / detail? / ref?`），可以和核心诊断放在同一个数组里；
- **一律 `phase: 'definition'`、`severity: 'error'`**：一份声明要么编译成 definition，要么不通过，没有 warning；
- 不计入 §13 的统计（§13 是对核心 `src/**` 的扫描结果）。

> 关于 `tests/diagnostics-catalogue.test.ts`：那个 drift guard 是单向的——它要求核心 `src/**` 发出的每个 warning 码都出现在本文件里，并且用行首 `` | `CODE` | `` 的形态识别「已文档化」。下表沿用同一形态，因此会被计入该集合；这只让集合变大，不影响该测试的判定（核心并不发出这些码）。

### 2A.1 由 `compileComponentDeclaration` / `register_component` 发出

这些在**校验声明时**判定，不需要 viewport。

| code | 级别 | 触发条件 | path 形态 | 修复建议 |
| --- | --- | --- | --- | --- |
| `DECLARATION_INVALID` | error | 声明不是 JSON 对象（`null`、字符串、数组），或不是 JSON-safe 数据（函数、循环引用、`undefined`） | `$` | 传一个纯数据的 JSON 对象 |
| `DECLARATION_SPEC_VERSION_UNSUPPORTED` | error | `specVersion` 缺失或不是 `"1"` | `$.specVersion` | 用 `"1"`（当前唯一实现的版本） |
| `DECLARATION_UNKNOWN_FIELD` | error | 出现 ComponentDeclaration@1 之外的字段（根、模板、timeline、子元素、path 点上的未知键） | `$.algorithms`、`$.template.children[1].unknown` | 删除未知字段；字段白名单见 README 的 MCP 一节 |
| `DECLARATION_FIELD_INVALID` | error | 字段类型或取值不合法（缺 `frame`、layout 不是 `free`、`additionalProperties` 不是 `false`、枚举值非法、paint 不是 token / `#rrggbb`、输入 schema 为 null / 未知 `type` / `object` 缺 `properties` 或未声明 `additionalProperties:false` / `array` 缺 `items` 或 `maxItems` 不在 1..256、`component` 元数据 category/variants/slots/constraints 不在核心闭集词表等） | `$.template.layout.mode`、`$.inputs.additionalProperties`、`$.inputs.properties.rows.maxItems`、`$.component.category`、`$.template.children[0].frame.width` | 按字段允许的形态改 |
| `DECLARATION_NAME_INVALID` | error | `name` / `version` / 子元素 `id` 不是小写 kebab-case（核心禁止名字与版本里出现 `@`） | `$.name`、`$.version`、`$.template.children[0].id` | 用小写字母、数字与连字符；版本用点分数字 |
| `DECLARATION_DUPLICATE_ID` | error | 两个子元素共用一个 `id`，或 motion / timeline 的 `id` 与子元素 `id` 冲突 | `$.template.children[2].id`、`$.template.motions[0].id` | 每个 id 唯一 |
| `DECLARATION_PRIMITIVE_UNSUPPORTED` | error | 子元素 `type` 不在 `rect \| ellipse \| text \| path \| image \| video \| shape` 内（含 `node-instance`、`group`、`slot`：声明不允许嵌套） | `$.template.children[3].type` | 只用 Intent v5 原语；需要组合时在外层 intent 里做 |
| `DECLARATION_STYLE_KEY_FORBIDDEN` | error | 子元素上出现白名单之外的样式键（`filter`、`opacity`、`fontFamily`、`fontSize`、`stroke`、`strokeWidth`、`shadow` …） | `$.template.children[1].filter` | 删除该键；用 `textStyle` / `fill` 等 token，由当前 style 解析 |
| `DECLARATION_EXPRESSION_INVALID` | error | frame 长度或 path 点坐标不是整数、也不是 `<base><±整数>`（如 `vw*2`、`50%`、`1.5e2`、`calc(...)`） | `$.template.children[0].frame.width` | 用整数或 `vw` / `vh` 加可选的 `+N` / `-N` |
| `DECLARATION_TEXT_EXPRESSION_INVALID` | error | 文本值以 `$` 开头但不是 `$inputs.<key>` 或 `$inputs.<key> ?? ""`（如 `${process.exit(1)}`、`$inputs.a + $inputs.b`） | `$.template.children[2].text` | 用字面量，或两种受支持的输入表达式之一 |
| `DECLARATION_INPUT_UNKNOWN` | error | 文本表达式读取的输入键不在 `inputs.properties` 里 | `$.template.children[2].text` | 在 `inputs.properties` 里声明该键，或改读已声明的键 |
| `DECLARATION_MOTION_PRESET_UNKNOWN` | error | motion 的 `preset` 不被目标算法集选择（内置集没有的 pack 预设也算） | `$.template.motions[0].preset` | 用 `describe_capabilities` 列出的 motion；需要 pack 预设时用装了 pack 的合成集 |
| `DECLARATION_MOTION_TARGET_UNKNOWN` | error | motion 的 `target` 指向模板里不存在的子元素；或时间线引用的主干不是已有子元素 | `$.template.motions[0].target[1]`、`$.template.timeline.windows[0].from` | 改成模板里存在的 `id` |
| `DECLARATION_BUDGET_EXCEEDED` | error | 超过硬编码预算：children > 64、单个字符串 > 2000、`inputs` 顶层属性 > 32、输入 schema 节点 > 256 / 嵌套深度 > 8 / object 属性 > 64 / array `maxItems` > 256、path 点 > 256、motions > 64 | `$.template.children`、`$.description`、`$.inputs.properties` | 拆分声明或缩短内容 |

### 2A.2 在模板展开时发出（需要 viewport）

声明是纯数据，注册时不知道 viewport，所以下面这一类无法在 `register_component` 判定，而是在 `compile_intent` 展开模板时抛出。核心会保留模板抛出的 `error.code`，因此稳定码得以出现在编译结果里。

| code | 级别 | 触发条件 | path 形态 | 修复建议 |
| --- | --- | --- | --- | --- |
| `DECLARATION_FRAME_OUTSIDE` | error | 解析后的 frame 越出 viewport：`x<0`、宽高 ≤ 0、或 `x+width` / `y+height` 超过视口 | `$.inputs`（核心对模板抛错的统一路径；`ref` 为越界的子元素 id） | 调整 frame 表达式；注意 `vw-N` / `vh-N` 在小视口下可能为负 |

> `path` 是 `$.inputs` 而不是子元素路径，是因为核心把模板抛出的任何错误都定位到这里；越界的是哪个子元素请看 `ref` 与 `message`。

### 2A.3 与声明相关、但由**核心**发出的码

这些码属于核心目录（见 §2），列出它们是为了说明「哪一层负责什么」——声明层不另造一套重复的校验：

| code | 谁发出 | 什么时候 | 说明 |
| --- | --- | --- | --- |
| `DEFINITION_UNKNOWN_INPUT` | 核心 | `compile_intent` 的**调用输入**里出现声明未声明的键 | 输入 schema 是核心的 `NodeInputSchema`，校验由核心做。注意：把未知键加到声明的 `inputs.properties` 里不会触发它（那是合法的新输入） |
| `DEFINITION_MISSING_INPUT` | 核心 | 调用输入缺少 `required: true` 的键 | 同上 |
| `DEFINITION_INPUT_TYPE` / `DEFINITION_INPUT_RANGE` / `DEFINITION_INPUT_ENUM` | 核心 | 调用输入与声明的 schema 不符 | 同上 |
| `TEXT_TRUNCATED` | 核心 | 展开后的文本放不进 frame，且 MCP 的 `strictTotality` 为 true | 声明组件同样受核心严格完全性约束 |
| `MOTION_ENVELOPE_CLIPPED` | 核心 | 所选 preset 的运动包络越出视口（如大元素上的 `pop-in`） | 同上 |

### 2A.4 `register_component` 的会话层拒绝码

这些不是声明诊断，而是注册请求本身的拒绝；同样 `phase: 'definition'`、`severity: 'error'`，`path` 为 `$.name`。

| code | 级别 | 触发条件 | path 形态 | 修复建议 |
| --- | --- | --- | --- | --- |
| `DEFINITION_NAME_TAKEN` | error | 声明名已被内置 / pack / 本会话的另一个 definition 占用。**不覆盖** | `$.name` | 换一个名字；发完全相同的声明是幂等的（返回 `alreadyRegistered: true`） |
| `DECLARATION_INVALID` | error | （同上）声明不是 JSON-safe 数据，算不出 hash | `$.name` | 传纯数据 |
| `DECLARATION_SDK_UNAVAILABLE` | error | 无法加载 `node-pack-sdk`（未 build 或缺导出） | `$.name` | `cd node-pack-sdk && npm run build` |
| `DEFINITION_REGISTRATION_FAILED` | error | 声明通过 SDK 校验后，先在临时核心 `NodeDefinitionRegistry` 试注册仍被核心拒绝；会话不提交该条目，之前的组件仍可用 | `$.name` | 按 `detail` 中核心的错误码修正声明；不需要重启服务器 |
| `ALGORITHM_SET_NOT_FOUND` | error | `algorithmSetVersion` 指向服务器没有的集合 | `$.name` | 用 `describe_capabilities` 返回的集合版本 |
| `SESSION_COMPONENT_NOT_FOUND` | error | `unregister_component` 指名的组件不在本会话里 | `$.name` | 用 `describe_capabilities.sessionComponents` 里的名字，或 `reset_session` |

> 为什么重名检查在会话层按**名字**做：核心注册表以 `name@version` 为键，`card@9` 可以与内置 `card@1` 并存，而裸名 `card` 会解析到**后注册**的那个。只靠核心的 `DUPLICATE_DEFINITION` 无法阻止声明悄悄遮蔽内置定义，所以 `register_component` 在注册前先按名字拒绝。

### 2A.5 pack 加载失败码（`packLoadError.code`）

MCP 的 `describe_capabilities` / `compile_intent` / `register_component` 在 pack 加载失败时带 `packLoadError: { code, message, pack?, manifestPath }`。这些不是 `Diagnostic`（不进入 `errors` / `diagnostics`），而是工具返回里的独立字段，同时打印到 stderr。

| code | 触发条件 | 修复 |
| --- | --- | --- |
| `PACK_MANIFEST_UNREADABLE` | 清单文件不存在或不可读 | `npx tsx scripts/build-pack-manifest.mts` 生成清单 |
| `PACK_MANIFEST_INVALID` | 清单不是 JSON、`manifestVersion` 不是 `"1"`、缺 `composition.algorithmSetVersion`、没有 pack、或 pack 行缺字段 | 重新生成清单 |
| `PACK_SDK_UNAVAILABLE` | 无法 import `node-pack-sdk/dist`，或缺 `composeNodePacksWithReport` | `cd node-pack-sdk && npm run build` |
| `PACK_IMPORT_FAILED` | 无法 import 某个 pack 的 `dist/index.js`、导出名不符，或工厂调用抛错 / 没返回 pack | build 对应的 pack；核对清单的 `entry` / `exportName` / `factory` |
| `PACK_COMPOSE_FAILED` | 组合抛出但没有稳定码 | 看 `message` |
| 组合协议码（透传） | `composeNodePacksWithReport` 自己抛出的 `PackError.code`，例如 `PACK_DUPLICATE`（同一 pack 出现两次）、`PACK_SEMANTIC_DUPLICATE`（同一语义被提供两次）、`PACK_PROTOCOL_MISMATCH`、`PACK_DECLARATION_MISSING`、`PACK_UNDECLARED_REGISTRATION` | 按组合协议的码处理；清单里的 pack 必须两两不提供同名定义 |

---

## 3. phase: layout（帧归属与溢出）

| code | 级别 | 触发条件 | path 形态 | 修复建议 |
| --- | --- | --- | --- | --- |
| `LAYOUT_OVERFLOW` | error | flow 主轴固定尺寸+gap 超过内容盒；或 `fill` 项分不到正空间；或 padding 吃掉整个视口 | `$.children`、`$.layout.padding` | 减小固定尺寸/gap/padding；把可伸缩项改 `fill`；加大 viewport |
| `TEXT_TRUNCATED` | error | 文本截断，按轴判定：①宽度溢出导致最终槽宽下必须重新折行（`lineCountChanged=true`，行数增加）；②高度溢出切进字形盒（`glyphClipped=true`）。测量/布局重测收敛后仍存在则编译失败、不返回 artifact | `$.children.<id>` | 加大 `size.width`/`size.height`/frame、缩短文本或降低 `textStyle`；`detail` 形如 `axis=width needed=285.6 available=282.667 lines=1 lineCountChanged=true previousCode=TEXT_OVERFLOW` |
| `TEXT_OVERFLOW_RECORDED` | **warning** (degraded) | 宽度或高度溢出但不改变可观察文本：宽度溢出来自不可再折的单个字符（`lineCountChanged=false`），或高度溢出只裁掉行盒 leading/descender（`glyphClipped=false`）。记账用，严格模式不升级 | `$.children.<id>` | 可接受为降级；要清零可加大槽宽/高度、缩短文本或降低 `textStyle`；`detail` 形如 `axis=height needed=33.6 available=30 lines=1 inkBottom=24 glyphClipped=false previousCode=TEXT_OVERFLOW` |
| `SIZE_CLAMPED` | **warning** (degraded) | `small/medium/large` 解出的尺寸大于 placement 容器或安全内容盒，已钳制到可用空间 | `$.children.<id>` | 换更小的档位、加大容器/视口；档位是请求，不是像素承诺 |
| `SPATIAL_ELEMENT_OUTSIDE` | error | 元素/frame 超出 viewport（注意：来自 layout solver，phase 是 `layout`） | `$.children.<id>` | 调整 size/place/inset/offset/frame，使整体落在 0..viewport 内 |
| `LAYOUT_FRAME_REQUIRED` | error | 求解阶段发现 free 布局子项没有 frame（防御性；正常会被结构校验先拦） | `$.children.<id>.frame` | 补 frame |
| `PLACEMENT_REF_UNKNOWN` | error | overlay/flow 求解时 `place.within` 目标没有已解析 frame（目标可能不存在或不是 frame-bearing） | `$.children.<id>.place.within` | 先声明可放置的兄弟（rect/ellipse/text/image/instance），再引用 |
| `INSTANCE_FRAME_MISSING` | error | 黑盒子实例在 layout 结果中没有 frame | `$.children[<index>].frame` | 检查 free/frame 或 flow 尺寸；这是内部一致性错误 |
| `LAYOUT_MEASUREMENT_UNCONVERGED` | **warning** (degraded) | 布局解出后按最终槽宽重测文本，重解 2 次后仍有槽宽与测量宽度不一致 | `$.children` | 简化 fill/嵌套组合；文本可能仍越出 frame，检查同帧的 `TEXT_TRUNCATED` / `TEXT_OVERFLOW_RECORDED` |
| `GROUP_AUTO_FILL_CONFLICT` | error | `auto` 高度的 group 在同一轴上有 `fill` 子项，尺寸循环无解 | `$.children.<group>` | 给 group 显式高度，或把子项改 `auto`/数值 |
| `GROUP_EMPTY` | info | `auto` group 没有子项，frame 被钳到 ≥1 | `$.children.<group>` | 正常提示；通常应删除空 group |
| `LAYOUT_CHILD_OUTSIDE_CONTAINER` | **warning** (degraded) | 固定尺寸子项越出所在 group 的内容盒 | `$.children.<id>` | 缩小子项或加大 group；这是 group 内的降级而非硬错误 |
| `CANVAS_INSET_INVALID` | error | `services.canvasInsetPolicy` 数值非法（负数或非有限数）；构造期以 TypeError 拒绝，此码是运行时防线 | `$.canvasInset` | 修正宿主注入的 policy（四边均为有限非负数） |
| `CANVAS_INSET_UNSATISFIABLE` | error | 内缩后的内容盒宽或高 ≤ 0，没有任何正的作画区域 | `$.canvasInset` | 减小 policy 或加大画布；`detail` 给出 policy 与剩余尺寸 |
| `CANVAS_INSET_APPLIED` | **info** | policy 生效：测量/根模板/布局在 inset 内容盒内求解，解出的 plan 已整体平移回画布坐标；只作用于根级，子实例不二次内缩 | `$.canvasInset` | 无需处理；`detail` 记录 policy/内容盒/画布供重放 |
| `PLACE_BETWEEN_NO_GAP` | error | `place.between` 的两个端点之间没有可用间隙 | `$.children.<id>.place.between` | 加大 gap 或改用 within |
| `PLACE_BETWEEN_OVERFLOW` | error | 被放置元素在主轴方向大于间隙 | `$.children.<id>` | 缩小元素、加大 gap 或改 `at` |

---

## 4. phase: boundary（公开边界 + Artifact ABI）

### 4.1 编译期边界

| code | 级别 | 触发条件 | path 形态 | 修复建议 |
| --- | --- | --- | --- | --- |
| `BOUNDARY_ANCHOR_MISSING` | error | relation 对 black-box 实例显式指定了其公开边界未声明的锚点（语义阶段）；或 resolver 在目标 boundary 上找不到锚点（求解阶段） | `$.relations[0].from.anchor`、`$.relations.<id>.<side>` | 只用定义声明的标准/命名锚点，或用 `anchor:"auto"`；模式声明的名称仍需模板实际发布 |
| `BOUNDARY_ANCHOR_UNDECLARED` | error | 模板把内部锚点发布为定义未声明的名称，或与标准锚点重名 | `$.publish.anchors.target` | 在 `boundary.anchors` 或 `anchorPatterns` 中先声明；标准锚点不要重复发布 |
| `BOUNDARY_ANCHOR_REF_MISSING` | error | 发布锚点引用的内部元素没有解析 frame | `$.publish.anchors.target.ref` | 指向已布局的 element/node-instance/group id |
| `COMPILER_ARTIFACT_INVALID` | error | 编译器自检发现生成的 artifact 不满足 ABI（内部不变量，不应出现在正常输入） | `$.artifact` | 视为编译器 bug；记录 intent/context 复现 |

### 4.2 Artifact 校验（`artifacts.js`，`validate_artifact` 工具返回）

| code | 级别 | 触发条件 | path 形态 | 修复建议 |
| --- | --- | --- | --- | --- |
| `ARTIFACT_INVALID` | error | artifact 不满足严格 ABI：未知字段、类型错、缺字段、数值域错、`children` 内嵌在 leaf 中 | `$.scene.elements[0].kind`、`$.motion.tracks[0].keys` | 不要手改 artifact；用编译产物；确认用的是 v2 ABI |
| `ARTIFACT_UNSUPPORTED_VERSION` | error | `protocolVersion` 不是 `"9"` | `$.protocolVersion` | 重新编译或升级消费端 |
| `ARTIFACT_BOUNDARY_MISMATCH` | error | `boundary.frameDomain.frameCount != temporal.frameCount` | `$.boundary.frameDomain` | 重新编译；不要拼接不同节点的 boundary |
| `ARTIFACT_BOUNDARY_EVENT_INVALID` | error | boundary event 窗口 `start > end` 或 `end > frameCount` | `$.boundary.events.<name>` | 重新编译 |
| `ARTIFACT_TEMPORAL_WINDOW_INVALID` | error | temporal window 为空（`start >= end`）或超出 frame 域 | `$.temporal.windows.<name>` | 重新编译；检查 timeline 声明 |
| `ARTIFACT_TEMPORAL_INSTANT_INVALID` | error | temporal instant 超出 frame 域 | `$.temporal.instants.<name>` | 重新编译 |
| `ARTIFACT_MOTION_INVALID` | error | motion.frameCount 不匹配；同一 target 重复 track；key 非严格递增/越界/非有限数；opacity/progress 不在 [0,1]；scaleX/scaleY ≤ 0 | `$.motion.tracks[<i>].keys` | 重新编译；不要手工合并 track 或写非正 scale |
| `ARTIFACT_MOTION_TARGET_MISSING` | error | opacity/transform 的 base id 不是 scene element/instance，或 progress 的 base id 不是 relation | `$.motion.tracks[<i>].target` | 重新编译；不要手工改 target |
| `ARTIFACT_LABEL_INVALID` | error | relation label 的 frame 越出 viewport，或 `anchorLength > relation.length` | `$.scene.relations[<i>].label` | 重新编译；不要手工改 label 几何 |
| `ARTIFACT_MOTION_TARGET_INVALID` | error | track target 不落在闭集 motion property，或 transform 指向 relation | `$.motion.tracks[<i>].target` | 重新编译；transform 只作用于 element/instance |
| `ARTIFACT_RELATION_PART_DUPLICATE` | error | 同一 scene 内 relation part id 重复 | `$.scene.relations[<i>].parts[<j>].id` | 每个 part 使用节点局部稳定 id |
| `ARTIFACT_RELATION_PART_INVALID` | error | text/region part 的 frame 越出 viewport，或 text 为空 | `$.scene.relations[<i>].parts[<j>]` | 重新编译；不要手工改 part 几何 |
| `ASSET_MEDIA_METADATA_MISSING` | error | video 资产的 PreparedAsset 没有 `media`（时长未知） | `$.assets.<assetId>` | AssetProvider 必须返回 durationSeconds；不要猜 3 秒 |
| `ASSET_MEDIA_MIME_UNSUPPORTED` | error | video 元素引用的资产 MIME 不是 `video/*` | `$.assets.<assetId>` | 提供真实视频 MIME |
| `IMAGE_MEDIA_UNEXPECTED` | error | image 元素引用的资产带有 media 元数据 | `$.children.<id>` | image 不要复用视频资产 |
| `VIDEO_INTRINSIC_MISSING` | error | video 资产缺少 intrinsicSize | `$.children.<id>` | 提供 width/height |
| `SHAPE_NOT_FOUND` | error | shape 名称未注册 | `$.children.<id>.shape` | 通过 ShapeDefinitionRegistry 注册 |
| `SHAPE_INPUT_INVALID` | error | shape inputs 不满足定义 | `$.children.<id>.inputs` | 按定义 inputs schema 传值 |
| `SHAPE_FRAME_MISSING` | error | shape 没有布局分配 frame | `$.children.<id>` | 检查 layout 是否产出该 id |
| `PLACEMENT_DEGRADED` | **warning** | `place.near` 的四个候选都越界或重叠，退回重叠面积最小的候选并夹紧到内容盒 | `$.children.<id>.place.near` | 调整目标位置/尺寸或改用显式布局 |
| `CALLOUT_TEXT_MISSING` | error | callout 没有非空 text | `$.relations.<id>.text` | 提供 annotation 文本 |
| `STYLE_CONTRAST_INSUFFICIENT` | error | StyleRecipe 的 text/background 对比度低于 WCAG AA 4.5:1 | style recipe | 替换品牌色或提高对比度 |
| `ARTIFACT_BOUNDARY_HASH_MISMATCH` | error | 实例的 `boundaryHash` 与其 boundary 内容不一致 | `$.scene.instances[<i>].boundaryHash` | 重新编译；不要改 boundary 后复用旧 hash |
| `ARTIFACT_BUNDLE_TOO_DEEP` | error | bundle 嵌套超过 16 层 | `$.children[0]...` | 扁平化组合 |
| `ARTIFACT_BUNDLE_INSTANCE_COUNT` | error | bundle 的 children 数量 != scene.instances 数量 | `$.children` | 重新发布完整 bundle；每个 instance 恰好一个 child bundle |
| `ARTIFACT_BUNDLE_INSTANCE_MISMATCH` | error | 子 artifact 的 nodeId 与对应 scene.instances[i].id 不一致 | `$.children[<i>]` | 按实例顺序重排/重编 |

### 4.3 Artifact 解析与存储异常（抛出 `ArtifactError`，不是 Diagnostic）

| code | 触发条件 | 修复建议 |
| --- | --- | --- |
| `ARTIFACT_INVALID_JSON` | `parseArtifact`/`parseBundle` 的文本不是合法 JSON | 传入真实 JSON 文本或对象 |
| `ARTIFACT_ID_INVALID` | store id 不是 64 位小写 sha256 hex | 用 `artifactHash` 返回值作 id |
| `ARTIFACT_HASH_MISMATCH` | 存储内容与 id（内容寻址 hash）不一致 | 重新保存；文件被篡改则丢弃 |
| `ARTIFACT_NOT_FOUND` | store 中无此 id | 先 `save`，或检查目录 |

---

## 5. phase: context（Node Context 与两个外部 Provider）

| code | 级别 | 触发条件 | path 形态 | 修复建议 |
| --- | --- | --- | --- | --- |
| `CONTEXT_INVALID` | error | context 不是对象；viewport 非正/非有限；frameRate 非正有理数；styleRef 缺 name/version；algorithmSetVersion 空；seed 非安全整数；assetSnapshotRef 空字符串 | `$.viewport.width`、`$.frameRate`、`$.styleRef`、`$.algorithmSetVersion`、`$.seed` | 按契约构造 context；seed 用整数；frameRate 用 `{numerator,denominator}` |
| `CONTEXT_UNKNOWN_FIELD` | error | context 顶层或 viewport 出现未知字段 | `$.viewport.foo`、`$.theme` | 删除；context 是闭集，不是扩展袋 |
| `ASSET_PROVIDER_FAILED` | error | `AssetProvider.prepare` 抛错、返回畸形 outcome，或 `ok:false` 却没有稳定诊断 | `$.assets` | 修 provider；失败必须返回 `{ok:false, errors:[Diagnostic]}` |
| `ASSET_SNAPSHOT_INVALID` | error | provider 成功返回的 snapshot 不符合 schema（hash/requestedIds/assets 记录形状） | `$.assets.<field>` | 修 provider 返回值 |
| `ASSET_SNAPSHOT_MISMATCH` | error | snapshot 未回显本次请求的 asset ids；缺少某资产记录；`snapshotRef` 不一致 | `$.assets`、`$.assets.<id>` | provider 必须严格回显请求；快照不可跨请求复用 |
| `ASSET_UNAVAILABLE` | error | 资产 `status != ready`（未知资产、加载失败） | `$.assets.<id>` | 注册资产/修 URL/换快照；失败资产绝不静默降级 |
| `MEASUREMENT_PROVIDER_FAILED` | error | 测量 provider 抛错、返回畸形 outcome，或失败时无诊断 | `$.measurements` | 修 provider |
| `MEASUREMENT_SNAPSHOT_INVALID` | error | 测量 snapshot 不符合 schema（hash/contextHash/viewport/texts 形状） | `$.measurements.*` | 修 provider |
| `MEASUREMENT_PROVIDER_INVALID` | error | `provider.identity()` 抛错或返回的 id/version/fontFingerprint 不是非空字符串 | `$.measurements.provider` | 修 provider 的 identity()；它必须是稳定纯函数 |
| `MEASUREMENT_IDENTITY_MISMATCH` | error | snapshot.provider 与 provider.identity() 不一致 | `$.measurements.provider` | 修 provider：同一次 measure 必须回显当前 identity |
| `MEASUREMENT_CONTEXT_MISMATCH` | error | snapshot 的 viewport 或 contextHash 与本次请求不符 | `$.measurements.viewport`、`$.measurements.contextHash` | 重新测量；不能用别的 viewport/样式/排版请求的快照 |
| `MEASUREMENT_MISSING` | error | 某文本元素没有测量结果（context 校验阶段）；或组装阶段仍取不到 | `$.measurements.texts.<id>`、`$.children.<id>` | provider 必须为每个 text 返回测量 |
| `MEASUREMENT_STALE` | error | 测量文本与请求文本不一致 | `$.measurements.texts.<id>` | 重新测量；缓存键要含文本 |
| `MEASUREMENT_METRICS_MISMATCH` | error | fontSize/fontFamily/lineHeight 与请求不一致 | `$.measurements.texts.<id>` | 用同一套 style/typography 测量 |
| `MEASUREMENT_UNAVAILABLE` | error | **仅 testing fake**：`createFakeMeasurementProvider({fail:true})` | `$.measurements` | 不要在生产用 fail:true 的 fake |
| `TEXT_MEASUREMENT_REFINED` | info | 首轮测量宽于布局解出的最终槽宽，已按槽宽重测并重解；`detail` 记录每轮元素与宽度变化 | `$.children` | 无需处理；这是测量/布局收敛的正常记录 |
| `PROVIDER_OUTCOME_INVALID` | error | provider 返回的 outcome 或 diagnostics 数组不符合协议 | `$.assets`、`$.measurements` | 按 SPI 契约返回 `{ok:true,value}`/`{ok:false,errors}` |

---

## 6. phase: spatial（落位之后的几何与连接）

| code | 级别 | 触发条件 | path 形态 | 修复建议 |
| --- | --- | --- | --- | --- |
| `SPATIAL_ENDPOINT_MISSING` | error | 关系端点在已落位 targets 中找不到（元素/实例缺失），或最终校验发现端点不存在 | `$.relations.<id>` | 修正 ref；端点必须是已声明的 primitive 元素或 node-instance id，不能引用元素内部的点或未声明 id |
| `SPATIAL_NO_FEASIBLE_PATH` | error | connect 在 viewport/safeMargin/障碍下找不到任何合法候选路径 | `$.relations.<id>` | 用 `avoid:"none"`；清理 `avoidFrames`；调整端点位置/尺寸或显式锚点；`detail` 会给出候选数与障碍数 |
| `RELATION_LABEL_OVERLAP` | **warning** (degraded) | 关系标签经视口钳制后仍与重要内容重叠（所有候选都重叠） | `$.relations.<id>.label` | 缩短标签、换 `side`/`align`，或给标签留出空间；可接受为降级 |
| `RELATION_LABEL_UNPLACED` | **warning** (degraded) | 关系标签没有可放入视口且不穿越连接线的 frame，已省略 | `$.relations.<id>.label` | 缩短标签或调整关系端点；标签被省略而不是越界绘制 |
| `SPATIAL_CROSSING_UNAVOIDABLE` | **warning** | `avoid` 交叉规避开启，但所有候选路径都无法避开其他关系（`crossing:"avoid"` 的语义折衷） | `$.relations.<id>` | 接受交叉（多为矩阵类场景的有意结果）；或调整端点/锚点/`avoidFrames` |
| `SPATIAL_ANCHOR_AUTO` | **info** | `anchor:"auto"` 且有多个候选时，求解器自动选择并报告选择结果 | `$.relations.<id>` | 无需处理；如需确定性更强可显式写 `left/right/top/bottom` |
| `MEASUREMENT_MISSING` | error | 组装元素时文本元素没有测量数据 | `$.children.<id>` | 同 context 的 `MEASUREMENT_MISSING` |
| `IMAGE_INTRINSIC_MISSING` | error | 图片资产已 ready，但 snapshot 中没有 `intrinsicSize` | `$.children.<id>` | provider 为图片提供固有尺寸；否则无法按 auto/size 布局 |
| `PATH_TOO_SHORT` | error | path 没有解析几何（布局阶段未产出） | `$.children.<id>.points` | 检查 points 至少 2 个且为有限数；这是内部一致性错误 |
| `DUPLICATE_ID` | error | 最终场景元素/实例 id 冲突 | `$.scene.elements.<id>`、`$.scene.instances.<id>` | 消除重名 |
| `MOTION_ENVELOPE_CLIPPED` | **warning** (degraded) | 内容 bounds 加 overshoot 后超出 viewport，运动包络被裁剪（**子节点全屏出血时很常见**） | `$.scene.motionEnvelope`（父编译会前缀成 `$.children[i].scene.motionEnvelope`） | 增加 padding/留白，或接受降级；不影响 ok |
| `MOTION_ENVELOPE_EMPTY` | **warning** | 运动包络宽或高 ≤0（没有可运动内容） | `$.scene.motionEnvelope` | 确保有元素/关系/实例 |

---

## 7. phase: temporal（时间线 DAG）

| code | 级别 | 触发条件 | path 形态 | 修复建议 |
| --- | --- | --- | --- | --- |
| `TEMPORAL_WINDOW_ARITY` | error | 解析时 window 仍不是恰好两个 from/until/for（防御性，正常被结构校验先拦） | `$.timeline.windows.<id>` | 同 intent 的修复 |
| `UNKNOWN_REFERENCE` | error | 解析时引用未知 window/instant/时间引用 | `$.timeline.windows.<id>.from` | 检查声明与拼写 |
| `TEMPORAL_CYCLE` | error | window/instant 之间形成依赖环 | `$.timeline.windows.<id>` | 打断循环引用（例如 A 依赖 B.end，B 又依赖 A.start） |
| `EMPTY_WINDOW` | error | 解析后 `end <= start` | `$.timeline.windows.<id>` | 增加时长或修正 from/until |
| `INSTANT_OUT_OF_RANGE` | error | window 起点/instant 为负；window/instant 超过 timeline 总长 | `$.timeline.windows.<id>`、`$.timeline.instants.<id>` | 延长 `timeline.end` 或前移时点 |
| `INVALID_INSTANT` | error | 帧不是非负安全整数；`{op,refs}` 的 refs 为空 | `$.timeline.instants.<id>` | 用整数帧；op 至少给一个引用 |
| `INVALID_TIMELINE_END` | error | `end` 解析结果非正整数，或 `{op,refs}` 的 refs 为空 | `$.timeline.end` | 用 ≥1 的整数，或非空 refs |
| `INVALID_EXTENT` | error | `for.frames` 不是非负安全整数；seconds 转帧失败 | `$.timeline.windows.<id>.for` | 修正 duration |
| `EXTENT_UNKNOWN` | error | `for.extent` 或 `for.motion` 指向未知 id | `$.timeline.windows.<id>.for` | 声明 extent/motion 或改正 id |
| `TEMPORAL_FRAME_RATE_MISMATCH` | error | 声明的 media extent frameRate 与节点 frameRate 不同 | `$.timeline.extents.<id>` | 统一 frameRate，或换算 frameCount |
| `TEMPORAL_WINDOW_INVALID` | error | 最终计划中的 window 越界或为空 | `$.temporal.windows.<id>` | 修正时间线 |
| `TEMPORAL_INSTANT_INVALID` | error | 最终计划中的 instant 越界 | `$.temporal.instants.<id>` | 修正时间线 |
| `TEMPORAL_WINDOW_MISSING` | error | motion 指向的窗口在解析结果中不存在（内部一致性） | `$.motions.<id>` | 检查 motion.window 或合成窗口命名冲突 |
| `NON_EXACT_FRAME_DURATION` | error | `quantize:"error"` 时 seconds 不能落在整帧边界 | `$.timeline.windows.<id>.for` | 改 `quantize` 为 round/floor/ceil，或用 frames |
| `INVALID_DURATION` | error | seconds 为负/非法（RationalError 透传，与 intent 同名码） | `.for.seconds` | 用非负有理数 |
| `INVALID_FRAME_RATE` | error | 秒转帧时 frameRate 非法（context 通常已先拦） | `$.context.frameRate` | 修 context |
| `FRAME_OVERFLOW` | error | 计算出的帧数超出安全整数 | `.for.seconds` | 缩短时长或提高帧率分辨率 |
| `RATIONAL_OVERFLOW` / `ZERO_DENOMINATOR` / `INVALID_RATIONAL` | error | 有理数辅助函数的极端输入（宿主 API/时间线都可能触发） | 取决于调用点 | 用安全整数、非零分母；避免天文数字时长 |

---

## 8. phase: motion（轨迹编译与最终不变量）

| code | 级别 | 触发条件 | path 形态 | 修复建议 |
| --- | --- | --- | --- | --- |
| `MOTION_WINDOW_TOO_SHORT` | error | 窗口长度小于 preset 的 `minFrames`（style/mood 决定；normal 默认 4） | `$.motion.tracks.<target>` | 延长窗口/`timeline.end`，或减小 `minFrames`（仍受 style 下限约束时无效） |
| `MOTION_COMPRESSED` | **warning** (degraded) | 窗口长度小于期望时长（如 fade 期望 12 帧、draw 按路径长度估算），动效被压缩 | `$.motion.tracks.<target>` | 延长窗口/时长；或接受降级。**这是最常见的 ok+warning** |
| `MOTION_DUPLICATE_TRACK` | error | 同一 target 属性被多条 track 动画（例如两个 motion 都产生 `x.opacity`） | `$.motion.tracks.<target>` | 合并 motion 的 target 列表 |
| `MOTION_INVALID_KEY` | error | keyframe 帧不是安全整数，或值非有限数 | `$.motion.tracks.<target>` | 由预设生成的 track 不应出现；检查自定义 preset |
| `MOTION_KEY_OUT_OF_RANGE` | error | keyframe 帧不在 `[0, frameCount - 1]` | `$.motion.tracks.<target>` | 修正窗口；编译器已自动钳制预设收尾帧，此错误表示产物被手工改写 |
| `MOTION_KEYS_UNORDERED` | error | keyframe 帧未严格递增 | `$.motion.tracks.<target>` | 修正 preset/窗口 |
| `MOTION_VALUE_RANGE` | error | `.opacity`/`.progress` 的值不在 `[0,1]` | `$.motion.tracks.<target>` | 修正 preset |
| `MOTION_HOLD_REQUIRED` | error | track 的 `before`/`after` 不是 `hold` | `$.motion.tracks.<target>` | 内置 preset 恒为 hold；自定义 preset 必须遵守 |
| `MOTION_EASING_UNSUPPORTED` | error | 自定义 preset 返回的 `easing` 不是 `linear` | `$.motion.tracks.<target>` | 当前协议只支持 linear；新增曲线必须升 protocol |
| `MOTION_TARGET_PROPERTY_UNKNOWN` | error | track target 的 `.property` 不在闭集 `opacity/progress/translateX/translateY/scaleX/scaleY/rotation` | `$.motion.tracks.<target>` | 由预设生成合法属性；自定义 preset 不能发明属性 |
| `MOTION_TARGET_KIND` | error | transform 指向 relation（关系的动态表达只有 progress） | `$.motion.tracks.<target>` | 改指向 element/instance，或改用 `.progress` |
| `MOTION_SCALE_INVALID` | error | `scaleX`/`scaleY` 的任一 key ≤ 0 | `$.motion.tracks.<target>` | 保持正 scale；翻面/归零不是当前协议能力 |
| `MOTION_ENVELOPE_CLIPPED` | **warning** | 见 spatial 组（同一码，phase spatial） | `$.scene.motionEnvelope` | 同 spatial |

---

## 9. phase: capability（版本选择与注册表）

| code | 级别 | 触发条件 | path 形态 | 修复建议 |
| --- | --- | --- | --- | --- |
| `STYLE_NOT_REGISTERED` | error | intent 的 `style`、context 的 `styleRef.name`、或实例的 `style` 未被当前 Algorithm Set 选择 | `$.style`、`$.styleRef.name`、`$.children[0].style` | 用 `default`、`hand-drawn` 或 `yellow-hand-drawn`；内置 set 只选这三个 |
| `STYLE_VERSION_MISMATCH` | error | context.styleRef.version 与 Algorithm Set 选中的版本不一致（`default`→`1`，`hand-drawn`→`v1`，`yellow-hand-drawn`→`v1`） | `$.styleRef.version` | 版本只能由 set 决定 |
| `STYLE_POLICY_INVALID` | error | Style 展开后的策略不满足语义不变量：`sizeScale` 必须 `0 < small <= medium <= large` | `$.style` | 修 Style 实现；尺寸档位是有序语义，不能倒序 |
| `STYLE_TOKEN_UNAVAILABLE` | error | layout/group 的 `gap`/`padding`、元素的 `radius`/`strokeWidth`、或关系的 `strokeWidth` 使用了语义 token，但当前 style 没有声明对应的 spacing/radius/strokeWidth 表。数字值永远绕过表 | `$.style` | 改用数字，或换用声明了该 token 表的 style；`detail` 会给出 style 版本与具体 token |
| `ALGORITHM_SET_NOT_FOUND` | error | context.algorithmSetVersion 未定义 | `$.algorithmSetVersion` | 内置只有 `studio-default@4` |
| `ALGORITHM_NOT_SELECTED` | error | set 缺少某 family 的选择（layout/relation/temporal/motion/style），在流水线解析时抛出 | `$.layout`、`$.relations`、`$.style` 等 | 修宿主注册的 Algorithm Set |
| `LAYOUT_RESOLVER_UNSUPPORTED` | error | intent v4 含 group，但当前 set 选择的 layout resolver 不是 `flow-overlay@v2` | `$.layout` | 选择支持嵌套容器的 `flow-overlay@v2`；v1 会静默压平 group，所以直接拒绝 |

> `ALGORITHM_NOT_FOUND`、`INVALID_ALGORITHM*`、`DUPLICATE_ALGORITHM*`、`ALGORITHMS_FROZEN`、`INVALID_ALGORITHM_SET`、`DUPLICATE_ALGORITHM_SET` 是宿主在**注册/定义 set** 时抛出的 `RegistryError`，不进入 `CompileResult`。见 §11 附录。

---

## 10. phase: backend（SPI 一致性套件）

这些码由 `spi/contract-suite.ts` 在验证 RenderBackend/AnimationBackend 适配器时产生，**不属于 intent 编译**；只有 `SPI_UNSUPPORTED_CAPABILITY` 会被 testing 的 fake render backend 在 `render()` 时返回。

| code | 触发条件 | 修复建议 |
| --- | --- | --- |
| `SPI_CAPABILITIES_INVALID` | `capabilities()` 返回非对象，或 required/optional 不是 capability 字符串数组 | 按 `CAPABILITIES` 词表返回 |
| `SPI_FRAME_COUNT_MISMATCH` | render/animation 返回的 frameCount 与 artifact 不一致 | 后端必须按 artifact.temporal.frameCount 精确输出 |
| `SPI_ANIMATION_SESSION_FAILED` | AnimationSession 创建/seek/sample 抛错或违背契约 | 修适配器 |
| `SPI_SILENT_DEGRADATION` | 后端缺少 required capability 却仍返回成功 | 必须显式失败或按 `degradations` 声明策略 |
| `SPI_ERROR_MISSING` | render 失败但没有带 Diagnostic | 失败必须带稳定诊断 |
| `SPI_RENDER_RESULT_INVALID` | render 返回值不是 `{ok, frameCount}` | 修返回值 |
| `SPI_RENDER_FAILED` | render 明确失败（一致性套件场景） | 查看 error 诊断 |
| `SPI_UNSUPPORTED_CAPABILITY` | render backend 不支持 artifact.requirements 中的能力 | 换后端或补齐能力；不允许静默输出部分帧 |

---

## 11. 附录：宿主接线期异常码（不进入 CompileResult）

这些码由构造注册表/定义/有理数工具时抛出，属于宿主或 SDK 使用错误。列在这里是为了让日志检索完整。

| code | 来源 | 触发条件 | 修复建议 |
| --- | --- | --- | --- |
| `INVALID_DEFINITION` | `scene/definitions.ts` | 定义 name/version 为空或含 `@` | 用合法 name/version |
| `INVALID_DEFINITION_BOUNDARY` | 同上 | boundary.anchors 不在 `left/right/top/bottom/center`，events 不是 `enter`，或缺少 `enter` | 按协议声明 |
| `DUPLICATE_DEFINITION` | 同上 | 同 `name@version` 重复注册 | 换版本号 |
| `DEFINITIONS_FROZEN` | 同上 | 编译器创建后（已 seal）再注册 | 新建编译器 |
| `INSTANCE_BINDING_MISSING` | `scene/build.ts` | 内部：实例没有编译后的 boundary binding | 编译器 bug；记录复现 |
| `ELEMENT_FRAME_MISSING` | 同上 | 内部：元素没有 layout frame | 同上 |
| `PATH_GEOMETRY_MISSING` | 同上 | 内部：path 没有解析几何 | 同上 |
| `ALGORITHMS_FROZEN` | `registry/algorithm-set.ts` | 已 seal 后 defineSet | 新建编译器 |
| `INVALID_ALGORITHM_SET` | 同上 | set version 为空 | 给非空版本 |
| `DUPLICATE_ALGORITHM_SET` | 同上 | set version 重复 | 换版本 |
| `ALGORITHM_NOT_FOUND` | 同上 | set 引用了未注册的算法实现 | 先注册实现 |
| `INVALID_ALGORITHM` / `INVALID_ALGORITHM_NAME` / `INVALID_ALGORITHM_VERSION` / `DUPLICATE_ALGORITHM` | `registry/versioned.ts` | 注册算法时 name/version 非法或重复 | 修注册代码 |
| `INVALID_RATIONAL` / `ZERO_DENOMINATOR` / `RATIONAL_OVERFLOW` / `INVALID_FRAME_COUNT` / `INVALID_FRAME_RATE` / `NON_EXACT_FRAME_DURATION` / `FRAME_OVERFLOW` | `contract/rational.ts` | 有理数工具非法输入 | 用安全整数与非零分母 |
| `SCHEMA_INVALID` | `contract/schema.ts` | `validateWith` 未传 code 时的兜底码（当前编译路径都显式传 code） | 一般不会出现 |
| `COMPILER_INTERNAL` | `compiler/create-compiler.ts` / `compiler/node.ts` | 编译中抛出未预期异常 | 记录 intent/context 与 detail，报 bug |

---

## 12. 快速排查顺序（给 Agent）

1. **先跑 schema**（`agent-surface/intent.schema.json`）。`INTENT_*` / `LAYOUT_FRAME_*` / `PATH_LAYOUT_FORBIDDEN` 大多数在本地就能消除。
2. **看 `ok:false` 的 `errors[0].phase`**：
   - `intent` → 改 JSON；
   - `definition` → 换定义/输⼊；
   - `layout` → 尺寸/溢出/越界；
   - `context` → context 或 provider；
   - `spatial` → connect/障碍；
   - `temporal` → 窗口/引用；
   - `motion` → 窗口太短或 preset 目标错；
   - `capability` → style 名称/版本、algorithmSet。
3. **`ok:true` 但有 warning**：确认 `degraded:true` 是否可接受（`MOTION_COMPRESSED`、`TEXT_OVERFLOW_RECORDED`、`MOTION_ENVELOPE_CLIPPED`）。`TEXT_OVERFLOW_RECORDED` 的 `detail` 会说明是哪个轴、差多少、是否改变行数/裁到字形（见 §3）。
4. 仍失败时用 `agent-surface/examples/` 中最近的示例做最小复现，再逐步替换为自己的 children。

---

## 13. 统计

- 源码中出现的全部大写诊断/异常码：**162 个唯一码**（扫描 `src/**` 中的 `code:`、`error('...')` 与 `throw new XxxError('...')`）。
- §1–§9 编译期/校验期条目：**139 行**，去重后 **131 个唯一码**。
- §4.2 Artifact ABI 校验码：11 个；§4.3 Artifact 解析/存储异常：4 个。
- §10 SPI 一致性套件：8 个。
- §11 宿主接线期异常：24 个（含与编译期同名的 `INVALID_DURATION`、`INVALID_FRAME_RATE`、`FRAME_OVERFLOW` 等，按来源重复列出）。
- 全目录合计 176 行 / 162 个唯一码；与源码扫描结果一致（无漏码）。

| 分组 | 行数 | 去重后 |
| --- | --- | --- |
| intent | 28 | 28 |
| definition | 18 | 18 |
| layout | 14 | 14 |
| boundary（编译期 + artifact 校验/解析） | 18 | 18 |
| context | 15 | 15 |
| spatial | 11 | 11 |
| temporal | 20 | 20 |
| motion | 9 | 9 |
| capability | 6 | 6 |
| backend（SPI） | 8 | 8 |
| 附录（宿主接线期） | 24 | 24 |

> 注：同一码可同时出现在多个阶段（`DUPLICATE_ID`、`UNKNOWN_REFERENCE`、`LAYOUT_FRAME_REQUIRED`、`PLACEMENT_REF_UNKNOWN`、`MOTION_AMBIGUOUS_TIMING`、`MEASUREMENT_MISSING`、`INVALID_DURATION`、`INVALID_FRAME_RATE`、`FRAME_OVERFLOW` 等），因此行数合计大于全局唯一码数 162。

