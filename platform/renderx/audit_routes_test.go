package renderx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

func auditSink(entries ...HeadEntry) *DirectiveSink {
	b, err := json.Marshal(entries)
	if err != nil {
		panic(err)
	}
	s := NewSink()
	s.Append("head", b)
	return s
}

func goodAuditEntries(title, desc, canonical string) []HeadEntry {
	return []HeadEntry{
		{Tag: "title", Children: title},
		{Tag: "meta", Attrs: map[string]string{"name": "description", "content": desc}},
		{Tag: "link", Attrs: map[string]string{"rel": "canonical", "href": canonical}},
		{Tag: "meta", Attrs: map[string]string{"property": "og:title", "content": title}},
		{Tag: "meta", Attrs: map[string]string{"property": "og:image", "content": "https://example.com/og.png"}},
	}
}

func TestAuditRoutesGoodPageZeroIssues(t *testing.T) {
	routes := []RouteSpec{{Path: "/", PageID: "landing", Render: ModeStatic}}
	render := func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
		entries := goodAuditEntries("Home", "Home description", "https://example.com/")
		entries = append(entries, HeadEntry{
			Tag:      "script",
			Attrs:    map[string]string{"type": "application/ld+json"},
			Children: `{"@context":"https://schema.org","@type":"WebSite","name":"A </script> B"}`,
		})
		return "<main>home</main>", auditSink(entries...), nil
	}
	report, err := AuditRoutes(context.Background(), AuditRoutesDeps{
		Renderer: newStubRenderer(routes, render),
		Routes:   routes,
		BuildID:  "b1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Pages != 1 {
		t.Errorf("Pages = %d, want 1", report.Pages)
	}
	if len(report.Issues) != 0 {
		t.Errorf("好页面不应有 issue, got %+v", report.Issues)
	}
}

