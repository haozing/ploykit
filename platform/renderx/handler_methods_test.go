package renderx

import (
	"encoding/json"
	"net/http"
	"testing"
)

// The MethodPolicy seam (HandlerDeps.Methods). Mounted as the "/" catch-all,
// the handler receives every request no registered route claimed; the
// historical answer to an unmatched write was the SPA shell with 200 — a
// client that checks only the status reads a successful write (zhanoo.com
// walkthrough, 2026-12-13: PATCH on an auth URL came back 200 text/html).
func TestHandlerMethodsPolicy(t *testing.T) {
	newHandler := func(methods MethodPolicy) (http.Handler, *spaStub) {
		spa := &spaStub{}
		h := Handler(HandlerDeps{
			SPA:   spa,
			Cache: newMemOnlyCache(t, "b1", 16, 0),
			Renderer: newStubRenderer(handlerTestRoutes(), func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
				return "<main>x</main>", titleSink("x"), nil
			}),
			Routes:   handlerTestRoutes(),
			BuildID:  "b1",
			Registry: newHandlerTestReg(),
			Methods:  methods,
		})
		return h, spa
	}

	t.Run("zero value keeps delegating non-GET/HEAD to the SPA handler", func(t *testing.T) {
		h, spa := newHandler("")
		resp := do(t, h, http.MethodPatch, "/auth/me")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("default policy status = %d, want 200 (historical behavior)", resp.StatusCode)
		}
		if got := body(t, resp); got != "SPA-FALLBACK" {
			t.Errorf("default policy body = %q, want the SPA handler's output", got)
		}
		if n := spa.hits.Load(); n != 1 {
			t.Errorf("SPA handler hits = %d, want 1", n)
		}
	})

	t.Run("MethodsNotAllowed: 405 with Allow, and the SPA handler never runs", func(t *testing.T) {
		h, spa := newHandler(MethodsNotAllowed)
		for _, method := range []string{
			http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions,
		} {
			resp := do(t, h, method, "/pricing")
			if resp.StatusCode != http.StatusMethodNotAllowed {
				t.Errorf("%s /pricing status = %d, want 405", method, resp.StatusCode)
			}
			if allow := resp.Header.Get("Allow"); allow != "GET, HEAD" {
				t.Errorf("%s: Allow = %q, want %q", method, allow, "GET, HEAD")
			}
			if tier := resp.Header.Get(HeaderTier); tier != TierError {
				t.Errorf("%s: tier = %q, want %q", method, tier, TierError)
			}
			if got := body(t, resp); got == "SPA-FALLBACK" {
				t.Errorf("%s: response carried the SPA shell", method)
			}
		}
		if n := spa.hits.Load(); n != 0 {
			t.Errorf("SPA handler hits = %d, want 0: the policy answers before delegation", n)
		}
	})

	t.Run("MethodsNotAllowed leaves GET/HEAD and real assets untouched", func(t *testing.T) {
		h := Handler(HandlerDeps{
			SPA:   &fileServingSPA{},
			Cache: newMemOnlyCache(t, "b1", 16, 0),
			Renderer: newStubRenderer(handlerTestRoutes(), func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
				return "<main>x</main>", titleSink("x"), nil
			}),
			Routes:      handlerTestRoutes(),
			BuildID:     "b1",
			Registry:    newHandlerTestReg(),
			UnknownPath: UnknownPathNotFound,
			Methods:     MethodsNotAllowed,
		})
		if resp := get(t, h, "/assets/app.js"); resp.StatusCode != http.StatusOK {
			t.Errorf("GET real asset status = %d, want 200", resp.StatusCode)
		} else {
			resp.Body.Close()
		}
		if resp := do(t, h, http.MethodHead, "/assets/app.js"); resp.StatusCode != http.StatusOK {
			t.Errorf("HEAD real asset status = %d, want 200", resp.StatusCode)
		} else {
			resp.Body.Close()
		}
		if resp := get(t, h, "/app/dashboard"); resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET unknown path status = %d, want the UnknownPath policy's 404", resp.StatusCode)
		} else {
			resp.Body.Close()
		}
	})

	t.Run("an unknown policy value panics at construction", func(t *testing.T) {
		panicked := false
		func() {
			defer func() {
				if recover() != nil {
					panicked = true
				}
			}()
			Handler(HandlerDeps{
				SPA:   &spaStub{},
				Cache: newMemOnlyCache(t, "b1", 16, 0),
				Renderer: newStubRenderer(handlerTestRoutes(), func(int, string, string, json.RawMessage) (string, *DirectiveSink, error) {
					return "<main>x</main>", titleSink("x"), nil
				}),
				Routes:   handlerTestRoutes(),
				BuildID:  "b1",
				Registry: newHandlerTestReg(),
				Methods:  MethodPolicy("bogus"),
			})
		}()
		if !panicked {
			t.Fatal("a malformed Methods value must fail loudly at construction, not fall back silently")
		}
	})
}
