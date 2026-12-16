package snapshot

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
)

const (
	defaultSitemapLimit = 20
	maxSitemapBytes     = 5 << 20
)

// Options controls the crawl.
type Options struct {
	Limit       int
	Concurrency int
	Timeout     time.Duration
	UserAgent   string
	MaxBytes    int64
	SitemapURL  string
	MaxSitemaps int
}

// Page is one HTML page discovered through the sitemap.
type Page struct {
	Path        string   `json:"path"`
	URL         string   `json:"url"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	H1          string   `json:"h1"`
	Canonical   string   `json:"canonical"`
	Slug        string   `json:"slug"`
	Tags        []string `json:"tags"`
	TextSnippet string   `json:"text_snippet"`
}

type crawler struct {
	base     *url.URL
	opts     Options
	client   *http.Client
	logger   *slog.Logger
	rootHost string
}

// Crawl fetches the site's sitemap (following sitemap index children), then
// fetches up to Options.Limit HTML pages with bounded concurrency. Page-level
// failures are logged and skipped; failure to fetch or parse the root sitemap
// is returned as an error.
func Crawl(ctx context.Context, baseURL string, opts Options, logger *slog.Logger) ([]Page, error) {
	base, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return nil, fmt.Errorf("invalid base URL %q", baseURL)
	}
	base.Path = strings.TrimRight(base.Path, "/")
	opts = normalizeOptions(opts)
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	c := &crawler{
		base:     base,
		opts:     opts,
		client:   &http.Client{Timeout: opts.Timeout},
		logger:   logger,
		rootHost: strings.ToLower(base.Host),
	}
	sitemapURL := opts.SitemapURL
	if sitemapURL == "" {
		sitemapURL = strings.TrimRight(base.String(), "/") + "/sitemap.xml"
	}
	urls, err := c.collectURLs(ctx, sitemapURL)
	if err != nil {
		return nil, err
	}
	targets := make([]string, 0, opts.Limit)
	for _, u := range urls {
		if !c.eligiblePage(u) {
			continue
		}
		targets = append(targets, u)
		if len(targets) >= opts.Limit {
			break
		}
	}
	if len(targets) == 0 {
		return []Page{}, nil
	}

	results := make([]Page, len(targets))
	ok := make([]bool, len(targets))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < opts.Concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				page, err := c.fetchPage(ctx, targets[idx])
				if err != nil {
					c.logger.Warn("snapshot: skipping page", "url", targets[idx], "error", err.Error())
					continue
				}
				results[idx] = page
				ok[idx] = true
			}
		}()
	}
	for i := range targets {
		select {
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return nil, ctx.Err()
		case jobs <- i:
		}
	}
	close(jobs)
	wg.Wait()

	out := make([]Page, 0, len(targets))
	for i := range results {
		if ok[i] {
			out = append(out, results[i])
		}
	}
	return out, nil
}

func normalizeOptions(o Options) Options {
	if o.Limit <= 0 {
		o.Limit = 200
	}
	if o.Concurrency <= 0 {
		o.Concurrency = 4
	}
	if o.Timeout <= 0 {
		o.Timeout = 15 * time.Second
	}
	if strings.TrimSpace(o.UserAgent) == "" {
		o.UserAgent = "ploykit-factory/0.1 (+https://github.com/haozing/ploykit-factory)"
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = 2 << 20
	}
	if o.MaxSitemaps <= 0 {
		o.MaxSitemaps = defaultSitemapLimit
	}
	return o
}

func (c *crawler) fetch(ctx context.Context, rawURL string, maxBytes int64) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", c.opts.UserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	limited := io.LimitReader(resp.Body, maxBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return nil, "", fmt.Errorf("read body: %w", err)
	}
	if int64(len(body)) > maxBytes {
		return nil, "", fmt.Errorf("body exceeds %d bytes", maxBytes)
	}
	// Transparent decompression normally handles Content-Encoding: gzip; this
	// covers servers that store raw gzip bytes (.xml.gz) without the header.
	if len(body) >= 2 && body[0] == 0x1f && body[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return nil, "", fmt.Errorf("gunzip: %w", err)
		}
		defer zr.Close()
		body, err = io.ReadAll(io.LimitReader(zr, maxBytes+1))
		if err != nil {
			return nil, "", fmt.Errorf("gunzip body: %w", err)
		}
		if int64(len(body)) > maxBytes {
			return nil, "", fmt.Errorf("decompressed body exceeds %d bytes", maxBytes)
		}
	}
	return body, resp.Header.Get("Content-Type"), nil
}

type sitemapDoc struct {
	URLs []struct {
		Loc string `xml:"loc"`
	} `xml:"url"`
	Sitemaps []struct {
		Loc string `xml:"loc"`
	} `xml:"sitemap"`
}

type sitemapItem struct {
	url   string
	depth int
}

func (c *crawler) collectURLs(ctx context.Context, rootSitemap string) ([]string, error) {
	queue := []sitemapItem{{url: rootSitemap, depth: 0}}
	visited := make(map[string]bool)
	seenPage := make(map[string]bool)
	pageURLs := make([]string, 0)
	fetchedSitemaps := 0
	for len(queue) > 0 {
		item := queue[0]
		queue = queue[1:]
		if visited[item.url] {
			continue
		}
		visited[item.url] = true
		if fetchedSitemaps >= c.opts.MaxSitemaps {
			c.logger.Warn("snapshot: sitemap limit reached; ignoring remaining sitemaps", "max_sitemaps", c.opts.MaxSitemaps)
			break
		}
		body, _, err := c.fetch(ctx, item.url, maxSitemapBytes)
		if err != nil {
			if item.depth == 0 {
				return nil, fmt.Errorf("fetch sitemap %s: %w", item.url, err)
			}
			c.logger.Warn("snapshot: skipping child sitemap", "url", item.url, "error", err.Error())
			continue
		}
		fetchedSitemaps++
		var doc sitemapDoc
		if err := xml.Unmarshal(body, &doc); err != nil {
			if item.depth == 0 {
				return nil, fmt.Errorf("parse sitemap %s: %w", item.url, err)
			}
			c.logger.Warn("snapshot: skipping unparseable child sitemap", "url", item.url, "error", err.Error())
			continue
		}
		if len(doc.Sitemaps) > 0 {
			if item.depth >= 2 {
				continue
			}
			for _, sm := range doc.Sitemaps {
				loc := strings.TrimSpace(sm.Loc)
				if loc == "" || !isHTTPURL(loc) {
					continue
				}
				queue = append(queue, sitemapItem{url: loc, depth: item.depth + 1})
			}
			continue
		}
		for _, u := range doc.URLs {
			loc := strings.TrimSpace(u.Loc)
			if loc == "" || !isHTTPURL(loc) {
				continue
			}
			clean := stripFragment(loc)
			if seenPage[clean] {
				continue
			}
			seenPage[clean] = true
			pageURLs = append(pageURLs, clean)
		}
	}
	return pageURLs, nil
}

func isHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func stripFragment(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Fragment = ""
	return u.String()
}

var nonHTMLexts = map[string]bool{
	".xml": true, ".gz": true, ".jpg": true, ".jpeg": true, ".png": true, ".gif": true,
	".webp": true, ".svg": true, ".ico": true, ".pdf": true, ".zip": true, ".tar": true,
	".css": true, ".js": true, ".mjs": true, ".json": true, ".txt": true, ".woff": true,
	".woff2": true, ".ttf": true, ".mp4": true, ".mp3": true, ".rss": true, ".atom": true,
}

func (c *crawler) eligiblePage(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if strings.ToLower(u.Host) != c.rootHost {
		return false
	}
	ext := strings.ToLower(path.Ext(u.Path))
	if nonHTMLexts[ext] {
		return false
	}
	return true
}

func (c *crawler) fetchPage(ctx context.Context, rawURL string) (Page, error) {
	body, contentType, err := c.fetch(ctx, rawURL, c.opts.MaxBytes)
	if err != nil {
		return Page{}, err
	}
	ct := strings.ToLower(contentType)
	if ct != "" && !strings.Contains(ct, "html") && !strings.Contains(ct, "xml") {
		return Page{}, fmt.Errorf("non-HTML content-type %q", contentType)
	}
	ex := Extract(body)
	u, err := url.Parse(rawURL)
	if err != nil {
		return Page{}, err
	}
	pagePath := canonicalPath(u, ex.CanonicalURL, c.rootHost)
	slug := slugForPath(pagePath)
	tags := tagsForPath(pagePath)
	for _, kw := range ex.Keywords {
		tags = appendUnique(tags, kw)
	}
	if tags == nil {
		tags = []string{}
	}
	return Page{
		Path:        pagePath,
		URL:         rawURL,
		Title:       ex.Title,
		Description: ex.Description,
		H1:          ex.H1,
		Canonical:   ex.CanonicalURL,
		Slug:        slug,
		Tags:        tags,
		TextSnippet: ex.TextSnippet,
	}, nil
}

func canonicalPath(pageURL *url.URL, canonicalHref, rootHost string) string {
	p := normalizePath(pageURL.Path)
	if strings.TrimSpace(canonicalHref) == "" {
		return p
	}
	ref, err := url.Parse(strings.TrimSpace(canonicalHref))
	if err != nil {
		return p
	}
	resolved := pageURL.ResolveReference(ref)
	if strings.ToLower(resolved.Host) != rootHost {
		return p
	}
	return normalizePath(resolved.Path)
}

func normalizePath(p string) string {
	if p == "" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p
}

func slugForPath(p string) string {
	p = strings.TrimRight(p, "/")
	if p == "" {
		return "index"
	}
	base := path.Base(p)
	base = strings.TrimSuffix(base, path.Ext(base))
	base = strings.ToLower(strings.TrimSpace(base))
	if base == "" || base == "." || base == "/" {
		return "index"
	}
	return base
}

func tagsForPath(p string) []string {
	tags := make([]string, 0)
	for _, seg := range strings.Split(p, "/") {
		seg = strings.ToLower(strings.TrimSpace(seg))
		if seg == "" {
			continue
		}
		seg = strings.TrimSuffix(seg, path.Ext(seg))
		if seg == "" {
			continue
		}
		tags = appendUnique(tags, seg)
		if len(tags) >= 8 {
			break
		}
	}
	return tags
}
