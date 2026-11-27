# 造景贴纸资产生产线 · 实施规划（2026-11-24）

> 性质：**施工依据**。前半节是本次会话已实证的技术结论（带实测数字），后半节是目标管线、验收标准、成本与风险。
> 关联：`docs/template-themes-art-prompt-2026-11-09.md`（**前代流程，2026-11-24 已冻结**；仅几何不变量 / ThemePack schema / 提示词纪律仍有效）、`docs/adr-themes-db-2026-11-10.md`（模板域存储边界）。
> **流程边界**：本文是 v2（场景驱动）流程的唯一依据，步骤编号 A–G。工装与产物在 `tmp/pipeline-v2/`（说明见该目录 README）；旧实验已归档到 `tmp/pipeline-v1-archive/`，**不是本流程的输入**。S 步编号（S0/S2/S1/S3/D0）只属于前代流程，不要混用。

---

## 0. 一句话

用**算法保证几何**（白模/剪影/蒙版），用**AI 保证风格**（整图/宫格/批量），再用**图生 3D 资产库**换取"角度统一 + 跨主题跨风格复用"。

---

## 1. 背景与目标

现状痛点（来自既有生产经验）：

| 痛点 | 表现 |
|---|---|
| 几何漂移 | 整图 i2i 后房间被放大 3–11%、家具各自用不同透视角度 |
| 逐件透视不一致 | 玩具箱画成正视图、书架层板接近水平，拼进等距房间即"贴纸感" |
| 风格复用成本 | 每套模板 8 次调用出 30 件；换风格必须整套重跑 |
| 角度不可控 | 同一物件换风格后姿态漂移（构造类风格最多漂 8–11%） |

目标：

1. **几何可控**：A1 白模是几何真源；立体件由固定机位 3D 锁定，平面件由蒙版/边线拟合校正，AI 只负责风格
2. **风格可换、可组合**：同一批 3D 白模资产，覆盖多主题 × 多风格
3. **角度唯一且可控**：所有物品与房间共用一套等距机位（k=0.53）
4. **成本可摊薄**：3D 一次性投入；换风格时立体件只跑 F（平面件另出），成本远低于重新建模

---

## 2. 已实证的技术底座（本次会话结论）

### 2.1 参数化白模（算法，零成本）

文件：`tmp/pipeline-v2/scripts/shell-white-iso.html`（A1 主渲染器）。原片拟合版 `index-fit.html` 属早期对照实验，已归档到 `tmp/pipeline-v1-archive/`。

构造（全部线性外推，无拟合）：

```
地板平行四边形：IB 内角 · convL 地左角 · convR 地右角 · FA = convL + convR − IB
  ↓ 垂直挤出 slabT → 地台（顶面 + 两个可见侧面 + 前尖竖缝）
  ↓ 两条后边向上挤出 wallH → 墙面
  ↓ 沿地面法向内量 wallT → 墙基条带；内缘升起为墙面、外缘升高为墙顶带、两端为墙端面
```

默认参数：`ibX=568, ibY=440, wL=430, wR=590, k=0.53, wallH=360, wallT=18, slabT=30`，画布 1448×1086（4:3）。

**机位换算（关键常量）**：地面轴斜率 `k=0.53` → 正交相机 **仰角 = asin(0.53) ≈ 32°、方位 45°**。3D 渲染必须用这组参数，物品才会与房间同角。

### 2.2 整图风格迁移的漂移实测（房间壳）

| 风格 | 外框偏差 | 逐行最大偏差 |
|---|---|---|
| 故事书厚墨线 | −2 / +4 / −3 / +1 px | 7 px（0.48%） |
| 恐龙主题（厚墨线） | ±3 px | 10 px（0.69%） |
| 水彩软边 | −1 / +6 / −1 / +5 px | 17 px（1.2%） |

结论：**画风越"硬"越稳**；软边风格需要剪影蒙版兜底（蒙版锁定后框偏差 0±1px）。

### 2.3 满摆场景（展示 + 提件需求源，不作几何真源）

- 恐龙满布置（17 件）：AI 把房间放大 **横向 +11.4% / 纵向 +9.0%**，给家具腾空间
- 白模底 + 10 件：房间仅放大 **3–4%**（右 +33 / 上 −33 / 下 +24 px）

结论：**白模做底会让 AI 更老实**。v2 的 A3 用 A2（风格化空房间）作底，机制相同；A3 承担双重角色：营销/预览图 + **B0 盘点的需求源**（看主题缺哪些非通用件）；但它仍不是几何真源——几何以 A1 白模为准。

### 2.4 风格迁移与姿势锁（单件实测；F 段配方来源）

| 风格 | 提示词类型 | 原始输出 IoU（bbox 对齐） |
|---|---|---|
| 故事书厚墨线 | 表面类 | 0.946 |
| 扁平矢量 | 构造类 | 0.892（无外扩） |
| 纸艺拼贴 | 构造类 | 0.948（外扩参考） |
| 国潮古风 | 表面类（高装饰） | 0.945（外扩参考） |

姿势锁流程：**参考图外扩 10px → 风格重绘 → 原图剪影蒙版裁切 → 蒙版内漏底最近邻填充**。

漏底率：无外扩 6.19% → 外扩后 0.52–0.89% → 填充后 0.18–0.39%（浅底不可见）。

### 2.5 风格词光谱（决定是否保结构）

| 类型 | 词例 | 行为 |
|---|---|---|
| **表面类**（保结构） | grain / shading / outline / watercolor / palette | 模型"重画表面"，姿势原位 |
| **构造类**（改比例） | icon / flat shapes / cut-paper / layered paper / clay / pixel | 模型"重建物体"，零件加粗变圆、比例漂移 |

### 2.6 3D 渲染机位与 yaw 归一化（2026-11-24 实测）

**机位（数学验证，非目测）**：正交投影、仰角 asin(0.53)=32.005°、方位 45°。
把世界轴投影到屏幕实测：X 轴斜率 **+0.5300**、Z 轴斜率 **−0.5300**、竖边 dx=**0** —— 与房间地面轴完全一致。
踩过的坑：视锥若按物体投影的 x/y 跨度**独立**拟合、而画布是 1:1，渲染会被拉伸（宽高比失真）→ 视锥必须**正方形**。

**yaw 归一化（关键，不可自动）**：
1. **主轴对齐**：最小面积外接矩形（footprint 采样 1° 步进）→ 模型轴对齐世界 X/Z（= 房间两墙方向）
2. **正面判定不能靠几何**：实测"面积最大的面=正面"启发式失败——打开的箱盖/箱体**内表面**面积最大，会把 a/e 转错 180°
3. **可靠流程**：每件渲 4 个 yaw 候选（0/90/180/270）→ 目视选定 → 写入 `YAW_PICK` 配置，后续批次复用

**六件实测（GLB 七件样本）**：选面后 a=0° / b=0° / c=0° / d=180° / e=0° / f=90° / g=0°。

### 2.7 F 步（六件批量风格化）实测（2026-11-24）

样本：七件 GLB 中的 6 件（三维来源、画风各不相同：科幻/奇幻/写实混排），白底 3×2 宫格 1536×1032。

- 风格化：1 次 i2i（参考 = repaint-dino），六件统一为故事书画风，结构/开口/摆件位置全部保留
- 切件三指标（验收线：覆盖≥0.95 / 溢出≤0.05 / 漏底≤5%）：

| 件 | 覆盖 | 溢出 | 漏底(填充前) |
|---|---|---|---|
| 仪器箱 | 0.990 | 0.008 | 0.99% |
| 环形装置 | 0.976 | 0.008 | 2.39% |
| 机甲 | 0.973 | 0.033 | 2.55% |
| 天文箱 | 0.980 | 0.021 | 1.91% |
| 长条箱 | 0.985 | 0.019 | 1.46% |
| 化石架 | 0.981 | 0.006 | 1.91% |

**六件全部一次通过**，覆盖率均 ≥0.973、溢出 ≤0.033、漏底 ≤2.6%（填充后浅底不可见）。
→ 结论：**F 步成立，无需逐件重跑**；不同来源的 3D 资产可以在同一张宫格里被统一到同一画风。

→ 任意风格都要姿势绝对不变时：**一律用蒙版锁**，风格词随便写。

---

## 3. 目标管线（v2 · 场景驱动，2026-11-24 定稿）

> 与 v1 的关键差别：**满摆场景不是“只展示”，它是提件需求源**。先让 AI 摆满 → agent 看图盘点“哪些是非通用件” → 只对这些件提件/3D；通用件复用库，平面件只提件、不建 3D。

```
A  白模与场景（3 个产物，全部保留）
   A1 固定角度白模截图（算法，零 AI）
      参数化白模 → 1448×1086 PNG，k=0.53
      用途：几何真源；A2 的垫图；E 的机位基准
   A2 风格底图（1 次 i2i）
      A1 + 风格参考 → 整图风格化 → 风格化空房间
      用途：营销/预览底图；A3 的垫图（几何仍以 A1 为准）
   A3 满摆场景（1 次 i2i）
      A2 + 主题描述（**不给物品清单**：摆什么由 AI 决定）→ 摆满的完整场景
      用途：营销/预览；B0 的盘点对象（不是几何真源）

B  场景 → 白底宫格（AI 提件，6 件/张）
   B0 agent 看图盘点（零 AI）
      A3 + 通用库目录（U1/U2/U3 + 平面库 P 的缩略图/名称/别名）
      **B0 的产出就是物品清单**——场景里有什么件，以 B0 认出的为准
      → scene-manifest.json：逐件 {name,bbox,is_universal,matched_uid,is_flat,action}
      action = reuse（通用命中）/ variant（通用原型+结构变体）/ extract（非通用立体）/ extract_flat（非通用平面）/ ignore
      除 reuse/ignore 外全部进 B1 宫格；extract_flat 只是跳过 D/E
   B1 AI 白底宫格（3×2，6 件/张）
      A3 + 本组 6 件（可给 bbox 裁片作识别参考）→ 白底宫格
      约束：纯白底、无投影、每件完整分离。**立体件不约束角度**（角度由 E1 决定）；
      平面件约束「贴墙/贴地」角度（它们不走 3D，B1 切出即成品）
      输出：N 张宫格（提件专用，不参与展示）

C  切件（程序）
   宫格 → 白底键控 → flood fill 补洞 → 连通域过滤 → 透明 PNG
   每件带 {theme,batch,cell,source_scene,is_flat}
   按 is_flat 分流：平面 → 直用素材池；立体 → D

D  逐件图生 3D（只对 extract / variant 清单）
   C 的透明 PNG → 中性白模材质、无风格 → GLB
   平面件（action=extract_flat）在 C 后分流，跳过 D/E，直接进最终素材池

E  统一机位渲染 + 拼图（不做真实尺寸）
   E1 canonical render：新 3D + 本主题需要的通用 3D（U1/U2/U3）
      正交/仰角 asin(0.53)=32°/方位 45°/1024²/透明底；每模型渲 1 张入库复用
   E2 6 件/张拼白底宫格：contain 等比缩放 + 底部中心对齐
      只做尺度归一化，不要求真实尺寸/比例
   → 3D 拼图（F 的输入）

F  批量风格化 + 合并
   F1 拼图 → 参考外扩 10px → 风格重绘 → 蒙版锁 → 漏底填充 → 切件
   F2 与直用素材池合并：F1 的 3D 派生件 + C 分流出的平面直用件
      （通用件若该风格已有库内渲染，直接用；否则并入 F1 一起渲）
   → 最终素材集（30 件/主题/风格）

G  资产库
   3D 白模 + canonical render + 元数据（id/类目/主题/平面/分层）
   换风格：立体件只重跑 F；平面件按新风格重画/重提（B1 或 2D）
   换主题：A3 → B0 盘点 → 复用 U/T，只补缺口 → E2/F
```

