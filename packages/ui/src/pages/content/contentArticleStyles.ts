/**
 * Scoped article typography for content entries. Tailwind v4 preflight zeroes
 * heading sizes, so a Markdown-rendered body needs this injected once per page.
 * Pure strings — safe to import during SSR.
 */
export const CONTENT_FOCUS_RING =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring'
export const CONTENT_CARD_SHADOW =
  'shadow-[0_1px_2px_rgba(46,32,16,0.05),0_14px_30px_-20px_rgba(76,50,20,0.26)]'
export const CONTENT_CARD_SHADOW_HOVER =
  'hover:shadow-[0_2px_4px_rgba(46,32,16,0.06),0_22px_44px_-20px_rgba(76,50,20,0.38)]'

export const CONTENT_ARTICLE_CLASS = 'content-article'

export const CONTENT_ARTICLE_STYLES = String.raw`
.content-article {
  color: #334155;
  font-size: 16px;
  line-height: 1.75;
  overflow-wrap: break-word;
}
.content-article h1,
.content-article h2,
.content-article h3,
.content-article h4 {
  color: #0f172a;
  letter-spacing: -0.01em;
  font-weight: 700;
}
.content-article h1 { font-size: 1.75rem; line-height: 1.25; margin: 2.2rem 0 0.8rem; }
.content-article h2 { font-size: 1.5rem; line-height: 1.3; margin: 2rem 0 0.75rem; }
.content-article h3 { font-size: 1.25rem; line-height: 1.35; margin: 1.6rem 0 0.6rem; }
.content-article h4 { font-size: 1.05rem; line-height: 1.4; margin: 1.3rem 0 0.5rem; }
.content-article p { margin: 0.85rem 0; }
.content-article ul,
.content-article ol { margin: 0.85rem 0; padding-left: 1.5rem; }
.content-article ul { list-style: disc; }
.content-article ol { list-style: decimal; }
.content-article li { margin: 0.35rem 0; }
.content-article li::marker { color: #94a3b8; }
.content-article img {
  display: block;
  max-width: 100%;
  height: auto;
  margin: 1.4rem auto;
  border: 1px solid #e2e8f0;
  border-radius: 12px;
}
.content-article figure { margin: 1.4rem 0; }
.content-article figcaption {
  margin-top: 0.45rem;
  text-align: center;
  font-size: 0.8rem;
  color: #64748b;
}
.content-article a {
  color: #2563eb;
  text-decoration: underline;
  text-underline-offset: 3px;
}
.content-article a:hover { color: #1d4ed8; }
.content-article strong { color: #0f172a; font-weight: 600; }
.content-article blockquote {
  margin: 1.3rem 0;
  padding: 0.25rem 1.1rem;
  border-left: 3px solid #d6d3d1;
  color: #64748b;
}
.content-article pre {
  margin: 1.3rem 0;
  padding: 1rem 1.1rem;
  background: #0f172a;
  color: #e2e8f0;
  border-radius: 12px;
  overflow-x: auto;
  font-size: 0.875rem;
  line-height: 1.6;
}
.content-article code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 0.9em;
}
.content-article pre code { background: none; padding: 0; border: none; }
.content-article :not(pre) > code {
  background: #f1f5f9;
  border: 1px solid #e2e8f0;
  border-radius: 6px;
  padding: 0.1em 0.35em;
}
.content-article table {
  width: 100%;
  border-collapse: collapse;
  margin: 1.3rem 0;
  font-size: 0.925rem;
}
.content-article th,
.content-article td {
  border: 1px solid #e2e8f0;
  padding: 0.5rem 0.7rem;
  text-align: left;
  vertical-align: top;
}
.content-article th { background: #f8fafc; color: #0f172a; font-weight: 600; }
.content-article hr {
  margin: 2rem 0;
  border: none;
  border-top: 1px solid #e2e8f0;
}
`
