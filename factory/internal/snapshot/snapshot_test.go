package snapshot

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestCrawlSitemapIndexAndPages(t *testing.T) {
	var mu sync.Mutex
	requested := map[string]int{}
	userAgents := map[string]string{}
	var base string

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requested[r.URL.Path]++
		userAgents[r.URL.Path] = r.Header.Get("User-Agent")
		mu.Unlock()
		switch r.URL.Path {
		case "/sitemap.xml":
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <sitemap><loc>%s/sitemap-1.xml</loc></sitemap>
  <sitemap><loc>%s/sitemap-2.xml</loc></sitemap>
  <sitemap><loc>%s/sitemap-1.xml</loc></sitemap>
</sitemapindex>`, base, base, base)
		case "/sitemap-1.xml":
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url><loc>%s/</loc></url>
  <url><loc>%s/guides/bead-size</loc></url>
  <url><loc>%s/canon</loc></url>
  <url><loc>%s/broken</loc></url>
  <url><loc>%s/image.png</loc></url>
  <url><loc>https://other.example/page</loc></url>
  <url><loc>%s/nonhtml</loc></url>
</urlset>`, base, base, base, base, base, base)
		case "/sitemap-2.xml":
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url><loc>%s/about</loc></url>
  <url><loc>%s/guides/bead-size</loc></url>
</urlset>`, base, base)
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, `<html><head><title>Home</title><meta name="description" content="Home description"><meta name="keywords" content="tools, beads"></head><body><h1>BeadSize</h1><p>Home body</p></body></html>`)
		case "/guides/bead-size":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><head><title>Bead Size Guide</title><meta name="description" content="Guide description"></head><body><h1>Bead Size</h1><p>Guide body text</p></body></html>`)
		case "/canon":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<html><head><title>Canon Page</title><link rel="canonical" href="%s/canonical-target"></head><body><h1>Canon</h1></body></html>`, base)
		case "/about":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><head><title>About</title><meta property="og:description" content="About description via og"></head><body><h1>About us</h1></body></html>`)
		case "/broken":
			http.Error(w, "boom", http.StatusInternalServerError)
		case "/nonhtml":
			w.Header().Set("Content-Type", "application/pdf")
			io.WriteString(w, "%PDF-1.4")
		case "/image.png":
			w.Header().Set("Content-Type", "image/png")
			io.WriteString(w, "png")
		default:
			http.NotFound(w, r)
		}
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()
	base = srv.URL

	pages, err := Crawl(context.Background(), base, Options{
		Limit:        20,
		Concurrency:  2,
		Timeout:      2 * time.Second,
		UserAgent:    "factory-test/1.0",
		AllowPrivate: true,
	}, quietLogger())
	if err != nil {
		t.Fatalf("Crawl: %v", err)
	}
	if len(pages) != 4 {
		t.Fatalf("got %d pages, want 4: %+v", len(pages), pages)
	}
	wantPaths := []string{"/", "/guides/bead-size", "/canonical-target", "/about"}
	for i, p := range pages {
		if p.Path != wantPaths[i] {
			t.Fatalf("page %d path = %q, want %q", i, p.Path, wantPaths[i])
		}
	}

	home := pages[0]
	if home.Title != "Home" || home.Description != "Home description" || home.H1 != "BeadSize" || home.Slug != "index" {
		t.Fatalf("home = %+v", home)
	}
	if !contains(home.Tags, "tools") || !contains(home.Tags, "beads") {
		t.Fatalf("home tags = %v", home.Tags)
	}
	guide := pages[1]
	if guide.Title != "Bead Size Guide" || guide.Slug != "bead-size" {
		t.Fatalf("guide = %+v", guide)
	}
	if !contains(guide.Tags, "guides") || !contains(guide.Tags, "bead-size") {
		t.Fatalf("guide tags = %v", guide.Tags)
	}
	canon := pages[2]
	if canon.URL != base+"/canon" || canon.Path != "/canonical-target" || canon.Slug != "canonical-target" {
		t.Fatalf("canon = %+v", canon)
	}
	if canon.Canonical != base+"/canonical-target" {
		t.Fatalf("canonical URL = %q", canon.Canonical)
	}
	about := pages[3]
	if about.Description != "About description via og" || about.Title != "About" || about.H1 != "About us" {
		t.Fatalf("about = %+v", about)
	}

	mu.Lock()
	defer mu.Unlock()
	if requested["/image.png"] != 0 {
		t.Fatalf("non-HTML extension should not be fetched: %d", requested["/image.png"])
	}
	if requested["/broken"] != 1 {
		t.Fatalf("broken page requested %d times, want 1", requested["/broken"])
	}
	if requested["/sitemap-1.xml"] != 1 {
		t.Fatalf("duplicate sitemap entries should be fetched once, got %d", requested["/sitemap-1.xml"])
	}
	if got := userAgents["/"]; got != "factory-test/1.0" {
		t.Fatalf("user agent = %q", got)
	}
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func TestCrawlLimit(t *testing.T) {
	var mu sync.Mutex
	fetched := []string{}
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sitemap.xml":
			fmt.Fprintf(w, `<urlset><url><loc>%s/one</loc></url><url><loc>%s/two</loc></url><url><loc>%s/three</loc></url></urlset>`, base, base, base)
		default:
			mu.Lock()
			fetched = append(fetched, r.URL.Path)
			mu.Unlock()
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<html><head><title>%s</title></head><body><h1>%s</h1></body></html>`, r.URL.Path, r.URL.Path)
		}
	}))
	defer srv.Close()
	base = srv.URL

	pages, err := Crawl(context.Background(), base, Options{Limit: 2, Concurrency: 4, Timeout: 2 * time.Second, AllowPrivate: true}, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 {
		t.Fatalf("got %d pages, want 2", len(pages))
	}
	if pages[0].Path != "/one" || pages[1].Path != "/two" {
		t.Fatalf("paths = %q, %q", pages[0].Path, pages[1].Path)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(fetched) != 2 {
		t.Fatalf("fetched %v, want only 2 pages", fetched)
	}
}

func TestCrawlRootSitemapError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	_, err := Crawl(context.Background(), srv.URL, Options{Timeout: 2 * time.Second, AllowPrivate: true}, quietLogger())
	if err == nil || !strings.Contains(err.Error(), "fetch sitemap") {
		t.Fatalf("err = %v, want sitemap fetch error", err)
	}
}

func TestCrawlInvalidBaseURL(t *testing.T) {
	for _, base := range []string{"", "not-a-url", "ftp://example.com"} {
		if _, err := Crawl(context.Background(), base, Options{}, quietLogger()); err == nil {
			t.Fatalf("expected error for base %q", base)
		}
	}
}

func TestCrawlGzipSitemapAndCustomSitemapURL(t *testing.T) {
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/custom.xml":
			var buf bytes.Buffer
			zw := gzip.NewWriter(&buf)
			fmt.Fprintf(zw, `<urlset><url><loc>%s/hello</loc></url></urlset>`, base)
			_ = zw.Close()
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write(buf.Bytes())
		case "/hello":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><head><title>Hello</title></head><body></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base = srv.URL
	pages, err := Crawl(context.Background(), base, Options{
		Timeout:      2 * time.Second,
		SitemapURL:   base + "/custom.xml",
		AllowPrivate: true,
	}, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].Title != "Hello" {
		t.Fatalf("pages = %+v", pages)
	}
}

func TestCrawlEmptySitemap(t *testing.T) {
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sitemap.xml" {
			fmt.Fprintf(w, `<urlset></urlset>`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	base = srv.URL
	pages, err := Crawl(context.Background(), base, Options{Timeout: 2 * time.Second, AllowPrivate: true}, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	if pages == nil || len(pages) != 0 {
		t.Fatalf("pages = %#v, want empty non-nil slice", pages)
	}
}

func TestIsBlockedIP(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "127.1.2.3", "::1",
		"10.0.0.1", "172.16.5.4", "192.168.1.1",
		"169.254.169.254", "100.64.0.1",
		"0.0.0.0", "0.1.2.3", "255.255.255.255",
		"::", "fc00::1", "fd12:3456::1", "fe80::1",
		"224.0.0.1", "ff02::1", "::ffff:127.0.0.1",
	}
	for _, raw := range blocked {
		ip, err := netip.ParseAddr(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if !isBlockedIP(ip) {
			t.Errorf("isBlockedIP(%s) = false, want true", raw)
		}
	}
	allowed := []string{
		"8.8.8.8", "1.1.1.1", "93.184.216.34",
		"2606:4700:4700::1111", "2001:4860:4860::8888",
	}
	for _, raw := range allowed {
		ip, err := netip.ParseAddr(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if isBlockedIP(ip) {
			t.Errorf("isBlockedIP(%s) = true, want false", raw)
		}
	}
}

func TestCrawlBlocksPrivateTargetsByDefault(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		io.WriteString(w, `<urlset></urlset>`)
	}))
	defer srv.Close()

	_, err := Crawl(context.Background(), srv.URL, Options{Timeout: time.Second}, quietLogger())
	if err == nil || !strings.Contains(err.Error(), "dial blocked") {
		t.Fatalf("err = %v, want dial blocked", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("loopback server hit %d times, want 0", hits.Load())
	}

	for _, base := range []string{
		"http://169.254.169.254",
		"http://10.0.0.1",
		"http://100.64.0.1",
		"http://[::1]",
	} {
		_, err := Crawl(context.Background(), base, Options{Timeout: time.Second}, quietLogger())
		if err == nil || !strings.Contains(err.Error(), "dial blocked") {
			t.Errorf("base %s err = %v, want dial blocked", base, err)
		}
	}
}

func TestCrawlAllowsLoopbackWhenAllowPrivate(t *testing.T) {
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sitemap.xml":
			fmt.Fprintf(w, `<urlset><url><loc>%s/ok</loc></url></urlset>`, base)
		case "/ok":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><head><title>OK</title></head><body></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base = srv.URL
	res, err := CrawlDetailed(context.Background(), base, Options{
		Timeout:      time.Second,
		AllowPrivate: true,
	}, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	if !res.Complete || len(res.Pages) != 1 || res.Pages[0].Path != "/ok" {
		t.Fatalf("result = %+v", res)
	}
}

func TestCrawlRootSitemapHostPolicy(t *testing.T) {
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHits.Add(1)
		fmt.Fprintf(w, `<urlset></urlset>`)
	}))
	defer other.Close()

	// Explicit sitemap URL on another host is rejected before any request.
	root := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<urlset></urlset>`)
	}))
	defer root.Close()
	_, err := Crawl(context.Background(), root.URL, Options{
		Timeout:      time.Second,
		SitemapURL:   other.URL + "/sitemap.xml",
		AllowPrivate: true,
	}, quietLogger())
	if err == nil || !strings.Contains(err.Error(), "site host") {
		t.Fatalf("err = %v, want host policy error", err)
	}
	if otherHits.Load() != 0 {
		t.Fatalf("other host hit %d times, want 0", otherHits.Load())
	}

	// A root sitemap redirect to another host is rejected too.
	var rootHits atomic.Int32
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rootHits.Add(1)
		http.Redirect(w, r, other.URL+"/sitemap.xml", http.StatusFound)
	}))
	defer redirecting.Close()
	_, err = Crawl(context.Background(), redirecting.URL, Options{
		Timeout:      time.Second,
		AllowPrivate: true,
	}, quietLogger())
	if err == nil || !strings.Contains(err.Error(), "redirect to disallowed URL") {
		t.Fatalf("err = %v, want redirect policy error", err)
	}
	if otherHits.Load() != 0 {
		t.Fatalf("other host hit %d times, want 0", otherHits.Load())
	}
	if rootHits.Load() != 1 {
		t.Fatalf("root host hit %d times, want 1", rootHits.Load())
	}
}

