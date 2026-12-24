package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validYAML = `
database_url: postgres://localhost/factory
defaults:
  days: 14
  chunk_days: 5
  dimensions: [device, country]
  thresholds:
    striking_min_impressions: 100
sites:
  - key: Beadsize
    domain: beadsize.com
  - key: Other
    domain: other.example
    property: https://other.example/
    timezone: America/New_York
    base_url: https://www.other.example/
    dimensions: [DEVICE]
`

func TestParseValidConfig(t *testing.T) {
	cfg, err := Parse([]byte(validYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.DatabaseURL != "postgres://localhost/factory" {
		t.Fatalf("database_url = %q", cfg.DatabaseURL)
	}
	if cfg.Defaults.Timezone != "UTC" {
		t.Fatalf("defaults.timezone = %q, want UTC", cfg.Defaults.Timezone)
	}
	if cfg.Defaults.Days != 14 || cfg.Defaults.ChunkDays != 5 {
		t.Fatalf("days/chunk = %d/%d", cfg.Defaults.Days, cfg.Defaults.ChunkDays)
	}
	if cfg.Defaults.WindowDays != DefaultWindowDays || cfg.Defaults.RowLimit != DefaultRowLimit {
		t.Fatalf("window/row defaults not applied: %d/%d", cfg.Defaults.WindowDays, cfg.Defaults.RowLimit)
	}
	if got := cfg.Defaults.Dimensions; len(got) != 2 || got[0] != "country" || got[1] != "device" {
		t.Fatalf("defaults.dimensions = %v, want [country device]", got)
	}
	if cfg.Defaults.Snapshot.Limit != DefaultSnapshotLimit || cfg.Defaults.Snapshot.Concurrency != DefaultSnapshotConcurrency {
		t.Fatalf("snapshot defaults not applied: %+v", cfg.Defaults.Snapshot)
	}
	if cfg.Defaults.Snapshot.MaxSitemaps != DefaultSnapshotMaxSitemaps || cfg.Defaults.Snapshot.MaxSitemapBytes != DefaultSnapshotMaxSitemapBytes {
		t.Fatalf("snapshot sitemap defaults not applied: %+v", cfg.Defaults.Snapshot)
	}
	if cfg.Defaults.Snapshot.AllowPrivate {
		t.Fatalf("snapshot allow_private should default to false: %+v", cfg.Defaults.Snapshot)
	}
	th := cfg.Defaults.Thresholds
	if th.StrikingMinImpressions != 100 {
		t.Fatalf("threshold override lost: %+v", th)
	}
	if th.StrikingMinPosition != 8 || th.StrikingMaxPosition != 20 || th.DecayDropPct != 30 || th.Top != 50 || len(th.CTRBands) == 0 {
		t.Fatalf("threshold defaults not applied: %+v", th)
	}
	if cfg.MCP.ServerName != DefaultMCPName || cfg.MCP.ServerVersion != DefaultMCPVersion {
		t.Fatalf("mcp defaults not applied: %+v", cfg.MCP)
	}

	if len(cfg.Sites) != 2 {
		t.Fatalf("sites = %d", len(cfg.Sites))
	}
	s0 := cfg.Sites[0]
	if s0.Key != "Beadsize" || s0.Property != "sc-domain:beadsize.com" {
		t.Fatalf("site0 = %+v", s0)
	}
	if s0.BaseURL != "https://beadsize.com" || s0.SitemapURL != "https://beadsize.com/sitemap.xml" {
		t.Fatalf("site0 URLs = %q / %q", s0.BaseURL, s0.SitemapURL)
	}
	if s0.Timezone != "UTC" {
		t.Fatalf("site0 timezone = %q", s0.Timezone)
	}
	if got := cfg.DimensionsFor(&s0); len(got) != 2 || got[0] != "country" {
		t.Fatalf("site0 dimensions = %v", got)
	}
	s1 := cfg.Sites[1]
	if s1.Property != "https://other.example/" || s1.Timezone != "America/New_York" {
		t.Fatalf("site1 = %+v", s1)
	}
	if s1.BaseURL != "https://www.other.example" {
		t.Fatalf("site1 base_url = %q (trailing slash should be trimmed)", s1.BaseURL)
	}
	if got := cfg.DimensionsFor(&s1); len(got) != 1 || got[0] != "device" {
		t.Fatalf("site1 dimensions override = %v, want [device]", got)
	}
}

func TestSnapshotAllowPrivateConfig(t *testing.T) {
	cfg, err := Parse([]byte(`
defaults:
  snapshot:
    allow_private: true
sites:
  - key: a
    domain: a.example
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !cfg.Defaults.Snapshot.AllowPrivate {
		t.Fatalf("allow_private not parsed: %+v", cfg.Defaults.Snapshot)
	}
}

func TestSnapshotSitemapLimitConfig(t *testing.T) {
	cfg, err := Parse([]byte(`
defaults:
  snapshot:
    max_sitemaps: 50
    max_sitemap_bytes: 1048576
    allow_empty: true
sites:
  - key: a
    domain: a.example
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	s := cfg.Defaults.Snapshot
	if s.MaxSitemaps != 50 || s.MaxSitemapBytes != 1048576 || !s.AllowEmpty {
		t.Fatalf("snapshot overrides = %+v", s)
	}
}

func TestParseErrors(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		wantSub string
	}{
		{
			name:    "no sites",
			yaml:    "defaults:\n  days: 7\n",
			wantSub: "at least one site",
		},
		{
			name:    "missing key",
			yaml:    "sites:\n  - domain: example.com\n",
			wantSub: "key is required",
		},
		{
			name:    "missing domain",
			yaml:    "sites:\n  - key: a\n",
			wantSub: "domain is required",
		},
		{
			name:    "duplicate keys",
			yaml:    "sites:\n  - key: a\n    domain: a.com\n  - key: A\n    domain: b.com\n",
			wantSub: "duplicate site key",
		},
		{
			name:    "invalid property",
			yaml:    "sites:\n  - key: a\n    domain: a.com\n    property: not-a-property\n",
			wantSub: "invalid property",
		},
		{
			name:    "invalid sc-domain property",
			yaml:    "sites:\n  - key: a\n    domain: a.com\n    property: \"sc-domain:\"\n",
			wantSub: "invalid property",
		},
		{
			name:    "invalid timezone",
			yaml:    "sites:\n  - key: a\n    domain: a.com\n    timezone: Mars/Olympus\n",
			wantSub: "invalid timezone",
		},
		{
			name:    "invalid default timezone",
			yaml:    "defaults:\n  timezone: Nope/Nope\nsites:\n  - key: a\n    domain: a.com\n",
			wantSub: "defaults.timezone",
		},
		{
			name:    "unknown dimension",
			yaml:    "defaults:\n  dimensions: [browser]\nsites:\n  - key: a\n    domain: a.com\n",
			wantSub: "unknown dimension",
		},
		{
			name:    "unknown site dimension",
			yaml:    "sites:\n  - key: a\n    domain: a.com\n    dimensions: [city]\n",
			wantSub: "unknown dimension",
		},
		{
			name:    "unknown field",
			yaml:    "sites:\n  - key: a\n    domain: a.com\n    bogus: 1\n",
			wantSub: "bogus",
		},
		{
			name:    "invalid base url",
			yaml:    "sites:\n  - key: a\n    domain: a.com\n    base_url: ftp://a.com\n",
			wantSub: "invalid base_url",
		},
		{
			name:    "invalid sitemap url",
			yaml:    "sites:\n  - key: a\n    domain: a.com\n    sitemap_url: /sitemap.xml\n",
			wantSub: "invalid sitemap_url",
		},
		{
			name:    "negative days",
			yaml:    "defaults:\n  days: -1\nsites:\n  - key: a\n    domain: a.com\n",
			wantSub: "defaults.days",
		},
		{
			name:    "row limit too high",
			yaml:    "defaults:\n  row_limit: 50000\nsites:\n  - key: a\n    domain: a.com\n",
			wantSub: "defaults.row_limit must be <=",
		},
		{
			name:    "negative cannibal min pages",
			yaml:    "defaults:\n  thresholds:\n    cannibal_min_pages: -1\nsites:\n  - key: a\n    domain: a.com\n",
			wantSub: "cannibal_min_pages",
		},
		{
			name:    "cannibal min pages below two",
			yaml:    "defaults:\n  thresholds:\n    cannibal_min_pages: 1\nsites:\n  - key: a\n    domain: a.com\n",
			wantSub: "cannibal_min_pages",
		},
		{
			name:    "negative decay drop pct",
			yaml:    "defaults:\n  thresholds:\n    decay_drop_pct: -30\nsites:\n  - key: a\n    domain: a.com\n",
			wantSub: "decay_drop_pct",
		},
		{
			name:    "low ctr tolerance out of range",
			yaml:    "defaults:\n  thresholds:\n    low_ctr_tolerance: 1.0\nsites:\n  - key: a\n    domain: a.com\n",
			wantSub: "low_ctr_tolerance",
		},
		{
			name:    "negative top",
			yaml:    "defaults:\n  thresholds:\n    top: -1\nsites:\n  - key: a\n    domain: a.com\n",
			wantSub: "top must be > 0",
		},
		{
			name:    "negative striking min impressions",
			yaml:    "defaults:\n  thresholds:\n    striking_min_impressions: -5\nsites:\n  - key: a\n    domain: a.com\n",
			wantSub: "striking_min_impressions",
		},
		{
			name:    "duplicate ctr band positions",
			yaml:    "defaults:\n  thresholds:\n    ctr_bands:\n      - {max_position: 10, expected_ctr: 0.1}\n      - {max_position: 10, expected_ctr: 0.05}\nsites:\n  - key: a\n    domain: a.com\n",
			wantSub: "strictly ascending",
		},
		{
			name:    "invalid expected ctr",
			yaml:    "defaults:\n  thresholds:\n    ctr_bands:\n      - {max_position: 10, expected_ctr: 1.5}\nsites:\n  - key: a\n    domain: a.com\n",
			wantSub: "expected_ctr",
		},
		{
			name:    "negative max sitemaps",
			yaml:    "defaults:\n  snapshot:\n    max_sitemaps: -1\nsites:\n  - key: a\n    domain: a.com\n",
			wantSub: "max_sitemaps",
		},
		{
			name:    "negative max sitemap bytes",
			yaml:    "defaults:\n  snapshot:\n    max_sitemap_bytes: -1\nsites:\n  - key: a\n    domain: a.com\n",
			wantSub: "max_sitemap_bytes",
		},
		{
			name:    "invalid yaml",
			yaml:    "sites: [",
			wantSub: "parse config",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected error containing %q", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestSiteByRef(t *testing.T) {
	cfg, err := Parse([]byte(validYAML))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		ref     string
		wantKey string
	}{
		{"Beadsize", "Beadsize"},
		{"beadsize", "Beadsize"},
		{"BEADSIZE.COM", "Beadsize"},
		{"sc-domain:beadsize.com", "Beadsize"},
		{"other", "Other"},
		{"other.example", "Other"},
		{"https://other.example/", "Other"},
	}
	for _, tc := range cases {
		site, err := cfg.SiteByRef(tc.ref)
		if err != nil {
			t.Fatalf("SiteByRef(%q): %v", tc.ref, err)
		}
		if site.Key != tc.wantKey {
			t.Fatalf("SiteByRef(%q) = %q, want %q", tc.ref, site.Key, tc.wantKey)
		}
	}
	if _, err := cfg.SiteByRef("unknown"); err == nil || !strings.Contains(err.Error(), "known: Beadsize, Other") {
		t.Fatalf("unknown site error = %v", err)
	}
	if _, err := cfg.SiteByRef("  "); err == nil {
		t.Fatal("empty ref should error")
	}
}

func TestSiteTimezone(t *testing.T) {
	cfg, err := Parse([]byte(validYAML))
	if err != nil {
		t.Fatal(err)
	}
	loc, err := cfg.SiteTimezone(&cfg.Sites[1])
	if err != nil || loc.String() != "America/New_York" {
		t.Fatalf("SiteTimezone = %v, %v", loc, err)
	}
}

func TestResolveDatabaseURL(t *testing.T) {
	t.Setenv(EnvDatabaseURL, "")
	cfg := &Config{DatabaseURL: "postgres://from-config"}
	if got := ResolveDatabaseURL(cfg); got != "postgres://from-config" {
		t.Fatalf("config fallback = %q", got)
	}
	t.Setenv(EnvDatabaseURL, "postgres://from-env")
	if got := ResolveDatabaseURL(cfg); got != "postgres://from-env" {
		t.Fatalf("env precedence = %q", got)
	}
}

func TestLoadFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "factory.yaml")
	if err := os.WriteFile(path, []byte(validYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SiteKeys()[0] != "Beadsize" {
		t.Fatalf("site keys = %v", cfg.SiteKeys())
	}
	if _, err := Load(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Fatal("expected error for missing file")
	}
	if _, err := Load(""); err == nil {
		t.Fatal("expected error for empty path")
	}
}

func TestExampleConfigFileParses(t *testing.T) {
	path := filepath.Join("..", "..", "factory.example.yaml")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("factory.example.yaml must parse cleanly: %v", err)
	}
	if len(cfg.Sites) < 2 {
		t.Fatalf("example config sites = %d", len(cfg.Sites))
	}
	if _, err := cfg.SiteByRef("beadsize"); err != nil {
		t.Fatalf("example site lookup: %v", err)
	}
}