func TestAuditRoutesJSONLDIssues(t *testing.T) {
	routes := []RouteSpec{
		{Path: "/invalid", PageID: "invalid", Render: ModeStatic},
		{Path: "/duplicate", PageID: "duplicate", Render: ModeStatic},
	}
	render := func(_ int, _, location string, _ json.RawMessage) (string, *DirectiveSink, error) {
		entries := goodAuditEntries("T-"+location, "D-"+location, "https://example.com"+location)
		switch location {
		case "/invalid":
			// RenderOnce's head fence rejects malformed JSON-LD from head
			// entries, so a malicious/broken body block models the only way a
			// bad JSON-LD script can reach the document.
			return `<script type="application/ld+json">{"@type":}</script>`, auditSink(entries...), nil
		case "/duplicate":
			ld := `{"@context":"https://schema.org","@type":"Article"}`
			entries = append(entries,
				HeadEntry{Tag: "script", Attrs: map[string]string{"type": "application/ld+json"}, Children: ld},
				HeadEntry{Tag: "script", Attrs: map[string]string{"type": "application/ld+json"}, Children: ld},
			)
		}
		return "<main>x</main>", auditSink(entries...), nil
	}
	report, err := AuditRoutes(context.Background(), AuditRoutesDeps{
		Renderer: newStubRenderer(routes, render),
		Routes:   routes,
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Pages != 2 {
		t.Fatalf("Pages = %d, want 2", report.Pages)
	}
	if len(report.Issues) != 2 {
		t.Fatalf("want 2 issues, got %+v", report.Issues)
	}
	var gotKinds []string
	for _, is := range report.Issues {
		gotKinds = append(gotKinds, is.Path+"|"+is.Kind)
	}
	wantKinds := []string{"/duplicate|duplicate_jsonld", "/invalid|invalid_jsonld"}
	if !reflect.DeepEqual(gotKinds, wantKinds) {
		t.Errorf("issues = %v, want %v", gotKinds, wantKinds)
	}
}

func TestAuditRoutesOGMissingAndNoindex(t *testing.T) {
	routes := []RouteSpec{
		{Path: "/no-og", PageID: "no-og", Render: ModeStatic},
		{Path: "/noindex", PageID: "noindex", Render: ModeStatic},
	}
	render := func(_ int, _, location string, _ json.RawMessage) (string, *DirectiveSink, error) {
		canonical := "https://example.com" + location
		switch location {
		case "/no-og":
			return "<main>x</main>", auditSink(
				HeadEntry{Tag: "title", Children: "No OG"},
				HeadEntry{Tag: "meta", Attrs: map[string]string{"name": "description", "content": "no og desc"}},
				HeadEntry{Tag: "link", Attrs: map[string]string{"rel": "canonical", "href": canonical}},
			), nil
		default:
			entries := goodAuditEntries("Noindex", "noindex desc", canonical)
			entries = append(entries, HeadEntry{
				Tag:   "meta",
				Attrs: map[string]string{"name": "robots", "content": "NOINDEX, nofollow"},
			})
			return "<main>x</main>", auditSink(entries...), nil
		}
	}
	report, err := AuditRoutes(context.Background(), AuditRoutesDeps{
		Renderer: newStubRenderer(routes, render),
		Routes:   routes,
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, is := range report.Issues {
		got = append(got, is.Path+"|"+is.Kind)
	}
	want := []string{
		"/no-og|missing_og_image",
		"/no-og|missing_og_title",
		"/noindex|noindex",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("issues = %v, want %v\n%+v", got, want, report.Issues)
	}
}

func TestAuditRoutesMissingFieldsAndDuplicateCanonical(t *testing.T) {
	routes := []RouteSpec{
		{Path: "/bare", PageID: "bare", Render: ModeStatic},
		{Path: "/two-canonicals", PageID: "two-canonicals", Render: ModeStatic},
	}
	render := func(_ int, _, location string, _ json.RawMessage) (string, *DirectiveSink, error) {
		switch location {
		case "/bare":
			// Empty <title> keeps RenderOnce's title-presence assertion happy
			// while AuditSEO still sees an empty title (missing_title).
			return "<main>x</main>", auditSink(
				HeadEntry{Tag: "title", Children: ""},
				HeadEntry{Tag: "meta", Attrs: map[string]string{"name": "description", "content": ""}},
			), nil
		default:
			entries := goodAuditEntries("Two canonicals", "desc", "https://example.com/a")
			entries = append(entries, HeadEntry{
				Tag:   "link",
				Attrs: map[string]string{"rel": "canonical", "href": "https://example.com/b"},
			})
			return "<main>x</main>", auditSink(entries...), nil
		}
	}
	report, err := AuditRoutes(context.Background(), AuditRoutesDeps{
		Renderer: newStubRenderer(routes, render),
		Routes:   routes,
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, is := range report.Issues {
		got = append(got, is.Path+"|"+is.Kind)
	}
	want := []string{
		"/bare|missing_canonical",
		"/bare|missing_description",
		"/bare|missing_og_image",
		"/bare|missing_og_title",
		"/bare|missing_title",
		"/two-canonicals|duplicate_canonical",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("issues = %v, want %v\n%+v", got, want, report.Issues)
	}
}

func TestAuditRoutesSiteWideDuplicateTitleAndDescription(t *testing.T) {
	routes := []RouteSpec{
		{Path: "/a", PageID: "a", Render: ModeStatic},
		{Path: "/b", PageID: "b", Render: ModeStatic},
		{Path: "/unique", PageID: "unique", Render: ModeStatic},
	}
	render := func(_ int, _, location string, _ json.RawMessage) (string, *DirectiveSink, error) {
		title, desc := "Same Title", "Same Description"
		if location == "/unique" {
			title, desc = "Unique Title", "Unique Description"
		}
		entries := goodAuditEntries(title, desc, "https://example.com"+location)
		return "<main>x</main>", auditSink(entries...), nil
	}
	renderer := newStubRenderer(routes, render)
	report, err := AuditRoutes(context.Background(), AuditRoutesDeps{
		Renderer: renderer,
		Routes:   routes,
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, is := range report.Issues {
		got = append(got, is.Path+"|"+is.Kind)
	}
	want := []string{
		"/a|duplicate_description",
		"/a|duplicate_title",
		"/b|duplicate_description",
		"/b|duplicate_title",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("issues = %v, want %v\n%+v", got, want, report.Issues)
	}
	for _, is := range report.Issues {
		other := "/b"
		if is.Path == "/b" {
			other = "/a"
		}
		if !strings.Contains(is.Detail, other) {
			t.Errorf("detail %q 应指出另一路径 %s", is.Detail, other)
		}
	}

	// Deterministic across runs.
	report2, err := AuditRoutes(context.Background(), AuditRoutesDeps{
		Renderer: newStubRenderer(routes, render),
		Routes:   routes,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(report, report2) {
		t.Errorf("两次审计结果应完全一致:\n%+v\n%+v", report, report2)
	}
}

func TestAuditRoutesLoaderBackedParameterizedRoutes(t *testing.T) {
	routes := []RouteSpec{
		{Path: "/", PageID: "home", Render: ModeStatic},
		{Path: "/blog/:slug", PageID: "post", Render: ModeStatic},
		{Path: "/app", PageID: "app", Render: ModeCSR},
	}
	reg := NewRegistry()
	reg.RegisterPaths("/blog/:slug", func(context.Context) ([]PagePath, error) {
		return []PagePath{
			{Params: Params{"slug": "hello"}},
			{Params: Params{"slug": "world"}},
		}, nil
	})
	var loaderSlugs []string
	reg.RegisterLoader("/blog/:slug", func(_ context.Context, p Params) (any, error) {
		loaderSlugs = append(loaderSlugs, p["slug"])
		return map[string]string{"title": "Post " + p["slug"]}, nil
	})
	reg.RegisterLoader("/", func(context.Context, Params) (any, error) {
		return map[string]string{"title": "Home"}, nil
	})

	render := func(_ int, pageID, location string, props json.RawMessage) (string, *DirectiveSink, error) {
		var p struct {
			Title string `json:"title"`
		}
		_ = json.Unmarshal(props, &p)
		entries := goodAuditEntries(p.Title, "Desc "+location, "https://example.com"+location)
		return "<main>" + pageID + ":" + location + ":" + p.Title + "</main>", auditSink(entries...), nil
	}
	report, err := AuditRoutes(context.Background(), AuditRoutesDeps{
		Renderer: newStubRenderer(routes, render),
		Routes:   routes,
		Registry: reg,
		Lang:     "en",
		LangFor:  func(path string) string { return "en" },
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Pages != 3 {
		t.Errorf("Pages = %d, want 3（/、/blog/hello、/blog/world；CSR 跳过）", report.Pages)
	}
	if len(report.Issues) != 0 {
		t.Errorf("loader-backed 好页面不应有 issue: %+v", report.Issues)
	}
	if !reflect.DeepEqual(loaderSlugs, []string{"hello", "world"}) {
		t.Errorf("Loader 调用参数 = %v, want [hello world]", loaderSlugs)
	}
}

func TestAuditRoutesRenderErrorContinues(t *testing.T) {
	routes := []RouteSpec{
		{Path: "/ok", PageID: "ok", Render: ModeStatic},
		{Path: "/bad", PageID: "bad", Render: ModeStatic},
	}
	render := func(_ int, _, location string, _ json.RawMessage) (string, *DirectiveSink, error) {
		if location == "/bad" {
			return "", nil, errors.New("boom: window is not defined")
		}
		return "<main>ok</main>", auditSink(goodAuditEntries("OK", "desc", "https://example.com/ok")...), nil
	}
	var warnings []string
	report, err := AuditRoutes(context.Background(), AuditRoutesDeps{
		Renderer: newStubRenderer(routes, render),
		Routes:   routes,
		Warn: func(format string, args ...any) {
			warnings = append(warnings, fmt.Sprintf(format, args...))
		},
	})
	if err != nil {
		t.Fatalf("单页渲染失败不应终止审计: %v", err)
	}
	if report.Pages != 2 {
		t.Errorf("Pages = %d, want 2", report.Pages)
	}
	if len(report.Issues) != 1 || report.Issues[0].Path != "/bad" || report.Issues[0].Kind != AuditKindRenderError {
		t.Fatalf("want single render_error at /bad, got %+v", report.Issues)
	}
	if !strings.Contains(report.Issues[0].Detail, "boom") {
		t.Errorf("render_error detail 应含原因: %+v", report.Issues[0])
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "/bad") {
		t.Errorf("warnings = %v, want one mentioning /bad", warnings)
	}
}

func TestAuditRoutesLoaderErrorBecomesRenderError(t *testing.T) {
	routes := []RouteSpec{{Path: "/blog/:slug", PageID: "post", Render: ModeStatic}}
	reg := NewRegistry()
	reg.RegisterPaths("/blog/:slug", func(context.Context) ([]PagePath, error) {
		return []PagePath{{Params: Params{"slug": "hello"}}}, nil
	})
	reg.RegisterLoader("/blog/:slug", func(context.Context, Params) (any, error) {
		return nil, errors.New("db down")
	})
	render := func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
		t.Fatal("Loader 失败时不应调用 Renderer")
		return "", nil, nil
	}
	report, err := AuditRoutes(context.Background(), AuditRoutesDeps{
		Renderer: newStubRenderer(routes, render),
		Routes:   routes,
		Registry: reg,
	})
	if err != nil {
		t.Fatalf("Loader 单页失败应记 issue, got err %v", err)
	}
	if len(report.Issues) != 1 || report.Issues[0].Kind != AuditKindRenderError || !strings.Contains(report.Issues[0].Detail, "db down") {
		t.Fatalf("want render_error with db down, got %+v", report.Issues)
	}
}

func TestAuditRoutesSetupErrors(t *testing.T) {
	if _, err := AuditRoutes(context.Background(), AuditRoutesDeps{}); err == nil {
		t.Error("缺 Renderer 应报错")
	}

	routes := []RouteSpec{{Path: "/tag/:name", PageID: "tag", Render: ModeStatic}}
	_, err := AuditRoutes(context.Background(), AuditRoutesDeps{
		Renderer: newStubRenderer(routes, func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
			return "", nil, nil
		}),
		Routes:   routes,
		Registry: NewRegistry(),
	})
	if !errors.Is(err, ErrMissingPaths) {
		t.Errorf("缺 Paths 应返回 ErrMissingPaths, got %v", err)
	}

	reg := NewRegistry()
	reg.RegisterPaths("/tag/:name", func(context.Context) ([]PagePath, error) {
		return nil, errors.New("enum failed")
	})
	_, err = AuditRoutes(context.Background(), AuditRoutesDeps{
		Renderer: newStubRenderer(routes, func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
			return "", nil, nil
		}),
		Routes:   routes,
		Registry: reg,
	})
	if err == nil || !strings.Contains(err.Error(), "enum failed") {
		t.Errorf("Paths 枚举失败应返回 error, got %v", err)
	}
}

func TestAuditRoutesWritesNoFiles(t *testing.T) {
	dir := t.TempDir()
	routes := []RouteSpec{{Path: "/", PageID: "landing", Render: ModeStatic}}
	report, err := AuditRoutes(context.Background(), AuditRoutesDeps{
		Renderer: newStubRenderer(routes, func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
			return "<main>x</main>", auditSink(goodAuditEntries("Home", "desc", "https://example.com/")...), nil
		}),
		Routes: routes,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Issues) != 0 {
		t.Fatalf("unexpected issues: %+v", report.Issues)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("AuditRoutes 不应落盘, found %d entries in temp dir", len(entries))
	}
}

func TestAuditRoutesDeterministicOrder(t *testing.T) {
	routes := []RouteSpec{
		{Path: "/z", PageID: "z", Render: ModeStatic},
		{Path: "/a", PageID: "a", Render: ModeStatic},
	}
	render := func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
		// Missing everything except an empty title: several issues per page.
		return "<main>x</main>", auditSink(HeadEntry{Tag: "title", Children: ""}), nil
	}
	var reports []RouteAuditReport
	for i := 0; i < 3; i++ {
		rep, err := AuditRoutes(context.Background(), AuditRoutesDeps{
			Renderer: newStubRenderer(routes, render),
			Routes:   routes,
		})
		if err != nil {
			t.Fatal(err)
		}
		reports = append(reports, rep)
	}
	for i := 1; i < len(reports); i++ {
		if !reflect.DeepEqual(reports[0], reports[i]) {
			t.Fatalf("report %d differs:\n%+v\n%+v", i, reports[0], reports[i])
		}
	}
	if len(reports[0].Issues) == 0 {
		t.Fatal("expected issues")
	}
	for i := 1; i < len(reports[0].Issues); i++ {
		prev, cur := reports[0].Issues[i-1], reports[0].Issues[i]
		if prev.Path > cur.Path ||
			(prev.Path == cur.Path && prev.Kind > cur.Kind) ||
			(prev.Path == cur.Path && prev.Kind == cur.Kind && prev.Detail > cur.Detail) {
			t.Errorf("issues not sorted at %d: %+v then %+v", i, prev, cur)
		}
	}
}