func TestCrawlIgnoresOffHostChildSitemap(t *testing.T) {
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHits.Add(1)
		io.WriteString(w, `<urlset></urlset>`)
	}))
	defer other.Close()

	var base string
	root := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sitemap.xml":
			fmt.Fprintf(w, `<sitemapindex><sitemap><loc>%s/sitemap.xml</loc></sitemap><sitemap><loc>%s/child.xml</loc></sitemap></sitemapindex>`, other.URL, base)
		case "/child.xml":
			fmt.Fprintf(w, `<urlset><url><loc>%s/ok</loc></url></urlset>`, base)
		case "/ok":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><head><title>OK</title></head><body></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer root.Close()
	base = root.URL

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	res, err := CrawlDetailed(context.Background(), base, Options{
		Timeout:      time.Second,
		AllowPrivate: true,
	}, logger)
	if err != nil {
		t.Fatal(err)
	}
	if otherHits.Load() != 0 {
		t.Fatalf("off-host sitemap host hit %d times, want 0", otherHits.Load())
	}
	if !res.Complete || res.FailedSitemaps != 0 || len(res.Pages) != 1 || res.Pages[0].Path != "/ok" {
		t.Fatalf("result = %+v, want complete with one page", res)
	}
	if !strings.Contains(logBuf.String(), "ignoring child sitemap URL outside site host") {
		t.Fatalf("expected off-host warning, logs: %s", logBuf.String())
	}
}

