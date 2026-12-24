package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/renderx"
)

func TestAuditSEOFiles(t *testing.T) {
	dir := t.TempDir()
	pages := map[string]string{
		"index.html":        `<html><head><title>首页</title><meta name="description" content="d"><link rel="canonical" href="/"></head><body></body></html>`,
		"blog/no-meta.html": `<html><head><title>只有标题</title></head><body></body></html>`,
		"about.html":        `<html><head><meta charset="utf-8"></head><body></body></html>`,
		"dup.html":          `<html><head><title>双份</title><meta name="description" content="d"><link rel="canonical" href="/a"><link rel="canonical" href="/b"></head><body></body></html>`,
	}
	manifest := renderx.PrerenderManifest{}
	for file, html := range pages {
		full := filepath.Join(dir, filepath.FromSlash(file))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(html), 0o644))
		manifest.Pages = append(manifest.Pages, renderx.PrerenderManifestEntry{Path: "/" + file, File: file})
	}

	rep, err := auditSEOFiles(dir, manifest)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"/about.html"}, rep.missingTitle)
	assert.ElementsMatch(t, []string{"/blog/no-meta.html", "/about.html"}, rep.missingDesc)
	assert.ElementsMatch(t, []string{"/blog/no-meta.html", "/about.html"}, rep.missingCanonical)
	assert.ElementsMatch(t, []string{"/dup.html"}, rep.duplicateCanonical)
}

func TestAuditSEOFilesMissingArtifact(t *testing.T) {
	_, err := auditSEOFiles(t.TempDir(), renderx.PrerenderManifest{
		Pages: []renderx.PrerenderManifestEntry{{Path: "/x", File: "x.html"}},
	})
	assert.Error(t, err, "产物缺失应报错（manifest 与磁盘不一致）")
}

func slogDiscard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestPrerenderBaseURL(t *testing.T) {
	log := slogDiscard()
	cases := []struct {
		in   string
		want string
		note string
	}{
		{"", "", "未设置 = no-op"},
		{"   ", "", "空白 = no-op"},
		{"https://example.test", "https://example.test", "正例"},
		{"https://example.test/", "https://example.test", "尾斜杠剥除"},
		{" http://127.0.0.1:8030 ", "http://127.0.0.1:8030", "trim + 端口"},
		{"example.test", "", "漏 scheme = no-op（带告警）"},
		{"/foo", "", "相对路径 = no-op"},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, PrerenderBaseURL(c.in, log), c.note)
	}
}

