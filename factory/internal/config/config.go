// Package config loads and validates factory.yaml.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/haozing/ploykit-factory/internal/dims"
	"github.com/haozing/ploykit-factory/internal/opps"
)

const (
	DefaultTimezone                = "UTC"
	DefaultDays                    = 28
	DefaultWindowDays              = 28
	DefaultRowLimit                = 25000
	MaxRowLimit                    = 25000
	DefaultChunkDays               = 7
	DefaultSnapshotLimit           = 200
	DefaultSnapshotConcurrency     = 4
	DefaultSnapshotTimeoutSecs     = 15
	DefaultSnapshotMaxBytes        = 2 << 20
	DefaultSnapshotMaxSitemaps     = 200
	DefaultSnapshotMaxSitemapBytes = 20 << 20
	DefaultSnapshotUserAgent       = "ploykit-factory/0.1 (+https://github.com/haozing/ploykit/tree/main/factory)"
	DefaultMCPName                 = "ploykit-factory"
	DefaultMCPVersion              = "0.1.0"
	EnvDatabaseURL                 = "FACTORY_DATABASE_URL"
	EnvServiceAccountJSON          = "GSC_SERVICE_ACCOUNT_JSON"
	EnvConfig                      = "FACTORY_CONFIG"
	DefaultConfigPath              = "factory.yaml"
)

// Config is the parsed factory.yaml document.
type Config struct {
	DatabaseURL string    `yaml:"database_url"`
	Defaults    Defaults  `yaml:"defaults"`
	Sites       []Site    `yaml:"sites"`
	MCP         MCPConfig `yaml:"mcp"`
}

// Defaults holds per-run defaults shared by all sites.
type Defaults struct {
	Timezone   string          `yaml:"timezone"`
	Days       int             `yaml:"days"`
	WindowDays int             `yaml:"window_days"`
	RowLimit   int             `yaml:"row_limit"`
	ChunkDays  int             `yaml:"chunk_days"`
	Dimensions []string        `yaml:"dimensions"`
	Snapshot   SnapshotConfig  `yaml:"snapshot"`
	Thresholds opps.Thresholds `yaml:"thresholds"`
}

// SnapshotConfig configures the polite content crawler.
type SnapshotConfig struct {
	Limit           int    `yaml:"limit"`
	Concurrency     int    `yaml:"concurrency"`
	TimeoutSeconds  int    `yaml:"timeout_seconds"`
	MaxBytes        int64  `yaml:"max_bytes"`
	MaxSitemaps     int    `yaml:"max_sitemaps"`
	MaxSitemapBytes int64  `yaml:"max_sitemap_bytes"`
	UserAgent       string `yaml:"user_agent"`
	// AllowPrivate disables the crawler's private/loopback IP guard. Keep it
	// false (the default) unless every configured site is on an internal
	// network; enabling it lets a compromised site reach internal services and
	// cloud metadata endpoints.
	AllowPrivate bool `yaml:"allow_private"`
	// AllowEmpty permits replacing a non-empty snapshot with a complete crawl
	// that found zero pages (e.g. a site that intentionally emptied its
	// sitemap). Off by default so a host/sitemap mismatch cannot clobber a
	// good snapshot.
	AllowEmpty bool `yaml:"allow_empty"`
}

// Site is one managed site and its Search Console property.
type Site struct {
	Key        string `yaml:"key"`
	Domain     string `yaml:"domain"`
	Property   string `yaml:"property"`
	Timezone   string `yaml:"timezone"`
	BaseURL    string `yaml:"base_url"`
	SitemapURL string `yaml:"sitemap_url"`
	// Dimensions overrides the global defaults when non-nil.
	Dimensions []string `yaml:"dimensions"`
}

// MCPConfig configures the MCP server identity.
type MCPConfig struct {
	ServerName    string `yaml:"server_name"`
	ServerVersion string `yaml:"server_version"`
}

