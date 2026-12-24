# 字体基线：确定性测量与渲染

日期：2026-11-23

本文说明 Artifact 与字体文件的责任边界、参考管线如何绑定具体字体文件、生产环境的字体许可与子集化策略，以及验收时必须检查的项目。

相关实现：`measurement-resvg`、`node-compiler/renderer/render.ts`、`node-compiler/renderer/raster.ts`。
验证记录：`reports/font-foundation-2026-11-23.md`。

---

## 1. 责任边界：Artifact 只保存字体栈，不保存字体字节

Artifact 的文本只带一个 family stack，例如：

```json
{
  "type": "text",
  "content": {
    "text": "语义编译器",
    "fontFamily": "Noto Sans SC, Source Han Sans SC, sans-serif",
    "fontSize": 32,
    "lineHeight": 1.3
  }
}
```

它**不包含**字体文件、字体 hash 或字体版权信息。`MeasurementSnapshot.provider.fontFingerprint` 记录的是测量时实际使用的字体环境，用于溯源，不是可分发资产。

字体字节由宿主 / provider 负责：

| 角色 | 责任 |
| --- | --- |
| Artifact | 只声明 family stack 和排版参数 |
| 编译期 measurement provider | 把宿主解析出的字体文件作为**测量字体集**，产出 line width |
| 渲染器 / 最终播放器 | 用**同一批字体文件**光栅化 |
| 宿主（capx / ploykit） | 存储、校验、授权并解析字体文件路径 |

因此：

- 仓库**不提交**字体文件（测试只使用本机已安装字体，缺失时跳过）；
- 产物可跨机器复现的前提是：宿主用同一份字体字节、同一个渲染引擎；
- 只绑定 family 名而依赖系统字体，等于把可复现性交给运行机器的字体安装状态。

---

## 2. 参考管线的确定性字体 API

### 2.1 统一语义：显式 `fontFiles` 是封闭字体集

测量端与渲染端采用同一条规则：

| `fontFiles` | 语义 | 系统字体 |
| --- | --- | --- |
| 省略 / 空数组 | 系统字体模式（历史行为） | 加载 |
| 非空数组 | 封闭字体集模式 | **不加载** |

非空时 `loadSystemFonts` 被设为 `false`。这样渲染结果只取决于传入的字节，不会因为机器装了额外字体、系统字体版本不同而漂移。代价是：字体集里没有的 glyph 不会自动回退到系统字体，必须自己把回退字体也放进列表。

路径要求：

- 必须是**绝对路径**；相对路径直接报错；
- 支持 TTF / OTF / TTC；**不支持 WOFF2**（resvg 会静默加载失败、渲染零 ink，见 §6）；
- 文件不存在、不可读、不是普通文件时**大声失败**。resvg-js 本身会静默忽略缺失文件，所以两层 API 都做了预检；
- 路径会去重并排序，保证同一组文件的加载顺序稳定。

### 2.2 measurement-resvg

```ts
import { createResvgMeasurementProvider } from 'measurement-resvg';

const provider = createResvgMeasurementProvider({
  fontFiles: [
    'D:/fonts/NotoSansSC-Regular.otf',
    'D:/fonts/NotoSansSC-Bold.otf',
  ],
});
```

- 工厂构造时即校验路径、读取字节并计算 SHA-256；
- `identity().fontFingerprint` = SHA-256(`resvg@<version>|font-set-v1\n` + 排序后的 `path \0 byteSize \0 sha256` 清单)。此时**不把 OS 字体目录元数据**算进去，因为封闭字体集不读取系统字体；
- 宽度缓存按字体集指纹分区，不同 provider 之间不会串数据；
- 底层光栅化调用（`measureCanvas`、`measureStrings`、`wrapText`、长 unit 拆分）全部使用同一个字体集；
- 每个 `MeasuredText` 除折行后的 `width`/`height`/`lines` 外，还发布两个模板反馈字段（均可选，旧快照仍通过 schema）：
  - `naturalWidth`：整段文本（去尾部空白）不折行时的 ink 宽，用同一个 resvg 字体集测出；
  - `wrapSlack`：provider 在 `maxWidth` 内预留的换行预算。resvg 的折行 budget 是 `maxWidth - 2`，常量 `WRAP_SLACK = 4` 再留 2px 光栅化/取整余量，因此 `naturalWidth + wrapSlack` 是稳定的单行 frame 宽。fake provider 的 `wrapSlack` 为 0；
- 独立辅助函数可选传入同一列表：

```ts
measureStrings(texts, style, fontFiles);
wrapText(text, style, maxWidth, fontFiles);
```

缺少字体文件时工厂构造抛错，例如：

```text
measurement-resvg: font file not found or inaccessible: D:\fonts\Missing.otf (ENOENT).
```

### 2.3 渲染器

