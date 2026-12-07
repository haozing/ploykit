# @ploykit/vite

Vite 集成层：把 React/lucide 的 chunk 分组、依赖去重和产品共享模块分组固化成可复用的 preset，避免每个产品手写 `manualChunks` 时踩到 chunk 环。

## 为什么需要它

Vite 的 `manualChunks` 按模块 id 匹配。一个常见但危险的写法是：

```ts
manualChunks(id) {
  if (id.includes('react')) return 'react'   // ❌
  if (id.includes('node_modules')) return 'vendor'
}
```

`id.includes('react')` 还会命中 `react-dom`、`@tanstack/react-router`、`@base-ui/react`、`lucide-react`、`react-is`……于是 `react` chunk 里有依赖 `vendor` 的包，`vendor` 又依赖 React，形成 chunk 环。Rollup 的初始化顺序被打乱后，React 的 CJS 包装函数会在 `exports` 尚未建立时执行，浏览器报：

```
Cannot set properties of undefined (setting 'Activity')
```

`Activity` 是 React 19 自己的导出，不是 lucide 图标。这不是 React 不能拆，是匹配写宽了。

另一个常见问题是把**所有** `node_modules` 塞进一个 `vendor`：

```ts
if (id.includes('node_modules')) return 'vendor'  // ❌ 按路由拆包失效
```

它会让每个页面 chunk 都依赖同一个大 chunk，路由级代码分割拿不到收益；如果页面还静态 import 了只存在于入口的业务模块，就会形成 `entry -> page` / `page -> entry` 的环，TanStack lazy route 会一直 pending。

## 使用

```ts
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import { ploykitVite } from '@ploykit/vite'

export default defineConfig({
  plugins: [
    react(),
    ploykitVite({
      // 入口和懒加载页面都会 import 的产品模块；放进独立 shared chunk，
      // 避免 page chunk 回头 import entry。
      shared: [/\/src\/(api-|lib\/)/],
    }),
  ],
})
```

插件做三件事：

1. `resolve.dedupe` 合并框架要求的单例包（React、React JSX runtime、TanStack Router/Query）。只放这些 peer 依赖：把未安装在项目根目录的包写进 dedupe 会让 Vite 解析失败。
2. `manualChunks` 只把 **精确的** React runtime（`react` / `react-dom` / `scheduler` / `use-sync-external-store`）放进 `react`，把 `lucide-react` 放进 `lucide`。
3. 其余模块返回 `undefined`，交给 Rollup 按入口/路由自动分块；`shared` 匹配的模块进入独立 `shared` chunk。

React/lucide 规则**先于函数型**消费方 `manualChunks` 执行，所以即使产品里还留着旧的宽泛 matcher，也不会再把 React 卷进 vendor 环；Rollup 传给 `manualChunks` 的第二参数 `{ getModuleInfo, getModuleIds }` 会原样透传。

对象型 `manualChunks`（`{ vendor: ['clsx'] }`）**不改写**：Rollup 自己负责把包名解析成模块并分配 chunk，改写成 id 查表会让这些分组静默失效。检测到对象型配置时插件会打印明确告警并跳过 React/lucide 分组；需要框架分组时请改用函数型 matcher 或 `ploykitChunks()`。

## API

### `ploykitVite(options?)`

返回 Vite `Plugin`，在 `config` hook 注入 dedupe 和 chunk 策略。支持多输出（`build.rollupOptions.output` 为数组）。

### `ploykitChunks(options?)`

纯函数，返回 `manualChunks` 函数。需要在已有配置里手动组合时用它：

```ts
import { ploykitChunks } from '@ploykit/vite'

export default defineConfig({
  build: {
    rollupOptions: {
      output: {
        manualChunks: ploykitChunks({ shared: [/\/src\/shared\//] }),
      },
    },
  },
})
```

### 选项

| 选项 | 默认 | 说明 |
|---|---|---|
| `reactChunk` | `'react'` | React runtime chunk 名；`false` 关闭 |
| `lucideChunk` | `'lucide'` | lucide-react chunk 名；`false` 关闭 |
| `groups` | `{}` | 额外分组，`Record<chunkName, Matcher[]>`；React/lucide 优先 |
| `shared` | `[]` | 入口与懒加载路由共享的产品模块 |
| `sharedChunk` | `'shared'` | shared 分组 chunk 名 |

`Matcher` 为字符串（子串匹配，自动归一化 Windows 路径）或正则。

### `PLOYKIT_DEDUPE`

框架要求的单例包列表（React runtime + TanStack Router/Query）。需要自己写 `resolve.dedupe` 时可直接展开；产品自己的包（例如 `@ploykit/ui`、zod）按需追加。

## 验证边界

- preset 只负责 chunk 图安全；首屏体积仍取决于产品是否按路由懒加载。页面全量静态 import 时，入口 chunk 依然会大。
- `shared` 路径要覆盖入口与懒加载页面都会 import 的产品模块。漏掉时仍可能出现 `page -> entry` 环。
- 对象型 `manualChunks` 会保留原语义但跳过框架分组；插件会告警，不会静默改写。
- 不要再用 `id.includes('react')` 或 `id.includes('node_modules')` 兜底；需要额外分组用 `groups`，并让框架规则先执行。

## 构建

```bash
npm run build -w @ploykit/vite   # tsc -> dist + ESM 扩展名修复
npm test -w @ploykit/vite
```

## 发布与 example 边界

`@ploykit/vite@0.1.0` 于 2026-12-07 手动首发（registry 版本列表里的 `0.0.0-stage` 是 npm 新包预留占位，`latest` 指向 0.1.0）。trusted publisher 已注册，`release.yml` 的发布循环已包含 `vite`（版本未 bump 时 `npm view` 检查会自动跳过）。example/web 已用 `ploykitVite()` 接线，路由与页面模块全部改为 `@ploykit/ui/...` 子路径导入：入口 chunk 685KB → 452KB，React runtime（226KB）与 lucide（30KB）独立成 chunk，构建不再有 >500KB 警告。

**`shared` 在 example 刻意未启用（实测结论）**：example 的落地页与博客页是 `render: 'static'` 同步导入，组件图本来就在首包；把 `@ploykit/ui` 组件整体搬进 shared 会让首载从 452KB 涨到 796KB（管理台专用组件被提前加载），而懒加载 chunk 静态 import 入口 chunk 在「入口先求值」的前提下未观察到 lazy route 卡 pending。产品只有真的遇到 `page -> entry` 环导致 TanStack 卡 pending 时，才按上文「验证边界」定向补 `shared` 匹配。