// Load reads, parses, normalizes and validates factory.yaml.
func Load(path string) (*Config, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("config path is empty")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// Parse decodes YAML bytes and validates the resulting config. Unknown fields
// are rejected so typos in factory.yaml fail loudly.
func Parse(data []byte) (*Config, error) {
	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if err := cfg.normalizeAndValidate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) normalizeAndValidate() error {
	c.DatabaseURL = strings.TrimSpace(c.DatabaseURL)

	d := &c.Defaults
	if d.Timezone == "" {
		d.Timezone = DefaultTimezone
	}
	if _, err := time.LoadLocation(d.Timezone); err != nil {
		return fmt.Errorf("defaults.timezone: invalid timezone %q: %w", d.Timezone, err)
	}
	if err := positiveOrDefault(&d.Days, DefaultDays, "defaults.days"); err != nil {
		return err
	}
	if err := positiveOrDefault(&d.WindowDays, DefaultWindowDays, "defaults.window_days"); err != nil {
		return err
	}
	if err := positiveOrDefault(&d.RowLimit, DefaultRowLimit, "defaults.row_limit"); err != nil {
		return err
	}
	if d.RowLimit > MaxRowLimit {
		return fmt.Errorf("defaults.row_limit must be <= %d (Search Analytics API maximum)", MaxRowLimit)
	}
	if err := positiveOrDefault(&d.ChunkDays, DefaultChunkDays, "defaults.chunk_days"); err != nil {
		return err
	}
	normDims, err := dims.Normalize(d.Dimensions)
	if err != nil {
		return fmt.Errorf("defaults.dimensions: %w", err)
	}
	d.Dimensions = normDims

	s := &d.Snapshot
	if err := positiveOrDefault(&s.Limit, DefaultSnapshotLimit, "defaults.snapshot.limit"); err != nil {
		return err
	}
	if err := positiveOrDefault(&s.Concurrency, DefaultSnapshotConcurrency, "defaults.snapshot.concurrency"); err != nil {
		return err
	}
	if err := positiveOrDefault(&s.TimeoutSeconds, DefaultSnapshotTimeoutSecs, "defaults.snapshot.timeout_seconds"); err != nil {
		return err
	}
	if s.MaxBytes < 0 {
		return fmt.Errorf("defaults.snapshot.max_bytes must be >= 0")
	}
	if s.MaxBytes == 0 {
		s.MaxBytes = DefaultSnapshotMaxBytes
	}
	if err := positiveOrDefault(&s.MaxSitemaps, DefaultSnapshotMaxSitemaps, "defaults.snapshot.max_sitemaps"); err != nil {
		return err
	}
	if s.MaxSitemapBytes < 0 {
		return fmt.Errorf("defaults.snapshot.max_sitemap_bytes must be >= 0")
	}
	if s.MaxSitemapBytes == 0 {
		s.MaxSitemapBytes = DefaultSnapshotMaxSitemapBytes
	}
	if strings.TrimSpace(s.UserAgent) == "" {
		s.UserAgent = DefaultSnapshotUserAgent
	}
	d.Thresholds = d.Thresholds.Normalize()
	if err := d.Thresholds.Validate(); err != nil {
		return fmt.Errorf("defaults.thresholds: %w", err)
	}

	if strings.TrimSpace(c.MCP.ServerName) == "" {
		c.MCP.ServerName = DefaultMCPName
	}
	if strings.TrimSpace(c.MCP.ServerVersion) == "" {
		c.MCP.ServerVersion = DefaultMCPVersion
	}

	if len(c.Sites) == 0 {
		return errors.New("sites: at least one site is required")
	}
	seenKeys := make(map[string]struct{}, len(c.Sites))
	for i := range c.Sites {
		site := &c.Sites[i]
		site.Key = strings.TrimSpace(site.Key)
		site.Domain = strings.TrimSpace(site.Domain)
		site.Property = strings.TrimSpace(site.Property)
		site.Timezone = strings.TrimSpace(site.Timezone)
		site.BaseURL = strings.TrimSpace(site.BaseURL)
		site.SitemapURL = strings.TrimSpace(site.SitemapURL)
		if site.Key == "" {
			return fmt.Errorf("sites[%d].key is required", i)
		}
		keyLower := strings.ToLower(site.Key)
		if _, dup := seenKeys[keyLower]; dup {
			return fmt.Errorf("sites[%d].key: duplicate site key %q", i, site.Key)
		}
		seenKeys[keyLower] = struct{}{}
		if site.Domain == "" {
			return fmt.Errorf("site %q: domain is required", site.Key)
		}
		if site.Property == "" {
			site.Property = "sc-domain:" + site.Domain
		}
		if err := validateProperty(site.Property); err != nil {
			return fmt.Errorf("site %q: %w", site.Key, err)
		}
		if site.Timezone == "" {
			site.Timezone = d.Timezone
		}
		if _, err := time.LoadLocation(site.Timezone); err != nil {
			return fmt.Errorf("site %q: invalid timezone %q: %w", site.Key, site.Timezone, err)
		}
		if site.BaseURL == "" {
			site.BaseURL = "https://" + site.Domain
		}
		u, err := url.Parse(site.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("site %q: invalid base_url %q", site.Key, site.BaseURL)
		}
		site.BaseURL = strings.TrimRight(site.BaseURL, "/")
		if site.SitemapURL == "" {
			site.SitemapURL = site.BaseURL + "/sitemap.xml"
		}
		if u, err := url.Parse(site.SitemapURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("site %q: invalid sitemap_url %q", site.Key, site.SitemapURL)
		}
		if site.Dimensions != nil {
			norm, err := dims.Normalize(site.Dimensions)
			if err != nil {
				return fmt.Errorf("site %q: dimensions: %w", site.Key, err)
			}
			site.Dimensions = norm
		}
	}
	return nil
}

func positiveOrDefault(v *int, def int, field string) error {
	if *v < 0 {
		return fmt.Errorf("%s must be >= 0", field)
	}
	if *v == 0 {
		*v = def
	}
	return nil
}

func validateProperty(prop string) error {
	if strings.HasPrefix(prop, "sc-domain:") {
		rest := strings.TrimPrefix(prop, "sc-domain:")
		if rest == "" || strings.ContainsAny(rest, "/ ") {
			return fmt.Errorf("invalid property %q: sc-domain property needs a bare domain", prop)
		}
		return nil
	}
	u, err := url.Parse(prop)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid property %q: expected sc-domain:<domain> or an http(s) URL property", prop)
	}
	return nil
}

