/**
 * Scoped article typography for content entries. Tailwind v4 preflight zeroes
 * heading sizes, so a Markdown-rendered body needs this injected once per page.
 * Pure strings — safe to import during SSR.
 */
export const CONTENT_FOCUS_RING =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring'
export const CONTENT_CARD_SHADOW =
  'shadow-[0_1px_2px_rgba(15,23,42,0.04),0_14px_32px_-22px_rgba(15,23,42,0.22)]'
export const CONTENT_CARD_SHADOW_HOVER =
  'hover:shadow-[0_2px_6px_rgba(15,23,42,0.06),0_24px_48px_-24px_rgba(15,23,42,0.32)]'

export const CONTENT_ARTICLE_CLASS = 'content-article'

export const CONTENT_ARTICLE_STYLES = String.raw`
.content-article {
  color: color-mix(in oklab, var(--foreground) 82%, var(--muted-foreground));
  font-size: 1.0625rem;
  line-height: 1.8;
  overflow-wrap: break-word;
}
.content-article h1,
.content-article h2,
.content-article h3,
.content-article h4 {
  color: var(--foreground);
  letter-spacing: -0.02em;
  font-weight: 700;
  scroll-margin-top: 5rem;
}
.content-article h1 { font-size: 1.875rem; line-height: 1.2; margin: 2.4rem 0 1rem; }
.content-article h2 { font-size: 1.5rem; line-height: 1.3; margin: 2.2rem 0 0.85rem; }
.content-article h3 { font-size: 1.2rem; line-height: 1.4; margin: 1.8rem 0 0.65rem; }
.content-article h4 { font-size: 1.05rem; line-height: 1.45; margin: 1.4rem 0 0.5rem; }
.content-article p { margin: 1rem 0; }
.content-article > :first-child { margin-top: 0; }
.content-article ul,
.content-article ol { margin: 1rem 0; padding-left: 1.5rem; }
.content-article ul { list-style: disc; }
.content-article ol { list-style: decimal; }
.content-article li { margin: 0.4rem 0; }
.content-article li::marker { color: color-mix(in oklab, var(--primary) 55%, var(--muted-foreground)); }
.content-article img {
  display: block;
  max-width: 100%;
  height: auto;
  margin: 1.75rem auto;
  border: 1px solid var(--border);
  border-radius: 16px;
  box-shadow: 0 18px 40px -28px rgba(15, 23, 42, 0.35);
}
.content-article figure { margin: 1.6rem 0; }
.content-article figcaption {
  margin-top: 0.55rem;
  text-align: center;
  font-size: 0.8rem;
  color: var(--muted-foreground);
}
.content-article a {
  color: var(--primary);
  font-weight: 500;
  text-decoration: underline;
  text-decoration-thickness: 1px;
  text-underline-offset: 4px;
  transition: color 0.15s ease;
}
.content-article a:hover { color: color-mix(in oklab, var(--primary) 78%, var(--foreground)); }
.content-article strong { color: var(--foreground); font-weight: 650; }
.content-article blockquote {
  margin: 1.6rem 0;
  padding: 0.75rem 1.25rem;
  border-left: 3px solid color-mix(in oklab, var(--primary) 55%, var(--border));
  border-radius: 0 12px 12px 0;
  background: color-mix(in oklab, var(--primary) 5%, transparent);
  color: var(--muted-foreground);
}
.content-article pre {
  margin: 1.5rem 0;
  padding: 1.1rem 1.25rem;
  background: oklch(0.21 0.025 265);
  color: oklch(0.94 0.01 260);
  border: 1px solid color-mix(in oklab, var(--primary) 18%, transparent);
  border-radius: 14px;
  overflow-x: auto;
  font-size: 0.875rem;
  line-height: 1.65;
}
.content-article code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 0.9em;
}
.content-article pre code { background: none; padding: 0; border: none; color: inherit; }
.content-article :not(pre) > code {
  background: var(--muted);
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 0.15em 0.4em;
  color: var(--foreground);
  font-size: 0.875em;
}
.content-article table {
  width: 100%;
  border-collapse: collapse;
  margin: 1.5rem 0;
  font-size: 0.95rem;
  overflow: hidden;
  border-radius: 12px;
}
.content-article th,
.content-article td {
  border: 1px solid var(--border);
  padding: 0.65rem 0.85rem;
  text-align: left;
  vertical-align: top;
}
.content-article th {
  background: color-mix(in oklab, var(--primary) 6%, var(--muted));
  color: var(--foreground);
  font-weight: 600;
}
.content-article hr {
  margin: 2.25rem 0;
  border: none;
  border-top: 1px solid var(--border);
}
`
