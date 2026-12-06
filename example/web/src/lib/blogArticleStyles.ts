/**
 * Scoped article typography. Tailwind v4 preflight zeroes heading sizes, so a
 * Markdown-rendered body needs this injected once per page (same shape as the
 * shuijing article styles, adapted to the example palette).
 */
export const BLOG_ARTICLE_STYLES = String.raw`
.blog-article {
  color: #334155;
  font-size: 16px;
  line-height: 1.75;
  overflow-wrap: break-word;
}
.blog-article h1,
.blog-article h2,
.blog-article h3,
.blog-article h4 {
  color: #0f172a;
  letter-spacing: -0.01em;
  font-weight: 700;
}
.blog-article h1 { font-size: 1.75rem; line-height: 1.25; margin: 2.2rem 0 0.8rem; }
.blog-article h2 { font-size: 1.5rem; line-height: 1.3; margin: 2rem 0 0.75rem; }
.blog-article h3 { font-size: 1.25rem; line-height: 1.35; margin: 1.6rem 0 0.6rem; }
.blog-article h4 { font-size: 1.05rem; line-height: 1.4; margin: 1.3rem 0 0.5rem; }
.blog-article p { margin: 0.85rem 0; }
.blog-article ul,
.blog-article ol { margin: 0.85rem 0; padding-left: 1.5rem; }
.blog-article ul { list-style: disc; }
.blog-article ol { list-style: decimal; }
.blog-article li { margin: 0.35rem 0; }
.blog-article li::marker { color: #94a3b8; }
.blog-article img {
  display: block;
  max-width: 100%;
  height: auto;
  margin: 1.4rem auto;
  border: 1px solid #e2e8f0;
  border-radius: 12px;
}
.blog-article figure { margin: 1.4rem 0; }
.blog-article figcaption {
  margin-top: 0.45rem;
  text-align: center;
  font-size: 0.8rem;
  color: #64748b;
}
.blog-article a {
  color: #2563eb;
  text-decoration: underline;
  text-underline-offset: 3px;
}
.blog-article a:hover { color: #1d4ed8; }
.blog-article strong { color: #0f172a; font-weight: 600; }
.blog-article blockquote {
  margin: 1.3rem 0;
  padding: 0.25rem 1.1rem;
  border-left: 3px solid #d6d3d1;
  color: #64748b;
}
.blog-article pre {
  margin: 1.3rem 0;
  padding: 1rem 1.1rem;
  background: #0f172a;
  color: #e2e8f0;
  border-radius: 12px;
  overflow-x: auto;
  font-size: 0.875rem;
  line-height: 1.6;
}
.blog-article code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 0.9em;
}
.blog-article pre code { background: none; padding: 0; border: none; }
.blog-article :not(pre) > code {
  background: #f1f5f9;
  border: 1px solid #e2e8f0;
  border-radius: 6px;
  padding: 0.1em 0.35em;
}
.blog-article table {
  width: 100%;
  border-collapse: collapse;
  margin: 1.3rem 0;
  font-size: 0.925rem;
}
.blog-article th,
.blog-article td {
  border: 1px solid #e2e8f0;
  padding: 0.5rem 0.7rem;
  text-align: left;
  vertical-align: top;
}
.blog-article th { background: #f8fafc; color: #0f172a; font-weight: 600; }
.blog-article hr {
  margin: 2rem 0;
  border: none;
  border-top: 1px solid #e2e8f0;
}
`