// SiteByRef resolves a site by key, domain or Search Console property
// (case-insensitive for key and domain).
func (c *Config) SiteByRef(ref string) (*Site, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, errors.New("site reference is empty")
	}
	lower := strings.ToLower(ref)
	// Exact property match first (case-sensitive, it can be a URL).
	for i := range c.Sites {
		if c.Sites[i].Property == ref {
			return &c.Sites[i], nil
		}
	}
	for i := range c.Sites {
		if strings.ToLower(c.Sites[i].Key) == lower || strings.ToLower(c.Sites[i].Domain) == lower {
			return &c.Sites[i], nil
		}
	}
	return nil, fmt.Errorf("unknown site %q (known: %s)", ref, strings.Join(c.SiteKeys(), ", "))
}

// SiteKeys returns configured site keys in declaration order.
func (c *Config) SiteKeys() []string {
	keys := make([]string, 0, len(c.Sites))
	for _, s := range c.Sites {
		keys = append(keys, s.Key)
	}
	return keys
}

// DimensionsFor returns the effective optional dimensions for a site.
func (c *Config) DimensionsFor(site *Site) []string {
	if site != nil && site.Dimensions != nil {
		return append([]string(nil), site.Dimensions...)
	}
	return append([]string(nil), c.Defaults.Dimensions...)
}

// SiteTimezone loads the site's timezone location.
func (c *Config) SiteTimezone(site *Site) (*time.Location, error) {
	tz := site.Timezone
	if tz == "" {
		tz = c.Defaults.Timezone
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("site %q: invalid timezone %q: %w", site.Key, tz, err)
	}
	return loc, nil
}

// ResolveDatabaseURL returns FACTORY_DATABASE_URL when set, otherwise the
// config's database_url.
func ResolveDatabaseURL(cfg *Config) string {
	if v := strings.TrimSpace(os.Getenv(EnvDatabaseURL)); v != "" {
		return v
	}
	if cfg != nil {
		return strings.TrimSpace(cfg.DatabaseURL)
	}
	return ""
}

// ServiceAccountPath returns the path from GSC_SERVICE_ACCOUNT_JSON, or "".
func ServiceAccountPath() string {
	return strings.TrimSpace(os.Getenv(EnvServiceAccountJSON))
}
