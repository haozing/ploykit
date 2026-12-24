# 语义表达力试跑（language trial）

用 3 个真实场景检验：**只写 v2 语义词汇，能不能表达一个真实视频画面**。

约束：

- 禁止 `layout.mode: 'free'`
- 禁止 `frame`（像素坐标）
- 禁止 `path`（自定位几何）
- 禁止数值 `size`
- 允许语义 spacing/radius/stroke 数值，但会统计为“仍需设计单位”

运行：

```bash
cd <本仓路径>/tovideo/node-compiler
npm run trial:language
```

它会：

1. 用真实 resvg MeasurementProvider 编译 3 个场景；
2. 记录编译耗时、诊断、逃逸词汇计数；
3. 渲染每个场景的 0 / 中 / 末帧到 `out/<scene>/`；
4. 写 `out/report.json`。

结论与缺口排序见 [`reports/semantic-language-trial-2026-11-20.md`](../../reports/semantic-language-trial-2026-11-20.md)。
