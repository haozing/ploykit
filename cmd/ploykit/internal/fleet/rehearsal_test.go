package fleet_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/haozing/ploykit/cmd/ploykit/internal/fleet"
	"github.com/haozing/ploykit/cmd/ploykit/internal/sitegen"
)

// TestFleetUpgradeTenSites rehearses the DoD scenario "upgrade 10 sites in one
// fleet upgrade run": a fleet.yaml pointing at 10 relative site directories
// generated from a v1 fixture, a read-only --check pass that writes nothing, an
// applying pass that upgrades and deploys every site exactly once, and an
// idempotent second pass that reports all sites up to date without deploying.
func TestFleetUpgradeTenSites(t *testing.T) {
	const siteCount = 10

	v1, v2 := buildV1V2Templates(t)

	root := t.TempDir()
	expectedDirs := make([]string, 0, siteCount)
	var yaml strings.Builder
	yaml.WriteString("sites:\n")
	for i := 0; i < siteCount; i++ {
		name := fmt.Sprintf("site-%02d", i+1)
		rel := filepath.ToSlash(filepath.Join("sites", name))
		abs := filepath.Join(root, "sites", name)
		newFixtureSite(t, abs, v1, "1.0.0")
		expectedDirs = append(expectedDirs, abs)
		// Relative dirs exercise LoadConfig's resolution against the config dir.
		fmt.Fprintf(&yaml, "  - name: %s\n    dir: %s\n", name, rel)
	}
	cfgPath := filepath.Join(root, "fleet.yaml")
	if err := os.WriteFile(cfgPath, []byte(yaml.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := fleet.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if len(cfg.Sites) != siteCount {
		t.Fatalf("loaded sites = %d, want %d", len(cfg.Sites), siteCount)
	}
	for i, s := range cfg.Sites {
		if s.Dir != expectedDirs[i] {
			t.Errorf("site %d dir = %q, want %q", i, s.Dir, expectedDirs[i])
		}
		if s.URL != "" || s.DeployCmd != "" {
			t.Errorf("site %s unexpected url/deploy_cmd: url=%q deploy_cmd=%q", s.Name, s.URL, s.DeployCmd)
		}
	}

	opts := fixtureOptions(v1, v2)
	var out, errOut bytes.Buffer
	opts.Stdout, opts.Stderr = &out, &errOut
	var calls []cmdCall
	opts.RunCmd = func(ctx context.Context, dir, name string, args ...string) error {
		calls = append(calls, cmdCall{dir: dir, name: name, args: append([]string(nil), args...)})
		return nil
	}

	// 1. --check pass: all 10 pending, no writes, no deploy calls.
	before := make([]map[string][]byte, len(cfg.Sites))
	for i, s := range cfg.Sites {
		before[i] = snapshotDir(t, s.Dir)
	}
	out.Reset()
	errOut.Reset()
	checkRep := fleet.Upgrade(context.Background(), cfg.Sites, opts, fleet.UpgradeOptions{Check: true})
	if len(checkRep.Sites) != siteCount {
		t.Fatalf("check sites = %d, want %d", len(checkRep.Sites), siteCount)
	}
	if !checkRep.AnyPending() || checkRep.Failed() || checkRep.HasErrors() {
		t.Errorf("check report flags: pending=%v failed=%v errors=%v",
			checkRep.AnyPending(), checkRep.Failed(), checkRep.HasErrors())
	}
	if len(calls) != 0 {
		t.Fatalf("check mode ran deploy: %+v", calls)
	}
	for i, s := range checkRep.Sites {
		if s.Status != fleet.SiteStatusPending || !s.Pending || s.Conflicts != 0 ||
			s.FromVersion != "1.0.0" || s.ToVersion != "2.0.0" {
			t.Errorf("check result %d = %+v", i, s)
		}
		assertSnapshotsEqual(t, "check "+s.Name, before[i], snapshotDir(t, s.Dir))
		m, err := sitegen.ReadManifest(s.Dir)
		if err != nil {
			t.Fatalf("check %s manifest: %v", s.Name, err)
		}
		if m.Version != "1.0.0" {
			t.Errorf("check %s changed manifest version to %q", s.Name, m.Version)
		}
		if _, err := os.Stat(filepath.Join(s.Dir, "cmd", "app", "version.go")); !os.IsNotExist(err) {
			t.Errorf("check %s created version.go (stat err=%v)", s.Name, err)
		}
	}
	if want := "fleet upgrade --check summary: 10 site(s): 10 pending, 0 up to date, 0 error(s)"; !strings.Contains(out.String(), want) {
		t.Errorf("check output missing %q:\n%s", want, out.String())
	}

	// 2. Apply pass: all 10 upgraded and deployed in a single fleet upgrade run.
	calls = nil
	out.Reset()
	errOut.Reset()
	start := time.Now()
	rep := fleet.Upgrade(context.Background(), cfg.Sites, opts, fleet.UpgradeOptions{})
	elapsed := time.Since(start)
	t.Logf("10 sites upgraded in %s", elapsed)

	if len(rep.Sites) != siteCount {
		t.Fatalf("apply sites = %d, want %d", len(rep.Sites), siteCount)
	}
	if rep.Failed() || rep.HasErrors() || rep.AnyPending() {
		t.Errorf("apply report flags: failed=%v errors=%v pending=%v",
			rep.Failed(), rep.HasErrors(), rep.AnyPending())
	}
	for i, s := range rep.Sites {
		if s.Name != cfg.Sites[i].Name || s.Dir != expectedDirs[i] {
			t.Errorf("apply result %d name/dir = %s/%s, want %s/%s",
				i, s.Name, s.Dir, cfg.Sites[i].Name, expectedDirs[i])
		}
		if s.Status != fleet.SiteStatusUpgraded || !s.Deployed || s.Pending || s.Conflicts != 0 ||
			s.FromVersion != "1.0.0" || s.ToVersion != "2.0.0" || s.Error != "" {
			t.Errorf("apply result %d = %+v", i, s)
		}
		m, err := sitegen.ReadManifest(s.Dir)
		if err != nil {
			t.Fatalf("apply %s manifest: %v", s.Name, err)
		}
		if m.Version != "2.0.0" {
			t.Errorf("apply %s manifest version = %q, want 2.0.0", s.Name, m.Version)
		}
		if got := string(readFile(t, s.Dir, "cmd/app/main.go")); !strings.Contains(got, "// template v2 marker") {
			t.Errorf("apply %s did not update cmd/app/main.go", s.Name)
		}
		if got := string(readFile(t, s.Dir, "deploy/Caddyfile")); !strings.Contains(got, "# v2 caddy edit") {
			t.Errorf("apply %s did not update deploy/Caddyfile", s.Name)
		}
		if got := string(readFile(t, s.Dir, "cmd/app/version.go")); !strings.Contains(got, `templateRevision = "v2"`) {
			t.Errorf("apply %s did not add cmd/app/version.go", s.Name)
		}
	}
	wantArgs := []string{"compose", "-f", "deploy/docker-compose.yml", "--env-file", ".env", "up", "-d", "--build", "--wait"}
	if len(calls) != siteCount {
		t.Fatalf("deploy calls = %d, want %d: %+v", len(calls), siteCount, calls)
	}
	for i, c := range calls {
		if c.dir != expectedDirs[i] || c.name != "docker" || !reflect.DeepEqual(c.args, wantArgs) {
			t.Errorf("deploy call %d = %+v, want dir=%s docker %v", i, c, expectedDirs[i], wantArgs)
		}
	}
	outStr := out.String()
	if want := "fleet upgrade summary: 10 site(s): 10 upgraded (10 deployed), 0 up to date, 0 conflict(s), 0 error(s), 0 deploy failure(s)"; !strings.Contains(outStr, want) {
		t.Errorf("apply output missing %q:\n%s", want, outStr)
	}
	if got := strings.Count(outStr, "upgrading template 1.0.0 -> 2.0.0"); got != siteCount {
		t.Errorf("upgrading lines = %d, want %d", got, siteCount)
	}
	if errOut.Len() != 0 {
		t.Errorf("apply stderr = %q", errOut.String())
	}

	// 3. Second apply pass: idempotent, all 10 up to date, no deploys.
	calls = nil
	out.Reset()
	errOut.Reset()
	rep2 := fleet.Upgrade(context.Background(), cfg.Sites, opts, fleet.UpgradeOptions{})
	if len(rep2.Sites) != siteCount {
		t.Fatalf("second apply sites = %d, want %d", len(rep2.Sites), siteCount)
	}
	if rep2.AnyPending() || rep2.Failed() || rep2.HasErrors() {
		t.Errorf("second apply report flags: pending=%v failed=%v errors=%v",
			rep2.AnyPending(), rep2.Failed(), rep2.HasErrors())
	}
	for i, s := range rep2.Sites {
		if s.Status != fleet.SiteStatusUpToDate || s.Pending || s.Deployed || s.Conflicts != 0 ||
			s.FromVersion != "2.0.0" || s.ToVersion != "2.0.0" {
			t.Errorf("second apply result %d = %+v", i, s)
		}
	}
	if len(calls) != 0 {
		t.Fatalf("second apply deployed again: %+v", calls)
	}
	if want := "fleet upgrade summary: 10 site(s): 0 upgraded (0 deployed), 10 up to date, 0 conflict(s), 0 error(s), 0 deploy failure(s)"; !strings.Contains(out.String(), want) {
		t.Errorf("second apply output missing %q:\n%s", want, out.String())
	}

	// 4. Post-upgrade --check reports nothing pending.
	out.Reset()
	checkRep2 := fleet.Upgrade(context.Background(), cfg.Sites, opts, fleet.UpgradeOptions{Check: true})
	if checkRep2.AnyPending() || checkRep2.Failed() || checkRep2.HasErrors() {
		t.Errorf("post-upgrade check flags: pending=%v failed=%v errors=%v",
			checkRep2.AnyPending(), checkRep2.Failed(), checkRep2.HasErrors())
	}
	for i, s := range checkRep2.Sites {
		if s.Status != fleet.SiteStatusUpToDate || s.Pending {
			t.Errorf("post-upgrade check result %d = %+v", i, s)
		}
	}
	if want := "fleet upgrade --check summary: 10 site(s): 0 pending, 10 up to date, 0 error(s)"; !strings.Contains(out.String(), want) {
		t.Errorf("post-upgrade check output missing %q:\n%s", want, out.String())
	}
}
