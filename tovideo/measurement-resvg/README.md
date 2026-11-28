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
- 前缀哨兵批量测量 + 缓存，避免每行单独光栅化；缓存按字体集指纹分区，不同字体集不会串数据。

## 命令

```bash
npm install
npm run build
npm run typecheck
npm test
```
