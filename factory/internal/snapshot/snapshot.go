package snapshot

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
)

const (
	defaultSitemapLimit = 200
	defaultSitemapBytes = 20 << 20
	maxRedirects        = 10
	dialTimeout         = 10 * time.Second
)

// Options controls the crawl.
type Options struct {
	Limit           int
	Concurrency     int
	Timeout         time.Duration
	UserAgent       string
	MaxBytes        int64
	MaxSitemapBytes int64
	SitemapURL      string
	MaxSitemaps     int
	// AllowPrivate disables the dial-time private/loopback IP guard. It is off
	// by default so a malicious or compromised site cannot make the crawler hit
	// internal services or cloud metadata endpoints. Only enable it for trusted
	// internal sites or local tests.
	AllowPrivate bool
}

// CrawlResult is the outcome of a crawl, including completeness signals used
// to avoid replacing a good snapshot with a partial one.
type CrawlResult struct {
	Pages           []Page
	FailedPages     int
	FailedSitemaps  int
	SkippedPages    int
	SkippedSitemaps int
	Truncated       bool
	Complete        bool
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
	opts     Options
	client   *http.Client
	logger   *slog.Logger
	rootHost string
}

// Crawl fetches the site's sitemap (following sitemap index children), then
// fetches up to Options.Limit HTML pages with bounded concurrency. Page-level
// failures are logged and skipped; failure to fetch or parse the root sitemap
// is returned as an error. Use CrawlDetailed when failures need to be
// distinguished from a complete crawl.
func Crawl(ctx context.Context, baseURL string, opts Options, logger *slog.Logger) ([]Page, error) {
	res, err := CrawlDetailed(ctx, baseURL, opts, logger)
	if err != nil {
		return nil, err
	}
	return res.Pages, nil
}

// CrawlDetailed is Crawl with completeness reporting. Complete is true only
// when every eligible page was fetched, every child sitemap was fetched and
// parsed, and no crawl limit truncated the result.
func CrawlDetailed(ctx context.Context, baseURL string, opts Options, logger *slog.Logger) (CrawlResult, error) {
	base, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return CrawlResult{}, fmt.Errorf("invalid base URL %q", baseURL)
	}
	base.Path = strings.TrimRight(base.Path, "/")
	opts = normalizeOptions(opts)
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	c := &crawler{
		opts:     opts,
		logger:   logger,
		rootHost: strings.ToLower(base.Host),
	}
	c.client = c.newHTTPClient()
	defer c.client.CloseIdleConnections()

	sitemapURL := strings.TrimSpace(opts.SitemapURL)
	if sitemapURL == "" {
		sitemapURL = strings.TrimRight(base.String(), "/") + "/sitemap.xml"
	}
	if err := c.validateURLString(sitemapURL); err != nil {
		return CrawlResult{}, fmt.Errorf("sitemap URL %s: %w", sitemapURL, err)
	}
	collected, err := c.collectURLs(ctx, sitemapURL)
	if err != nil {
		return CrawlResult{}, err
	}
	targets := make([]string, 0, opts.Limit)
	truncated := collected.truncated
	skippedPages := 0
	for _, u := range collected.urls {
		if !c.eligiblePage(u) {
			skippedPages++
			continue
		}
		if len(targets) >= opts.Limit {
			truncated = true
			break
		}
		targets = append(targets, u)
	}
	if len(targets) == 0 {
		res := CrawlResult{
			Pages:           []Page{},
			FailedSitemaps:  collected.failedSitemaps,
			SkippedPages:    skippedPages,
			SkippedSitemaps: collected.skippedSitemaps,
			Truncated:       truncated,
		}
		// A genuinely empty sitemap is complete; candidates that were all
		// rejected by the host/extension policy (or an index whose child
		// sitemaps were all off-host) must not pass as an empty snapshot.
		res.Complete = res.FailedSitemaps == 0 && !res.Truncated && res.SkippedPages == 0 && res.SkippedSitemaps == 0
		return res, nil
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
			return CrawlResult{}, ctx.Err()
		case jobs <- i:
		}
	}
	close(jobs)
	wg.Wait()

	out := make([]Page, 0, len(targets))
	failedPages := 0
	for i := range results {
		if ok[i] {
			out = append(out, results[i])
		} else {
			failedPages++
		}
	}
	res := CrawlResult{
		Pages:           out,
		FailedPages:     failedPages,
		FailedSitemaps:  collected.failedSitemaps,
		SkippedPages:    skippedPages,
		SkippedSitemaps: collected.skippedSitemaps,
		Truncated:       truncated,
	}
	res.Complete = failedPages == 0 && collected.failedSitemaps == 0 && !truncated
	return res, nil
}

