package fleet_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/haozing/ploykit/cmd/ploykit/internal/fleet"
	"github.com/haozing/ploykit/cmd/ploykit/internal/sitegen"
)

type cmdCall struct {
	dir  string
	name string
	args []string
}

func TestFleetUpgradeCheckPending(t *testing.T) {
	v1, v2 := buildV1V2Templates(t)
	dir := filepath.Join(t.TempDir(), "site")
	newFixtureSite(t, dir, v1, "1.0.0")
	before := snapshotDir(t, dir)

	opts := fixtureOptions(v1, v2)
	var out, errOut bytes.Buffer
	opts.Stdout, opts.Stderr = &out, &errOut
	deployCalled := false
	opts.RunCmd = func(ctx context.Context, dir, name string, args ...string) error {
		deployCalled = true
		return nil
	}
	rep := fleet.Upgrade(context.Background(), []fleet.SiteConfig{{Name: "alpha", Dir: dir}}, opts,
		fleet.UpgradeOptions{Check: true, Diff: true})
	if len(rep.Sites) != 1 {
		t.Fatalf("sites = %d", len(rep.Sites))
	}
	st := rep.Sites[0]
	if st.Status != fleet.SiteStatusPending || !st.Pending || st.Conflicts != 0 {
		t.Errorf("result = %+v", st)
	}
	if st.FromVersion != "1.0.0" || st.ToVersion != "2.0.0" {
		t.Errorf("versions = %s -> %s", st.FromVersion, st.ToVersion)
	}
	for _, want := range []string{
		"--- a/cmd/app/main.go\n",
		"+++ b/cmd/app/main.go\n",
		"+// template v2 marker\n",
		"+++ b/cmd/app/version.go\n",
		"+package main\n",
	} {
		if !strings.Contains(st.Diff, want) {
			t.Errorf("diff missing %q:\n%s", want, st.Diff)
		}
	}
	for _, want := range []string{
		"upgrade check (no files written)",
		"pending updates",
		"--- a/cmd/app/main.go",
		"fleet upgrade --check summary: 1 site(s): 1 pending, 0 up to date, 0 error(s)",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q:\n%s", want, out.String())
		}
	}
	if deployCalled {
		t.Error("check mode must not run deploy")
	}
	if !rep.AnyPending() || rep.HasErrors() || rep.Failed() {
		t.Errorf("report flags: pending=%v errors=%v failed=%v", rep.AnyPending(), rep.HasErrors(), rep.Failed())
	}
	// No writes at all: identical snapshot and no sidecars.
	assertSnapshotsEqual(t, "check mode", before, snapshotDir(t, dir))
	if _, err := os.Stat(filepath.Join(dir, "cmd/app/version.go")); !os.IsNotExist(err) {
		t.Errorf("check mode created version.go (stat err=%v)", err)
	}
	m, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != "1.0.0" {
		t.Errorf("check mode changed manifest version to %q", m.Version)
	}

	// Without --diff, check mode prints the plan/summary but no diff body.
	out.Reset()
	rep2 := fleet.Upgrade(context.Background(), []fleet.SiteConfig{{Name: "alpha", Dir: dir}}, opts,
		fleet.UpgradeOptions{Check: true})
	if rep2.Sites[0].Status != fleet.SiteStatusPending {
		t.Errorf("check without --diff status = %+v", rep2.Sites[0])
	}
	if strings.Contains(out.String(), "--- a/cmd/app/main.go") {
		t.Errorf("check without --diff printed a diff:\n%s", out.String())
	}
	assertSnapshotsEqual(t, "check without diff", before, snapshotDir(t, dir))
}

