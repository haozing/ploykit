/**
 * 营销页（英文面）站点级常量：品牌名与导航/footer 配置（docs/12 §1/§2）。
 *
 * 与中文面（TemplatePickPage/TemplateLandingPage 的 '叠景贴纸'）分开：英文
 * 营销面是 SEO 主战场，品牌位 = title 逐字定稿里的 "Sticker Scene Maker"
 * （docs/12 §1 路由表 '/' 行）。导航挂 Templates/Gallery/Pricing，About/
 * Docs 留 footer（任务 G）。
 */

export const SITE_NAME_EN = 'Sticker Scene Maker';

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
  { to: '/pricing', label: 'Pricing' },
  { to: '/about', label: 'About' },
  { to: '/docs', label: 'Docs' },
  { to: '/privacy', label: 'Privacy' },
  { to: '/terms', label: 'Terms' },
] as const;