**顺序要点（为什么是这个顺序）**

| # | 问题 | 答案 |
|---|---|---|
| 1 | 几何真源是谁 | A1 算法白模；A3 只做需求发现与展示，不作几何依据 |
| 2 | 为什么先满摆再提件 | 场景里有什么件由 AI 摆出来、B0 认出来——没有预写清单。B0 再判断哪些是通用件，避免把所有件都送 3D |
| 3 | 提谁 | `extract`/`variant`/`extract_flat` 都进宫格；`extract_flat` 切完直接进素材池，跳过 D/E；`reuse` 不提取 |
| 4 | 一次几件 | 6 件/张（3×2） |
| 5 | 3D 从哪来 | 新件走 D；通用件走库；E1 统一机位渲一次 |
| 6 | 尺寸 | 不做真实尺寸，只做归一化；相对大小由 B0 的 `size_class` 记录 |
| 7 | 最终素材 | F1 的 3D 派生件 + C 分流出的平面直用件 |

---

## 4. 分步规格与验收标准

### A. 白模与场景（3 个产物）

| 子步 | 输入 | 输出 | 验收 |
|---|---|---|---|
| **A1 白模截图** | 几何参数 | 1448×1086 白模 PNG | 关键点/区域与参数完全一致；机位与 E1 同源 |
| **A2 风格底图** | A1 + 风格参考 | 风格化空房间（**1 次 i2i**） | 风格一致；A2 只作展示/A3 垫图，几何漂移不影响生产（A1 为真源）；漂移明显时用 A1 线稿/蒙版做程序合成校正（零 AI） |
| **A3 满摆场景** | A2 + 主题描述（场所/氛围 + 画风 + 期望件数；**不给物品清单**） | 摆满的完整场景 | 件数接近期望值（±几件）、可辨认；无严重穿模；房间放大 ≤5%。**不验收物品角度**——A3 不是几何真源，立体件角度由 E1 的固定机位决定。注：A3 是展示场景，家具上可以有物品；“空载”只约束库模型（U1/U2）生成 |

### B. 场景盘点 + 白底宫格（立体与平面同一套宫格）

**B0 agent 盘点**（提件前的过滤器，零 AI 成本）：

| 项 | 规格 |
|---|---|
| 输入 | A3 场景图 + 通用库目录（U1/U2/U3 + 平面库 P 的缩略图、名称、别名、archetype）。**没有预写清单**——场景里有哪些件由这一步认出来 |
| 输出 | `scene-manifest.json`：逐件 `{id,desc,bbox,is_universal,matched_uid,is_flat,plane,action,size_class}`（`desc` 是看图认出的描述，B1 靠它告诉 AI 取哪件） |
| 动作 | `reuse` 通用件直接复用（不提取）；`variant` 通用原型+主题结构变体（床头柜=方桌+抽屉、高柜=衣柜变体）；`extract` 非通用立体件；`extract_flat` 非通用平面件；`ignore` 背景/纯装饰 |
| 规则 | **B0 的产出就是物品清单**——没有预写清单可逐件对照，场景里有什么就是什么，不往回补「缺的件」；`extract`/`variant`/`extract_flat` 都进 B1 宫格；`extract_flat` 只在 C 后跳过 D/E；`variant` 复用基础几何但仍需 3D 变体；能 `reuse` 的不重建 |
| 验收 | 盘点件数 = 场景可见件；件数与期望值比对（差得多 = 场景太满/太空，或盘点漏看/重复认，回头检查）；U/T 误判率 ≤5%（人工抽检）；每件有 bbox 与 size_class |

```json
{
  "theme": "woodland",
  "source_scene": "A3/woodland.png",
  "items": [
    {"name": "fox", "bbox": [820, 640, 120, 90], "is_universal": false, "matched_uid": null, "is_flat": false, "action": "extract", "size_class": "S"},
    {"name": "nightstand", "bbox": [520, 700, 110, 90], "is_universal": false, "matched_uid": "u1/table_rect_m", "is_flat": false, "action": "variant", "size_class": "M"},
    {"name": "open shelf", "bbox": [120, 300, 260, 420], "is_universal": true, "matched_uid": "u1/shelf_open_m", "is_flat": false, "action": "reuse", "size_class": "L"},
    {"name": "hand-drawn map", "bbox": [900, 220, 180, 140], "is_universal": false, "matched_uid": null, "is_flat": true, "action": "extract_flat", "size_class": "S"},
    {"name": "round mirror", "bbox": [300, 210, 100, 110], "is_universal": true, "matched_uid": "p/mirror_oval_s", "is_flat": true, "action": "reuse", "size_class": "S"}
  ]
}
```

**B1 AI 白底宫格**：

| 项 | 规格 |
|---|---|
| 每张件数 | **6 件/张（3×2）**；件数 ≤4 时自动降为 2×2 |
| 分组 | **按 B0 的 size_class 同档分组**，不要大小件混放：画布固定时每件像素只由「一行放几件」决定，大件和小件同张会把小件画得很小（实测：6 件/张每件最长边仅 383px，2 件/张 574px）。B1 的分组由调用方读 B0 产出决定，主题清单不预填尺寸 |
| 范围 | 所有非通用件（`extract`/`variant`/`extract_flat`）；立体与平面可同组 |
| 输入 | A3 + 本组 6 件的名称（可附 bbox 裁片作识别参考） |
| 必写约束 | 纯白底；无投影；每件完整可见；件间留白；粗描边。**角度**：立体件不约束（A3 里各件角度本就由 AI 各画各的，保持它等于把不统一带进素材；走 3D 的件角度由 E1 重渲决定）；平面件要求贴墙的平行墙面、铺地的平行地面（与房间几何一致，可规定） |
| 输出 | N 张白底宫格（提件专用，不参与展示） |
| 验收 | 6/6 齐全、可辨认；无背景残留；件间不粘连。**不验收立体件角度** |

> 为什么不在 A3 上直接键控切件：主题色（草地/墙色）会与物品撞色，连通域碎裂；B1 统一转白底后再交给 C。

### C. 切件（程序，零 AI）

| 项 | 规格 |
|---|---|
| 流程 | 白底键控（取四角中位色，色彩距离 <26 判背景；与 `sheet-cut.py` 一致）→ 外轮廓 flood fill 补洞 → 连通域过滤（面积/长宽比） |
| **命名** | **切件按宫格几何格位命名（`assetpipe.CellOrder`：外接框中心落在 GridFor 的第几格），不得按阅读序当清单序**——2026-11-26 candy run 实测：`SortReadingOrder` 按 Min.Y 排，顶排 Y 相近（挂画 56 / 边桌 41）即翻串，造成 3 对 id 互换、2 个立体件被错当平面件漏掉 3D 生成 |
| 排列校验 | 格位映射必须恰为 0..N-1 的排列，重复/缺格即报错人工复核（切件溢出格位或误检），不静默沿用 |
| 输出 | 每件透明 PNG + `{theme,batch,cell,source_scene,is_flat}` |
| 分流 | `is_flat=true` → 直用素材池（跳过 D/E/F1，在 F2 合并）；`is_flat=false` → D 图生 3D |
| 验收 | 成功率 ≥95%（每张允许重跑 1 次）；奶白件内部补满；无投影残留；透明边 1px 抗锯齿 |

### D. 图生 3D（只对 extract / variant 清单）

| 项 | 规格 |
|---|---|
| 范围 | **只处理 `action=extract` 或 `variant` 的立体件**；`extract_flat` 已在 C 后分流，不进 D |
| 输入 | C 的透明 PNG（白底回贴版本，产品图式） |
| 材质 | 中性（无主题色、无花纹）——风格全部留给 F |
| 输出 | GLB + 登记 id/类目/主题/是否分层 |
| 验收 | 目检：结构/比例与原 2D 一致；薄片/镂空件不糊；单件成本与耗时登记 |

### E. 统一机位渲染 + 拼图（不做真实尺寸）

| 项 | 规格 |
|---|---|
| 范围 | 新 3D 资产 + 本主题需要的通用 3D 资产（U1/U2/U3） |
| 机位 | 正交投影；仰角 asin(0.53)=32°；方位 45°；画幅 1:1；透明底 |
| E1 | 每模型渲 **1 张 canonical render**（1024²），入库复用；不按拼图重渲 |
| E2 | 6 件/张（3×2）拼白底宫格：contain 等比缩放 + 底部中心对齐 |
| 尺寸 | **不要求真实尺寸/比例**；只做归一化；`size_class` 仅用于最终组合 |
| 验收 | 底面边缘斜率 = 0.53±0.02；竖边垂直；6 件不被裁切；拼图无重叠 |

### F. 批量风格化 + 合并

| 项 | 规格 |
|---|---|
| F1 | 6 件拼图 → 参考外扩 10px → 风格重绘 → 蒙版锁 → 漏底填充 → 切件 |
| 风格 | 每批固定 1 个风格参考；构造类风格必须走蒙版锁 |
| F2 | 与直用素材池合并：F1 的 3D 派生件 + C 分流出的平面直用件；通用件该风格已有库内渲染则直接用，否则并入 F1 |
| 验收 | 形状 IoU ≥0.90（原始输出）；蒙版锁定后剪影 = 参考；漏底填充后残留 <0.5%；30 件齐全；同主题风格一致 |

