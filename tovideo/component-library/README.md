# 组件库（Component Library）

首批 20 个有源码、变体声明和编译验证的精品组件。**manifest 是契约**：`definitionRef` 指向真实注册的 Definition（编译器默认集 + explainer-pack / free-scene 冻结车道），`npx tsx scripts/verify-component-library.mts` 随时可复核。

## 结构

```
manifest.json          # 契约：20 条目（kind/source/viewports/styles/capabilities/publicEvents/examples）
styles/                # ink@1 / midnight@1（宿主侧 StyleProfile；编译期映射 editorial-clean@v1 / dark-studio@v1）
native/                # 6 个 Go 原生模板卡（cover/listicle/feature/chart/quote/endcard；template.Apply 的 Card 输入）
nodes/<name>/          # 11 个 Node 组件 source（ComponentSource 文档，definitionRef 名不带版本——verify 动态解析）
free-scene/<name>/     # 3 个自由视觉冻结源（character/stage/beat-indicator；sanitize 车道）
```

## 使用

### 编译一个变体（Node 侧）

```bash
cd tovideo
npx tsx scripts/compile-component.mts \
  --source component-library/nodes/hero-title/source.json \
  --style  component-library/styles/midnight@1.json \
  --viewport 1080x1920 --fps 30 --out /tmp/hero-out
# 产出 source.json / manifest.json / bundle.json / assets.json / review.json 五件套
```

### 导入 Go 宿主

编译五件套经 `POST /api/video/components/import`（单包）或逐件 ingest；变体落库为 draft，评审门（Task 15）PASS 后 published，即可被 `video_embed_node` / SceneSpec 组件实例引用。

### 原生组件

native/ 的 Card 直接喂 `scriptgen`（Compose 管线）——它们不是 NodePackage，走 Go 模板车道（T11 注册包装）。

## 验证

```bash
npx tsx scripts/verify-component-library.mts
# 20/20 entries verified：源存在、styles 可解析、node/free-scene 走真实编译车道、
# 64-hex bundleHash、capability 无非目标、publicEvents 与 Definition boundary 一致
```

## 风格映射

| 库内风格 | 宿主语义 | 编译期 StyleRef（真实注册名） |
|---|---|---|
| ink@1 | 亮色纸面 | editorial-clean@v1 |
| midnight@1 | 暗色演播室 | dark-studio@v1 |

`StyleProfile.Node` 是显式映射（Task 9 语义）——宿主风格名与编译器风格名**不强行同名**。

## 与 plan 清单的差异（mapping 列全记录）

- plan 的 bar-chart/sparkline 是**编译器默认集真身**（`bar-chart@2` / `sparkline@1`）——直接用。
- plan 的 comparison-split→`comparison@3`、flow-node→`flow-diagram@3`、protocol-node→`numbered-steps@2`、capability-card→`key-message@4`（最近邻映射，无虚构）。
- Definition 版本不进 manifest（verify 动态解析注册表现版本）——版本会演进，名字是稳定契约。