func TestCrawlBlocksRedirectsOutsideSite(t *testing.T) {
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHits.Add(1)
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<html><head><title>Secret</title></head><body></body></html>`)
	}))
	defer other.Close()

	var base string
	root := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sitemap.xml":
			fmt.Fprintf(w, `<urlset><url><loc>%s/ok</loc></url><url><loc>%s/jump</loc></url><url><loc>%s/meta</loc></url></urlset>`, base, base, base)
		case "/ok":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><head><title>OK</title></head><body></body></html>`)
		case "/jump":
			http.Redirect(w, r, other.URL+"/secret", http.StatusFound)
		case "/meta":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer root.Close()
	base = root.URL

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	res, err := CrawlDetailed(context.Background(), base, Options{
		Concurrency:  2,
		Timeout:      time.Second,
		AllowPrivate: true,
	}, logger)
	if err != nil {
		t.Fatal(err)
	}
	if otherHits.Load() != 0 {
		t.Fatalf("redirect target host hit %d times, want 0", otherHits.Load())
	}
	if res.Complete || res.FailedPages != 2 || len(res.Pages) != 1 || res.Pages[0].Path != "/ok" {
		t.Fatalf("result = %+v, want 1 page and 2 failed redirects", res)
	}
	if !strings.Contains(logBuf.String(), "redirect to disallowed URL") {
		t.Fatalf("expected redirect warning, logs: %s", logBuf.String())
	}
}

