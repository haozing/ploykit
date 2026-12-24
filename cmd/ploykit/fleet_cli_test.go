package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/haozing/ploykit/cmd/ploykit/internal/sitegen"
	"github.com/haozing/ploykit/templates"
	"github.com/haozing/ploykit/versions"
)

func TestFleetUsageErrors(t *testing.T) {
	cases := [][]string{
		{"fleet"},
		{"fleet", "bogus"},
		{"fleet", "status", "--nope"},
		{"fleet", "status", "extra"},
		{"fleet", "status", "--config"},
		{"fleet", "status", "--config="},
		{"fleet", "status", "--json=true"},
		{"fleet", "upgrade", "--nope"},
		{"fleet", "upgrade", "extra"},
		{"fleet", "upgrade", "--site"},
		{"fleet", "upgrade", "--site="},
		{"fleet", "upgrade", "--check=1"},
		{"fleet", "upgrade", "--no-deploy=yes"},
		{"fleet", "upgrade", "--diff=1"},
		{"fleet", "upgrade", "--config="},
	}
	for _, args := range cases {
		code, _, errOut := runCLI(args...)
		if code != exitUsage {
			t.Errorf("args %v: exit=%d want %d (stderr=%q)", args, code, exitUsage, errOut)
		}
		if errOut == "" {
			t.Errorf("args %v: expected stderr message", args)
		}
	}
	for _, args := range [][]string{
		{"fleet", "--help"},
		{"fleet", "help"},
		{"fleet", "status", "--help"},
		{"fleet", "upgrade", "-h"},
	} {
		code, out, errOut := runCLI(args...)
		if code != exitOK || !strings.Contains(out, "usage: ploykit fleet") {
			t.Errorf("args %v: exit=%d out=%q stderr=%q", args, code, out, errOut)
		}
	}
	// Missing config is a runtime error, not a usage error.
	code, _, errOut := runCLI("fleet", "status", "--config", filepath.Join(t.TempDir(), "missing.yaml"))
	if code != exitError || !strings.Contains(errOut, "read config") {
		t.Errorf("missing config: exit=%d stderr=%q", code, errOut)
	}
}

func writeFleetConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fleet.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFleetStatusCLI(t *testing.T) {
	man := versions.MustLoad()
	siteDir := filepath.Join(t.TempDir(), "site")
	if _, err := sitegen.NewSite(sitegen.NewSiteOptions{
		Dir:             siteDir,
		Template:        templates.SiteFS(),
		TemplateVersion: man.Template,
		GoModuleVersion: man.GoModule,
		NPMRanges:       man.NPM,
		Module:          "mysite",
		GeneratedFrom:   "ploykit " + man.GoModule,
	}); err != nil {
		t.Fatal(err)
	}
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer good.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer bad.Close()

	// Healthy fleet: human table + exit 0.
	cfgGood := writeFleetConfig(t, fmt.Sprintf("sites:\n  - name: good\n    dir: %q\n    url: %s\n", siteDir, good.URL))
	code, out, errOut := runCLI("fleet", "status", "--config", cfgGood)
	if code != exitOK {
		t.Fatalf("fleet status exit=%d out=%s err=%s", code, out, errOut)
	}
	for _, want := range []string{"NAME", "HEALTH", "READYZ", "TEMPLATE", "good", "ok (200)", "yes", man.Template} {
		if !strings.Contains(out, want) {
			t.Errorf("status table missing %q:\n%s", want, out)
		}
	}

	// Unhealthy site: JSON output + exit 1.
	cfgMixed := writeFleetConfig(t, fmt.Sprintf(
		"sites:\n  - name: good\n    dir: %q\n    url: %s\n  - name: bad\n    dir: %q\n    url: %s\n",
		siteDir, good.URL, siteDir, bad.URL))
	code, out, errOut = runCLI("fleet", "status", "--config", cfgMixed, "--json")
	if code != exitError {
		t.Fatalf("mixed status exit=%d out=%s err=%s", code, out, errOut)
	}
	var doc struct {
		Sites []struct {
			Name            string `json:"name"`
			Dir             string `json:"dir"`
			URL             string `json:"url"`
			TemplateVersion string `json:"template_version"`
			TargetVersion   string `json:"target_version"`
			Pending         bool   `json:"pending"`
			Conflicts       int    `json:"conflicts"`
			Healthy         bool   `json:"healthy"`
			Health          struct {
				OK     bool `json:"ok"`
				Status int  `json:"status"`
			} `json:"health"`
			Readyz struct {
				OK     bool `json:"ok"`
				Status int  `json:"status"`
			} `json:"readyz"`
		} `json:"sites"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("decode status json: %v\n%s", err, out)
	}
	if len(doc.Sites) != 2 {
		t.Fatalf("json sites = %d", len(doc.Sites))
	}
	g, b := doc.Sites[0], doc.Sites[1]
	if g.Name != "good" || !g.Healthy || g.TemplateVersion != man.Template || g.TargetVersion != man.Template ||
		!g.Health.OK || g.Health.Status != 200 || !g.Readyz.OK {
		t.Errorf("json good = %+v", g)
	}
	if b.Name != "bad" || b.Healthy || b.Health.OK || b.Health.Status != 503 || !b.Readyz.OK {
		t.Errorf("json bad = %+v", b)
	}
}

func cloneTemplateFiles(t *testing.T) map[string][]byte {
	t.Helper()
	files, err := sitegen.ReadTemplateFiles(templates.SiteFS())
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string][]byte, len(files))
	for k, v := range files {
		out[k] = append([]byte(nil), v...)
	}
	return out
}

func TestFleetUpgradeCLI(t *testing.T) {
	realMan, err := versions.Load()
	if err != nil {
		t.Fatal(err)
	}
	v1 := cloneTemplateFiles(t)
	v2 := cloneTemplateFiles(t)
	v2["cmd/app/main.go"] = append(append([]byte(nil), v2["cmd/app/main.go"]...), []byte("\n// template v2 marker\n")...)
	v2["cmd/app/version.go"] = []byte("package main\n\nconst templateRevision = \"v2\"\n")

	makeSite := func(name string, tpl map[string][]byte, version string) string {
		dir := filepath.Join(t.TempDir(), name)
		if _, err := sitegen.NewSite(sitegen.NewSiteOptions{
			Dir:             dir,
			Template:        sitegen.NewMemFS(tpl),
			TemplateVersion: version,
			GoModuleVersion: realMan.GoModule,
			NPMRanges:       realMan.NPM,
			Module:          "mysite",
			GeneratedFrom:   "ploykit " + realMan.GoModule,
		}); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	alphaDir := makeSite("alpha", v1, "1.0.0")
	betaDir := makeSite("beta", v2, "2.0.0")
	gammaDir := makeSite("gamma", v1, "1.0.0")
	cfgPath := writeFleetConfig(t, fmt.Sprintf(
		"sites:\n  - name: alpha\n    dir: %q\n  - name: beta\n    dir: %q\n  - name: gamma\n    dir: %q\n",
		alphaDir, betaDir, gammaDir))

	oldLoad, oldStore, oldCmd := loadVersions, openTemplateStore, fleetRunCmd
	defer func() {
		loadVersions, openTemplateStore, fleetRunCmd = oldLoad, oldStore, oldCmd
	}()
	loadVersions = func() (versions.Manifest, error) {
		m := realMan
		m.Template = "2.0.0"
		return m, nil
	}
	currentFS := sitegen.NewMemFS(v2)
	historyFS := sitegen.NewMemFS(v1)
	openTemplateStore = func(current string) (*templateStore, error) {
		return &templateStore{
			current:   current,
			currentFS: currentFS,
			history:   map[string]fs.FS{"1.0.0": historyFS, "2.0.0": currentFS},
		}, nil
	}
	type call struct {
		dir  string
		name string
		args []string
	}
	var calls []call
	fleetRunCmd = func(ctx context.Context, dir, name string, args ...string) error {
		calls = append(calls, call{dir: dir, name: name, args: append([]string(nil), args...)})
		return nil
	}

	// --check --diff: pending, exit 3, writes nothing, no deploy.
	before := snapshotMain(t, alphaDir)
	code, out, errOut := runCLI("fleet", "upgrade", "--config", cfgPath, "--check", "--diff")
	if code != exitPending {
		t.Fatalf("pending check exit=%d want %d\nout=%s\nerr=%s", code, exitPending, out, errOut)
	}
	for _, want := range []string{"pending updates", "--- a/cmd/app/main.go", "+++ b/cmd/app/main.go", "template 1.0.0 -> 2.0.0", "fleet upgrade --check summary: 3 site(s): 2 pending, 1 up to date, 0 error(s)"} {
		if !strings.Contains(out, want) {
			t.Errorf("check output missing %q:\n%s", want, out)
		}
	}
	after := snapshotMain(t, alphaDir)
	if len(after) != len(before) {
		t.Fatalf("--check wrote files (%d -> %d)", len(before), len(after))
	}
	if len(calls) != 0 {
		t.Fatalf("--check ran deploy: %+v", calls)
	}

	// --site filter: up-to-date site exits 0 and does not deploy.
	code, out, errOut = runCLI("fleet", "upgrade", "--config", cfgPath, "--site", "beta", "--check")
	if code != exitOK || !strings.Contains(out, "up to date") {
		t.Errorf("beta check: exit=%d out=%q err=%q", code, out, errOut)
	}
	if len(calls) != 0 {
		t.Errorf("beta check deployed: %+v", calls)
	}

	// Unknown --site is a usage error.
	code, _, errOut = runCLI("fleet", "upgrade", "--config", cfgPath, "--site", "nope")
	if code != exitUsage || !strings.Contains(errOut, `unknown site "nope"`) {
		t.Errorf("unknown site: exit=%d stderr=%q", code, errOut)
	}

	// Apply selected site with deploy hook.
	code, out, errOut = runCLI("fleet", "upgrade", "--config", cfgPath, "--site", "alpha")
	if code != exitOK {
		t.Fatalf("apply alpha exit=%d\nout=%s\nerr=%s", code, out, errOut)
	}
	for _, want := range []string{"--- a/cmd/app/main.go", "+// template v2 marker", "deployed", "1 upgraded (1 deployed)"} {
		if !strings.Contains(out, want) {
			t.Errorf("apply output missing %q:\n%s", want, out)
		}
	}
	m, err := sitegen.ReadManifest(alphaDir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != "2.0.0" {
		t.Errorf("alpha manifest version = %q", m.Version)
	}
	wantArgs := []string{"compose", "-f", "deploy/docker-compose.yml", "--env-file", ".env", "up", "-d", "--build", "--wait"}
	if len(calls) != 1 || calls[0].dir != alphaDir || calls[0].name != "docker" || !reflect.DeepEqual(calls[0].args, wantArgs) {
		t.Errorf("deploy calls = %+v", calls)
	}

	// --no-deploy applies without calling the deploy hook.
	code, out, errOut = runCLI("fleet", "upgrade", "--config", cfgPath, "--site", "gamma", "--no-deploy")
	if code != exitOK || !strings.Contains(out, "deploy skipped (--no-deploy)") {
		t.Fatalf("no-deploy gamma exit=%d\nout=%s\nerr=%s", code, out, errOut)
	}
	if len(calls) != 1 {
		t.Errorf("--no-deploy invoked deploy hook: %+v", calls)
	}
	gm, err := sitegen.ReadManifest(gammaDir)
	if err != nil || gm.Version != "2.0.0" {
		t.Errorf("gamma manifest: %+v err=%v", gm, err)
	}

	// Everything is now up to date: check exits 0.
	code, out, errOut = runCLI("fleet", "upgrade", "--config", cfgPath, "--check")
	if code != exitOK || !strings.Contains(out, "up to date") {
		t.Errorf("post-upgrade check: exit=%d out=%q err=%q", code, out, errOut)
	}
}