func (c *crawler) newHTTPClient() *http.Client {
	var transport *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = base.Clone()
	} else {
		transport = &http.Transport{}
	}
	// Never route through environment proxies: the dial-time IP guard must see
	// the actual target address rather than a proxy address.
	transport.Proxy = nil
	dialer := &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return c.dialContext(ctx, dialer, network, addr)
	}
	return &http.Client{
		Timeout:   c.opts.Timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("stopped after %d redirects", maxRedirects)
			}
			if err := c.validateURL(req.URL); err != nil {
				return fmt.Errorf("redirect to disallowed URL: %w", err)
			}
			return nil
		},
	}
}

// validateURL enforces the same-origin policy: http/https only and the URL's
// host (including non-default port) must match the site base URL host.
func (c *crawler) validateURL(u *url.URL) error {
	if u == nil {
		return fmt.Errorf("empty URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("scheme %q is not http/https", u.Scheme)
	}
	if u.Host == "" {
		return fmt.Errorf("missing host")
	}
	if strings.ToLower(u.Host) != c.rootHost {
		return fmt.Errorf("host %q is not the site host %q", u.Host, c.rootHost)
	}
	return nil
}

func (c *crawler) validateURLString(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("parse URL: %w", err)
	}
	return c.validateURL(u)
}

func (c *crawler) dialContext(ctx context.Context, dialer *net.Dialer, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("invalid dial address %q: %w", addr, err)
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.WithZone("").Unmap()
		if !c.opts.AllowPrivate && isBlockedIP(ip) {
			return nil, fmt.Errorf("dial blocked: %s is a private/loopback address (set snapshot.allow_private to allow internal targets)", host)
		}
		return dialer.DialContext(ctx, network, addr)
	}
	resolved, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", host, err)
	}
	if len(resolved) == 0 {
		return nil, fmt.Errorf("resolve %s: no addresses", host)
	}
	var lastErr error
	for _, entry := range resolved {
		ip, ok := netip.AddrFromSlice(entry.IP)
		if !ok {
			continue
		}
		ip = ip.Unmap()
		if !c.opts.AllowPrivate && isBlockedIP(ip) {
			lastErr = fmt.Errorf("dial blocked: %s resolves to private/loopback address %s (set snapshot.allow_private to allow internal targets)", host, ip)
			continue
		}
		target := net.JoinHostPort(entry.IP.String(), port)
		if entry.Zone != "" {
			target = net.JoinHostPort(entry.IP.String()+"%"+entry.Zone, port)
		}
		conn, dialErr := dialer.DialContext(ctx, network, target)
		if dialErr == nil {
			return conn, nil
		}
		lastErr = dialErr
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("resolve %s: no usable addresses", host)
	}
	return nil, lastErr
}

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

// isBlockedIP reports whether ip belongs to a private, loopback, link-local,
// CGNAT, unspecified, multicast or broadcast range that the crawler must not
// contact by default.
func isBlockedIP(ip netip.Addr) bool {
	if !ip.IsValid() {
		return true
	}
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	if ip.Is4() {
		a := ip.As4()
		if cgnatPrefix.Contains(ip) {
			return true
		}
		if a[0] == 0 {
			return true // 0.0.0.0/8 "this network"
		}
		if a[0] == 255 && a[1] == 255 && a[2] == 255 && a[3] == 255 {
			return true // limited broadcast
		}
	}
	return false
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
		o.UserAgent = "ploykit-factory/0.1 (+https://github.com/haozing/ploykit/tree/main/factory)"
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = 2 << 20
	}
	if o.MaxSitemapBytes <= 0 {
		o.MaxSitemapBytes = defaultSitemapBytes
	}
	if o.MaxSitemaps <= 0 {
		o.MaxSitemaps = defaultSitemapLimit
	}
	return o
}

type fetchResult struct {
	body        []byte
	contentType string
	finalURL    string
}

