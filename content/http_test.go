package content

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

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

type auditCall struct {
	workspaceID  *string
	principal    *webx.Principal
	action       string
	resourceType string
	resourceID   string
	meta         map[string]any
}

type fakeAuditor struct{ calls []auditCall }

func (f *fakeAuditor) Record(_ context.Context, workspaceID *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any) {
	f.calls = append(f.calls, auditCall{workspaceID, p, action, resourceType, resourceID, meta})
}

func (f *fakeAuditor) last(t *testing.T) auditCall {
	t.Helper()
	require.NotEmpty(t, f.calls)
	return f.calls[len(f.calls)-1]
}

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
	// content:write is still refused.
	check("non-admin PAT with content:write",
		&webx.Principal{Source: webx.SourcePAT, PATID: "p", UserID: "u",
			Scope: &webx.CredentialScope{Permissions: []string{"content:write"}}}, false)
	check("non-admin PAT with unrestricted scope", &webx.Principal{Source: webx.SourcePAT, PATID: "p", UserID: "u"}, false)

	check("admin session", &webx.Principal{IsPlatformAdmin: true, UserID: "u"}, true)
	check("admin PAT with unrestricted scope",
		&webx.Principal{Source: webx.SourcePAT, PATID: "p", IsPlatformAdmin: true}, true)
	check("admin PAT narrowed away from content:write",
		&webx.Principal{Source: webx.SourcePAT, PATID: "p", IsPlatformAdmin: true,
			Scope: &webx.CredentialScope{Permissions: []string{"task:write"}}}, false)
	check("admin PAT with content:* wildcard",
		&webx.Principal{Source: webx.SourcePAT, PATID: "p", IsPlatformAdmin: true,
			Scope: &webx.CredentialScope{Permissions: []string{"content:*"}}}, true)

	check("allowlisted service user",
		&webx.Principal{Source: webx.SourcePAT, PATID: "p", UserID: "svc",
			Scope: &webx.CredentialScope{Permissions: []string{"content:write"}}}, true)
	check("allowlisted user with narrowed scope",
		&webx.Principal{Source: webx.SourcePAT, PATID: "p", UserID: "svc",
			Scope: &webx.CredentialScope{Permissions: []string{"task:write"}}}, false)
	check("allowlisted user with unrestricted scope",
		&webx.Principal{Source: webx.SourcePAT, PATID: "p", UserID: "svc"}, true)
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
	d := AdminDeps{Collections: []Collection{{Key: "blog", BasePath: "/blog"}}}
	req := httptest.NewRequest("POST", "/api/content/blog/admin/preview",
		strings.NewReader(`{"content":"<script>alert(1)</script><p>ok</p>","body_format":"html"}`))
	req.SetPathValue("collection", "blog")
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

	req := httptest.NewRequest("POST", "/api/content/blog/admin/assets", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	uploadAsset(rec, req, store, "blog")
	require.Equal(t, http.StatusOK, rec.Code)
	var out struct {
		Key  string `json:"key"`
		URL  string `json:"url"`
		Size int64  `json:"size"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	assert.Contains(t, out.Key, "content/blog/assets/")
	assert.Contains(t, out.URL, "/uploads/content/blog/assets/")
	assert.NotZero(t, out.Size)

	// Non-image part is rejected.
	var bad bytes.Buffer
	mw = multipart.NewWriter(&bad)
	fw, err = mw.CreateFormFile("file", "x.txt")
	require.NoError(t, err)
	_, err = fw.Write([]byte("not an image"))
	require.NoError(t, err)
	require.NoError(t, mw.Close())
	req = httptest.NewRequest("POST", "/api/content/blog/admin/assets", &bad)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	uploadAsset(rec, req, store, "blog")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestIngestHTTP(t *testing.T) {
	pool := testPool(t)
	store := uploadsForTest(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	evil := "evil-" + col
	// cleanup in case a regression stored the front matter collection
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM content_entry WHERE collection=$1`, evil) })

	slug := fmt.Sprintf("t%d-http", time.Now().UnixNano())
	ext := fmt.Sprintf("ext-http-%d", time.Now().UnixNano())
	hooks := &hookRecorder{}
	auditor := &fakeAuditor{}
	d := IngestDeps{
		Pool: pool, Uploads: store, Auditor: auditor, Hooks: hooks.hooks(),
		Collections: []Collection{{Key: col, BasePath: "/blog"}}, DefaultLang: "zh-CN",
	}
	body := fmt.Sprintf(`---
title: HTTP Ingest
slug: %s
tags: [testing]
external_id: %s
collection: %s
---

## body
`, slug, ext, evil)
	p := &webx.Principal{Source: webx.SourcePAT, PATID: "pat-test", IsPlatformAdmin: true}
	post := func(payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/content/"+col+"/ingest", strings.NewReader(payload))
		req.Header.Set("Content-Type", "text/markdown")
		req.SetPathValue("collection", col)
		rec := httptest.NewRecorder()
		d.ingest(rec, req, p)
		return rec
	}

	rec := post(body)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var out struct {
		Entry  Entry  `json:"entry"`
		ID     string `json:"id"`
		Slug   string `json:"slug"`
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	assert.Equal(t, col, out.Entry.Collection, "collection comes from the path, not front matter")
	assert.Equal(t, slug, out.Entry.Slug)
	assert.Equal(t, StatusDraft, out.Entry.Status)
	assert.Equal(t, out.Entry.ID.String(), out.ID)
	assert.Equal(t, slug, out.Slug)
	assert.Equal(t, StatusDraft, out.Status)
	require.Len(t, hooks.changes, 1)
	assert.Equal(t, ChangeCreated, hooks.changes[0].Kind)
	assert.Equal(t, col, hooks.changes[0].Collection)
	require.Len(t, auditor.calls, 1)
	call := auditor.last(t)
	assert.Equal(t, "content.entry.ingest.create", call.action)
	assert.Equal(t, "content_entry", call.resourceType)
	assert.Equal(t, col+"/zh-CN/"+slug, call.resourceID)

	var evilCount int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM content_entry WHERE collection=$1 AND slug=$2`, evil, slug).Scan(&evilCount))
	assert.Zero(t, evilCount)

	rec = post(body)
	require.Equal(t, http.StatusOK, rec.Code)
	var unchanged struct {
		Unchanged bool `json:"unchanged"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &unchanged))
	assert.True(t, unchanged.Unchanged)
	assert.Len(t, hooks.changes, 1, "unchanged ingest emits no change")
	assert.Len(t, auditor.calls, 1, "unchanged ingest is not re-audited")

	// Draft update: audited as ingest.update and emits OnChanged(updated).
	changedDraft := strings.Replace(body, "## body", "## body changed", 1)
	rec = post(changedDraft)
	require.Equal(t, http.StatusOK, rec.Code)
	var updated struct {
		Updated bool `json:"updated"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &updated))
	assert.True(t, updated.Updated)
	assert.Equal(t, ChangeUpdated, hooks.changes[len(hooks.changes)-1].Kind)
	assert.Equal(t, "content.entry.ingest.update", auditor.last(t).action)

	// Publish through the admin service, then a different ingest is refused.
	_, err := NewService(pool, Hooks{}).Publish(ctx, col, out.Entry.ID)
	require.NoError(t, err)

	rec = post(body)
	assert.Equal(t, http.StatusConflict, rec.Code)
}

func TestIngestAuthorizationMatrixHTTP(t *testing.T) {
	pool := testPool(t)
	store := uploadsForTest(t)
	col := testCollection(t, pool)
	d := IngestDeps{
		Pool: pool, Uploads: store, Auditor: &fakeAuditor{},
		Collections:  []Collection{{Key: col, BasePath: "/blog"}},
		DefaultLang:  DefaultLang,
		AllowedUsers: map[string]bool{"svc": true},
	}
	mkBody := func(suffix string) string {
		return fmt.Sprintf("---\ntitle: Auth %s\nslug: %s\nexternal_id: ext-auth-%s-%d\n---\n\nbody\n",
			suffix, col+"-auth-"+suffix, col, time.Now().UnixNano())
	}
	call := func(p *webx.Principal, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/content/"+col+"/ingest", strings.NewReader(body))
		req.Header.Set("Content-Type", "text/markdown")
		req.SetPathValue("collection", col)
		rec := httptest.NewRecorder()
		d.ingest(rec, req, p)
		return rec
	}

	cases := []struct {
		name string
		p    *webx.Principal
		want int
	}{
		{"non-admin PAT unrestricted", &webx.Principal{Source: webx.SourcePAT, PATID: "p1", UserID: "u1"}, http.StatusForbidden},
		{"non-admin PAT with content:write", &webx.Principal{Source: webx.SourcePAT, PATID: "p2", UserID: "u1",
			Scope: &webx.CredentialScope{Permissions: []string{"content:write"}}}, http.StatusForbidden},
		{"impersonated admin", &webx.Principal{Source: webx.SourceSession, UserID: "u1",
			IsPlatformAdmin: true, ImpersonatedBy: "admin"}, http.StatusForbidden},
		{"admin PAT narrowed away", &webx.Principal{Source: webx.SourcePAT, PATID: "p3", IsPlatformAdmin: true,
			Scope: &webx.CredentialScope{Permissions: []string{"task:write"}}}, http.StatusForbidden},
		{"admin PAT unrestricted", &webx.Principal{Source: webx.SourcePAT, PATID: "p4", IsPlatformAdmin: true}, http.StatusCreated},
		{"allowlisted user with content:write", &webx.Principal{Source: webx.SourcePAT, PATID: "p5", UserID: "svc",
			Scope: &webx.CredentialScope{Permissions: []string{"content:write"}}}, http.StatusCreated},
		{"allowlisted user narrowed", &webx.Principal{Source: webx.SourcePAT, PATID: "p6", UserID: "svc",
			Scope: &webx.CredentialScope{Permissions: []string{"task:write"}}}, http.StatusForbidden},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := mkBody(fmt.Sprintf("%d", i))
			rec := call(tc.p, body)
			assert.Equal(t, tc.want, rec.Code, rec.Body.String())
			if tc.want == http.StatusCreated {
				// A second delivery of the same admin PAT is a 200 (unchanged).
				rec = call(tc.p, body)
				assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestMountIngestRoutesAndScope(t *testing.T) {
	pool := testPool(t)
	store := uploadsForTest(t)
	col := testCollection(t, pool)
	mux := webx.NewMux()
	MountIngest(mux, IngestDeps{
		Pool: pool, Uploads: store, Auditor: &fakeAuditor{},
		Collections: []Collection{{Key: col, BasePath: "/blog"}}, DefaultLang: DefaultLang,
	})
	routes := mux.Routes()
	require.Len(t, routes, 2)
	paths := []string{routes[0].Path, routes[1].Path}
	assert.ElementsMatch(t, []string{
		"/api/content/{collection}/ingest", "/api/content/{collection}/assets",
	}, paths)

	body := fmt.Sprintf("---\ntitle: Mount\nslug: %s\nexternal_id: mount-%d\n---\n\nbody\n", col+"-mount", time.Now().UnixNano())
	do := func(p *webx.Principal) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/content/"+col+"/ingest", strings.NewReader(body))
		req.Header.Set("Content-Type", "text/markdown")
		req = req.WithContext(webx.WithPrincipal(req.Context(), p))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	// Non-admin PAT (unrestricted passes RequireScope, handler denies).
	rec := do(&webx.Principal{Source: webx.SourcePAT, PATID: "p1", UserID: "u1"})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	// Admin PAT narrowed away is rejected by the content:write scope gate.
	rec = do(&webx.Principal{Source: webx.SourcePAT, PATID: "p2", IsPlatformAdmin: true,
		Scope: &webx.CredentialScope{Permissions: []string{"task:write"}}})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Contains(t, rec.Body.String(), "scope")
	// Admin PAT with scope creates the entry.
	rec = do(&webx.Principal{Source: webx.SourcePAT, PATID: "p3", IsPlatformAdmin: true,
		Scope: &webx.CredentialScope{Permissions: []string{"content:write"}}})
	assert.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
}

func TestAdminHTTP(t *testing.T) {
	pool := testPool(t)
	store := uploadsForTest(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	slug := fmt.Sprintf("t%d-admin", time.Now().UnixNano())
	newSlug := fmt.Sprintf("t%d-admin2", time.Now().UnixNano())
	hooks := &hookRecorder{}
	auditor := &fakeAuditor{}
	d := AdminDeps{
		Pool: pool, Uploads: store, Auditor: auditor, Hooks: hooks.hooks(),
		Collections: []Collection{{Key: col, BasePath: "/blog", PageSize: 12, Tags: true}},
		DefaultLang: DefaultLang,
		Guard:       func(h http.Handler) http.Handler { return h },
	}
	p := &webx.Principal{IsPlatformAdmin: true, UserID: "admin", Source: webx.SourceSession}
	withPath := func(req *http.Request, name, value string) *http.Request {
		req.SetPathValue(name, value)
		return req
	}

	// Create.
	payload := fmt.Sprintf(`{"title":"Admin","slug":%q,"excerpt":"e","content":"## body","body_format":"markdown","tags":["testing"],"lang":"zh-CN","template":"comparison","data":{"k":"v"}}`, slug)
	req := withPath(httptest.NewRequest("POST", "/api/content/"+col+"/admin/entries", strings.NewReader(payload)), "collection", col)
	rec := httptest.NewRecorder()
	d.adminCreate(rec, req, p)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var createOut struct {
		Entry Entry `json:"entry"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &createOut))
	id := createOut.Entry.ID
	require.NotEqual(t, uuid.Nil, id)
	assert.Equal(t, col, createOut.Entry.Collection)
	assert.Equal(t, "comparison", createOut.Entry.Template)
	assert.Equal(t, map[string]any{"k": "v"}, createOut.Entry.Data)
	require.Len(t, hooks.changes, 1)
	assert.Equal(t, ChangeCreated, hooks.changes[0].Kind)
	assert.Equal(t, "content.entry.create", auditor.last(t).action)
	assert.Equal(t, "content_entry", auditor.last(t).resourceType)
	assert.Equal(t, col+"/zh-CN/"+slug, auditor.last(t).resourceID)

	// Publish.
	req = withPath(httptest.NewRequest("POST", "/api/content/"+col+"/admin/entries/"+id.String()+"/publish", nil), "collection", col)
	req.SetPathValue("id", id.String())
	rec = httptest.NewRecorder()
	d.adminPublish(rec, req, p)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var pubOut struct {
		Entry Entry `json:"entry"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &pubOut))
	assert.Equal(t, StatusPublished, pubOut.Entry.Status)
	assert.Equal(t, ChangePublished, hooks.changes[len(hooks.changes)-1].Kind)
	assert.Equal(t, "content.entry.publish", auditor.last(t).action)

	// Update with a slug change: produces a 301 and emits ChangeUpdated with
	// the old slug/tags/translation key.
	updated := fmt.Sprintf(`{"title":"Admin updated","slug":%q,"excerpt":"e","content":"## body","body_format":"markdown","tags":["testing","fresh"],"lang":"zh-CN","translation_key":"tk-admin","template":"comparison","data":{"k":"v2"}}`, newSlug)
	req = withPath(httptest.NewRequest("PUT", "/api/content/"+col+"/admin/entries/"+id.String(), strings.NewReader(updated)), "collection", col)
	req.SetPathValue("id", id.String())
	rec = httptest.NewRecorder()
	d.adminUpdate(rec, req, p)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var updOut struct {
		Entry Entry `json:"entry"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &updOut))
	assert.Equal(t, newSlug, updOut.Entry.Slug)
	assert.Equal(t, "Admin updated", updOut.Entry.Title)
	assert.Equal(t, []string{"testing", "fresh"}, updOut.Entry.Tags)
	assert.Equal(t, "tk-admin", updOut.Entry.TranslationKey)
	assert.Equal(t, map[string]any{"k": "v2"}, updOut.Entry.Data)
	assert.Equal(t, ChangeUpdated, hooks.changes[len(hooks.changes)-1].Kind)
	last := hooks.changes[len(hooks.changes)-1]
	assert.Equal(t, slug, last.OldSlug)
	assert.Equal(t, newSlug, last.NewSlug)
	assert.Equal(t, []string{"testing"}, last.OldTags)
	assert.Equal(t, []string{"testing", "fresh"}, last.Tags)
	assert.Equal(t, "tk-admin", last.TranslationKey)
	assert.Equal(t, "", last.OldTranslationKey)
	assert.Equal(t, "content.entry.update", auditor.last(t).action)

	to, ok, err := LookupRedirect(ctx, pool, col, "zh-CN", slug)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, newSlug, to)

	// Get returns the entry plus translations.
	req = withPath(httptest.NewRequest("GET", "/api/content/"+col+"/admin/entries/"+id.String(), nil), "collection", col)
	req.SetPathValue("id", id.String())
	rec = httptest.NewRecorder()
	d.adminGet(rec, req, p)
	require.Equal(t, http.StatusOK, rec.Code)
	var getOut struct {
		Entry        Entry         `json:"entry"`
		Translations []Translation `json:"translations"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &getOut))
	assert.Equal(t, id, getOut.Entry.ID)
	assert.Len(t, getOut.Translations, 1)

	// List / config.
	req = withPath(httptest.NewRequest("GET", "/api/content/"+col+"/admin/entries?status=published", nil), "collection", col)
	rec = httptest.NewRecorder()
	d.adminList(rec, req, p)
	require.Equal(t, http.StatusOK, rec.Code)
	var listOut struct {
		Items      []AdminRow `json:"items"`
		TotalPages int        `json:"totalPages"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listOut))
	require.Len(t, listOut.Items, 1)
	assert.Equal(t, id, listOut.Items[0].ID)

	req = withPath(httptest.NewRequest("GET", "/api/content/"+col+"/admin/config", nil), "collection", col)
	rec = httptest.NewRecorder()
	d.adminConfig(rec, req, p)
	require.Equal(t, http.StatusOK, rec.Code)
	var cfgOut struct {
		Collection  string   `json:"collection"`
		BasePath    string   `json:"basePath"`
		DefaultLang string   `json:"defaultLang"`
		Languages   []string `json:"languages"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &cfgOut))
	assert.Equal(t, col, cfgOut.Collection)
	assert.Equal(t, "/blog", cfgOut.BasePath)
	assert.Equal(t, DefaultLang, cfgOut.DefaultLang)
	assert.NotEmpty(t, cfgOut.Languages)

	// Unpublish, then delete.
	req = withPath(httptest.NewRequest("POST", "/api/content/"+col+"/admin/entries/"+id.String()+"/unpublish", nil), "collection", col)
	req.SetPathValue("id", id.String())
	rec = httptest.NewRecorder()
	d.adminUnpublish(rec, req, p)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, ChangeUnpublished, hooks.changes[len(hooks.changes)-1].Kind)
	assert.Equal(t, "content.entry.unpublish", auditor.last(t).action)

	req = withPath(httptest.NewRequest("DELETE", "/api/content/"+col+"/admin/entries/"+id.String(), nil), "collection", col)
	req.SetPathValue("id", id.String())
	rec = httptest.NewRecorder()
	d.adminDelete(rec, req, p)
	require.Equal(t, http.StatusNoContent, rec.Code)
	assert.Equal(t, ChangeDeleted, hooks.changes[len(hooks.changes)-1].Kind)
	assert.Equal(t, "content.entry.delete", auditor.last(t).action)
	_, found, err := AdminGet(ctx, pool, col, id)
	require.NoError(t, err)
	assert.False(t, found)

	// 404s: unknown id, malformed id, missing entry.
	missing := uuid.NewString()
	for _, rawID := range []string{missing, "not-a-uuid"} {
		req = withPath(httptest.NewRequest("GET", "/api/content/"+col+"/admin/entries/"+rawID, nil), "collection", col)
		req.SetPathValue("id", rawID)
		rec = httptest.NewRecorder()
		d.adminGet(rec, req, p)
		assert.Equal(t, http.StatusNotFound, rec.Code, rawID)
	}
	req = withPath(httptest.NewRequest("POST", "/api/content/"+col+"/admin/entries/"+missing+"/publish", nil), "collection", col)
	req.SetPathValue("id", missing)
	rec = httptest.NewRecorder()
	d.adminPublish(rec, req, p)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestAdminListRejectsOutOfRangePage(t *testing.T) {
	d := AdminDeps{Collections: []Collection{{Key: "blog", BasePath: "/blog"}}, DefaultLang: DefaultLang}
	for _, page := range []string{"0", "-1", "100001", "999999999999999999999"} {
		req := httptest.NewRequest("GET", "/api/content/blog/admin/entries?page="+page, nil)
		req.SetPathValue("collection", "blog")
		rec := httptest.NewRecorder()
		d.adminList(rec, req, &webx.Principal{IsPlatformAdmin: true})
		assert.Equal(t, http.StatusBadRequest, rec.Code, page)
	}
}

func TestMountAdminRoutesAndDefaultGuard(t *testing.T) {
	pool := testPool(t)
	store := uploadsForTest(t)
	col := testCollection(t, pool)
	mux := webx.NewMux()
	MountAdmin(mux, AdminDeps{
		Pool: pool, Uploads: store, Auditor: nil,
		Collections: []Collection{{Key: col, BasePath: "/blog"}}, DefaultLang: DefaultLang,
	})
	routes := mux.Routes()
	paths := make([]string, 0, len(routes))
	for _, r := range routes {
		paths = append(paths, r.Pattern)
	}
	assert.ElementsMatch(t, []string{
		"GET /api/content/{collection}/admin/config",
		"GET /api/content/{collection}/admin/entries",
		"POST /api/content/{collection}/admin/entries",
		"GET /api/content/{collection}/admin/entries/{id}",
		"PUT /api/content/{collection}/admin/entries/{id}",
		"DELETE /api/content/{collection}/admin/entries/{id}",
		"POST /api/content/{collection}/admin/entries/{id}/publish",
		"POST /api/content/{collection}/admin/entries/{id}/unpublish",
		"POST /api/content/{collection}/admin/preview",
		"POST /api/content/{collection}/admin/assets",
	}, paths)

	// Default guard: anonymous request is rejected before the handler.
	req := httptest.NewRequest("GET", "/api/content/"+col+"/admin/config", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// Non-admin session rejected.
	req = httptest.NewRequest("GET", "/api/content/"+col+"/admin/config", nil)
	req = req.WithContext(webx.WithPrincipal(req.Context(), &webx.Principal{Source: webx.SourceSession, UserID: "u"}))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// Platform admin session passes the default guard.
	req = httptest.NewRequest("GET", "/api/content/"+col+"/admin/config", nil)
	req = req.WithContext(webx.WithPrincipal(req.Context(), &webx.Principal{Source: webx.SourceSession, UserID: "admin", IsPlatformAdmin: true}))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}
