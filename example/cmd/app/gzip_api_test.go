package main

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/webx"
)

// The reference chain compresses /api/ responses (main: `apiGzip :=
// pathGate(webx.Gzip, "/api/")`). webx.Gzip's own contract covers "everything
// dynamic (renderx HTML, API JSON)", but for a long while only the render
// handler sat inside it — a product copied from the reference served every
// list page uncompressed (zhanoo.com walkthrough, 2026-12-13). This pins the
// gate: /api/ is compressed for clients that accept it, and the long-lived
// transports outside it (/ws, /mcp) never see a compressor.
func TestAPIResponsesGoThroughGzip(t *testing.T) {
	// JSON with the repetition real list payloads have, so the test can
	// observe an actual size reduction rather than only a header.
	payload := `{"items":[` + strings.Repeat(`"repeated-row",`, 200) + `"end"]}`
	h := pathGate(webx.Gzip, "/api/")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, payload)
	}))

	get := func(path, acceptEncoding string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if acceptEncoding != "" {
			r.Header.Set("Accept-Encoding", acceptEncoding)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	t.Run("gzip client on /api/: compressed, decodes to the same JSON, Vary set", func(t *testing.T) {
		w := get("/api/tasks", "gzip")
		if enc := w.Header().Get("Content-Encoding"); enc != "gzip" {
			t.Fatalf("Content-Encoding = %q, want gzip", enc)
		}
		if vary := w.Header().Get("Vary"); !strings.Contains(vary, "Accept-Encoding") {
			t.Errorf("Vary = %q, must carry Accept-Encoding so a shared cache keeps the variants apart", vary)
		}
		if cl := w.Header().Get("Content-Length"); cl != "" {
			t.Errorf("identity Content-Length %q survived compression and now describes the wrong body", cl)
		}
		zr, err := gzip.NewReader(w.Body)
		if err != nil {
			t.Fatalf("body is not a gzip stream: %v", err)
		}
		body, err := io.ReadAll(zr)
		if err != nil {
			t.Fatalf("gzip stream truncated: %v", err)
		}
		if string(body) != payload {
			t.Errorf("decompressed body differs from the handler's output")
		}
		if w.Body.Len() >= len(payload) {
			t.Errorf("compressed body is %d bytes, identity is %d — no reduction", w.Body.Len(), len(payload))
		}
	})

	t.Run("client without gzip gets the identity body, still stamped with Vary", func(t *testing.T) {
		w := get("/api/tasks", "")
		if enc := w.Header().Get("Content-Encoding"); enc != "" {
			t.Errorf("Content-Encoding = %q, want none", enc)
		}
		if w.Body.String() != payload {
			t.Errorf("identity body differs from the handler's output")
		}
		if vary := w.Header().Get("Vary"); !strings.Contains(vary, "Accept-Encoding") {
			t.Errorf("Vary = %q, the same URL is served compressed to other clients", vary)
		}
	})

	t.Run("outside /api/ nothing is compressed: /ws and /mcp keep a clean writer", func(t *testing.T) {
		for _, path := range []string{"/ws", "/mcp", "/auth/login", "/"} {
			w := get(path, "gzip")
			if enc := w.Header().Get("Content-Encoding"); enc != "" {
				t.Errorf("%s: Content-Encoding = %q, a streaming transport must not sit behind the compressor", path, enc)
			}
			if w.Body.String() != payload {
				t.Errorf("%s: body altered outside the gate", path)
			}
		}
	})

	t.Run("Range requests on /api/ bypass the compressor", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodGet, "/api/video/renders/x.mp4", nil)
		r.Header.Set("Accept-Encoding", "gzip")
		r.Header.Set("Range", "bytes=0-3")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if enc := w.Header().Get("Content-Encoding"); enc != "" {
			t.Errorf("Content-Encoding = %q: a ranged read must address identity-body offsets", enc)
		}
	})
}