func (c *crawler) fetch(ctx context.Context, rawURL string, maxBytes int64) (fetchResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fetchResult{}, fmt.Errorf("build request: %w", err)
	}
	if err := c.validateURL(req.URL); err != nil {
		return fetchResult{}, err
	}
	req.Header.Set("User-Agent", c.opts.UserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	resp, err := c.client.Do(req)
	if err != nil {
		return fetchResult{}, err
	}
	defer resp.Body.Close()
	// Defense in depth: CheckRedirect already rejects disallowed hops, but
	// verify the final response URL before reading any body.
	if resp.Request == nil || resp.Request.URL == nil {
		return fetchResult{}, fmt.Errorf("response has no final URL")
	}
	if err := c.validateURL(resp.Request.URL); err != nil {
		return fetchResult{}, fmt.Errorf("final response URL disallowed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return fetchResult{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	limited := io.LimitReader(resp.Body, maxBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return fetchResult{}, fmt.Errorf("read body: %w", err)
	}
	if int64(len(body)) > maxBytes {
		return fetchResult{}, fmt.Errorf("body exceeds %d bytes", maxBytes)
	}
	// Transparent decompression normally handles Content-Encoding: gzip; this
	// covers servers that store raw gzip bytes (.xml.gz) without the header.
	if len(body) >= 2 && body[0] == 0x1f && body[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return fetchResult{}, fmt.Errorf("gunzip: %w", err)
		}
		defer zr.Close()
		body, err = io.ReadAll(io.LimitReader(zr, maxBytes+1))
		if err != nil {
			return fetchResult{}, fmt.Errorf("gunzip body: %w", err)
		}
		if int64(len(body)) > maxBytes {
			return fetchResult{}, fmt.Errorf("decompressed body exceeds %d bytes", maxBytes)
		}
	}
	return fetchResult{
		body:        body,
		contentType: resp.Header.Get("Content-Type"),
		finalURL:    resp.Request.URL.String(),
	}, nil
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

type collectResult struct {
	urls            []string
	failedSitemaps  int
	skippedSitemaps int
	truncated       bool
}

func (c *crawler) collectURLs(ctx context.Context, rootSitemap string) (collectResult, error) {
	var out collectResult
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
			out.truncated = true
			break
		}
		if err := c.validateURLString(item.url); err != nil {
			if item.depth == 0 {
				return collectResult{}, fmt.Errorf("sitemap %s: %w", item.url, err)
			}
			out.skippedSitemaps++
			c.logger.Warn("snapshot: ignoring child sitemap outside site host", "url", item.url, "error", err.Error())
			continue
		}
		fetched, err := c.fetch(ctx, item.url, c.opts.MaxSitemapBytes)
		if err != nil {
			if item.depth == 0 {
				return collectResult{}, fmt.Errorf("fetch sitemap %s: %w", item.url, err)
			}
			out.failedSitemaps++
			c.logger.Warn("snapshot: skipping child sitemap", "url", item.url, "error", err.Error())
			continue
		}
		body := fetched.body
		fetchedSitemaps++
		var doc sitemapDoc
		if err := xml.Unmarshal(body, &doc); err != nil {
			if item.depth == 0 {
				return collectResult{}, fmt.Errorf("parse sitemap %s: %w", item.url, err)
			}
			out.failedSitemaps++
			c.logger.Warn("snapshot: skipping unparseable child sitemap", "url", item.url, "error", err.Error())
			continue
		}
		if len(doc.Sitemaps) > 0 {
			if item.depth >= 2 {
				c.logger.Warn("snapshot: ignoring nested sitemap index beyond depth limit", "url", item.url, "depth", item.depth)
				out.truncated = true
				continue
			}
			for _, sm := range doc.Sitemaps {
				loc := strings.TrimSpace(sm.Loc)
				if loc == "" {
					continue
				}
				if err := c.validateURLString(loc); err != nil {
					// Off-host child sitemaps are a policy rejection, not a
					// fetch failure: warn, skip, and do not poison completeness
					// when other sitemaps supplied pages. If every child sitemap
					// is skipped the crawl has no targets and is incomplete.
					out.skippedSitemaps++
					c.logger.Warn("snapshot: ignoring child sitemap URL outside site host", "url", loc, "error", err.Error())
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
	out.urls = pageURLs
	return out, nil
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
	fetched, err := c.fetch(ctx, rawURL, c.opts.MaxBytes)
	if err != nil {
		return Page{}, err
	}
	ct := strings.ToLower(fetched.contentType)
	if ct != "" && !strings.Contains(ct, "html") && !strings.Contains(ct, "xml") {
		return Page{}, fmt.Errorf("non-HTML content-type %q", fetched.contentType)
	}
	ex := Extract(fetched.body)
	// Resolve path/slug/tags and relative canonicals against the final URL
	// after redirects, not the requested URL.
	u, err := url.Parse(fetched.finalURL)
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
		URL:         fetched.finalURL,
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
