/**
 * 预设风格卡常量表（docs/10-dynamic-items-design.md v2 §4：首批 6 张，前端呈现层资产）。
 *
 * id/label 与 example/assets/templates/style_cards.json（I1 落地的种子数据）
 * 逐字段对齐——POST /api/v1/generations 的 styleId 直接取这里的 id；
 * promptEn 不进前端（后端按卡 id 组装提示词，前端只渲染 label/emoji/色样）。
 *
 * "custom" 不是一张卡：选「自定义风格」时 styleId 固定传 CUSTOM_STYLE_ID，
 * styleBrief 带用户原文（≤200 字，后端校验）。都不选 = 经典模板风格
 * （POST 不带 styleId/styleBrief，免费零额外调用——UI 明示「经典风格 · 免费」）。
 */

/** 一张预设风格卡（swatch = 色块小样的渐变起止色，纯 CSS 呈现用）。 */
export interface StyleCard {
  id: string;
  label: string;
  emoji: string;
  /** [渐变起始色, 渐变结束色]（与风格卡主色调直觉对应，非设计系统 token）。 */
  swatch: [string, string];
}

/** 首批 6 张预设卡（docs/10 §4：海洋/森林/糖果/圣诞/太空/复古厨房——
 *  2026-11-08 语言裁决后 label 呈现英文；id 与后端契约冻结不变）。 */
export const STYLE_CARDS: StyleCard[] = [
  { id: 'ocean', label: 'Ocean', emoji: '🌊', swatch: ['#8fd3e8', '#2b7fa8'] },
  { id: 'forest', label: 'Forest', emoji: '🌲', swatch: ['#b0cf9a', '#4a6b3d'] },
  { id: 'candy', label: 'Candy', emoji: '🍬', swatch: ['#f9c5d5', '#e58fb1'] },
  { id: 'christmas', label: 'Christmas', emoji: '🎄', swatch: ['#b8d8be', '#9c2b2b'] },
  { id: 'space', label: 'Space', emoji: '🚀', swatch: ['#9aa7d8', '#2d3561'] },
  { id: 'retro_kitchen', label: 'Retro Kitchen', emoji: '🍳', swatch: ['#f2d291', '#c94f3d'] },
];

/** 自定义风格的 styleId 语义值（后端契约：styleId="custom" 时 styleBrief 必填）。 */
export const CUSTOM_STYLE_ID = 'custom';

/** 自定义风格文本上限（docs/10 §4：自由文本 ≤200 字）。 */
export const STYLE_TEXT_LIMIT = 200;

/** 主题描述（brief）上限：与后端契约一致 ≤200 字，留空 = 经典物品清单。 */
export const BRIEF_TEXT_LIMIT = 200;
