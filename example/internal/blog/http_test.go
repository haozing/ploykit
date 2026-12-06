package blog

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/haozing/ploykit/audit"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIngestAllowed(t *testing.T) {
	d := IngestDeps{AllowedUsers: map[string]bool{"svc": true}}
	check := func(name string, p *webx.Principal, want bool) {
		t.Helper()
		assert.Equal(t, want, d.ingestAllowed(p), name)
	}

	check("unauthenticated", nil, false)
	check("impersonated admin", &webx.Principal{IsPlatformAdmin: true, ImpersonatedBy: "admin"}, false)
	check("ordinary user", &webx.Principal{UserID: "u"}, false)

	// Scope is a restriction, never a grant: a non-admin PAT that declares
	// blog:write is still refused.
	check("non-admin PAT with blog:write",
		&webx.Principal{Source: webx.SourcePAT, PATID: "p", UserID: "u",
			Scope: &webx.CredentialScope{Permissions: []string{"blog:write"}}}, false)
	check("non-admin PAT with unrestricted scope", &webx.Principal{Source: webx.SourcePAT, PATID: "p", UserID: "u"}, false)

	check("admin session", &webx.Principal{IsPlatformAdmin: true, UserID: "u"}, true)
	check("admin PAT with unrestricted scope",
		&webx.Principal{Source: webx.SourcePAT, PATID: "p", IsPlatformAdmin: true}, true)
	check("admin PAT narrowed away from blog:write",
		&webx.Principal{Source: webx.SourcePAT, PATID: "p", IsPlatformAdmin: true,
			Scope: &webx.CredentialScope{Permissions: []string{"task:write"}}}, false)

	check("allowlisted service user",
		&webx.Principal{Source: webx.SourcePAT, PATID: "p", UserID: "svc",
			Scope: &webx.CredentialScope{Permissions: []string{"blog:write"}}}, true)
	check("allowlisted user with narrowed scope",
		&webx.Principal{Source: webx.SourcePAT, PATID: "p", UserID: "svc",
			Scope: &webx.CredentialScope{Permissions: []string{"task:write"}}}, false)
}

func TestReadLimited(t *testing.T) {
	_, err := readLimited(strings.NewReader("123456"), 5)
	require.Error(t, err)
	b, err := readLimited(strings.NewReader("12345"), 5)
	require.NoError(t, err)
	assert.Equal(t, "12345", string(b))
}

func TestImageExt(t *testing.T) {
	cases := map[string]string{
		"image/jpeg": ".jpg", "image/png": ".png",
		"image/webp": ".webp", "image/gif": ".gif",
	}
	for ct, want := range cases {
		got, ok := imageExt(ct)
		require.True(t, ok, ct)
		assert.Equal(t, want, got)
	}
	_, ok := imageExt("image/svg+xml")
	assert.False(t, ok)
}

