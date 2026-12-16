package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
}