### G. 资产库

| 项 | 规格 |
|---|---|
| 目录 | `assets/3d/{u1,u2,u3,t/<theme>}/` + `assets/2d/plane/`；每个模型 GLB + canonical render |
| 元数据 | `id/route/family/archetype/slot/composability/size_class/themes/plane/yaw/layered`（见 §10.13） |
| 验收 | 同机位同参数出同图；换风格时立体件只跑 F、平面件重画/重提；换主题只补缺口（A3→B0→E2/F） |

---

## 5. 成本模型（v2，只对非通用件付费）

| 环节 | 单价 | 每主题（30 件） |
|---|---|---|
| A1 白模截图 | $0 | $0 |
| A2 风格底图（1 次 i2i） | ≈$0.1/张 | ≈$0.1 |
| A3 满摆场景 | ≈$0.1/张 | ≈$0.1 |
| B0 agent 盘点 | $0 | $0 |
| B1 白底宫格（6 件/张，含平面件） | ≈$0.1/张 | 每主题 6–12 件非通用件 → 1–2 张 ≈$0.1–0.2 |
| C 切件 | $0 | $0 |
| D 图生 3D | $0.2–0.5/件 | **只算非通用件：每主题 2–7 件 → $0.4–3.5（一次性）** |
| E 渲染 + 拼图 | $0（本地） | $0 |
| F 风格化（6 件/张） | ≈$0.1/张 | ≈$0.5/风格 |

**单主题首次**：A $0.2 + B $0.1–0.2 + D $0.4–3.5 + F $0.5 ≈ **$1.2–4.4**。
**同主题换风格**：立体件只跑 F ≈ **$0.5–0.7/风格**；平面件换风格需单独重绘（B1 或 2D），另计。
**摊薄**：13 主题 × 5 风格 ≈ 1950 件，按中位估算 **<$0.05/件**。

---

## 6. 风险与对策

| # | 风险 | 影响 | 对策 |
|---|---|---|---|
| R1 | 图生 3D 对薄片/镂空/细纹件质量差（书页、格栅、化石纹） | 资产库出现废件 | 先 3 件小样本验收；废件回退 2D 通道（已验证的四风格配方） |
| R2 | 3D 供应商成本/排队不可控 | 批次交付延迟 | 供应商对比（Tripo/Rodin/混元3D），登记单件耗时；资产库入库即复用 |
| R3 | 白底撞色（奶白件）导致空心切件 | 素材缺块 | 打洞填充；仍失败则单件换深色底重提（B1 局部重跑） |
| R4 | 构造类风格改比例（扁平/纸艺） | 风格件与参考不一致 | 蒙版锁 + 漏底填充（已实证） |
| R5 | 满摆图被 AI 放大房间（3–11%） | 展示图与编辑器线框不符 | A3 只做需求/展示；几何真源用 A1 算法白模；A3 验收限放大 ≤5% |
| R6 | A3 把立体件画成纯正视图/角度不足 | 3D 种子深度靠猜、重渲形态不可控 | B0 标记立体件是否 2.5D 三面可见；不合格的先重提（B1 要求三面）或走 2D 通道，不要用纯正视图送 D |
| R7 | 多张宫格图风格不一致 | 批次花 | 每批固定同一风格参考 + 固定调色板；同批同日生成 |
| **R8** | **AI 从场景提件时漏画/画错件/带背景残留** | 提件不齐、切件脏 | bbox 裁片仅作识别参考（不用来规定位置/角度）；C 步校验件数/粘连/背景残留；漏画或画错的张直接重跑 |
| **R9** | **B0 误判通用/非通用，或漏看被遮挡件** | 多建、漏建 | 通用库目录带缩略图+别名；抽检 5%；件数与期望值比对，差得多就回头查（没有预写清单可逐件对照）；误判件人工改 `action` 后重跑对应步 |
| **R10** | **平面件宫格切出后带阴影/被遮挡** | 直用素材边缘脏 | C 切件时留 2px 内缩 + 边缘清理；严重遮挡件改用三平面仿射重绘 |
| **R11** | **A2 单次 i2i 漂移 → A3 里的平面件角度不是精确 ±k** | 直用平面件贴墙/贴地时角度偏一点 | 平面对边线拟合斜率并做小仿射校正；偏差大时改用前视 art + 三平面仿射重绘 |
| **R12** | **人物/带脸件在 6 件宫格里细节不足**（旧流程实测：脸在 1/6 格必糊，为此专门做过 L1 单件画布；见 `template-themes-art-prompt-2026-11-09.md` §5.5） | nativity 的圣母/约瑟/圣婴等人物件出图糊脸；而旧流程的对策（VLM 分级路由）已随 §5.5 冻结 | **未决，待测**。受影响范围很小：全库 82 个 3D 模型里人物只有 3 个。**旧流程的实际做法**：圣家庭 3 件当年走单件通道 1:1 出图、3/3 通过，之后直接复用、未进宫格（同文 裁决 3 + §4 第 3 条）。候选：① B0 给这类件打 `detail=high` 标记，B1/F1 单件出图（2 件/张或 1 件/张）——这是固定的人工白名单，不是 VLM 自动分级；② A3 阶段就用“藏手/侧脸/远景小人”的克制画法规避（旧流程 nativity 的做法）；③ 人物件整体走 2D 直出，不进 3D。M2 跑 nativity 时定 |

---

## 7. 待决策（流程已定，剩执行项）

1. **图生 3D 供应商**（决定 D 的成本/质量/时长）——建议先做 3 件对比测（Tripo / Rodin / 混元3D）
2. **宫格画幅**：1536×1032（F 实测 3:2） vs 1024²（供应商默认）；影响切件与风格化对齐
3. **B0 盘点方式**：纯 agent 视觉 vs agent + 人工抽检比例（建议 5% 抽检）
4. **人物件怎么出图**（R12）：单件白名单 / 克制画法 / 2D 直出，M2 跑 nativity 时定

---

## 8. 里程碑（v2）

| 里程碑 | 内容 | 验收 | 预估 |
|---|---|---|---|
| M0 | **A3→B0→B1→C 实测**：一个满摆场景盘点出非通用件，提 6 件白底宫格并切件 | 盘点无误判；6/6 切件成功 | 0.5 天 / ≈$0.2 |
| M1 ✅ 2026-11-24 | 7 件 GLB + 固定机位 + yaw 归一化 + F 步六件风格化 | 斜率 ±0.5300 精确；六件覆盖 0.973–0.990 | 已完成 |
| M2 | **v2 端到端首个主题包**（A1→A2→A3→B0→B1→C→D→E→F→合并） | 30 件齐全、姿势 IoU ≥0.9、浅底无白缝 | 1–2 天 / ≈$1.2–4.4 |
| M3 | U1 家具 18 + U2 小件 20 入库（空载） | 空桌+3 小件组合通过 | 2–3 天 / $4–10 |
| M4 | 批量主题（13）× 风格（5）+ 接入编辑器 | 素材可直接进 pack/ | 按批次 |

---

## 9. 附录

### 9.1 几何常量与公式

```
IB  = (ibX, ibY)
eL  = (-wL,  wL·k)        eR = ( wR, wR·k)
convL = IB + eL            convR = IB + eR
FA    = convL + eR        （平行四边形第四点）
offInR = ( wallT,  wallT·k)   offInL = (-wallT, wallT·k)
I     = IB + offInR + offInL
convLin = convL + offInR   convRin = convR + offInL
*_u   = 点向上平移 wallH；*_b = 点向下平移 slabT
机位：正交；仰角 asin(k)=32°（k=0.53）；方位 45°
```

### 9.2 提示词模板

**（a）场景 → 白底宫格（B1，提件）**

```
Image 1: a furnished room scene.
From Image 1, take out exactly these <N> objects: <item names>.
Draw each of them, whole and complete, on a plain pure white background, arranged in a
<C> by <R> grid reading left to right, top to bottom. Each object fully visible and
clearly separated from the others, with generous white space between them.
Thick dark outlines, flat shading, same colors and style as in Image 1.
No shadows, no text, no extra objects, no background, no floor.
```

- **不写「保持原角度」**：A3 里各件的角度是 AI 各画各的，保持它会把不统一带进素材。
  走 3D 的立体件，角度由 E1 的固定机位重渲决定，B1 只需画得完整、干净、是那个东西。
- **平面件追加一句**（地毯/挂画/花环/挂钟等，切出即成品）：挂墙的 `wall-hung pieces lie
  flat against the wall plane, parallel to the wall edges`；铺地的 `floor pieces lie flat on
  the floor, following its isometric angle`。
- 若 AI 把某件画错或漏画：重跑该张（B1 单张成本低），不要靠加位置描述去「纠正」。

**（b）六件拼图 → 风格化（F1，配合算法蒙版锁）**

```
Image 1: a 3x2 sticker sheet with 6 objects on pure white. Image 2: style reference.
Repaint the entire sheet in <风格描述>. Pure surface restyle: keep each object's identical
silhouette, pose, angle, proportions, position and the grid layout; every part stays in
the same place, same size, same gaps. The background stays pure white and empty.
No new objects, no text, no shadows.
（构造类风格额外加）The material language may change, but geometry must not change.
```

### 9.3 工装与已验证产物（`tmp/pipeline-v2/`）

> 本文 §2 引用的每个实测结论，对应的脚本与产物如下。旧实验（分区风格化、单件四风格、旧切件对照）在 `tmp/pipeline-v1-archive/`，只作档案保留。