func TestCrawlAllowsSameHostRedirect(t *testing.T) {
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sitemap.xml":
			fmt.Fprintf(w, `<urlset><url><loc>%s/old</loc></url></urlset>`, base)
		case "/old":
			http.Redirect(w, r, base+"/new", http.StatusFound)
		case "/new":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><head><title>New</title></head><body></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base = srv.URL

	res, err := CrawlDetailed(context.Background(), base, Options{
		Timeout:      time.Second,
		AllowPrivate: true,
	}, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	if !res.Complete || len(res.Pages) != 1 || res.Pages[0].Title != "New" {
		t.Fatalf("result = %+v", res)
	}
	page := res.Pages[0]
	if page.Path != "/new" || page.URL != base+"/new" || page.Slug != "new" || contains(page.Tags, "old") {
		t.Fatalf("redirected page should use the final URL, got %+v", page)
	}
	if !contains(page.Tags, "new") {
		t.Fatalf("tags should include final path segment: %v", page.Tags)
	}
}

func TestCrawlDetailedRejectsAllSkippedCandidates(t *testing.T) {
	t.Run("all off-host pages", func(t *testing.T) {
		var base string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/sitemap.xml":
				io.WriteString(w, `<urlset><url><loc>https://other.invalid/a</loc></url><url><loc>https://other.invalid/b</loc></url></urlset>`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		base = srv.URL
		res, err := CrawlDetailed(context.Background(), base, Options{Timeout: time.Second, AllowPrivate: true}, quietLogger())
		if err != nil {
			t.Fatal(err)
		}
		if res.Complete || res.SkippedPages != 2 || len(res.Pages) != 0 {
			t.Fatalf("result = %+v, want incomplete with 2 skipped pages", res)
		}
	})

	t.Run("all non-HTML extensions", func(t *testing.T) {
		var base string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/sitemap.xml":
				fmt.Fprintf(w, `<urlset><url><loc>%s/image.png</loc></url><url><loc>%s/doc.pdf</loc></url></urlset>`, base, base)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		base = srv.URL
		res, err := CrawlDetailed(context.Background(), base, Options{Timeout: time.Second, AllowPrivate: true}, quietLogger())
		if err != nil {
			t.Fatal(err)
		}
		if res.Complete || res.SkippedPages != 2 || len(res.Pages) != 0 {
			t.Fatalf("result = %+v, want incomplete with 2 skipped pages", res)
		}
	})

	t.Run("all off-host child sitemaps", func(t *testing.T) {
		var otherHits atomic.Int32
		other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			otherHits.Add(1)
			io.WriteString(w, `<urlset></urlset>`)
		}))
		defer other.Close()
		var base string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/sitemap.xml":
				fmt.Fprintf(w, `<sitemapindex><sitemap><loc>%s/sitemap-a.xml</loc></sitemap><sitemap><loc>%s/sitemap-b.xml</loc></sitemap></sitemapindex>`, other.URL, other.URL)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		base = srv.URL
		res, err := CrawlDetailed(context.Background(), base, Options{Timeout: time.Second, AllowPrivate: true}, quietLogger())
		if err != nil {
			t.Fatal(err)
		}
		if res.Complete || res.SkippedSitemaps != 2 || len(res.Pages) != 0 {
			t.Fatalf("result = %+v, want incomplete with 2 skipped sitemaps", res)
		}
		if otherHits.Load() != 0 {
			t.Fatalf("off-host sitemap host hit %d times, want 0", otherHits.Load())
		}
	})

	t.Run("genuinely empty sitemap stays complete", func(t *testing.T) {
		var base string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/sitemap.xml":
				io.WriteString(w, `<urlset></urlset>`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		base = srv.URL
		res, err := CrawlDetailed(context.Background(), base, Options{Timeout: time.Second, AllowPrivate: true}, quietLogger())
		if err != nil {
			t.Fatal(err)
		}
		if !res.Complete || res.SkippedPages != 0 || res.SkippedSitemaps != 0 || len(res.Pages) != 0 {
			t.Fatalf("result = %+v, want complete empty crawl", res)
		}
	})
}

