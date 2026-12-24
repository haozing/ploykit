package renderx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func propsTestHandler(loaders map[string]LoaderFn, warn *[]string) http.Handler {
	reg := NewRegistry()
	for pattern, fn := range loaders {
		reg.RegisterLoader(pattern, fn)
	}
	var warnFn func(string, ...any)
	if warn != nil {
		warnFn = func(format string, args ...any) {
			*warn = append(*warn, fmt.Sprintf(format, args...))
		}
	}
	return PropsHandler(PropsHandlerDeps{
		Routes: []RouteSpec{
			{Path: "/templates/:id", PageID: "template-landing-page", Render: ModeStatic},
			{Path: "/about", PageID: "about-page", Render: ModeStatic},
			{Path: "/editor", PageID: "editor-page", Render: ModeCSR},
		},
		Registry: reg,
		Warn:     warnFn,
	})
}

func doProps(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestPropsHandlerReturnsLoaderProps(t *testing.T) {
	h := propsTestHandler(map[string]LoaderFn{
		"/templates/:id": func(_ context.Context, p Params) (any, error) {
			return map[string]any{"template": map[string]any{"id": p["id"]}}, nil
		},
	}, nil)

	rec := doProps(t, h, http.MethodGet, "/__renderx/props?path=%2Ftemplates%2Froom_shell_A")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	var body propsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是合法 JSON: %v (%q)", err, rec.Body.String())
	}
	if body.PageID != "template-landing-page" {
		t.Fatalf("pageId = %q, want template-landing-page", body.PageID)
	}
	if !strings.Contains(string(body.Props), "room_shell_A") {
		t.Fatalf("props 未携带 loader 数据: %s", body.Props)
	}
}

func TestPropsHandlerNoContentForLoaderlessStaticPage(t *testing.T) {
	h := propsTestHandler(nil, nil)
	rec := doProps(t, h, http.MethodGet, "/__renderx/props?path=%2Fabout")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (loader-less static page)", rec.Code)
	}
}

func TestPropsHandlerNoContentForUnknownOrCSRPath(t *testing.T) {
	h := propsTestHandler(nil, nil)
	for _, target := range []string{
		"/__renderx/props?path=%2Fnope",   // 未匹配任何路由
		"/__renderx/props?path=%2Feditor", // CSR 路由不在 static 投影里
	} {
		rec := doProps(t, h, http.MethodGet, target)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("%s: status = %d, want 204", target, rec.Code)
		}
	}
}

func TestPropsHandlerRejectsBadRequests(t *testing.T) {
	h := propsTestHandler(nil, nil)
	if rec := doProps(t, h, http.MethodGet, "/__renderx/props"); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing path: status = %d, want 400", rec.Code)
	}
	if rec := doProps(t, h, http.MethodGet, "/__renderx/props?path=relative"); rec.Code != http.StatusBadRequest {
		t.Fatalf("relative path: status = %d, want 400", rec.Code)
	}
	rec := doProps(t, h, http.MethodPost, "/__renderx/props?path=%2Fabout")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: status = %d, want 405", rec.Code)
	}
	if got := rec.Header().Get("Allow"); got != http.MethodGet {
		t.Fatalf("Allow = %q, want GET", got)
	}
}

func TestPropsHandlerMapsLoaderErrors(t *testing.T) {
	notFound := propsTestHandler(map[string]LoaderFn{
		"/templates/:id": func(context.Context, Params) (any, error) {
			return nil, fmt.Errorf("post %q: %w", "x", ErrPageNotFound)
		},
	}, nil)
	if rec := doProps(t, notFound, http.MethodGet, "/__renderx/props?path=%2Ftemplates%2Fgone"); rec.Code != http.StatusNotFound {
		t.Fatalf("ErrPageNotFound: status = %d, want 404", rec.Code)
	}

	var warns []string
	broken := propsTestHandler(map[string]LoaderFn{
		"/templates/:id": func(context.Context, Params) (any, error) {
			return nil, errors.New("db down")
		},
	}, &warns)
	rec := doProps(t, broken, http.MethodGet, "/__renderx/props?path=%2Ftemplates%2Fx")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("loader error: status = %d, want 500", rec.Code)
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "db down") {
		t.Fatalf("Warn 未携带 loader 错误: %v", warns)
	}
}
