# @ploykit/runtime

React SSR / prerender bridge：`hydrate`（客户端注水）、`server`（流式渲染）、`routes`（`routeTable` 契约）与 `browser` 工具。

## 路由栈绑定（编译期，非可选 peer）

`react-router` 是**值引用**（`Routes` / `Route` 在 `routes.ts` 参与运行时渲染），不是类型依赖——`peerDependencies` 里的 `react-router: ^7` 因此是硬性要求，装了本包就必须装 react-router。

**自选路由栈的产品**（如 @tanstack/react-router）**不要安装本包**：直接消费 `@ploykit/client`（请求层）与 `@ploykit/hooks`（状态层）即可，两者对路由栈零依赖。安装警告"missing peer react-router"的正确反应是不装本包，而不是补装一个用不上的路由栈。

## 浏览器兼容与结构化数据

- `installDomCompatGuard()`（根入口导出）：浏览器自动翻译会把文本节点移出 React 的节点树，导致提交阶段 `removeChild`/`insertBefore` 抛 `NotFoundError`（React #11538）。该守卫把父节点不匹配的调用变为安全 no-op，幂等、在 SSR / QuickJS 下为空操作；`createClientEntry` 会自动安装，自建 `createRoot` 入口显式调用一次即可。
- JSON-LD：`emitDirective('head', [{ tag: 'script', attrs: { type: 'application/ld+json' }, children: '<json>' }])` 在浏览器端按单例 upsert（水合采纳 SSR 元素、SPA 导航原位替换 `textContent`、空正文删除），与 renderx 的 head 白名单例外配套；日常使用 `@ploykit/hooks` 的 `useJsonLd()`。