```ts
import { renderToDirectory } from './renderer/render.js';

await renderToDirectory({
  artifactPath: 'out/artifact.json',
  outDir: 'out/frames',
  fontFiles: ['D:/fonts/NotoSansSC-Regular.otf'],
});
```

`rasterizeSvg` 向后兼容地增加第二个参数：

```ts
rasterizeSvg(svg);                                   // 系统字体
rasterizeSvg(svg, { fontFiles: ['D:/fonts/a.otf'] }); // 封闭字体集
```

CLI 增加可重复的 `--font-file`：

```bash
npx tsx render.ts --artifact out/artifact.json --out out/frames \
  --font-file "D:/fonts/NotoSansSC-Regular.otf"
```

日志会明确打印封闭字体集，避免“以为传了字体、其实还在用系统字体”：

```text
fonts: 1 explicit file(s), system fonts disabled: D:\fonts\NotoSansSC-Regular.otf
```

注意：`manifest.json` 当前**不记录**字体 hash。需要长期归档时，宿主应把字体绑定清单（含 SHA-256）与 manifest 一起保存；这是后续可以补的字段。

### 2.4 capx `NodeFontBinding` 映射

capx / ploykit 的节点导出里，字体绑定结构（见 `docs/superpowers/plans/2026-11-21-ploykit-node-component-system.md`）是：

```go
type NodeFontBinding struct {
    ArtifactFamily string `json:"artifactFamily"`
    Key            string `json:"key"`
    Family         string `json:"family"`
    Weight         string `json:"weight,omitempty"`
    SHA256         string `json:"sha256"`
}
```

推荐映射方式：

1. **Artifact 侧只写一个主 family + 明确的 fallback 列表**，不要把一个整栈字符串当成单个 family 名去绑定；
2. `ArtifactFamily` 记录 Artifact 中实际查询的主 family；
3. `Family` 是该字体文件声明的真实 family 名，必须与 Artifact 的主 family 一致；
4. `Key` 指向宿主资产存储中的字体文件，`SHA256` 是文件内容校验值；宿主解析后先校验 hash，再把本地绝对路径传给 measurement provider 与 renderer；
5. 编译（测量换行）与最终渲染必须使用**同一 `Key`、同一 hash** 的文件。否则 Artifact 里已经烘焙的 line width 会和最终 glyph 对不上。

示意流程：

```text
NodeFontBinding[] --(host resolves Key + verifies SHA256)--> absolute font paths
        |                                                        |
        +--> createResvgMeasurementProvider({ fontFiles })        |
        |         （编译期测量，生成 Artifact line widths）         |
        +--> renderToDirectory({ fontFiles })  <------------------+
                  （渲染期光栅化，必须使用同一批文件）
```

如果宿主暂时只能拿到 WOFF2（例如浏览器端绑定），必须先在宿主侧转换成 TTF/OTF 再交给本管线；不能把 WOFF2 直接塞给 resvg。

---

## 3. 许可：不要分发系统字体

- **禁止**把 Windows（微软雅黑、楷体、宋体等）、macOS（苹方等）或其他商业系统字体打进仓库、制品或容器镜像；这通常违反其授权，也不能随产物再分发。
- 推荐使用 SIL Open Font License 的字体，例如：
  - **Noto Sans SC / Noto Serif SC**（Google，OFL 1.1）；
  - **Source Han Sans / Source Han Serif**（Adobe，OFL 1.1）。
- 使用 OFL 字体时随制品保留 `OFL.txt` / 字体自带的许可证文件，并遵守保留名称等条款。
- 也可以使用**用户自备字体**：由宿主资产存储保存，校验 SHA-256，不进入代码仓库。
- 本仓库的测试只在本机存在 `C:/Windows/Fonts/simkai.ttf` 时做 CJK 宽度检查；该文件不会被复制或提交。

字体选择同时是**产品决策**：同一份 Artifact 换字体就会改变宽度、换行与观感，因此生产环境应固定“字体文件 hash”，而不是固定“family 名字”。

---

## 4. 子集化：`pyftsubset` 配方与代价

固定脚本文案（例如一套视频的标题、正文、按钮文案）可以子集化，显著减小字体体积。

```bash
python -m pip install fonttools brotli

# 只保留 script.txt 中出现的字符
pyftsubset "NotoSansSC-Regular.otf" \
  --text-file=script.txt \
  --output-file="NotoSansSC-script.otf" \
  --layout-features='*' \
  --glyph-names \
  --symbol-cmap --legacy-cmap \
  --notdef-glyph --notdef-outline \
  --recommended-glyphs \
  --name-IDs='*' --name-legacy --name-languages='*'
```

也可以按 Unicode 区间保留（适合“全部常用汉字”）：

```bash
pyftsubset "SourceHanSansSC-Regular.otf" \
  --unicodes="U+0020-007E,U+2000-206F,U+3000-303F,U+4E00-9FFF,U+FF00-FFEF" \
  --output-file="SourceHanSansSC-common.otf" \
  --layout-features='*'
```

