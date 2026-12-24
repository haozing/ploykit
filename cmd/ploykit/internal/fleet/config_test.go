package fleet_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haozing/ploykit/cmd/ploykit/internal/fleet"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "fleet.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadConfigAndRelativeDirs(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "fleet.yaml")
	content := `sites:
  - name: alpha
    dir: sites/alpha
    url: https://alpha.example
    deploy_cmd: make deploy
  - name: beta
    url: http://beta.example:8080
`
	if err := os.WriteFile(cfgPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := fleet.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if len(cfg.Sites) != 2 {
		t.Fatalf("sites = %d, want 2", len(cfg.Sites))
	}
	a := cfg.Sites[0]
	if a.Name != "alpha" || a.URL != "https://alpha.example" || a.DeployCmd != "make deploy" {
		t.Errorf("alpha = %+v", a)
	}
	wantDir := filepath.Join(dir, "sites", "alpha")
	if a.Dir != wantDir {
		t.Errorf("relative dir = %q, want %q", a.Dir, wantDir)
	}
	b := cfg.Sites[1]
	if b.Name != "beta" || b.Dir != "" || b.URL != "http://beta.example:8080" || b.DeployCmd != "" {
		t.Errorf("beta = %+v", b)
	}
}

func TestLoadConfigErrors(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "duplicate names",
			content: "sites:\n  - name: a\n    dir: /one\n  - name: a\n    url: https://a.example\n",
			want:    `duplicate site name "a"`,
		},
		{
			name:    "missing name",
			content: "sites:\n  - dir: /one\n",
			want:    "name is required",
		},
		{
			name:    "missing dir and url",
			content: "sites:\n  - name: a\n    deploy_cmd: true\n",
			want:    "dir or url is required",
		},
		{
			name:    "invalid url",
			content: "sites:\n  - name: a\n    url: ftp://a.example\n",
			want:    "invalid url",
		},
		{
			name:    "relative url",
			content: "sites:\n  - name: a\n    url: not-a-url\n",
			want:    "invalid url",
		},
		{
			name:    "unknown site field",
			content: "sites:\n  - name: a\n    dir: /one\n    region: eu\n",
			want:    "region",
		},
		{
			name:    "unknown top-level field",
			content: "sites:\n  - name: a\n    dir: /one\nowner: ops\n",
			want:    "owner",
		},
		{
			name:    "no sites",
			content: "sites: []\n",
			want:    "no sites configured",
		},
		{
			name:    "empty file",
			content: "",
			want:    "empty configuration",
		},
		{
			name:    "malformed yaml",
			content: "sites: [\n",
			want:    "parse config",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeConfig(t, tc.content)
			_, err := fleet.LoadConfig(path)
			if err == nil {
				t.Fatalf("expected error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not contain %q", err, tc.want)
			}
		})
	}
	// Missing config file / empty path.
	if _, err := fleet.LoadConfig(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Error("expected error for missing config file")
	}
	if _, err := fleet.LoadConfig(""); err == nil {
		t.Error("expected error for empty config path")
	}
}

func TestSelectSites(t *testing.T) {
	cfg := fleet.Config{Sites: []fleet.SiteConfig{
		{Name: "a", Dir: "/a"},
		{Name: "b", Dir: "/b"},
		{Name: "c", Dir: "/c"},
	}}
	all, err := fleet.SelectSites(cfg, nil)
	if err != nil || len(all) != 3 {
		t.Fatalf("all: %v len=%d err=%v", all, len(all), err)
	}
	sel, err := fleet.SelectSites(cfg, []string{"c", "a", "c"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sel) != 2 || sel[0].Name != "a" || sel[1].Name != "c" {
		t.Errorf("selected = %+v (want config order a, c)", sel)
	}
	if _, err := fleet.SelectSites(cfg, []string{"a", "nope"}); err == nil {
		t.Fatal("expected unknown site error")
	} else if !strings.Contains(err.Error(), `unknown site "nope"`) || !strings.Contains(err.Error(), "a, b, c") {
		t.Errorf("unknown site error = %v", err)
	}
	if _, err := fleet.SelectSites(cfg, []string{" "}); err == nil {
		t.Error("expected empty site name error")
	}
}