func TestCrawlSitemapLimitsConfigurable(t *testing.T) {
	var base string
	var reqMu sync.Mutex
	requested := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqMu.Lock()
		requested[r.URL.Path]++
		reqMu.Unlock()
		switch r.URL.Path {
		case "/sitemap.xml":
			fmt.Fprintf(w, `<sitemapindex><sitemap><loc>%s/c1.xml</loc></sitemap><sitemap><loc>%s/c2.xml</loc></sitemap><sitemap><loc>%s/c3.xml</loc></sitemap></sitemapindex>`, base, base, base)
		case "/c1.xml":
			fmt.Fprintf(w, `<urlset><url><loc>%s/p1</loc></url></urlset>`, base)
		case "/c2.xml":
			fmt.Fprintf(w, `<urlset><url><loc>%s/p2</loc></url></urlset>`, base)
		case "/c3.xml":
			fmt.Fprintf(w, `<urlset><url><loc>%s/p3</loc></url></urlset>`, base)
		case "/p1", "/p2", "/p3":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<html><head><title>%s</title></head><body></body></html>`, r.URL.Path)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base = srv.URL

	// Default limit (200) fetches every child sitemap.
	res, err := CrawlDetailed(context.Background(), base, Options{Timeout: time.Second, AllowPrivate: true}, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	if !res.Complete || len(res.Pages) != 3 {
		t.Fatalf("default limits result = %+v, want complete 3 pages", res)
	}

	// A smaller MaxSitemaps truncates the crawl and marks it incomplete.
	res, err = CrawlDetailed(context.Background(), base, Options{Timeout: time.Second, AllowPrivate: true, MaxSitemaps: 2}, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	if res.Complete || !res.Truncated || len(res.Pages) != 1 {
		t.Fatalf("MaxSitemaps=2 result = %+v, want incomplete truncated with 1 page", res)
	}

	// MaxSitemapBytes applies to sitemap fetches (root fetch fails loudly).
	_, err = CrawlDetailed(context.Background(), base, Options{Timeout: time.Second, AllowPrivate: true, MaxSitemapBytes: 10}, quietLogger())
	if err == nil || !strings.Contains(err.Error(), "body exceeds 10 bytes") {
		t.Fatalf("err = %v, want sitemap body size error", err)
	}
}

func TestCrawlRedirectLimit(t *testing.T) {
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sitemap.xml":
			fmt.Fprintf(w, `<urlset><url><loc>%s/loop</loc></url></urlset>`, base)
		case "/loop":
			http.Redirect(w, r, base+"/loop", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base = srv.URL

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	res, err := CrawlDetailed(context.Background(), base, Options{
		Timeout:      time.Second,
		AllowPrivate: true,
	}, logger)
	if err != nil {
		t.Fatal(err)
	}
	if res.Complete || res.FailedPages != 1 || len(res.Pages) != 0 {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(logBuf.String(), "stopped after 10 redirects") {
		t.Fatalf("expected redirect limit warning, logs: %s", logBuf.String())
	}
}

func TestCrawlDetailedCompleteness(t *testing.T) {
	t.Run("all good", func(t *testing.T) {
		var base string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/sitemap.xml":
				fmt.Fprintf(w, `<urlset><url><loc>%s/a</loc></url><url><loc>%s/b</loc></url></urlset>`, base, base)
			case "/a", "/b":
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprintf(w, `<html><head><title>%s</title></head><body></body></html>`, r.URL.Path)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		base = srv.URL
		res, err := CrawlDetailed(context.Background(), base, Options{
			Limit:        2,
			Timeout:      time.Second,
			AllowPrivate: true,
		}, quietLogger())
		if err != nil {
			t.Fatal(err)
		}
		if !res.Complete || res.FailedPages != 0 || res.FailedSitemaps != 0 || res.Truncated || len(res.Pages) != 2 {
			t.Fatalf("result = %+v", res)
		}
	})

	t.Run("page failure", func(t *testing.T) {
		var base string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/sitemap.xml":
				fmt.Fprintf(w, `<urlset><url><loc>%s/a</loc></url><url><loc>%s/bad</loc></url></urlset>`, base, base)
			case "/a":
				w.Header().Set("Content-Type", "text/html")
				io.WriteString(w, `<html><head><title>A</title></head><body></body></html>`)
			case "/bad":
				http.Error(w, "boom", http.StatusInternalServerError)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		base = srv.URL
		res, err := CrawlDetailed(context.Background(), base, Options{
			Timeout:      time.Second,
			AllowPrivate: true,
		}, quietLogger())
		if err != nil {
			t.Fatal(err)
		}
		if res.Complete || res.FailedPages != 1 || len(res.Pages) != 1 {
			t.Fatalf("result = %+v", res)
		}
	})

	t.Run("child sitemap failure", func(t *testing.T) {
		var base string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/sitemap.xml":
				fmt.Fprintf(w, `<sitemapindex><sitemap><loc>%s/child.xml</loc></sitemap><sitemap><loc>%s/missing.xml</loc></sitemap></sitemapindex>`, base, base)
			case "/child.xml":
				fmt.Fprintf(w, `<urlset><url><loc>%s/a</loc></url></urlset>`, base)
			case "/a":
				w.Header().Set("Content-Type", "text/html")
				io.WriteString(w, `<html><head><title>A</title></head><body></body></html>`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		base = srv.URL
		res, err := CrawlDetailed(context.Background(), base, Options{
			Timeout:      time.Second,
			AllowPrivate: true,
		}, quietLogger())
		if err != nil {
			t.Fatal(err)
		}
		if res.Complete || res.FailedSitemaps != 1 || len(res.Pages) != 1 {
			t.Fatalf("result = %+v", res)
		}
	})

	t.Run("unparseable child sitemap", func(t *testing.T) {
		var base string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/sitemap.xml":
				fmt.Fprintf(w, `<sitemapindex><sitemap><loc>%s/child.xml</loc></sitemap><sitemap><loc>%s/bad.xml</loc></sitemap></sitemapindex>`, base, base)
			case "/child.xml":
				fmt.Fprintf(w, `<urlset><url><loc>%s/a</loc></url></urlset>`, base)
			case "/bad.xml":
				io.WriteString(w, `not xml`)
			case "/a":
				w.Header().Set("Content-Type", "text/html")
				io.WriteString(w, `<html><head><title>A</title></head><body></body></html>`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		base = srv.URL
		res, err := CrawlDetailed(context.Background(), base, Options{
			Timeout:      time.Second,
			AllowPrivate: true,
		}, quietLogger())
		if err != nil {
			t.Fatal(err)
		}
		if res.Complete || res.FailedSitemaps != 1 || len(res.Pages) != 1 {
			t.Fatalf("result = %+v", res)
		}
	})

	t.Run("truncated by page limit", func(t *testing.T) {
		var base string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/sitemap.xml":
				fmt.Fprintf(w, `<urlset><url><loc>%s/a</loc></url><url><loc>%s/b</loc></url><url><loc>%s/c</loc></url></urlset>`, base, base, base)
			case "/a", "/b", "/c":
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprintf(w, `<html><head><title>%s</title></head><body></body></html>`, r.URL.Path)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		base = srv.URL
		res, err := CrawlDetailed(context.Background(), base, Options{
			Limit:        2,
			Timeout:      time.Second,
			AllowPrivate: true,
		}, quietLogger())
		if err != nil {
			t.Fatal(err)
		}
		if res.Complete || !res.Truncated || len(res.Pages) != 2 {
			t.Fatalf("result = %+v, want truncated incomplete with 2 pages", res)
		}
	})
}
