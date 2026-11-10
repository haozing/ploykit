/**
 * JSON-LD <script> 安全序列化（e2e T5 P2-1）。
 *
 * 为什么存在：`JSON.stringify(data)` 直进 dangerouslySetInnerHTML 时，内容里
 * 的 `</script>` 会截断 script 元素（经典 JSON-LD break-out）→ 存储型 XSS。
 * 今天进入各 JSON-LD sink 的名字全部来自 builtin 种子（用户主题被货架过滤挡在
 * List 之外），不可达——但 Phase 4 一旦允许用户主题带清单上架即成现实洞。
 * 统一走本助手：`<` 转义为 `\u003c`（JSON 语义不变，HTML 语义安全）。
 */
export function jsonLd(data: unknown): string {
  return JSON.stringify(data).replace(/</g, '\u003c');
}