注意事项：

- **子集是固定脚本契约**。出现新字符（新文案、用户输入、模型生成文本）时，子集字体没有对应 glyph，会出现豆腐块、空白或错误回退；必须重新生成子集并更新 hash。
- 子集化后仍保留原 family 名时，Artifact 的 family 不需要改；如果重命名 family，必须同步修改 Artifact 或 `ArtifactFamily` 绑定。
- 子集产物必须是 TTF/OTF 才能给 resvg 用。`pyftsubset --flavor=woff2` 生成的是 WOFF2，只适合浏览器/capx，不能用于本渲染管线。
- 若只有 WOFF2，可先转回 TTF：

```python
from fontTools.ttLib import TTFont
font = TTFont("input.woff2")
font.flavor = None
font.save("output.ttf")
```

- 子集是**性能与许可**优化，不是可复现性的前提；可复现性来自“同一份字节 + 同一引擎 + hash 绑定”。

---

## 5. 回退栈与豆腐块风险

### 5.1 family 名不匹配时会发生什么

resvg 的字体查询按 family 名匹配。封闭字体集里若没有匹配的 family，它会退回到已加载的字体（实测：只加载楷体时，`font-family="Nonexistent"` 仍会用楷体渲染）。这意味着：

- **family 写错不会报错**，只会静默用另一个字体；
- 多个字体文件时，回退顺序取决于加载顺序（本实现按绝对路径排序，保证稳定，但不保证符合你的审美预期）；
- 因此“family 是否正确”必须由集成方校验，不能依赖渲染器报错。

### 5.2 回退栈建议

```json
"fontFamily": "Noto Sans SC, Source Han Sans SC, sans-serif"
```

- 栈里每个 family 都应有明确的文件绑定，或至少保证它们视觉接近；
- 不要写一长串系统字体名（`PingFang SC, Microsoft YaHei, ...`）当作“兼容性”：封闭字体集模式下这些名字没有对应文件，只会触发隐式回退；
- 如果确实需要 Latin 与 CJK 由不同字体承担，把两个文件都放进 `fontFiles`，并让栈中第一个 family 对应主字体，后续 family 对应回退字体；
- 最终交付前用真实文案检查：缺字时测量宽度可能仍然大于 0（`.notdef` 也有宽度），所以**不能只看数值**。

### 5.3 最小验收检查

对每个要发布的字体集，至少执行：

1. **编译期测量**：用 `createResvgMeasurementProvider({ fontFiles })` 编译一段代表性中文（标题 + 正文 + 中英混排 + 标点）；
2. **渲染期一致性**：用 `renderToDirectory({ fontFiles })` 渲染同一个 Artifact；
3. 对比每一行的 Artifact 宽度与最终 PNG 的 ink 宽度，误差应为 0–1 px（重采样/抗锯齿边界允许 1 px）；
4. 两次执行应得到相同的 `MeasurementSnapshot.hash` 与 `manifest.frames[].rgbaSha256`；
5. 人工或截图检查代表字符：正文首句、标点、拉丁字母、数字、Emoji（若文案包含），确认没有豆腐块、错字或意外回退；
6. 记录字体文件的 `path + byteSize + sha256`。字体文件被替换但路径不变时，provider 指纹会变化，应视为一次字体变更并重新验收。

参考命令：

```bash
# 测量端
npm --prefix measurement-resvg run build
npm --prefix measurement-resvg run typecheck
npm --prefix measurement-resvg test

# 渲染端（示例）
cd node-compiler/renderer
npx tsx render.ts --artifact ../examples/out/artifact.json --out out/font-check \
  --font-file "D:/fonts/NotoSansSC-Regular.otf"
```

生产 CI 建议把“字体文件缺失 / hash 不符 / WOFF2 被传入”作为硬失败，而不是告警。

---

## 6. 当前限制（2026-11-23）

- 渲染器没有独立测试框架；字体文件路径的运行时验证通过脚本完成，未纳入 `node-compiler` 单测门禁。
- `manifest.json` 未记录字体文件 hash；归档时需宿主额外保存绑定清单。
- `node-compiler/renderer/measurement.ts` 是 `measurement-resvg` 的旧副本，尚未支持 `fontFiles`（本次改动范围外）。使用 `measurement-check.ts` 时仍走系统字体；生产集成应改用 `measurement-resvg` 的 provider。
- resvg-js 每次 `new Resvg` 都会重新加载字体集，帧数多时字体加载是固定开销；本版本未做跨帧字体缓存。
- 不支持 WOFF2、可变字体轴选择、TTC 内单个 face 选择；需要这些能力时先在宿主侧准备静态 TTF/OTF。
- family 名匹配失败会静默回退，渲染器无法区分“命中主字体”与“回退到唯一字体”。