| 所属步骤 | 文件 | 说明 |
|---|---|---|
| A1 | `scripts/shell-white-iso.html` | 参数化白模渲染器（§2.1） |
| A1/E1 校准 | `scripts/angle-check.html` | 机位投影诊断（§2.6：X 轴 +0.5300 / Z 轴 −0.5300） |
| R3 落位 | `scripts/plane-affine-check.html`、`refs/plane-affine-check.png` | 三平面仿射验证（§10.4） |
| E1 | `scripts/glb-render.html`、`renders/glb-cands/`、`renders/glb-out/`、`renders/glb-pick/`、`renders/yaw-candidates.png` | GLB 统一机位渲染 + yaw 四候选与选定（§2.6）。样本 GLB 在 `tmp/pipeline-v1-archive/shell-white-canvas/glb/`，由 `?dir=` 指向 |
| E2 / F1 / F2 | `scripts/f1-sheet-compose.py`、`scripts/f1-sheet-style.mjs`、`scripts/f2-sheet-cut.py` | 宫格拼图 / 风格化 / 切件三件套 |
| F 实测 | `renders/sheet-glb6.png`、`renders/sheet-glb6-styled.png`、`renders/sheet-glb6-styled-item-*.png`、`renders/sheet-dryrun*` | 六件宫格风格化与切件结果（§2.7） |
| 风格参考 | `refs/repaint-dino.png`、`refs/repaint-storybook.png`、`refs/repaint-watercolor.png` | A2/A3/F1 的风格参考 |
| A3 样本 | `refs/furnished-dino.png` | 满摆场景样本（§2.3，B0 盘点演练用） |
| §10 分类 | `taxonomy/item-inventory.py`、`taxonomy/item-taxonomy.py`、`taxonomy/universal-models.json`、`taxonomy/item-taxonomy.json` | 390 件统计与 105 件逐件归类 |

---

## 10. 物品统计与 3D 库规划（2026-11-24 实测）

### 10.1 统计口径

13 套已上架模板 × 30 件 = **390 件**物品（`assets/templates/room_shell_*/template.json` 的 `sheets[].items`）。
机器可读清单：`tmp/pipeline-v2/taxonomy/universal-models.json`（原始统计，脚本 `item-inventory.py`）；
**分类体系清单**：`tmp/pipeline-v2/taxonomy/item-taxonomy.json`（脚本 `item-taxonomy.py`，逐件归类见附录 C）。

### 10.2 类别分布（按跨主题复用度排序）

> 24 个原始类目 → **16 个立体类目**（进 3D 库）+ **8 个平面类目**（地毯/画框/花环/钟表/镜子/织物/服饰/平面装饰；不建 3D，但与立体件同走 B1 宫格，C 切后直用）。

| 类别 | 可用主题 | 物品数 |
|---|---|---|
| 地毯/垫（rug/mat/carpet） | 13/13 | 72 |
| 架子/书架（shelf/bookshelf/rack） | 12/13 | 41 |
| 花环/彩旗（wreath/garland/bunting） | 12/13 | 24 |
| 椅/凳（chair/stool/bench） | 11/13 | 21 |
| 画框/挂画（framed/print/poster） | 10/13 | 14 |
| 柜/收纳（cabinet/cupboard/wardrobe/dresser） | 8/13 | 18 |
| 篮/筐（basket/bin） | 8/13 | 11 |
| 桌（table/desk/vanity） | 7/13 | 12 |
| 箱/盒（chest/trunk/crate） | 7/13 | 8 |
| 收纳小件（tray/hooks/stand） | 6/13 | 8 |
| 植物/盆栽（plant/fern/potted） | 5/13 | 7 |
| 床（bed/cradle） | 5/13 | 5 |
| 玩具/玩偶（toy/plush/figurine） | 4/13 | 11 |
| 灯/烛（lamp/lantern/candle） | 4/13 | 6 |
| 钟表（clock） | 4/13 | 4 |
| 食物/餐具 | 3/13 | 6 |
| 织物/抱枕 | 3/13 | 4 |
| 建筑结构件（ladder/railing/fireplace） | 3/13 | 4 |
| 镜子 | 3/13 | 3 |
| 服饰/挂件 | 3/13 | 3 |
| 平面装饰（cutout/decal/mural） | 3/13 | 3 |
| 瓶/罐/容器 | 2/13 | 4 |
| 工具/器械 | 1/13 | 3 |
| 文具/书/纸 | 1/13 | 1 |
| **未归类（已归并，见 §10.11）** | — | **97** |
| **合计** | | **390** |

### 10.3 分类总则：8 个正交轴

物品不是按一个维度分类，而是同时带 8 个标签。**几何只由前 4 个轴决定；主题和风格是皮肤，不决定几何。**

| 轴 | 取值 | 作用 |
|---|---|---|
| A 生产路线 | R1 通用立体 / R2 主题立体 / R3 平面附着 / R4 纯 2D | 决定建不建 3D、走哪条管线 |
| B 形态原型 | F01–F14（坐卧/桌台/收纳/架类/容器/植物自然/灯具/玩偶动物/器械载具/食物餐具/工具文具/堆叠/建筑结构/平面装饰） | 决定几何复用与建模方式 |
| C 摆位槽位 | S1 地面大件 / S2 地面小件 / S3 台面 / S4 架内柜内 / S5 墙面 / S6 悬挂 / S7 堆叠 | 决定组合、遮挡与缩放 |
| D 可组合性 | C1 空载承托 / C2 空载容器 / C3 一体件 / C4 可选组合 / C5 堆叠件 | 决定“面上/里面”能不能放东西 |
| E 主题 | 13 套 | 皮肤轴：配色/纹样/道具偏好 |
| F 风格 | 5 种 | 皮肤轴：笔触/材质/描边 |
| G 尺寸档 | L / M / S / XS | 决定缩放与占位 |
| H 复用层级 | U 通用 / T 主题 / P 平面 | 决定生产批次 |

**四条定稿原则**：

1. **主题/风格不是几何维度**：同一把椅子出现在 11 个主题里，只建 1 个模型，靠 F 段换风格；不按主题重复建模。
2. **平面件不进 3D 库**：挂画/地毯/花环/挂钟/镜子/墙牌/墙贴 → 与立体件同走 B1 宫格 → C 切后直用；需要落位时用三平面仿射（见 §10.4 的 R3 小节）。
3. **库模型默认空载**：桌椅床柜的承托面必须干净，内容物单独进 U2 小件库（§10.7 空载规则、§10.10 U2 库）；A3 展示场景不受此限。
4. **一物一原型**：每件物品只归一个形态原型；主题、风格、槽位都是标签，不是互斥分类。

机器可读清单：`tmp/pipeline-v2/taxonomy/item-taxonomy.json`（生成脚本 `item-taxonomy.py`），逐件归类见附录 C。

### 10.4 轴 A：生产路线

| 路线 | 范围 | 数量 | 处理 |
|---|---|---|---|
| **R1 通用立体** | 跨主题复用的家具/容器/小件/堆叠 | **40 个模型**（U1 家具 18 + U2 小件 20 + U3 堆叠 2） | 建一次库；A3 场景里被 B0 判为 `reuse`，不提取不重建 |
| **R2 主题立体** | 单主题符号件（动物/人物/器械/植物…） | **42 个新模型**（105 件特有件归并后） | B0 判 `extract`/`variant` → B1 宫格 → C 切 → D 3D → E 渲染 |
| **R3 平面附着** | 挂画/地毯/花环/挂钟/镜子/墙牌/地布 | **14 类通用模板 + 24 件主题件** | B0 判 `extract_flat` → 与立体件同走 B1 宫格 → C 切后进直用池；**跳过 D/E/F1**；角度偏差用边线拟合校正；通用模板按风格存版本 |
| **R4 纯 2D 装饰** | 墙贴/剪影/贴纸 | 含在 R3 内 | 与 R3 同路（B1 宫格 → C 切后直用）；纯 2D 可程序绘制，不必 3D |

**3D 库总规模 = 40 通用 + 42 主题 = 82 个模型**（一次性 $16–41）；平面件 38 件/模板全部零 3D。
**R3 平面件落位（三平面仿射，零 3D）**

`c = cos45° = 0.7071`、`r = k·c = 0.3748`（k = 0.53）：

```
floor:  P = A + x·(-c,+r) + y·(+c,+r)
wallL:  P = A + x·(+c,-r) + y·(0,+1)      // art +x 指向内角
wallR:  P = A + x·(-c,-r) + y·(0,+1)
桌面:   floor 基 + (0,-h)                  // 正交投影下所有水平面共享同一仿射
```

纪律：**先映射点、再在屏幕空间描边**（`ctx.transform` 后直接 stroke 会各向异性缩放线宽）；圆按平面采样点映射成椭圆，不要按外接矩形拉伸。验证页 `tmp/pipeline-v2/scripts/plane-affine-check.html` / `refs/plane-affine-check.png`。

### 10.5 轴 B：形态原型（14 族）

这是“到底怎么分类”的主表：**先看它是什么形态，再看它放哪里、能不能装东西**。

| 族 | 原型（archetype） | 典型物品 | 默认槽位 | 可组合 | 进 3D？ |
|---|---|---|---|---|---|
| **F01 坐卧** | seat / bed | 木椅、圆凳、长凳、单人床、婴儿床 | S1 | C1 空载承托 | ✅ |
| **F02 桌台** | table / desk / vanity | 方桌、圆桌、梳妆台、床头柜、控制台 | S1 | C1 空载承托 | ✅ |
| **F03 收纳** | cabinet / chest / crate | 矮柜、高柜、平盖箱、拱盖箱、工装柜、货箱 | S1/S2 | C2 空载容器 | ✅ |
| **F04 架类** | shelf / rack | 开放书架、壁挂搁板、梯形架、托盘架、工具挂板 | S1/S5 | C1+C4（层板空载，书另放） | ✅（挂板除外） |
| **F05 容器** | basket / bin / barrel / jar / vase / trough | 藤篮、收纳筐、木桶、陶罐、玻璃罐、水槽 | S2/S3 | C2 空载容器 | ✅ |
| **F06 植物自然** | plant / flower / mushroom / coral / rock / shell | 盆栽、花束、蘑菇、珊瑚、礁石、贝壳 | S2/S3 | C3 一体件 | ✅ |
| **F07 灯具** | lamp / lantern / candle | 台灯、提灯、烛台、吊灯 | S3/S2 | C3 一体件 | ✅ |
| **F08 玩偶动物** | plush / person / animal | 泰迪熊、人物、牛羊、狐狸、恐龙、章鱼、海龟 | S2/S3 | C3 一体件 | ✅ |
| **F09 器械载具** | machine / vehicle | 火箭、控制台、氧气站、营灶、烤炉、独轮车、雪橇、纺车 | S1 | C3 一体件 | ✅ |
| **F10 食物餐具** | food / tableware | 蛋糕、面包、饼干、奶酪、茶壶、杯、盘 | S3 | C3 / C5 | ✅ |
| **F11 工具文具** | tool / stationery / book | 锤、铲、望远镜、罗盘、书堆、工具箱、卷轴 | S3 | C3 / C4 | ✅ |
| **F12 堆叠** | stack | 干草捆、柴堆、砖堆、轮胎堆、礼物堆、谷袋、彩蛋、饼干 | S2/S7 | C5 堆叠件 | ✅ |
| **F13 建筑结构** | structure / board | 梯子、栏杆、路牌、锯木架、遮阳伞、告示板 | S1/S5 | C3 一体件 | ✅（板类除外） |
| **F14 平面装饰** | rug / frame / wreath / clock / mirror / plaque / decal / textile | 地毯、挂画、花环、挂钟、镜子、墙牌、墙贴、抱枕、地布 | S1/S5 | C3 | ❌ 不建 3D（仍走 B1 宫格） |

