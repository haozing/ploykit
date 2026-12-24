package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/haozing/ploykit-factory/internal/service"
	"github.com/haozing/ploykit-factory/internal/store"
)

func TestExtractConfig(t *testing.T) {
	t.Setenv("FACTORY_CONFIG", "")
	cases := []struct {
		name     string
		args     []string
		wantPath string
		wantRest []string
	}{
		{"before command", []string{"--config", "x.yaml", "gsc", "sync"}, "x.yaml", []string{"gsc", "sync"}},
		{"after command", []string{"gsc", "sync", "--config=my.yaml"}, "my.yaml", []string{"gsc", "sync"}},
		{"single dash", []string{"-config", "a.yaml", "mcp"}, "a.yaml", []string{"mcp"}},
		{"default", []string{"seo", "opportunities"}, "factory.yaml", []string{"seo", "opportunities"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path, rest, err := extractConfig(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			if path != tc.wantPath {
				t.Fatalf("path = %q, want %q", path, tc.wantPath)
			}
			if strings.Join(rest, " ") != strings.Join(tc.wantRest, " ") {
				t.Fatalf("rest = %v, want %v", rest, tc.wantRest)
			}
		})
	}
	if _, _, err := extractConfig([]string{"--config"}); err == nil {
		t.Fatal("expected error for missing --config value")
	}
	t.Setenv("FACTORY_CONFIG", "env.yaml")
	path, _, err := extractConfig([]string{"mcp"})
	if err != nil || path != "env.yaml" {
		t.Fatalf("env config path = %q, %v", path, err)
	}
}

func TestRunUsageAndErrors(t *testing.T) {
	ctx := context.Background()
	var out, errOut bytes.Buffer
	if err := run(ctx, nil, &out, &errOut); err == nil || !strings.Contains(err.Error(), "missing command") {
		t.Fatalf("no args err = %v", err)
	}
	if !strings.Contains(out.String(), "Usage:") {
		t.Fatalf("usage not printed: %q", out.String())
	}
	if !strings.Contains(out.String(), "content_snapshot") {
		t.Fatalf("usage should list content_snapshot MCP tool: %q", out.String())
	}

	cfgPath := filepath.Join(t.TempDir(), "factory.yaml")
	if err := os.WriteFile(cfgPath, []byte(`
sites:
  - key: beadsize
    domain: beadsize.com
`), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	err := run(ctx, []string{"--config", cfgPath, "nope"}, &out, &errOut)
	if err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("unknown command err = %v", err)
	}

	// seo opportunities requires --site before touching the database.
	err = run(ctx, []string{"--config", cfgPath, "seo", "opportunities"}, &out, &errOut)
	if err == nil || !strings.Contains(err.Error(), "--site is required") {
		t.Fatalf("missing site err = %v", err)
	}

	// --json and --md are mutually exclusive.
	err = run(ctx, []string{"--config", cfgPath, "seo", "opportunities", "--site", "beadsize", "--json", "--md"}, &out, &errOut)
	if err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("json+md err = %v", err)
	}

	// Missing database URL is reported before any connection attempt.
	t.Setenv("FACTORY_DATABASE_URL", "")
	err = run(ctx, []string{"--config", cfgPath, "seo", "opportunities", "--site", "beadsize"}, &out, &errOut)
	if err == nil || !strings.Contains(err.Error(), "database URL is not configured") {
		t.Fatalf("missing DB URL err = %v", err)
	}

	// Invalid config path is reported.
	err = run(ctx, []string{"--config", filepath.Join(t.TempDir(), "missing.yaml"), "gsc", "sync"}, &out, &errOut)
	if err == nil || !strings.Contains(err.Error(), "read config") {
		t.Fatalf("missing config err = %v", err)
	}

	// Negative snapshot timeout is rejected before touching the database.
	err = run(ctx, []string{"--config", cfgPath, "content", "snapshot", "--site", "beadsize", "--timeout-seconds", "-1"}, &out, &errOut)
	if err == nil || !strings.Contains(err.Error(), "--timeout-seconds must be >= 0") {
		t.Fatalf("negative timeout err = %v", err)
	}
}

