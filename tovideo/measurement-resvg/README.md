# measurement-resvg

真实 `MeasurementProvider` 实现：用与参考渲染器相同的 `@resvg/resvg-js` 引擎测量文本 ink 宽度，并提供确定性换行。

它是 SPI 提供者，不是核心或宿主的一部分：

```text
semantic-node-compiler/spi  ←  measurement-resvg  ←  authoring-review / renderer
```

- 行宽 = 该行光栅化后的 ink 宽度；
- 高度 = `lines.length * fontSize * lineHeight`；
- 空格宽度由 `"x x" - "xx"` 推导；
- `identity()` 返回 `resvg-measurement@1` 和字体指纹；
- 可传 `fontFiles: [绝对路径]` 固定字体字节：非空即封闭字体集（不加载系统字体），指纹包含每个文件的 path + size + SHA-256；缺失/不可读文件在构造时报错；
- 按 break unit（词/单字/空格）去重后每个唯一 unit 只测一次 advance（非空格 `u+u - u`，空格 `"x x" - "xx"`），换行用前缀和完成，定稿后只对最终行测精确 ink 宽；不再构造累积前缀字符串；
- 批量光栅化按 `canvasWidth × canvasHeight` 像素预算动态分批；宽度缓存是带上限的 LRU，按字体集指纹 + 样式分区，不同字体集不会串数据。

## 折行规则（`wrapText`）

产物里的 `content.lines` 就是这里给出的断行，所以排版规则属于本包的契约（改动会影响所有走该 provider 的组件）：

1. **贪心断行**：断行单位是词、空格和单个可断字符（CJK 表意文字、全角标点、General Punctuation 各自为单位）；行宽按 ink 宽度计。
2. **禁则（kinsoku）**：收尾标点（`，。、！？；：）】」”’` 及西文对应）不在行首，开括号/开引号不在行尾——断点前移一个单位，让标点跟着它的邻居走。
3. **孤字不成行**：贪心断行若让末行只剩一个 CJK 表意文字（至多带收尾标点），就从上一行再带一个字下来
   （`…的口 / 号` → `…的 / 口号`）。仅限 CJK 表意文字——西文末行是一个词，挪字符会把词拆开；上一行不足两个字、
   要挪的字是括号/标点、或两字放不进行宽时不处理。
4. 每行放不下的单个超宽单位按字符拆分，放不下就作为不可避免的溢出保留。

规则 2、3 都有带真字体的测试（`tests/measurement.test.ts`，需要 `RESVG_TEST_CJK_FONT` 或本机任一 CJK 字体，没有则跳过）。
模拟实现 `semantic-node-compiler/spi` 的 fake provider 只做贪心断行，不含 2、3。

## 命令

```bash
npm install
npm run build
npm run typecheck
npm test
```