**归类判定顺序**（每件物品只走一次）：
1. 能贴在一个平面上（墙/地/桌面）且厚度可忽略 → **F14 平面装饰**（R3/R4）
2. 是“承载别的物品”的结构（有台面/坐面/床面/层板）→ **F01/F02/F03/F04**（C1）
3. 是“装东西”的容器（有内腔）→ **F03/F05**（C2）
4. 由多个相同单元堆起来 → **F12 堆叠**（C5）
5. 其余一体成型的立体件 → **F06–F11、F13**（C3）

### 10.6 轴 C：摆位槽位（S1–S7）

| 槽位 | 定义 | 典型物品 | 需要宿主？ | 组合方式 |
|---|---|---|---|---|
| **S1 地面大件** | footprint ≥ 0.25 房间宽 | 桌椅、床、柜、书架、大盆栽、器械、结构件 | 否 | 放在地面，按 y 排序遮挡 |
| **S2 地面小件** | 0.05–0.25 房间宽 | 篮子、箱子、动物、小盆栽、落地灯 | 否 | 放在地面 |
| **S3 台面** | 站在某个水平面上 | 杯盘、书本、蜡烛、小盆栽、玩偶、食物 | **是（C1 宿主）** | 宿主 sprite 之上，底边锚定台面 |
| **S4 架内/柜内** | 放在开放架/柜/篮内部 | 书、罐子、礼物、衣物 | **是（层板/内腔）** | 需要宿主分层（后板+前框），阶段二 |
| **S5 墙面** | 挂在左墙/右墙 | 挂画、花环、挂钟、镜子、墙牌、挂钩 | 是（墙面） | A3 提取已带角度，直用；重画/校正时用三平面仿射 |
| **S6 悬挂** | 挂在墙高处/顶部 | 吊饰、彩旗、吊灯 | 是（墙高） | 按 wallL/wallR 平面 + 上锚点 |
| **S7 堆叠** | 多个单元叠放 | 干草、砖、轮胎、礼物、柴、彩蛋 | 否/可叠 | 单件模型 + 1/3/堆变体 |

**“面上”和“里面”要分开**：
- **S3 台面 = 一期就能做**：宿主只需顶面干净，小件按底边锚点画在宿主之上（z-order 在后），缩放按尺寸档。
- **S4 架内/柜内 = 二期**：单个 sprite 无法表现“在内部”的遮挡（小件会盖住前框）。需要宿主拆成 **后板层 + 前框层** 两层，小件夹在中间；或只做“开架”（无门）宿主。闭门柜/盖箱不提供 S4。
- 因此**家具空载**是一期组合的前提：桌子/椅子/床/柜顶/层板都不许画上固化的内容物。

### 10.7 轴 D：可组合性（C1–C5）与空载规则

| 等级 | 定义 | 典型物品 | 生产要求 |
|---|---|---|---|
| **C1 空载承托** | 有可用的台面/坐面/床面/层板 | 桌、椅、凳、长凳、床、书架层板、柜顶、箱顶 | **承托面必须完全干净**；不许桌布/杯盘/书/靠垫/被子 |
| **C2 空载容器** | 有内腔，默认空置 | 篮、筐、箱、柜、桶、罐、槽 | 门/盖默认关闭；内部不画内容物；需要“打开”另做变体 |
| **C3 一体件** | 不可拆的整体 | 盆栽（盆+植物）、灯、动物、器械、食物盘、工具 | 直接整体建模，不做拆件 |
| **C4 可选组合** | 主体 + 可换配件 | 书架+书、桌+桌布、营灶+壶杯、工具箱+工具 | 默认只做主体；配件走 U2；需要时做“含配件”变体 |
| **C5 堆叠件** | 相同/相似单元叠放 | 干草、砖、轮胎、礼物、谷袋、柴、彩蛋、饼干 | 做“单件 + 1/3/堆”三档变体，或单件 + 程序化堆叠 |

**空载规则的例外（允许留在结构里）**：
- 书架层板、椅背/扶手、柜门把手、床架、抽屉拉手、篮子的提手——这些是**结构**，不是内容物。
- 固定软包坐垫（椅子自带）可以保留；可拆抱枕/坐垫属于 U2 小件。
- 床垫属于结构；被子/枕头属于 C4 软装（平面件或 U2）。

**AI 提示词禁令**（生成 U1/U2 库模型的 C1/C2 宿主时逐条写进 prompt；A3 展示场景不受此限）：
```
Keep the tabletop / seat / bed surface completely empty.
Do not place any objects, cups, plates, books, plants, or cloth on it.
Cabinet doors and chest lids must be closed.
No tablecloth, no bedding, no cushions (unless part of the upholstery).
No props, no decorations on the surface.
```

**回答“桌子椅子面上是不是不放东西最好？”——是，而且这是库结构的前提**：
- 放了东西 = 小件被烘焙进家具，不能替换、不能跨主题复用、不能换风格单独出图。
- 空载 = 一个桌子 × 20 个小件 × 5 风格 = 100 种组合，只需 1 个桌子模型 + 20 个小件模型。
- 唯一代价是组合时要处理锚点/缩放/遮挡，这部分由 S3 规则解决。

### 10.8 轴 E/F：主题与风格（皮肤轴）

#### 主题：13 套，按视觉家族分组（只影响批次排期，不影响几何）

| 家族 | 主题 | 共同视觉 | 生产特征 |
|---|---|---|---|
| **暖木乡村** | A、B、farm、woodland、nativity、christmas、gingerbread | 木色/暖棕/奶油/红绿点缀 | 家具+动物+食物多，平面墙饰多 |
| **冷色探索** | ocean、space、expedition、construction、dino | 蓝绿/金属/灰岩 | 器械+动物+堆叠多 |
| **节庆** | christmas、easter、nativity、gingerbread | 高饱和点缀/糖果色 | 节庆小件+平面装饰多 |

> 节庆与暖木有重叠（christmas/nativity/gingerbread），分组只用于 prompt 与批次组织，不是互斥分类。

**主题不决定几何的直接证据**：主题特有件里，坐卧 0 件、灯具 0 件、架类 0 件——这三族在所有主题里都用同一批通用模型；差异主要集中在平面装饰（23 件）、玩偶动物（22 件）、堆叠（12 件）上。

#### 风格：5 种，按“是否改结构”分两类

| 风格 | 类型 | 结构保留 | 风险点 | 处理 |
|---|---|---|---|---|
| **厚墨线故事书** | 表面类 | 高 | 无 | 默认风格 |
| **水彩软边** | 表面类 | 高 | 细腿/细绳易糊 | 叠一层算法轮廓线 |
| **国潮古风** | 表面+纹样 | 高 | 小件纹样拥挤 | 大件优先，小件简化纹样 |
| **纸艺拼贴** | 构造类 | 中 | 层叠边/镂空/细杆 | 剪影蒙版锁 + 分层 |
| **扁平矢量** | 构造类 | 中 | 重新比例、丢细节 | 蒙版锁 + 轮廓优先；动物四肢高风险 |

**风格 × 原型族风险预判**（待实测，✅=低风险，⚠️=需蒙版锁，❌=暂不做）：

| 族 | 厚墨线 | 水彩 | 国潮 | 纸艺 | 扁平 |
|---|---|---|---|---|---|
| F01 坐卧 | ✅ | ✅ | ✅ | ⚠️ | ⚠️ |
| F02 桌台 | ✅ | ✅ | ✅ | ⚠️ | ⚠️ |
| F03 收纳 | ✅ | ✅ | ✅ | ⚠️ | ⚠️ |
| F04 架类 | ✅ | ✅ | ✅ | ⚠️ | ❌ |
| F05 容器 | ✅ | ✅ | ✅ | ✅ | ⚠️ |
| F06 植物自然 | ✅ | ⚠️ | ✅ | ✅ | ⚠️ |
| F07 灯具 | ✅ | ⚠️ | ✅ | ⚠️ | ⚠️ |
| F08 玩偶动物 | ✅ | ✅ | ✅ | ⚠️ | ❌ |
| F09 器械载具 | ✅ | ✅ | ✅ | ⚠️ | ⚠️ |
| F10 食物餐具 | ✅ | ✅ | ✅ | ✅ | ✅ |
| F11 工具文具 | ✅ | ⚠️ | ✅ | ⚠️ | ⚠️ |
| F12 堆叠 | ✅ | ✅ | ✅ | ⚠️ | ✅ |
| F13 建筑结构 | ✅ | ✅ | ✅ | ⚠️ | ⚠️ |

**纪律：风格永远不新建 3D 模型**。立体件风格差异在 F 段完成；F14 平面件不经 F1，风格在 A3/B1 提取时已带。构造类风格靠“外扩参考 + 剪影蒙版 + 补洞”锁姿势。

### 10.9 轴 G/H：尺寸档与复用层级

#### 尺寸档（相对房间宽度，房间宽 = 1.0）

| 档 | 相对宽度 | 典型物品 | 组合规则 |
|---|---|---|---|
| **L** | 0.35–0.80 | 床、衣柜、大书架、大器械、大树 | 占 S1，通常靠墙/靠角 |
| **M** | 0.15–0.35 | 桌椅、矮柜、大盆栽、动物（牛/鹿） | S1/S2，可并排 |
| **S** | 0.05–0.15 | 篮子、台灯、小盆栽、猫狗、礼物堆 | S2/S3 |
| **XS** | <0.05 | 杯、书、蜡烛、彩蛋、小工具 | S3/S4 |

模型入库只记 `size_class`（L/M/S/XS，由 B0 从场景 bbox 相对房间宽度判定）；**不要求真实尺寸/比例**（用户裁决）。E2 只做归一化，最终大小由编辑器/组合阶段按 `size_class` 缩放。

#### 复用层级

