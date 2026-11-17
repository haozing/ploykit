/**
 * 营销页站点级常量：品牌名与导航/footer 配置（docs/12 §1/§2）。
 *
 * 2026-11-08 语言裁决（SEO 审计）：全站统一英文面——原「模板页中文面
 * （叠景贴纸）」分工废除（与选词文档 §6.3「/templates/{id} = 英文长尾词
 * 承接页」正面冲突）。英文营销面是 SEO 主战场，品牌位 = title 逐字定稿
 * 里的 "Sticker Scene Maker"。导航挂 Templates/Gallery/Pricing，About/
 * Docs 留 footer（任务 G）。
 */

export const SITE_NAME_EN = 'Sticker Scene Maker';

/**
 * 站点绝对地址：body 内 JSON-LD / og:url / share 卡需要的可达 URL 前缀。
 * 2026-11-17 从 lib/works.ts 迁入——那里是「作品 DTO」模块，语义错位，而
 * BlogPosting / BreadcrumbList / ImageObject 都要用它。canonical 与 head 内
 * 的 og:* 由 Go 组装层按 PUBLIC_BASE_URL 绝对化，不走本常量。
 * works.ts 保留 `export { SITE_URL, absoluteUrl } from './site'` 兼容旧 import。
 */
export const SITE_URL = 'https://www.stickerscenemaker.com';

/** 相对路径 → 站点绝对 URL（schema.org 要求可达 URL 的字段专用；已绝对原样返回）。 */
export function absoluteUrl(path: string): string {
  if (/^https?:\/\//.test(path)) return path;
  return `${SITE_URL}${path.startsWith('/') ? '' : '/'}${path}`;
}

/**
 * 全站联系邮箱（2026-11-13）：about/privacy/terms 三页共用同一常量。
 * 发件域 stickerscenemaker.com 已在 Resend 验证（DKIM/SPF），可按此域收发
 * （收信走 MX/转发规则，见 prod-external-services-audit 记忆）。改地址只动这一处。
 */
export const SITE_CONTACT_EMAIL = 'hello@stickerscenemaker.com';

/** 顶部导航（薄条）：产品词簇入口 + 编辑器转化口。 */
export const SITE_NAV_TOP = [
  { to: '/templates', label: 'Templates' },
  { to: '/gallery', label: 'Gallery' },
  { to: '/pricing', label: 'Pricing' },
] as const;

/** footer 兜底导航：低频页（About/Docs）按任务约定只留 footer。 */
export const SITE_NAV_FOOTER = [
  { to: '/templates', label: 'Templates' },
  { to: '/gallery', label: 'Gallery' },
  { to: '/online', label: 'Online Sticker Maker' },
  { to: '/blog', label: 'Blog' },
  { to: '/pricing', label: 'Pricing' },
  { to: '/about', label: 'About' },
  { to: '/docs', label: 'Docs' },
  { to: '/privacy', label: 'Privacy' },
  { to: '/terms', label: 'Terms' },
] as const;