func TestAdminPreviewSanitizesHTML(t *testing.T) {
	d := AdminDeps{}
	req := httptest.NewRequest("POST", "/api/admin/blog/preview",
		strings.NewReader(`{"content":"<script>alert(1)</script><p>ok</p>","body_format":"html"}`))
	rec := httptest.NewRecorder()
	d.adminPreview(rec, req, &webx.Principal{IsPlatformAdmin: true})
	require.Equal(t, http.StatusOK, rec.Code)
	var out struct {
		HTML string `json:"html"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	assert.NotContains(t, out.HTML, "<script")
	assert.Contains(t, out.HTML, "<p>ok</p>")
}

func uploadsForTest(t *testing.T) *storagex.LocalBackend {
	t.Helper()
	store, err := storagex.NewLocal(t.TempDir())
	require.NoError(t, err)
	return store
}

func TestUploadAsset(t *testing.T) {
	store := uploadsForTest(t)
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	var pngBuf bytes.Buffer
	require.NoError(t, png.Encode(&pngBuf, img))

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "cover.png")
	require.NoError(t, err)
	_, err = fw.Write(pngBuf.Bytes())
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	req := httptest.NewRequest("POST", "/api/admin/blog/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	uploadAsset(rec, req, store)
	require.Equal(t, http.StatusOK, rec.Code)
	var out struct {
		Key  string `json:"key"`
		URL  string `json:"url"`
		Size int64  `json:"size"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	assert.Contains(t, out.Key, "blog/assets/")
	assert.Contains(t, out.URL, "/uploads/blog/assets/")
	assert.NotZero(t, out.Size)

	// Non-image part is rejected.
	var bad bytes.Buffer
	mw = multipart.NewWriter(&bad)
	fw, err = mw.CreateFormFile("file", "x.txt")
	require.NoError(t, err)
	_, err = fw.Write([]byte("not an image"))
	require.NoError(t, err)
	require.NoError(t, mw.Close())
	req = httptest.NewRequest("POST", "/api/admin/blog/upload", &bad)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	uploadAsset(rec, req, store)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestIngestHTTP(t *testing.T) {
	pool := testPool(t)
	store := uploadsForTest(t)
	ctx := context.Background()
	uniq := time.Now().UnixNano()
	slug := fmt.Sprintf("t%d-http", uniq)
	ext := fmt.Sprintf("ext-http-%d", uniq)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM blog_post WHERE external_id=$1`, ext)
		_, _ = pool.Exec(ctx, `DELETE FROM blog_redirect WHERE lang='zh-CN' AND to_slug=$1`, slug)
	})

	d := IngestDeps{Pool: pool, Uploads: store, Auditor: audit.NewRecorder(pool, nil), DefaultLang: "zh-CN"}
	body := fmt.Sprintf(`---
title: HTTP Ingest
slug: %s
tags: [testing]
external_id: %s
---

## body
`, slug, ext)
	p := &webx.Principal{Source: webx.SourcePAT, PATID: "pat-test", IsPlatformAdmin: true}
	req := httptest.NewRequest("POST", "/api/blog/ingest", strings.NewReader(body))
	req.Header.Set("Content-Type", "text/markdown")
	rec := httptest.NewRecorder()
	d.ingest(rec, req, p)
	require.Equal(t, http.StatusCreated, rec.Code)

	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/blog/ingest", strings.NewReader(body))
	req.Header.Set("Content-Type", "text/markdown")
	d.ingest(rec, req, p)
	require.Equal(t, http.StatusOK, rec.Code)
	var out struct {
		Unchanged bool `json:"unchanged"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	assert.True(t, out.Unchanged)

	_, err := Publish(ctx, pool, "zh-CN", slug)
	require.NoError(t, err)

	changed := strings.Replace(body, "## body", "## body changed", 1)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/blog/ingest", strings.NewReader(changed))
	req.Header.Set("Content-Type", "text/markdown")
	d.ingest(rec, req, p)
	assert.Equal(t, http.StatusConflict, rec.Code)
}

func TestAdminHTTP(t *testing.T) {
	pool := testPool(t)
	store := uploadsForTest(t)
	ctx := context.Background()
	uniq := time.Now().UnixNano()
	slug := fmt.Sprintf("t%d-admin", uniq)
	newSlug := fmt.Sprintf("t%d-admin2", uniq)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM blog_post WHERE slug IN ($1,$2)`, slug, newSlug)
		_, _ = pool.Exec(ctx,
			`DELETE FROM blog_redirect WHERE lang='zh-CN' AND (from_slug IN ($1,$2) OR to_slug IN ($1,$2))`, slug, newSlug)
	})

	var changes []Change
	d := AdminDeps{
		Pool: pool, Uploads: store, Auditor: audit.NewRecorder(pool, nil),
		Guard: func(h http.Handler) http.Handler { return h }, DefaultLang: "zh-CN",
		OnChanged: func(_ context.Context, c Change) { changes = append(changes, c) },
	}
	p := &webx.Principal{IsPlatformAdmin: true, UserID: "admin"}
	payload := fmt.Sprintf(`{"title":"Admin","slug":%q,"excerpt":"e","content":"## body","body_format":"markdown","tags":["testing"],"lang":"zh-CN"}`, slug)
	req := httptest.NewRequest("POST", "/api/admin/blog/posts", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	d.adminCreate(rec, req, p)
	require.Equal(t, http.StatusCreated, rec.Code)

	req = httptest.NewRequest("POST", "/api/admin/blog/posts/"+slug+"/publish?lang=zh-CN", nil)
	req.SetPathValue("slug", slug)
	rec = httptest.NewRecorder()
	d.adminPublish(rec, req, p)
	require.Equal(t, http.StatusOK, rec.Code)

	updated := fmt.Sprintf(`{"title":"Admin updated","slug":%q,"excerpt":"e","content":"## body","body_format":"markdown","tags":["testing"],"lang":"zh-CN"}`, newSlug)
	req = httptest.NewRequest("PUT", "/api/admin/blog/posts/"+slug+"?lang=zh-CN", strings.NewReader(updated))
	req.SetPathValue("slug", slug)
	rec = httptest.NewRecorder()
	d.adminUpdate(rec, req, p)
	require.Equal(t, http.StatusOK, rec.Code)

	to, ok, err := LookupRedirect(ctx, pool, "zh-CN", slug)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, newSlug, to)
	assert.NotEmpty(t, changes)
}
