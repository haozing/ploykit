/**
 * 模板 DTO 与 mock 兜底（docs/09-tool-site-dev-plan.md §6）。
 *
 * 为什么独立成模块而不是写在页面里：TemplatePickPage 与 TemplateLandingPage
 * 消费同一份类型与兜底数据——「共享规则不进页面」（rendering.md §2.2：从页面
 * 模块 import 一个值会把整页拖进对方的 chunk）。
 *
 * 字段与 Go 侧 sticker.templateListDTO（example/internal/sticker/templates.go）
 * 逐字段一致；Loader（集成阶段注册，example/cmd/app/renderx.go）的返回值
 * 直接展开为本组件 props（rendering.md §4.4：loader 返回值 = props 本身）。
 */

/** 一个面的槽位定义（slots 为兼容字段保留；张数事实源 = template.json 的 sheets（5×6=30），docs/09 D4）。 */
export interface TemplateFaceSpec {
  slots: number;
}

/** GET /api/v1/templates 的单条模板（§6 schema）。 */
export interface TemplateInfo {
  id: string;
  name: string;
  previewUrl: string;
  faces: Record<string, TemplateFaceSpec>;
}

/** GET /api/v1/templates 的整体响应。 */
export interface TemplateListResponse {
  templates: TemplateInfo[];
}

/**
 * mock 兜底：Loader 未接线（vite dev CSR 直开 / 集成前）时页面仍有完整可看
 * 的首屏。数据与 example/assets/templates/room_shell_B/template.json 一致——
 * 该资产已真实伺服于 public/templates/room_shell_B/，mock 不是假图。
 */
export const MOCK_TEMPLATES: TemplateInfo[] = [
  {
    id: 'room_shell_B',
    name: '暖色小屋',
    previewUrl: '/templates/room_shell_B/shell.png',
    faces: { left: { slots: 18 }, right: { slots: 18 }, floor: { slots: 18 } },
  },
];

/**
 * 模板落地页文案（前端呈现层资产；API DTO 不带文案，Loader 侧按 id 组装
 * description 后注入的方案留给集成阶段——本表是 id 命中时的前端兜底）。
 */
export const TEMPLATE_DESCRIPTIONS: Record<string, string> = {
  room_shell_B:
    '暖棕木屋×奶油纸配色，两墙一地三面等距房间。AI 按七点几何与五类图纸生成 30 张透视贴纸，拖入即自动吸附墙面与地板，导出即可打印的素材包。',
};

/** 取模板描述：命中文案表用文案，否则给通用兜底（含模板名）。 */
export function templateDescription(t: TemplateInfo): string {
  return TEMPLATE_DESCRIPTIONS[t.id] ?? `${t.name}：AI 透视贴纸模板，按五类图纸生成 30 张贴纸，拖入 2.5D 编辑器自由摆放与导出。`;
}