| 层级 | 定义 | 数量 | 生产 |
|---|---|---|---|
| **U 通用** | 跨 ≥3 主题复用，或作为组合基础件 | 40 个模型 | 建一次，全主题换风格 |
| **T 主题** | 单主题符号件 | 42 个模型 | 按主题建，同型变体共用 |
| **P 平面** | 平面附着/纯 2D | 14 类模板 + 24 件主题件 | B1 宫格 → C 切后直用，零 3D |

原 A/B/C 三档全部并入 **U 层**（用户裁决：A/B/C 都做通用）；不再按“主题覆盖数”分三档。

### 10.10 通用库结构（40 个模型）

#### U1 家具与承托（18 个，全部空载）

| 组 | 模型 | 槽位 | 可组合 |
|---|---|---|---|
| 坐卧 4 | 木椅 / 圆凳 / 长条凳 / 单人床 | S1 | C1 |
| 桌台 2 | 方桌 / 圆桌·梳妆台 | S1 | C1 |
| 收纳家具 4 | 双门矮柜 / 高衣柜·储物柜 / 平盖木箱 / 拱盖储物箱 | S1/S2 | C2 |
| 架类 4 | 开放书架 / 壁挂搁板 / 梯形置物架 / 多层托盘架 | S1/S5 | C1+C4 |
| 容器 4 | 提手藤篮 / 敞口收纳筐 / 陶罐·花瓶 / 木桶 | S2 | C2 |

#### U2 通用小物件（20 个，S3 内容物库；S4 二期）

| 组 | 模型 |
|---|---|
| 餐饮 4 | 茶具组（壶+杯）/ 盘·碗 / 食物（面包·蛋糕·饼干·奶酪）/ 节庆小件（彩蛋·糖果） |
| 书房 3 | 书堆 / 文具（卷轴·笔筒）/ 蜡烛·烛台 |
| 植物容器 4 | 小盆栽 / 玻璃罐·瓶 / 小篮·托盘 / 浇水壶 |
| 玩偶 1 | 玩偶·布偶（换色即变体） |
| 工具 4 | 小工具组 / 望远镜·罗盘 / 自然标本（化石·贝壳·海星）/ 工具箱（打开） |
| 灯具 2 | 台灯 / 提灯 |
| 杂项 2 | 礼物盒·小箱 / 头盔·护具 |

#### U3 堆叠（2 个）

| 模型 | 变体 | 出现主题 |
|---|---|---|
| 干草捆 | 单捆 / 三捆 / 草堆 | farm、easter |
| 柴堆 | 小堆 / 大堆 | christmas、nativity |

> U2 是“面上/里面”的内容物层，与 U1 解耦：桌子不画杯子，杯子单独建；篮子不画果子，果子单独建。

### 10.11 主题特有件重新归类（105 件 → 42 个新模型）

**归类方法**（每件走四步）：
1. **归原型**：按 §10.5 判定顺序落到 F01–F14。
2. **查通用**：原型已有 U1/U2/U3 模型的，直接复用（如 nightstand→方桌、locker→高柜、crate→木箱、barrel→木桶、watering can→U2 浇水壶）。
3. **查平面**：能贴墙/地的 → R3 平面件，与立体件同走 B1 宫格，C 切后直用（如墙牌、图表、地布、彩旗）。
4. **同型变体**：同主题内同一原型只建 1 个模型，其余做缩放/换色/换贴图变体（兔子大小、珊瑚 5 形态、礼物堆/礼物盒）。

**逐主题汇总**：

| 主题 | 件数 | 新增 3D | 复用通用 | 同型变体 | 平面件 | 主题新模型 |
|---|---|---|---|---|---|---|
| A | 3 | 2 | 1 | 0 | 0 | parasol, wheelbarrow |
| B | 4 | 0 | 4 | 0 | 0 | — |
| christmas | 7 | 3 | 1 | 1 | 2 | gift_stack, sled, snow_globe |
| construction | 9 | 4 | 1 | 0 | 4 | tire_stack, cone_group, brick_pile, sawhorse |
| dino | 2 | 0 | 1 | 0 | 1 | — |
| easter | 7 | 2 | 3 | 1 | 1 | rabbit, chick |
| expedition | 11 | 4 | 5 | 0 | 2 | camp_stove, signpost, dino_trex, dino_trike |
| farm | 12 | 6 | 3 | 0 | 3 | trough, wheelbarrow, sack_stack, cow, pig, duck |
| gingerbread | 6 | 1 | 4 | 0 | 1 | oven |
| nativity | 14 | 7 | 4 | 0 | 3 | spinning_wheel, mary, joseph, jesus_manger, lamb, donkey, ox |
| ocean | 14 | 4 | 2 | 4 | 4 | coral, rock, octopus, turtle |
| space | 9 | 4 | 3 | 0 | 2 | console, oxygen_station, comms_station, rocket |
| woodland | 7 | 6 | 0 | 0 | 1 | log_mushrooms, fox, mushrooms, squirrel, owl, fawn |
| **合计** | **105** | **43** | **32** | **6** | **24** | 去重后 **42**（wheelbarrow 由 A/farm 共用） |

**关键结论**：
- 105 件 = **24 件平面件**（走 B1 宫格，C 切后直用，不建 3D）+ **5 件提为通用堆叠**（干草/柴堆 → U3 两个模型）+ **76 件主题立体**。
- 76 件主题特有立体件 = **43 次新建（去重后 42 个模型，wheelbarrow 由 A/farm 共用）** + **27 件复用 U1/U2** + **6 件同型变体**。
- 42 个新模型按族分布：**玩偶动物 19、器械载具 9、堆叠 5、植物自然 4、建筑结构 3、容器 2**；坐卧/灯具/架类 0 新增。
- 按生产路线计（105 件）：**R1 通用立体 32 件**（27 件复用 U1/U2 + 5 件提为通用堆叠）、**R2 主题立体 49 件**（43 次新建 + 6 件同型变体）、**R3 平面 24 件**。

### 10.12 主题 × 原型矩阵

（只统计 105 件主题特有件；通用件覆盖的类目不在此表）

| 族 | A | B | christmas | construction | dino | easter | expedition | farm | gingerbread | nativity | ocean | space | woodland | 合计 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| 坐卧 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| 桌台 | 0 | 1 | 0 | 0 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 2 |
| 收纳 | 0 | 0 | 0 | 1 | 0 | 0 | 1 | 0 | 0 | 1 | 0 | 1 | 0 | 4 |
| 架类 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| 容器 | 1 | 1 | 1 | 0 | 0 | 1 | 1 | 1 | 1 | 1 | 0 | 0 | 0 | 8 |
| 植物自然 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 1 | 7 | 0 | 2 | 10 |
| 灯具 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| 玩偶动物 | 0 | 1 | 0 | 0 | 0 | 3 | 2 | 3 | 0 | 6 | 3 | 0 | 4 | 22 |
| 器械载具 | 1 | 0 | 1 | 0 | 0 | 0 | 1 | 1 | 1 | 1 | 0 | 4 | 0 | 10 |
| 食物餐具 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 1 | 3 | 0 | 0 | 0 | 0 | 4 |
| 工具文具 | 0 | 1 | 0 | 0 | 0 | 0 | 3 | 0 | 0 | 0 | 0 | 2 | 0 | 6 |
| 堆叠 | 0 | 0 | 3 | 3 | 0 | 2 | 0 | 3 | 0 | 1 | 0 | 0 | 0 | 12 |
| 建筑结构 | 1 | 0 | 0 | 2 | 0 | 0 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 4 |
| 平面装饰 | 0 | 0 | 2 | 3 | 1 | 1 | 2 | 3 | 1 | 3 | 4 | 2 | 1 | 23 |

**读法**：
- **平面装饰 23 件**：主题差异的第一载体 → 全部走 B1 宫格提件，跳过 3D，不占 3D 预算。
- **玩偶动物 22 件**：主题符号的第二载体 → 动物/人物是主题新模型的主要来源。
- **堆叠 12 件**：干草/礼物/轮胎/砖/柴/蛋 → 用“单件 + 堆叠变体”覆盖，不逐个建。
- **坐卧 0 / 灯具 0 / 架类 0**：三族在主题特有件里完全缺席 → 全部用通用库，证明“主题不决定几何”。
- **平面件总数 24 = F14 23 + F13 板类 1**（construction 的 drafting board 归 F13，但仍走 `extract_flat`）。

### 10.13 命名与 manifest 契约

**目录**：
```
assets/3d/
  u1/<archetype>_<variant>_<size>.glb     # 通用家具
  u2/<archetype>_<variant>_<size>.glb     # 通用小件
  u3/<archetype>_<variant>.glb            # 堆叠
  t/<theme>/<archetype>_<variant>.glb     # 主题件
assets/2d/plane/<style>/<archetype>_<variant>.png # 平面件（按风格存版本）
```

**manifest 字段**（每个模型一条）：
```json
{
  "id": "u1/table_rect_m",
  "route": "R1",
  "family": "F02",
  "archetype": "table",
  "slot": "S1",
  "composability": "C1",
  "size_class": "M",
  "themes": ["*"],
  "plane": null,
  "yaw": 0,
  "model": "assets/3d/u1/table_rect_m.glb",
  "render": "assets/3d/u1/table_rect_m.png",
  "variants": ["rect", "round"],
  "layered": false
}
```
平面件：
```json
{
  "id": "p/frame_rect_s",
  "route": "R3",
  "family": "F14",
  "archetype": "frame",
  "slot": "S5",
  "composability": "C3",
  "size_class": "S",
  "themes": ["*"],
  "plane": "wall",
  "style": "storybook",
  "affine": "wallL|wallR",
  "art": "assets/2d/plane/storybook/frame_rect.png",
  "layered": false
}
```
规则：
- `id` 前缀 = 复用层级：`u1/` `u2/` `u3/` `t/<theme>/` `p/`。
- `slot` 允许多值（如书架 `S1+S5`），用数组。
- `layered: true` 表示宿主支持 S4（后板+前框分层）；一期全部 false。
- `yaw` 只对 3D 模型有效，写入人工选面结果（§2.7）。
- `themes: ["*"]` = 全主题通用；主题件写具体主题列表。
- 平面库按风格存版本；B0 的 `reuse` 只匹配**当前风格**已有版本，否则判 `extract_flat`。

### 10.14 生产批次与落地顺序

> P4–P12 是**首版主题件预建**（清单来自现有 390 件统计与 §10.11 归并），用于先填库；正式主题上线仍以 **A3 满摆 → B0 盘点** 为准，B0 判 `extract`/`variant` 的缺口再补。

