// Package fleet manages a fleet of ploykit-generated sites described by a
// fleet.yaml configuration: read-only status probes (health endpoints and
// template versions) and batched template upgrades with diff previews and
// deploys.
package fleet

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Config is the fleet.yaml document.
type Config struct {
	Sites []SiteConfig `yaml:"sites"`
}

// SiteConfig is one site entry in fleet.yaml.
type SiteConfig struct {
	// Name is the unique site identifier used by --site and reports.
	Name string `yaml:"name"`
	// Dir is the site checkout/generated directory. Relative paths are
	// resolved against the directory containing fleet.yaml. Required for
	// template-version checks and upgrades; optional for status-only sites
	// that only set URL.
	Dir string `yaml:"dir"`
	// URL is the public origin probed at /healthz and /readyz. Optional.
	URL string `yaml:"url"`
	// DeployCmd overrides the default deploy command
	// (`docker compose -f deploy/docker-compose.yml --env-file .env up -d --build --wait`).
	// It is run through `sh -c` in the site directory.
	DeployCmd string `yaml:"deploy_cmd"`
}

// LoadConfig reads and validates a fleet.yaml file. Unknown fields are
// rejected. Relative site directories are resolved against the config file's
// directory, so the returned Config is ready to use from any working
// directory.
func LoadConfig(path string) (Config, error) {
	if strings.TrimSpace(path) == "" {
		return Config{}, fmt.Errorf("config path is required")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return Config{}, fmt.Errorf("resolve config path %s: %w", path, err)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return Config{}, fmt.Errorf("config %s: empty configuration (expected 'sites:')", path)
		}
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	if len(cfg.Sites) == 0 {
		return Config{}, fmt.Errorf("config %s: no sites configured (expected a non-empty 'sites:' list)", path)
	}
	baseDir := filepath.Dir(abs)
	seen := make(map[string]int, len(cfg.Sites))
	for i := range cfg.Sites {
		s := &cfg.Sites[i]
		s.Name = strings.TrimSpace(s.Name)
		s.Dir = strings.TrimSpace(s.Dir)
		s.URL = strings.TrimSpace(s.URL)
		s.DeployCmd = strings.TrimSpace(s.DeployCmd)
		if s.Name == "" {
			return Config{}, fmt.Errorf("config %s: sites[%d]: name is required", path, i)
		}
		if prev, ok := seen[s.Name]; ok {
			return Config{}, fmt.Errorf("config %s: duplicate site name %q (sites[%d] and sites[%d])", path, s.Name, prev, i)
		}
		seen[s.Name] = i
		if s.Dir == "" && s.URL == "" {
			return Config{}, fmt.Errorf("config %s: site %q: dir or url is required", path, s.Name)
		}
		if s.URL != "" {
			u, err := url.Parse(s.URL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return Config{}, fmt.Errorf("config %s: site %q: invalid url %q (expected http:// or https:// origin)", path, s.Name, s.URL)
			}
		}
		if s.Dir != "" && !filepath.IsAbs(s.Dir) {
			s.Dir = filepath.Clean(filepath.Join(baseDir, s.Dir))
		}
	}
	return cfg, nil
}

// SelectSites returns the sites selected by names in config order. An empty
// names list selects every site. Unknown names are rejected with an error
// listing the available site names.
func SelectSites(cfg Config, names []string) ([]SiteConfig, error) {
	if len(names) == 0 {
		return append([]SiteConfig(nil), cfg.Sites...), nil
	}
	known := make(map[string]bool, len(cfg.Sites))
	for _, s := range cfg.Sites {
		known[s.Name] = true
	}
	want := make(map[string]bool, len(names))
	var unknown []string
	seenUnknown := map[string]bool{}
	for _, raw := range names {
		n := strings.TrimSpace(raw)
		if n == "" {
			return nil, fmt.Errorf("--site name must not be empty")
		}
		if !known[n] {
			if !seenUnknown[n] {
				unknown = append(unknown, n)
				seenUnknown[n] = true
			}
			continue
		}
		want[n] = true
	}
	if len(unknown) > 0 {
		available := make([]string, 0, len(cfg.Sites))
		for _, s := range cfg.Sites {
			available = append(available, s.Name)
		}
		return nil, fmt.Errorf("unknown site %q (available: %s)", strings.Join(unknown, ", "), strings.Join(available, ", "))
	}
	out := make([]SiteConfig, 0, len(want))
	for _, s := range cfg.Sites {
		if want[s.Name] {
			out = append(out, s)
		}
	}
	return out, nil
}
