-- GSC 首轮复盘 P0（docs/seo-review-2026-11-14.md）：两篇中文框架自述 demo 文
-- （59 词孤儿薄页，英文营销面全站 0 内链）下架。种子清单已从 internal/blog
-- 移除，但 ON CONFLICT DO NOTHING 只插不删——存量 DB 的行在此物理删除，
-- sitemap（renderx RegisterPaths("/blog/:slug") ← blog.List）随之不再枚举。
DELETE FROM blog_post WHERE slug IN ('hello-renderx', 'quickjs-inside');