func TestContentSnapshotCLIJSONContractAndBatch(t *testing.T) {
	dbURL := strings.TrimSpace(os.Getenv("FACTORY_DATABASE_URL"))
	if dbURL == "" {
		t.Skip("FACTORY_DATABASE_URL not set; skipping database tests")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}

	var badBase string
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sitemap.xml":
			fmt.Fprintf(w, `<urlset><url><loc>%s/ok</loc></url><url><loc>%s/bad</loc></url></urlset>`, badBase, badBase)
		case "/ok":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><head><title>OK</title></head><body></body></html>`)
		case "/bad":
			http.Error(w, "boom", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer badSrv.Close()
	badBase = badSrv.URL

	var goodBase string
	goodSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sitemap.xml":
			fmt.Fprintf(w, `<urlset><url><loc>%s/a</loc></url><url><loc>%s/b</loc></url></urlset>`, goodBase, goodBase)
		case "/a", "/b":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<html><head><title>%s</title></head><body></body></html>`, r.URL.Path)
		default:
			http.NotFound(w, r)
		}
	}))
	defer goodSrv.Close()
	goodBase = goodSrv.URL

	badKey := fmt.Sprintf("cli-bad-%d", time.Now().UnixNano())
	goodKey := fmt.Sprintf("cli-good-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = st.ReplaceSnapshot(c, badKey, nil)
		_, _ = st.ReplaceSnapshot(c, goodKey, nil)
	})
	cfgPath := filepath.Join(t.TempDir(), "factory.yaml")
	cfgYAML := fmt.Sprintf(`
defaults:
  snapshot:
    limit: 10
    timeout_seconds: 5
    allow_private: true
sites:
  - key: %s
    domain: bad.example
    base_url: %s
  - key: %s
    domain: good.example
    base_url: %s
`, badKey, badBase, goodKey, goodBase)
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	// Single site: an incomplete snapshot still writes the JSON result (with
	// complete/failed_pages/error) to stdout before returning a non-zero error.
	var out, errOut bytes.Buffer
	err = run(ctx, []string{"--config", cfgPath, "content", "snapshot", "--site", badKey}, &out, &errOut)
	if err == nil || !strings.Contains(err.Error(), "incomplete content snapshot") {
		t.Fatalf("single-site err = %v, want incomplete snapshot error", err)
	}
	var single service.SnapshotResult
	if err := json.Unmarshal(out.Bytes(), &single); err != nil {
		t.Fatalf("stdout is not a JSON SnapshotResult: %v (output %q)", err, out.String())
	}
	if single.Site != badKey || single.Complete || single.FailedPages != 1 || single.Pages != 1 || single.Error == "" {
		t.Fatalf("single-site JSON result = %+v", single)
	}

	// Batch mode: the failing first site must not stop the second site, and
	// the JSON array includes both results with per-site errors.
	out.Reset()
	errOut.Reset()
	err = run(ctx, []string{"--config", cfgPath, "content", "snapshot"}, &out, &errOut)
	if err == nil || !strings.Contains(err.Error(), badKey) {
		t.Fatalf("batch err = %v, want error naming %s", err, badKey)
	}
	var batch []service.SnapshotResult
	if err := json.Unmarshal(out.Bytes(), &batch); err != nil {
		t.Fatalf("stdout is not a JSON SnapshotResult array: %v (output %q)", err, out.String())
	}
	if len(batch) != 2 {
		t.Fatalf("batch results len = %d, want 2: %+v", len(batch), batch)
	}
	if batch[0].Site != badKey || batch[0].Error == "" || batch[0].Complete {
		t.Fatalf("first batch result = %+v, want failed %s", batch[0], badKey)
	}
	if batch[1].Site != goodKey || batch[1].Error != "" || !batch[1].Complete || batch[1].Pages != 2 {
		t.Fatalf("second batch result = %+v, want complete %s with 2 pages", batch[1], goodKey)
	}
	pages, err := st.ContentPages(ctx, goodKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 {
		t.Fatalf("stored good snapshot pages = %d, want 2", len(pages))
	}
}