func TestRouteAuditErrorPolicy(t *testing.T) {
	issue := func(kind string) renderx.RouteAuditIssue {
		return renderx.RouteAuditIssue{Path: "/blog/post", Kind: kind, Detail: "detail"}
	}
	report := func(issues ...renderx.RouteAuditIssue) renderx.RouteAuditReport {
		return renderx.RouteAuditReport{Pages: 1, Issues: issues}
	}
	cases := []struct {
		name      string
		report    renderx.RouteAuditReport
		strict    bool
		wantFail  bool
		wantParts []string
		noParts   []string
	}{
		{
			name:   "clean report passes non-strict",
			report: report(),
		},
		{
			name:   "clean report passes strict",
			report: report(),
			strict: true,
		},
		{
			name:      "missing_title fails even non-strict",
			report:    report(issue(renderx.AuditKindMissingTitle)),
			wantFail:  true,
			wantParts: []string{"missing_title=1", "/blog/post[missing_title]"},
		},
		{
			name:   "missing_description warns non-strict",
			report: report(issue(renderx.AuditKindMissingDescription)),
		},
		{
			name:      "missing_description fails strict",
			report:    report(issue(renderx.AuditKindMissingDescription)),
			strict:    true,
			wantFail:  true,
			wantParts: []string{"missing_description=1", "/blog/post[missing_description]"},
		},
		{
			name:   "noindex never fails strict",
			report: report(issue(renderx.AuditKindNoindex)),
			strict: true,
		},
		{
			name:      "strict fails other issue while ignoring noindex",
			report:    report(issue(renderx.AuditKindNoindex), issue(renderx.AuditKindMissingCanonical)),
			strict:    true,
			wantFail:  true,
			wantParts: []string{"missing_canonical=1", "/blog/post[missing_canonical]"},
			noParts:   []string{"noindex"},
		},
		{
			name:      "invalid_jsonld fails strict",
			report:    report(issue(renderx.AuditKindInvalidJSONLD)),
			strict:    true,
			wantFail:  true,
			wantParts: []string{"invalid_jsonld=1"},
		},
		{
			name:   "invalid_jsonld warns non-strict",
			report: report(issue(renderx.AuditKindInvalidJSONLD)),
		},
		{
			name:      "duplicate_title fails strict",
			report:    report(issue(renderx.AuditKindDuplicateTitle)),
			strict:    true,
			wantFail:  true,
			wantParts: []string{"duplicate_title=1"},
		},
		{
			name:      "duplicate_jsonld fails strict",
			report:    report(issue(renderx.AuditKindDuplicateJSONLD)),
			strict:    true,
			wantFail:  true,
			wantParts: []string{"duplicate_jsonld=1"},
		},
		{
			name:      "missing_og_image fails strict",
			report:    report(issue(renderx.AuditKindMissingOGImage)),
			strict:    true,
			wantFail:  true,
			wantParts: []string{"missing_og_image=1"},
		},
		{
			name:      "render_error fails strict",
			report:    report(issue(renderx.AuditKindRenderError)),
			strict:    true,
			wantFail:  true,
			wantParts: []string{"render_error=1"},
		},
		{
			name:   "render_error warns non-strict",
			report: report(issue(renderx.AuditKindRenderError)),
		},
		{
			name:      "strict summarizes multiple kinds deterministically",
			report:    report(issue(renderx.AuditKindMissingDescription), issue(renderx.AuditKindMissingCanonical)),
			strict:    true,
			wantFail:  true,
			wantParts: []string{"2 failing issue(s)", "missing_canonical=1, missing_description=1"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := routeAuditError(c.report, c.strict)
			if !c.wantFail {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			for _, part := range c.wantParts {
				assert.Contains(t, err.Error(), part)
			}
			for _, part := range c.noParts {
				assert.NotContains(t, err.Error(), part)
			}
		})
	}
}

func TestRouteAuditErrorExplicitPageCheckLevels(t *testing.T) {
	rep := renderx.RouteAuditReport{Issues: []renderx.RouteAuditIssue{
		{Path: "/pricing", Kind: renderx.AuditKindThinBody, Level: renderx.AuditLevelWarn},
		{Path: "/pricing", Kind: renderx.AuditKindMissingRequiredText, Level: renderx.AuditLevelFail},
	}}
	err := routeAuditError(rep, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing_required_text=1")
	assert.NotContains(t, err.Error(), "thin_body")

	warnOnly := renderx.RouteAuditReport{Issues: []renderx.RouteAuditIssue{
		{Path: "/pricing", Kind: renderx.AuditKindThinBody, Level: renderx.AuditLevelWarn},
	}}
	require.NoError(t, routeAuditError(warnOnly, true), "explicit warn must not fail even under strict SEO")
}

type auditPageRenderer struct {
	routes []renderx.RouteSpec
	head   []renderx.HeadEntry
	html   string
}

func (r auditPageRenderer) Routes(context.Context) ([]renderx.RouteSpec, error) {
	return r.routes, nil
}

func (r auditPageRenderer) Render(context.Context, string, string, json.RawMessage) (renderx.RenderResult, error) {
	b, err := json.Marshal(r.head)
	if err != nil {
		return renderx.RenderResult{}, err
	}
	s := renderx.NewSink()
	s.Append("head", b)
	return renderx.RenderResult{HTML: r.html, Sink: s}, nil
}

func auditTestHead(title, desc, canonical string) []renderx.HeadEntry {
	return []renderx.HeadEntry{
		{Tag: "title", Children: title},
		{Tag: "meta", Attrs: map[string]string{"name": "description", "content": desc}},
		{Tag: "link", Attrs: map[string]string{"rel": "canonical", "href": canonical}},
		{Tag: "meta", Attrs: map[string]string{"property": "og:title", "content": title}},
		{Tag: "meta", Attrs: map[string]string{"property": "og:image", "content": "https://example.com/og.png"}},
	}
}

func TestRunRouteAuditAppliesPolicy(t *testing.T) {
	routes := []renderx.RouteSpec{{Path: "/", PageID: "home", Render: renderx.ModeStatic}}
	reg := renderx.NewRegistry()
	log := slogDiscard()

	good := auditPageRenderer{routes: routes, html: "<main>home</main>",
		head: auditTestHead("Home", "Home description", "https://example.com/")}
	require.NoError(t, runRouteAudit(context.Background(), PrerenderConfig{Lang: "en"}, good, routes, reg, "b1", renderx.ViteAssets{}, log))
	require.NoError(t, runRouteAudit(context.Background(), PrerenderConfig{Lang: "en", StrictSEO: true}, good, routes, reg, "b1", renderx.ViteAssets{}, log))

	noDesc := auditPageRenderer{routes: routes, html: "<main>home</main>",
		head: auditTestHead("Home", "", "https://example.com/")}
	require.NoError(t, runRouteAudit(context.Background(), PrerenderConfig{Lang: "en"}, noDesc, routes, reg, "b1", renderx.ViteAssets{}, log),
		"missing description is a warning without StrictSEO")
	err := runRouteAudit(context.Background(), PrerenderConfig{Lang: "en", StrictSEO: true}, noDesc, routes, reg, "b1", renderx.ViteAssets{}, log)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing_description")

	noTitle := auditPageRenderer{routes: routes, html: "<main>home</main>",
		head: auditTestHead("", "Home description", "https://example.com/")}
	err = runRouteAudit(context.Background(), PrerenderConfig{Lang: "en"}, noTitle, routes, reg, "b1", renderx.ViteAssets{}, log)
	require.Error(t, err, "missing title fails even non-strict")
	assert.Contains(t, err.Error(), "missing_title")

	noindexHead := append(auditTestHead("Home", "Home description", "https://example.com/"),
		renderx.HeadEntry{Tag: "meta", Attrs: map[string]string{"name": "robots", "content": "noindex, follow"}})
	noindex := auditPageRenderer{routes: routes, html: "<main>home</main>", head: noindexHead}
	require.NoError(t, runRouteAudit(context.Background(), PrerenderConfig{Lang: "en", StrictSEO: true}, noindex, routes, reg, "b1", renderx.ViteAssets{}, log),
		"noindex is an intentional marker and must not fail strict mode")
}
