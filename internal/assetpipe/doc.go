// Package assetpipe 是造景贴纸资产生产线 v2（场景驱动）的流程实现。
//
// 唯一依据：docs/plan-sticker-asset-pipeline-2026-11-24.md §3–§8。步骤编号 A–G：
//
//	A1 参数化白模截图（算法，零 AI）      → A2 风格底图（1 次 i2i）
//	A3 满摆场景（1 次 i2i）               → B0 agent 盘点（scene-manifest.json）
//	B1 场景 → 白底宫格（6 件/张）          → C 切件（按 is_flat 分流）
//	D  图生 3D（只对立体件）               → E1 统一机位渲染 / E2 拼图
//	F1 宫格风格化 / F2 带蒙版切件 + 合并   → G 资产库
//
// 与前代流程（docs/template-themes-art-prompt-2026-11-09.md，S0/S2/S1/S3/D0，
// 已冻结）的边界：本包只 import 线上包的**确定性原语**（hiapi 通道客户端、
// cutout 连通域切件），不调用也不修改其流程编排；步骤编号一律用 A–G。
package assetpipe