| 批次 | 内容 | 模型数 | 说明 |
|---|---|---|---|
| **P0** | 目录/manifest 契约/渲染器参数钉死 | 0 | 先定契约再建模型（与管线 B0 盘点区分） |
| **P1** | U1 家具与承托 | 18 | 全部空载，先验证 S3 组合 |
| **P2** | U2 通用小物件 | 20 | 桌椅上的内容物 |
| **P3** | U3 堆叠 | 2 | 干草/柴堆 |
| **P4** | 主题 nativity | 7 | 人物 3 + 动物 3 + 纺车 |
| **P5** | 主题 farm | 6 | 动物 3 + 槽 + 谷袋 + 独轮车 |
| **P6** | 主题 woodland | 6 | 动物 4 + 蘑菇 + 原木桩 |
| **P7** | 主题 construction | 4 | 轮胎/锥/砖/锯木架 |
| **P8** | 主题 expedition | 4 | 营灶/路牌/两只恐龙 |
| **P9** | 主题 ocean | 4 | 珊瑚组/礁石/章鱼/海龟 |
| **P10** | 主题 space | 4 | 控制台/氧气站/通讯站/火箭 |
| **P11** | 主题 christmas | 3 | 礼物堆/雪橇/雪景球 |
| **P12** | 其余主题（easter/A/gingerbread） | 5 | 兔/鸡/伞/独轮车/烤炉 |
| **P13** | 主题平面件宫格提件（24 件） | 24 | 与立体件同批走 B1；C 切后直用 |
| **P13b** | 通用平面模板（14 类，按风格生成） | 14 | 不建 3D；入平面库供 B0 `reuse` |
| **P14** | 风格批 | — | 先厚墨线+水彩，再扩 3 种；平面件按风格在 B1/2D 单独出 |

**验证顺序**：
0. 先用 A3 满摆场景 + B0 盘点跑一遍：确认“通用/非通用/平面”三类判定正确，且场景可见件覆盖主题 30 件清单（缺件单独补提）。
1. U1 建完先做“空桌 + 3 个 U2 小件”组合测试（锚点/缩放/遮挡）。
2. 再跑一个完整主题（建议 nativity：人物+动物+平面件都有）。
3. 通过后批量建其余主题；平面件与立体件同批走 B1，C 切后直用。
4. 最后开风格批（2 风格验证 → 5 风格全量）。

---

## 附录 C：105 件主题特有件逐件归类

> 路线列：**通用立体 3D** = 复用 U1/U2/U3；**主题立体 3D** = 新建/变体（42 个去重模型）；**平面附着** = B1 宫格 → C 切后直用（不建 3D）。

