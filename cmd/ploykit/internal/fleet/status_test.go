package fleet_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/haozing/ploykit/cmd/ploykit/internal/fleet"
	"github.com/haozing/ploykit/cmd/ploykit/internal/sitegen"
)

func TestStatusReport(t *testing.T) {
	v1, v2 := buildV1V2Templates(t)
	opts := fixtureOptions(v1, v2)
	goodSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz", "/readyz":
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer goodSrv.Close()
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/readyz":
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer badSrv.Close()

	goodDir := filepath.Join(t.TempDir(), "good")
	newFixtureSite(t, goodDir, v2, "2.0.0")
	outdatedDir := filepath.Join(t.TempDir(), "outdated")
	newFixtureSite(t, outdatedDir, v1, "1.0.0")
	conflictDir := filepath.Join(t.TempDir(), "conflict")
	newFixtureSite(t, conflictDir, v1, "1.0.0")
	p := filepath.Join(conflictDir, "deploy", "Caddyfile")
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(data, []byte("\n# local caddy edit\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	missingDir := t.TempDir()

	outdatedBefore := snapshotDir(t, outdatedDir)
	conflictBefore := snapshotDir(t, conflictDir)

	cfg := fleet.Config{Sites: []fleet.SiteConfig{
		{Name: "good", Dir: goodDir, URL: goodSrv.URL},
		{Name: "unhealthy", Dir: goodDir, URL: badSrv.URL},
		{Name: "outdated", Dir: outdatedDir},
		{Name: "conflict", Dir: conflictDir, URL: goodSrv.URL},
		{Name: "urlonly", URL: goodSrv.URL},
		{Name: "missingmanifest", Dir: missingDir, URL: goodSrv.URL},
	}}
	rep := fleet.Status(context.Background(), cfg, opts)
	if len(rep.Sites) != len(cfg.Sites) {
		t.Fatalf("sites = %d, want %d", len(rep.Sites), len(cfg.Sites))
	}
	byName := map[string]fleet.SiteStatus{}
	for _, s := range rep.Sites {
		byName[s.Name] = s
	}

	good := byName["good"]
	if !good.Healthy || !good.Health.OK || good.Health.Status != 200 || !good.Readyz.OK ||
		good.TemplateVersion != "2.0.0" || good.TargetVersion != "2.0.0" ||
		good.Outdated || good.Pending || good.Conflicts != 0 || good.Error != "" {
		t.Errorf("good = %+v", good)
	}
	if !strings.HasSuffix(good.Health.URL, "/healthz") || !strings.HasSuffix(good.Readyz.URL, "/readyz") {
		t.Errorf("probe URLs = %q %q", good.Health.URL, good.Readyz.URL)
	}

	bad := byName["unhealthy"]
	if bad.Healthy || bad.Health.OK || bad.Health.Status != 503 || bad.Readyz.Status != 200 {
		t.Errorf("unhealthy = %+v", bad)
	}
	if !strings.Contains(bad.Health.Error, "503") {
		t.Errorf("unhealthy probe error = %q", bad.Health.Error)
	}

	outdated := byName["outdated"]
	if !outdated.Healthy || !outdated.Outdated || !outdated.Pending || outdated.Conflicts != 0 ||
		outdated.TemplateVersion != "1.0.0" || outdated.TargetVersion != "2.0.0" {
		t.Errorf("outdated = %+v", outdated)
	}
	if !outdated.Health.Skipped || !outdated.Readyz.Skipped {
		t.Errorf("outdated probes should be skipped: %+v %+v", outdated.Health, outdated.Readyz)
	}

	conflict := byName["conflict"]
	if conflict.Healthy || !conflict.Pending || conflict.Conflicts != 1 {
		t.Errorf("conflict = %+v (conflicts must report pending and unhealthy)", conflict)
	}

	urlOnly := byName["urlonly"]
	if !urlOnly.Healthy || urlOnly.Dir != "" || urlOnly.TemplateVersion != "" ||
		urlOnly.TargetVersion != "2.0.0" || urlOnly.Pending ||
		urlOnly.Health.Skipped || urlOnly.Health.Status != 200 || urlOnly.Readyz.Status != 200 {
		t.Errorf("urlonly = %+v", urlOnly)
	}

	missing := byName["missingmanifest"]
	if missing.Healthy || missing.Error == "" || !strings.Contains(missing.Error, ".ploykit-template.json") {
		t.Errorf("missingmanifest = %+v", missing)
	}
	if rep.AllHealthy() {
		t.Error("AllHealthy should be false")
	}

	// Status must never write to site directories.
	assertSnapshotsEqual(t, "outdated status", outdatedBefore, snapshotDir(t, outdatedDir))
	assertSnapshotsEqual(t, "conflict status", conflictBefore, snapshotDir(t, conflictDir))

	// JSON shape: required keys are present even when empty.
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	sites, ok := doc["sites"].([]any)
	if !ok || len(sites) != len(cfg.Sites) {
		t.Fatalf("json sites = %#v", doc["sites"])
	}
	first, ok := sites[0].(map[string]any)
	if !ok {
		t.Fatalf("json site = %#v", sites[0])
	}
	for _, key := range []string{
		"name", "dir", "url", "health", "readyz", "template_version",
		"target_version", "pending", "conflicts", "healthy",
	} {
		if _, ok := first[key]; !ok {
			t.Errorf("json site missing key %q: %s", key, raw)
		}
	}
	healthMap, ok := first["health"].(map[string]any)
	if !ok {
		t.Fatalf("json health = %#v", first["health"])
	}
	for _, key := range []string{"ok", "status", "url"} {
		if _, ok := healthMap[key]; !ok {
			t.Errorf("json health missing key %q: %s", key, raw)
		}
	}

	// Human-readable table.
	var buf bytes.Buffer
	fleet.FormatStatus(&buf, rep)
	table := buf.String()
	for _, want := range []string{
		"NAME", "HEALTH", "READYZ", "TEMPLATE", "TARGET", "PENDING", "CONFLICTS", "HEALTHY",
		"good", "ok (200)", "unhealthy", "fail (503)", "outdated", "urlonly", "n/a",
		"missingmanifest", "error", ".ploykit-template.json",
	} {
		if !strings.Contains(table, want) {
			t.Errorf("status table missing %q:\n%s", want, table)
		}
	}
}

func TestStatusProbeConnectionError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	rep := fleet.Status(context.Background(), fleet.Config{Sites: []fleet.SiteConfig{
		{Name: "down", URL: url},
	}}, fleet.Options{CurrentVersion: "0.1.0", ProbeTimeout: 500 * time.Millisecond})
	if len(rep.Sites) != 1 {
		t.Fatalf("sites = %d", len(rep.Sites))
	}
	st := rep.Sites[0]
	if st.Healthy || st.Health.OK || st.Health.Status != 0 || st.Health.Error == "" {
		t.Errorf("down status = %+v", st)
	}
	if st.Readyz.OK || st.Readyz.Error == "" {
		t.Errorf("down readyz = %+v", st.Readyz)
	}
	if rep.AllHealthy() {
		t.Error("AllHealthy should be false")
	}
}

func TestInvalidManifestPathSurfacedInStatusAndUpgrade(t *testing.T) {
	v1, v2 := buildV1V2Templates(t)
	dir := filepath.Join(t.TempDir(), "badmanifest")
	newFixtureSite(t, dir, v1, "1.0.0")
	m, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	m.Files["../outside.txt"] = sitegen.FileRecord{SHA256: strings.Repeat("0", 64), Owner: sitegen.OwnerTemplate}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, sitegen.ManifestFile), append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}

	opts := fixtureOptions(v1, v2)
	var out, errOut bytes.Buffer
	opts.Stdout, opts.Stderr = &out, &errOut

	rep := fleet.Status(context.Background(), fleet.Config{Sites: []fleet.SiteConfig{{Name: "bad", Dir: dir}}}, opts)
	st := rep.Sites[0]
	if st.Healthy || !strings.Contains(st.Error, "../outside.txt") {
		t.Errorf("status = %+v, want error naming offending key", st)
	}

	urep := fleet.Upgrade(context.Background(), []fleet.SiteConfig{{Name: "bad", Dir: dir}}, opts, fleet.UpgradeOptions{Check: true})
	if urep.Sites[0].Status != fleet.SiteStatusError || !strings.Contains(urep.Sites[0].Error, "../outside.txt") || !urep.HasErrors() {
		t.Errorf("upgrade = %+v, want error status naming offending key", urep.Sites[0])
	}
	urepApply := fleet.Upgrade(context.Background(), []fleet.SiteConfig{{Name: "bad", Dir: dir}}, opts, fleet.UpgradeOptions{})
	if urepApply.Sites[0].Status != fleet.SiteStatusError || !strings.Contains(urepApply.Sites[0].Error, "../outside.txt") || !urepApply.Failed() {
		t.Errorf("upgrade apply = %+v, want error status naming offending key", urepApply.Sites[0])
	}
}
