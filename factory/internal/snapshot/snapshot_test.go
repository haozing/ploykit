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
	"strings"
	"sync"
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
		Limit:       20,
		Concurrency: 2,
		Timeout:     2 * time.Second,
		UserAgent:   "factory-test/1.0",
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

	pages, err := Crawl(context.Background(), base, Options{Limit: 2, Concurrency: 4, Timeout: 2 * time.Second}, quietLogger())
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
	_, err := Crawl(context.Background(), srv.URL, Options{Timeout: 2 * time.Second}, quietLogger())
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
		Timeout:    2 * time.Second,
		SitemapURL: base + "/custom.xml",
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
	pages, err := Crawl(context.Background(), base, Options{Timeout: 2 * time.Second}, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	if pages == nil || len(pages) != 0 {
		t.Fatalf("pages = %#v, want empty non-nil slice", pages)
	}
}