| 主题 | 物品（原文） | 族 | 原型 | 槽位 | 可组合 | 路线 | 模型/复用 | 说明 |
|---|---|---|---|---|---|---|---|---|
| A | striped garden parasol with a wooden pole and scalloped edge | 建筑结构 | `parasol` | 地面大件 | 一体件 | 主题立体 3D | `theme.parasol` | 新 |
| A | copper watering can with a long spout | 容器 | `watering_can` | 台面 | 一体件 | 通用立体 3D | `U2.watering_can` | 并入通用小件 |
| A | wooden wheelbarrow filled with daisies | 器械载具 | `wheelbarrow` | 地面大件 | 一体件 | 主题立体 3D | `theme.wheelbarrow` | 与 farm 共用 |
| B | small nightstand with a drawer | 桌台 | `nightstand` | 地面大件 | 空载承托 | 通用立体 3D | `U1.table` | 复用方桌（抽屉/把手走贴图变体） |
| B | classic teddy bear with bow | 玩偶动物 | `plush` | 台面 | 一体件 | 通用立体 3D | `U2.plush` | 并入通用小件 |
| B | tall vase with dried flowers | 容器 | `vase` | 地面小件 | 一体件 | 通用立体 3D | `U1.vase` | 复用花瓶 |
| B | stack of old books | 工具文具 | `book_stack` | 台面 | 堆叠件 | 通用立体 3D | `U2.book_stack` | 并入通用小件 |
| christmas | stack of wrapped Christmas gifts with red and green ribbons | 堆叠 | `gift_stack` | 地面小件 | 堆叠件 | 主题立体 3D | `theme.gift_stack` | 新（礼物堆） |
| christmas | wooden sled with red ribbon and a small gift sack | 器械载具 | `sled` | 地面大件 | 一体件 | 主题立体 3D | `theme.sled` | 新 |
| christmas | neat stack of split firewood with pine sprigs | 堆叠 | `firewood_stack` | 地面小件 | 堆叠件 | 通用立体 3D | `U3.firewood` | 提为通用（christmas+nativity） |
| christmas | advent calendar with 24 little colorful doors | 平面装饰 | `calendar` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| christmas | group of three wrapped gift boxes with satin ribbons and bows | 堆叠 | `gift_stack` | 台面 | 堆叠件 | 主题立体 3D | `theme.gift_stack` | 复用礼物堆 |
| christmas | glass snow globe with a tiny snowy pine forest inside | 容器 | `snow_globe` | 台面 | 一体件 | 主题立体 3D | `theme.snow_globe` | 新 |
| christmas | striped floor cloth in deep green and cream | 平面装饰 | `floor_cloth` | 地面大件 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| construction | large blueprint drafting board with pinned site plans | 建筑结构 | `board` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用（立板可选 3D 变体） |
| construction | tool pegboard with wrenches, hammers and screwdrivers | 平面装饰 | `pegboard` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| construction | tall metal locker with a yellow and black hazard stripe | 收纳 | `locker` | 地面大件 | 空载容器 | 通用立体 3D | `U1.cabinet` | 复用高柜 |
| construction | wooden site notice board with pinned work memos | 平面装饰 | `notice_board` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| construction | round site emblem plaque with a crossed shovel and wrench | 平面装饰 | `plaque` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| construction | stack of two rubber tires with a wooden block | 堆叠 | `tire_stack` | 地面小件 | 堆叠件 | 主题立体 3D | `theme.tire_stack` | 新 |
| construction | group of three orange traffic cones | 堆叠 | `cone_group` | 地面小件 | 堆叠件 | 主题立体 3D | `theme.cone_group` | 新 |
| construction | small pile of red bricks on a wooden pallet | 堆叠 | `brick_pile` | 地面小件 | 堆叠件 | 主题立体 3D | `theme.brick_pile` | 新 |
| construction | wooden sawhorse with a folded tool belt | 建筑结构 | `sawhorse` | 地面大件 | 一体件 | 主题立体 3D | `theme.sawhorse` | 新 |
| dino | small nightstand with an egg-shaped knob | 桌台 | `nightstand` | 地面大件 | 空载承托 | 通用立体 3D | `U1.table` | 复用方桌（把手走贴图变体） |
| dino | hanging pterodactyl mobile with felt wings | 平面装饰 | `mobile` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| easter | a round bunny family wall plaque with three white rabbits | 平面装饰 | `plaque` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| easter | a galvanized metal watering can hanging from a wooden wall hook with a small daisy sprig | 容器 | `watering_can` | 台面 | 一体件 | 通用立体 3D | `U2.watering_can` | 并入通用小件 |
| easter | a friendly large white rabbit sitting with long ears and a pink nose | 玩偶动物 | `rabbit` | 地面小件 | 一体件 | 主题立体 3D | `theme.rabbit` | 新 |
| easter | a friendly speckled brown baby rabbit with a tiny cottontail | 玩偶动物 | `rabbit` | 地面小件 | 一体件 | 主题立体 3D | `theme.rabbit` | 复用兔（缩放变体） |
| easter | a fluffy yellow chick standing with tiny orange feet | 玩偶动物 | `chick` | 地面小件 | 一体件 | 主题立体 3D | `theme.chick` | 新 |
| easter | a cluster of painted Easter eggs in pink, yellow and blue with dot patterns | 堆叠 | `egg_cluster` | 台面 | 堆叠件 | 通用立体 3D | `U2.egg_cluster` | 并入通用小件 |
| easter | a small golden hay bale with a tuft of loose straw | 堆叠 | `hay` | 地面小件 | 堆叠件 | 通用立体 3D | `U3.hay` | 提为通用（farm+easter） |
| expedition | a stack of wooden supply crates with painted labels | 收纳 | `crate_stack` | 地面大件 | 堆叠件 | 通用立体 3D | `U1.chest` | 复用箱（堆叠变体） |
| expedition | a camp cooking stove with a kettle and two tin cups | 器械载具 | `camp_stove` | 地面大件 | 可选组合 | 主题立体 3D | `theme.camp_stove` | 新；壶/杯走 U2 |
| expedition | a wooden expedition signpost with three arrow boards | 建筑结构 | `signpost` | 地面大件 | 一体件 | 主题立体 3D | `theme.signpost` | 新 |
| expedition | a wooden water barrel with a long wooden ladle | 容器 | `barrel` | 地面小件 | 空载容器 | 通用立体 3D | `U1.barrel` | 并入通用容器 |
| expedition | a round compass wall board with a painted red needle | 平面装饰 | `plaque` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| expedition | a dinosaur bone wall plaque showing a painted skeleton | 平面装饰 | `plaque` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| expedition | a friendly green tyrannosaurus rex model with tiny arms and a big grin | 玩偶动物 | `dino_trex` | 地面小件 | 一体件 | 主题立体 3D | `theme.dino_trex` | 新 |
| expedition | a friendly triceratops model with three horns and a wide frill | 玩偶动物 | `dino_trike` | 地面小件 | 一体件 | 主题立体 3D | `theme.dino_trike` | 新 |
| expedition | a three-toed dinosaur footprint cast fossil in gray stone | 工具文具 | `specimen` | 台面 | 一体件 | 通用立体 3D | `U2.specimen` | 并入通用小件 |
| expedition | a spiral ammonite fossil stone with ridged rings | 工具文具 | `specimen` | 台面 | 一体件 | 通用立体 3D | `U2.specimen` | 并入通用小件 |
| expedition | a pair of field binoculars with a leather strap | 工具文具 | `binoculars` | 台面 | 一体件 | 通用立体 3D | `U2.binoculars` | 并入通用小件 |
| farm | a neat stack of rectangular golden hay bales tied with twine | 堆叠 | `hay` | 地面小件 | 堆叠件 | 通用立体 3D | `U3.hay` | 提为通用 |
| farm | a long wooden feed trough filled with fresh hay | 容器 | `trough` | 地面大件 | 空载容器 | 主题立体 3D | `theme.trough` | 新 |
| farm | a wooden wheelbarrow filled with golden hay | 器械载具 | `wheelbarrow` | 地面大件 | 一体件 | 主题立体 3D | `theme.wheelbarrow` | 与 A 共用 |
| farm | a stack of burlap grain sacks with stitched labels | 堆叠 | `sack_stack` | 地面小件 | 堆叠件 | 主题立体 3D | `theme.sack_stack` | 新 |
| farm | a wooden board holding a round wheel of cheese | 食物餐具 | `cheese` | 台面 | 一体件 | 通用立体 3D | `U2.food` | 并入通用食物 |
| farm | a round rooster wall plaque with a painted farm emblem | 平面装饰 | `plaque` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| farm | a pair of crossed wooden barn boards as a wall decoration | 平面装饰 | `wall_decor` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| farm | a cow bell wall hanger with a leather strap | 平面装饰 | `wall_hanger` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| farm | a friendly brown and white dairy cow with a small brass bell | 玩偶动物 | `cow` | 地面大件 | 一体件 | 主题立体 3D | `theme.cow` | 新 |
| farm | a small pink piglet with floppy ears and a curly tail | 玩偶动物 | `pig` | 地面小件 | 一体件 | 主题立体 3D | `theme.pig` | 新 |
| farm | a yellow duckling with a tiny orange beak and webbed feet | 玩偶动物 | `duck` | 地面小件 | 一体件 | 主题立体 3D | `theme.duck` | 新 |
| farm | a round golden hay mound with loose straw sticking out | 堆叠 | `hay` | 地面小件 | 堆叠件 | 通用立体 3D | `U3.hay` | 复用干草 |
| gingerbread | gingerbread brick oven with white icing mortar lines | 器械载具 | `oven` | 地面大件 | 一体件 | 主题立体 3D | `theme.oven` | 新 |
| gingerbread | gingerbread man wall plaque with icing bow | 平面装饰 | `plaque` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| gingerbread | hot cocoa pot with marshmallows | 食物餐具 | `teapot` | 台面 | 一体件 | 通用立体 3D | `U2.teapot` | 并入通用茶具 |
| gingerbread | glass jar filled with gumdrops | 容器 | `jar` | 台面 | 一体件 | 通用立体 3D | `U2.jar` | 并入通用瓶罐 |
| gingerbread | peppermint lollipop in a small pot | 食物餐具 | `lollipop` | 台面 | 一体件 | 通用立体 3D | `U2.lollipop` | 并入通用糖果 |
| gingerbread | stack of frosted sugar cookies | 食物餐具 | `cookies` | 台面 | 堆叠件 | 通用立体 3D | `U2.food` | 并入通用食物 |
| nativity | neat stack of split firewood | 堆叠 | `firewood_stack` | 地面小件 | 堆叠件 | 通用立体 3D | `U3.firewood` | 复用柴堆 |
| nativity | antique wooden spinning wheel | 器械载具 | `spinning_wheel` | 地面大件 | 一体件 | 主题立体 3D | `theme.spinning_wheel` | 新 |
| nativity | wooden barrel with wooden lid | 容器 | `barrel` | 地面小件 | 空载容器 | 通用立体 3D | `U1.barrel` | 并入通用容器 |
| nativity | three small gift chests with lids | 收纳 | `chest` | 地面大件 | 空载容器 | 通用立体 3D | `U1.chest` | 复用箱 |
| nativity | radiant Star of Bethlehem with long golden rays | 平面装饰 | `wall_decor` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| nativity | dried palm branch arrangement | 植物自然 | `plant` | 地面小件 | 一体件 | 通用立体 3D | `U1.plant` | 复用盆栽（换叶形） |
| nativity | young woman Mary kneeling in a blue robe with white veil, hands gently folded | 玩偶动物 | `person_mary` | 地面小件 | 一体件 | 主题立体 3D | `theme.mary` | 新 |
| nativity | bearded Joseph standing in a brown robe, one hand resting on a wooden staff | 玩偶动物 | `person_joseph` | 地面小件 | 一体件 | 主题立体 3D | `theme.joseph` | 新 |
| nativity | newborn baby Jesus lying in a wooden manger filled with fresh straw, swaddled snugly in a white cloth, sleeping peacefully | 玩偶动物 | `person_jesus_manger` | 地面小件 | 一体件 | 主题立体 3D | `theme.jesus_manger` | 新（人+马槽一体） |
| nativity | fluffy white lamb sitting on small hay patch | 玩偶动物 | `lamb` | 地面小件 | 一体件 | 主题立体 3D | `theme.lamb` | 新 |
| nativity | gray donkey standing with gentle eyes | 玩偶动物 | `donkey` | 地面小件 | 一体件 | 主题立体 3D | `theme.donkey` | 新 |
| nativity | brown ox standing with curved horns | 玩偶动物 | `ox` | 地面大件 | 一体件 | 主题立体 3D | `theme.ox` | 新 |
| nativity | scattered straw patch with tiny star shapes | 平面装饰 | `ground_decor` | 地面大件 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| nativity | striped floor cloth in earth tones | 平面装饰 | `floor_cloth` | 地面大件 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| ocean | a wide branching coral cluster with layered pink and orange branches | 植物自然 | `coral` | 地面小件 | 一体件 | 主题立体 3D | `theme.coral` | 新（珊瑚 3 变体） |
| ocean | a layered reef rock formation stacked from rounded gray and beige stones | 植物自然 | `rock` | 地面大件 | 一体件 | 主题立体 3D | `theme.rock` | 新 |
| ocean | a large round brain coral dome with winding ridges | 植物自然 | `coral` | 地面小件 | 一体件 | 主题立体 3D | `theme.coral` | 复用珊瑚 |
| ocean | a soft cluster of sea anemones with waving tentacles | 植物自然 | `coral` | 地面小件 | 一体件 | 主题立体 3D | `theme.coral` | 复用珊瑚 |
| ocean | a group of tall tube sponges with striped coral and cream bodies | 植物自然 | `coral` | 地面小件 | 一体件 | 主题立体 3D | `theme.coral` | 复用珊瑚 |
| ocean | a glass fishing float net hung from a wooden hook with three round floats | 平面装饰 | `wall_hanger` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| ocean | a round driftwood wall plaque painted with a flowing school of tiny fish | 平面装饰 | `plaque` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| ocean | a coral branch wall plaque mounted on a driftwood board | 平面装饰 | `plaque` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| ocean | a curling ocean wave wall scroll painted in blue and white | 平面装饰 | `wall_scroll` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| ocean | a large friendly octopus with curling arms and gentle round eyes | 玩偶动物 | `octopus` | 地面小件 | 一体件 | 主题立体 3D | `theme.octopus` | 新 |
| ocean | a friendly sea turtle with a patterned shell and wide flippers | 玩偶动物 | `turtle` | 地面小件 | 一体件 | 主题立体 3D | `theme.turtle` | 新 |
| ocean | a red starfish with rounded arms and small bumps | 玩偶动物 | `starfish` | 台面 | 一体件 | 通用立体 3D | `U2.specimen` | 并入通用小件 |
| ocean | a large spiral seashell resting on a little sand mound | 植物自然 | `shell` | 台面 | 一体件 | 通用立体 3D | `U2.specimen` | 并入通用小件 |
| ocean | a soft coral mound with small polyps and tiny leaves | 植物自然 | `coral` | 地面小件 | 一体件 | 主题立体 3D | `theme.coral` | 复用珊瑚 |
| space | wide control console with glowing amber buttons and three round screens | 器械载具 | `console` | 地面大件 | 一体件 | 主题立体 3D | `theme.console` | 新 |
| space | oxygen recharge station with two silver tanks and amber gauges | 器械载具 | `station` | 地面大件 | 一体件 | 主题立体 3D | `theme.oxygen_station` | 新 |
| space | stack of strapped cargo crates with blue labels | 收纳 | `crate_stack` | 地面大件 | 堆叠件 | 通用立体 3D | `U1.chest` | 复用箱（堆叠） |
| space | communications station with a small round antenna dish | 器械载具 | `station` | 地面大件 | 一体件 | 主题立体 3D | `theme.comms_station` | 新 |
| space | round wall plaque showing a painted solar system chart with planets on orbit rings | 平面装饰 | `chart` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| space | single round planet wall plaque showing a ringed gas planet | 平面装饰 | `plaque` | 墙面 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
| space | tall model rocket with white and orange fins and a round porthole | 器械载具 | `rocket` | 地面大件 | 一体件 | 主题立体 3D | `theme.rocket` | 新 |
| space | astronaut helmet with a reflective amber visor | 工具文具 | `helmet` | 台面 | 一体件 | 通用立体 3D | `U2.helmet` | 并入通用小件 |
| space | open metal toolbox with wrenches and spare bolts | 工具文具 | `toolbox` | 台面 | 可选组合 | 通用立体 3D | `U2.toolbox` | 并入通用工具 |
| woodland | a wall-mounted log slice with a cluster of red-capped mushrooms growing on it | 植物自然 | `log_mushrooms` | 墙面 | 一体件 | 主题立体 3D | `theme.log_mushrooms` | 新（原木桩） |
| woodland | a friendly orange fox sitting with a fluffy white-tipped tail and pointy ears | 玩偶动物 | `fox` | 地面小件 | 一体件 | 主题立体 3D | `theme.fox` | 新 |
| woodland | a large cluster of red-capped mushrooms with white spots and cream stems | 植物自然 | `mushrooms` | 地面小件 | 一体件 | 主题立体 3D | `theme.mushrooms` | 新 |
| woodland | a friendly reddish-brown squirrel holding an acorn with a big bushy tail | 玩偶动物 | `squirrel` | 地面小件 | 一体件 | 主题立体 3D | `theme.squirrel` | 新 |
| woodland | a friendly round brown owl with big golden eyes and folded wings | 玩偶动物 | `owl` | 地面小件 | 一体件 | 主题立体 3D | `theme.owl` | 新 |
| woodland | a gentle spotted fawn with long ears and thin legs | 玩偶动物 | `fawn` | 地面小件 | 一体件 | 主题立体 3D | `theme.fawn` | 新 |
| woodland | a neat pile of golden and orange autumn leaves with a few small twigs | 平面装饰 | `ground_decor` | 地面大件 | 一体件 | 平面附着 | `-` | 宫格提件→C 切后直用 |
