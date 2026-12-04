# 组件库（Component Library）

首批 21 个有源码、变体声明和**交付矩阵证据**的精品组件。**manifest 是契约**：`definitionRef` 指向真实注册的 Definition 并钉住当前版本（explainer-pack / 编译器默认集 / free-scene 冻结车道），source 文档的 `definitionRef` 与 manifest 一致、**原样可重编译**——`npx tsx scripts/verify-component-library.mts` 随时复核整张验收矩阵（交付审计 2026-12-04 P1-11 修复）。

## 结构

```
manifest.json          # 契约：21 条目（20 视觉组件 + chart@1 原生卡自身条目）（kind/source/viewports/styles/capabilities/publicEvents/examples）
styles/                # ink@1 / midnight@1（宿主侧 StyleProfile；编译期映射 editorial-clean@v1 / dark-studio@v1）
native/                # 5 个 Go 原生模板卡（cover/listicle/feature/quote/endcard；template.Apply 的 Card 输入；
                       #   每条目的 long-text 样例在 <name>.long.json）
nodes/<name>/          # 12 个 Node 组件 source（ComponentSource 文档，definitionRef 带完整版本、原样可重编译；
                       #   long-text 压力样例在 source.long.json）
free-scene/<name>/     # 3 个自由视觉冻结源（character/stage/beat-indicator；sanitize 车道；
                       #   冻结车道按 viewBox 长宽比 fail-closed，逐比例供源：source.json=portrait、
                       #   source.landscape.json=landscape）
artifacts/             # 验收矩阵机器产物（每变体五件套 + 全部哈希，JSON 文本，入库）
reviews/               # 每条目一份评审记录（矩阵结果 + humanVisualCheck 如实 pending）
final-e2e-report.json  # verify 汇总：矩阵通过率；视觉列如实 pending
final-performance-report.json  # 每变体真实编译耗时（本次运行实测）
```

## 验收矩阵（verify-component-library.mts）

每条目 × 声明的每个 example（default + long-text）× 声明的每个 viewport × 声明的每个 style：

- **node / free-scene**：全部走真实编译车道（`compileComponent`），source 原样编译、零改写；每变体持久化
  `artifacts/<definitionRef>/<viewport>-<style>[.long].json`（manifest/bundle/assets/review + sourceHash/styleHash/variantHash/bundleHash）；
- **golden 关键帧**：每变体一帧，用参考渲染器（node-compiler/renderer）渲到 `reports/component-library/<definitionRef>/`
  ——**本地产物，不入库**（reports/ 已 gitignore）：像素是评审材料，不是提交物；
- **native**：真实编译与 lowering 在 Go 宿主（`template.Apply`）。Node 侧断言其声明的 templateKey 在 Go 模板目录
  （example/internal/video/app/template 的 `builtinTemplates` 注册表）真实存在，且每个 example 的原生输入文档
  （kind/templateKey/card.role/fps）符合契约——原生像素证据是 Go 车道的事，边界如实注明。

调试用参数：`--only <ref 子串>`（可多次）、`--concurrency <n>`、`--skip-golden`。

## 使用

### 编译一个变体（Node 侧）

```bash
cd tovideo
npx tsx node-compiler/scripts/compile-component.mts \
  --source component-library/nodes/hero-title/source.json \
  --style  component-library/styles/midnight@1.json \
  --viewport 1080x1920 --fps 30 --out /tmp/hero-out
# 产出 source.json / manifest.json / bundle.json / assets.json / review.json 五件套
# source 的 definitionRef 已带完整版本（hero-title@3）——原样编译，无需改写
```

### 导入 Go 宿主

编译五件套经 `POST /api/video/components/import`（单包）或逐件 ingest；变体落库为 draft，评审门（Task 15）PASS 后 published，即可被 `video_embed_node` / SceneSpec 组件实例引用。

### 原生组件

native/ 的 Card 直接喂 `scriptgen`（Compose 管线）——它们不是 NodePackage，走 Go 模板车道（T11 注册包装）。

## 验证

```bash
npx tsx scripts/verify-component-library.mts
# 全矩阵真实编译 + 原生契约核对 + 机器产物入库 + golden 本地渲染 + 两份汇总报告
# 结束打印矩阵摘要；任何真实编译失败都会如实列入失败清单并以非零码退出
```

## 风格映射

| 库内风格 | 宿主语义 | 编译期 StyleRef（真实注册名） |
|---|---|---|
| ink@1 | 亮色纸面 | editorial-clean@v1 |
| midnight@1 | 暗色演播室 | dark-studio@v1 |

`StyleProfile.Node` 是显式映射（Task 9 语义）——宿主风格名与编译器风格名**不强行同名**。

## 与 plan 清单的差异（mapping 列全记录）

- plan 的 bar-chart/sparkline 是**编译器默认集真身**（`bar-chart@2` / `sparkline@1`）——直接用。bar-chart 条目为
  kind=node，走编译器车道全矩阵真实编译（P1-11 修复：原声明 kind=native 却指向 nodes/bar-chart，被 native 分支跳过）。
- plan 的 comparison-split→`comparison@3`、flow-node→`flow-diagram@3`、protocol-node→`numbered-steps@2`、capability-card→`key-message@4`（最近邻映射，无虚构；另引入 metric-card@7，属明确范围变更）。
- **Definition 版本钉进 manifest 与 source**（verify 三方核对：source = manifest = 注册表现版本）——版本演进时三处一起改，
  verify 会拒绝任何漂移；名字仍是稳定契约。这是 P1-11 的修复语义：交付矩阵钉住"验证时的真实版本"。
- free-scene 条目逐比例供源（冻结车道的 fail-closed 宽容比约束），Go 原生模板几何只属 1080×1920 竖版画布（宿主
  native.go 的 viewport 守卫），其双比例证据在 Go 车道。