func TestFleetUpgradeApplyAndDeploy(t *testing.T) {
	v1, v2 := buildV1V2Templates(t)
	oldDir := filepath.Join(t.TempDir(), "old")
	newFixtureSite(t, oldDir, v1, "1.0.0")
	currentDir := filepath.Join(t.TempDir(), "current")
	newFixtureSite(t, currentDir, v2, "2.0.0")

	opts := fixtureOptions(v1, v2)
	var out, errOut bytes.Buffer
	opts.Stdout, opts.Stderr = &out, &errOut
	var calls []cmdCall
	opts.RunCmd = func(ctx context.Context, dir, name string, args ...string) error {
		calls = append(calls, cmdCall{dir: dir, name: name, args: append([]string(nil), args...)})
		return nil
	}
	rep := fleet.Upgrade(context.Background(), []fleet.SiteConfig{
		{Name: "old", Dir: oldDir},
		{Name: "current", Dir: currentDir},
	}, opts, fleet.UpgradeOptions{})
	if len(rep.Sites) != 2 {
		t.Fatalf("sites = %d", len(rep.Sites))
	}
	oldRes, curRes := rep.Sites[0], rep.Sites[1]
	if oldRes.Status != fleet.SiteStatusUpgraded || !oldRes.Deployed || oldRes.Pending || oldRes.Conflicts != 0 ||
		oldRes.FromVersion != "1.0.0" || oldRes.ToVersion != "2.0.0" {
		t.Errorf("old result = %+v", oldRes)
	}
	if curRes.Status != fleet.SiteStatusUpToDate || curRes.Deployed || curRes.Pending {
		t.Errorf("current result = %+v", curRes)
	}
	if rep.Failed() || rep.HasErrors() || rep.AnyPending() {
		t.Errorf("report flags: failed=%v errors=%v pending=%v", rep.Failed(), rep.HasErrors(), rep.AnyPending())
	}
	// Upgrade applied to disk.
	m, err := sitegen.ReadManifest(oldDir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != "2.0.0" {
		t.Errorf("manifest version = %q", m.Version)
	}
	if !strings.Contains(string(readFile(t, oldDir, "cmd/app/main.go")), "// template v2 marker") {
		t.Error("main.go was not updated to v2")
	}
	if !strings.Contains(string(readFile(t, oldDir, "cmd/app/version.go")), `templateRevision = "v2"`) {
		t.Error("version.go was not added")
	}
	// Exactly one deploy for the upgraded site, default compose command.
	wantArgs := []string{"compose", "-f", "deploy/docker-compose.yml", "--env-file", ".env", "up", "-d", "--build", "--wait"}
	if len(calls) != 1 {
		t.Fatalf("deploy calls = %+v, want 1", calls)
	}
	if calls[0].dir != oldDir || calls[0].name != "docker" || !reflect.DeepEqual(calls[0].args, wantArgs) {
		t.Errorf("deploy call = %+v, want dir=%s docker %v", calls[0], oldDir, wantArgs)
	}
	outStr := out.String()
	for _, want := range []string{
		"upgrading template 1.0.0 -> 2.0.0",
		"--- a/cmd/app/main.go",
		"+// template v2 marker",
		"deploying: docker compose -f deploy/docker-compose.yml --env-file .env up -d --build --wait",
		"deployed",
		"up to date (template 2.0.0)",
		"fleet upgrade summary: 2 site(s): 1 upgraded (1 deployed), 1 up to date, 0 conflict(s), 0 error(s), 0 deploy failure(s)",
	} {
		if !strings.Contains(outStr, want) {
			t.Errorf("output missing %q:\n%s", want, outStr)
		}
	}
	// Re-running is up to date and does not deploy again.
	calls = nil
	out.Reset()
	rep2 := fleet.Upgrade(context.Background(), []fleet.SiteConfig{{Name: "old", Dir: oldDir}}, opts, fleet.UpgradeOptions{})
	if rep2.Sites[0].Status != fleet.SiteStatusUpToDate || len(calls) != 0 {
		t.Errorf("second run: %+v calls=%+v", rep2.Sites[0], calls)
	}
	// Check mode on the up-to-date site reports up to date.
	out.Reset()
	rep3 := fleet.Upgrade(context.Background(), []fleet.SiteConfig{{Name: "current", Dir: currentDir}}, opts,
		fleet.UpgradeOptions{Check: true, Diff: true})
	if rep3.Sites[0].Status != fleet.SiteStatusUpToDate || rep3.AnyPending() {
		t.Errorf("up-to-date check = %+v", rep3.Sites[0])
	}
	if !strings.Contains(out.String(), "up to date") {
		t.Errorf("up-to-date output:\n%s", out.String())
	}
}

func TestFleetUpgradeConflictSkipsDeployAndContinues(t *testing.T) {
	v1, v2 := buildV1V2Templates(t)
	conflictDir := filepath.Join(t.TempDir(), "conflict")
	newFixtureSite(t, conflictDir, v1, "1.0.0")
	caddy := filepath.Join(conflictDir, "deploy", "Caddyfile")
	data, err := os.ReadFile(caddy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(caddy, append(data, []byte("\n# local caddy edit\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	okDir := filepath.Join(t.TempDir(), "ok")
	newFixtureSite(t, okDir, v1, "1.0.0")

	opts := fixtureOptions(v1, v2)
	var out, errOut bytes.Buffer
	opts.Stdout, opts.Stderr = &out, &errOut
	var calls []cmdCall
	opts.RunCmd = func(ctx context.Context, dir, name string, args ...string) error {
		calls = append(calls, cmdCall{dir: dir, name: name, args: append([]string(nil), args...)})
		return nil
	}

	// Check mode reports the conflict without writing.
	before := snapshotDir(t, conflictDir)
	check := fleet.Upgrade(context.Background(), []fleet.SiteConfig{{Name: "conflict", Dir: conflictDir}}, opts,
		fleet.UpgradeOptions{Check: true, Diff: true})
	if check.Sites[0].Status != fleet.SiteStatusPending || check.Sites[0].Conflicts != 1 {
		t.Errorf("check conflict result = %+v", check.Sites[0])
	}
	if !strings.Contains(out.String(), "conflict") || !strings.Contains(out.String(), "1 conflict(s)") {
		t.Errorf("check conflict output:\n%s", out.String())
	}
	assertSnapshotsEqual(t, "conflict check", before, snapshotDir(t, conflictDir))
	if len(calls) != 0 {
		t.Fatalf("check mode deployed: %+v", calls)
	}

	out.Reset()
	errOut.Reset()
	rep := fleet.Upgrade(context.Background(), []fleet.SiteConfig{
		{Name: "conflict", Dir: conflictDir},
		{Name: "ok", Dir: okDir},
	}, opts, fleet.UpgradeOptions{})
	if len(rep.Sites) != 2 {
		t.Fatalf("sites = %d", len(rep.Sites))
	}
	cRes, oRes := rep.Sites[0], rep.Sites[1]
	if cRes.Status != fleet.SiteStatusConflict || cRes.Deployed || cRes.Conflicts == 0 || cRes.Error == "" {
		t.Errorf("conflict result = %+v", cRes)
	}
	if oRes.Status != fleet.SiteStatusUpgraded || !oRes.Deployed {
		t.Errorf("ok result = %+v", oRes)
	}
	if !rep.Failed() {
		t.Error("conflict report should be failed")
	}
	// Conflict site kept local content and wrote sidecar; manifest advanced.
	if !strings.Contains(string(readFile(t, conflictDir, "deploy/Caddyfile")), "# local caddy edit") {
		t.Error("local Caddyfile edit lost")
	}
	if !strings.Contains(string(readFile(t, conflictDir, "deploy/Caddyfile.ploykit-new")), "# v2 caddy edit") {
		t.Error("Caddyfile.ploykit-new missing v2 content")
	}
	cm, err := sitegen.ReadManifest(conflictDir)
	if err != nil {
		t.Fatal(err)
	}
	if cm.Version != "2.0.0" {
		t.Errorf("conflict manifest version = %q", cm.Version)
	}
	// Only the clean site was deployed.
	if len(calls) != 1 || calls[0].dir != okDir {
		t.Errorf("deploy calls = %+v, want only %s", calls, okDir)
	}
	outStr := out.String()
	if !strings.Contains(outStr, "deploy skipped") ||
		!strings.Contains(outStr, "fleet upgrade summary: 2 site(s): 1 upgraded (1 deployed), 0 up to date, 1 conflict(s), 0 error(s), 0 deploy failure(s)") {
		t.Errorf("conflict apply output:\n%s", outStr)
	}
}

func TestFleetUpgradeNoDeployAndCustomDeployCmd(t *testing.T) {
	v1, v2 := buildV1V2Templates(t)
	opts := fixtureOptions(v1, v2)
	var out, errOut bytes.Buffer
	opts.Stdout, opts.Stderr = &out, &errOut
	opts.RunCmd = func(ctx context.Context, dir, name string, args ...string) error {
		t.Fatal("deploy must not run with --no-deploy")
		return nil
	}
	noDeployDir := filepath.Join(t.TempDir(), "nodeploy")
	newFixtureSite(t, noDeployDir, v1, "1.0.0")
	rep := fleet.Upgrade(context.Background(), []fleet.SiteConfig{{Name: "nd", Dir: noDeployDir}}, opts,
		fleet.UpgradeOptions{NoDeploy: true})
	if rep.Sites[0].Status != fleet.SiteStatusUpgraded || rep.Sites[0].Deployed || rep.Failed() {
		t.Errorf("no-deploy result = %+v", rep.Sites[0])
	}
	if !strings.Contains(out.String(), "deploy skipped (--no-deploy)") {
		t.Errorf("no-deploy output:\n%s", out.String())
	}
	m, err := sitegen.ReadManifest(noDeployDir)
	if err != nil || m.Version != "2.0.0" {
		t.Errorf("no-deploy manifest: %+v err=%v", m, err)
	}

	// Custom deploy_cmd runs through sh -c in the site directory.
	customDir := filepath.Join(t.TempDir(), "custom")
	newFixtureSite(t, customDir, v1, "1.0.0")
	out.Reset()
	var calls []cmdCall
	opts.RunCmd = func(ctx context.Context, dir, name string, args ...string) error {
		calls = append(calls, cmdCall{dir: dir, name: name, args: append([]string(nil), args...)})
		return nil
	}
	rep2 := fleet.Upgrade(context.Background(), []fleet.SiteConfig{
		{Name: "custom", Dir: customDir, DeployCmd: "make deploy"},
	}, opts, fleet.UpgradeOptions{})
	if rep2.Sites[0].Status != fleet.SiteStatusUpgraded || !rep2.Sites[0].Deployed {
		t.Errorf("custom deploy result = %+v", rep2.Sites[0])
	}
	if len(calls) != 1 || calls[0].dir != customDir || calls[0].name != "sh" ||
		!reflect.DeepEqual(calls[0].args, []string{"-c", "make deploy"}) {
		t.Errorf("custom deploy call = %+v", calls)
	}
	if !strings.Contains(out.String(), `deploying: sh -c "make deploy"`) {
		t.Errorf("custom deploy output:\n%s", out.String())
	}
}

func TestFleetUpgradeDeployFailureContinues(t *testing.T) {
	v1, v2 := buildV1V2Templates(t)
	dir1 := filepath.Join(t.TempDir(), "first")
	newFixtureSite(t, dir1, v1, "1.0.0")
	dir2 := filepath.Join(t.TempDir(), "second")
	newFixtureSite(t, dir2, v1, "1.0.0")

	opts := fixtureOptions(v1, v2)
	var out, errOut bytes.Buffer
	opts.Stdout, opts.Stderr = &out, &errOut
	var calls []cmdCall
	opts.RunCmd = func(ctx context.Context, dir, name string, args ...string) error {
		calls = append(calls, cmdCall{dir: dir, name: name, args: append([]string(nil), args...)})
		if dir == dir1 {
			return errors.New("boom")
		}
		return nil
	}
	rep := fleet.Upgrade(context.Background(), []fleet.SiteConfig{
		{Name: "first", Dir: dir1},
		{Name: "second", Dir: dir2},
	}, opts, fleet.UpgradeOptions{})
	if rep.Sites[0].Status != fleet.SiteStatusDeployFailed || rep.Sites[0].Deployed ||
		!strings.Contains(rep.Sites[0].Error, "boom") {
		t.Errorf("first result = %+v", rep.Sites[0])
	}
	if rep.Sites[1].Status != fleet.SiteStatusUpgraded || !rep.Sites[1].Deployed {
		t.Errorf("second result = %+v", rep.Sites[1])
	}
	if len(calls) != 2 {
		t.Errorf("deploy calls = %d, want 2", len(calls))
	}
	if !rep.Failed() || rep.HasErrors() {
		t.Errorf("report flags: failed=%v errors=%v", rep.Failed(), rep.HasErrors())
	}
	// Both sites were upgraded before deploy.
	for _, dir := range []string{dir1, dir2} {
		m, err := sitegen.ReadManifest(dir)
		if err != nil || m.Version != "2.0.0" {
			t.Errorf("%s manifest: %+v err=%v", dir, m, err)
		}
	}
	if !strings.Contains(errOut.String(), "deploy failed") ||
		!strings.Contains(out.String(), "fleet upgrade summary: 2 site(s): 1 upgraded (1 deployed), 0 up to date, 0 conflict(s), 0 error(s), 1 deploy failure(s)") {
		t.Errorf("output:\n%s\nerr:\n%s", out.String(), errOut.String())
	}
}

func TestFleetUpgradeRequiresDir(t *testing.T) {
	v1, v2 := buildV1V2Templates(t)
	opts := fixtureOptions(v1, v2)
	var out, errOut bytes.Buffer
	opts.Stdout, opts.Stderr = &out, &errOut
	rep := fleet.Upgrade(context.Background(), []fleet.SiteConfig{
		{Name: "urlonly", URL: "https://example.com"},
	}, opts, fleet.UpgradeOptions{})
	if len(rep.Sites) != 1 {
		t.Fatalf("sites = %d", len(rep.Sites))
	}
	st := rep.Sites[0]
	if st.Status != fleet.SiteStatusError || !strings.Contains(st.Error, "no dir") {
		t.Errorf("result = %+v", st)
	}
	if !rep.HasErrors() || !rep.Failed() {
		t.Errorf("flags: errors=%v failed=%v", rep.HasErrors(), rep.Failed())
	}
	if !strings.Contains(errOut.String(), "no dir") {
		t.Errorf("stderr = %q", errOut.String())
	}
	if !strings.Contains(out.String(), "1 error(s)") {
		t.Errorf("stdout = %q", out.String())
	}
}
