package contentmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/content"
	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/mcpx"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/webx"
)

func adminPAT(scopes ...string) *webx.Principal {
	p := &webx.Principal{Source: webx.SourcePAT, PATID: "pat-admin", UserID: "admin", IsPlatformAdmin: true}
	if len(scopes) > 0 {
		p.Scope = &webx.CredentialScope{Permissions: scopes}
	}
	return p
}

func TestRegisterToolsExposesExpectedNames(t *testing.T) {
	ct, st := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := mcp.NewServer(&mcp.Implementation{Name: "contentmcp-test"}, nil)
	RegisterTools(s, Deps{})
	go func() { _ = s.Run(ctx, st) }()
	c := mcp.NewClient(&mcp.Implementation{Name: "test-client"}, nil)
	cs, err := c.Connect(ctx, ct, nil)
	require.NoError(t, err)
	defer func() { _ = cs.Close() }()
	list, err := cs.ListTools(ctx, nil)
	require.NoError(t, err)
	names := make([]string, 0, len(list.Tools))
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	assert.ElementsMatch(t, []string{
		"content_ingest", "content_list", "content_preview",
		"content_publish", "content_unpublish", "content_delete",
		"site_indexnow_push", "site_doctor",
	}, names)
}

func TestContentListRejectsOutOfRangePage(t *testing.T) {
	_, err := toolContentList(context.Background(), Deps{}, adminPAT("content:read"),
		ListInput{Page: content.MaxPage + 1})
	require.Error(t, err)
	var we *webx.Error
	require.True(t, errors.As(err, &we), "got %T", err)
	assert.Equal(t, webx.CodeValidation, we.Code)
}

func TestAuthorizeToolMatrix(t *testing.T) {
	allowed := map[string]bool{"svc": true}
	cases := []struct {
		name  string
		p     *webx.Principal
		scope string
		ok    bool
	}{
		{"nil principal", nil, ScopeWrite, false},
		{"session rejected even admin", &webx.Principal{Source: webx.SourceSession, UserID: "u", IsPlatformAdmin: true}, ScopeWrite, false},
		{"non-admin PAT unrestricted", &webx.Principal{Source: webx.SourcePAT, PATID: "p", UserID: "u"}, ScopeWrite, false},
		{"non-admin PAT scoped", &webx.Principal{Source: webx.SourcePAT, PATID: "p", UserID: "u",
			Scope: &webx.CredentialScope{Permissions: []string{"content:write"}}}, ScopeWrite, false},
		{"admin PAT unrestricted", adminPAT(), ScopeWrite, true},
		{"admin PAT correct scope", adminPAT("content:write"), ScopeWrite, true},
		{"admin PAT wildcard", adminPAT("content:*"), ScopeRead, true},
		{"admin PAT wrong scope", adminPAT("content:read"), ScopeWrite, false},
		{"impersonated admin PAT", &webx.Principal{Source: webx.SourcePAT, PATID: "p", IsPlatformAdmin: true, ImpersonatedBy: "x"}, ScopeWrite, false},
		{"allowlisted user with scope", &webx.Principal{Source: webx.SourcePAT, PATID: "p", UserID: "svc",
			Scope: &webx.CredentialScope{Permissions: []string{"content:read"}}}, ScopeRead, true},
		{"allowlisted user wrong scope", &webx.Principal{Source: webx.SourcePAT, PATID: "p", UserID: "svc",
			Scope: &webx.CredentialScope{Permissions: []string{"content:write"}}}, ScopeRead, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := authorizeTool(tc.p, tc.scope, allowed)
			if tc.ok {
				assert.NoError(t, err)
			} else {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrScopeDenied), "wrapped sentinel: %v", err)
			}
		})
	}
}

func TestContentPreviewTool(t *testing.T) {
	p := adminPAT("content:read")
	out, err := toolContentPreview(context.Background(), Deps{}, p, PreviewInput{
		Content:    "<script>alert(1)</script><p>ok</p>",
		BodyFormat: "html",
	})
	require.NoError(t, err)
	html := out.(map[string]any)["html"].(string)
	assert.NotContains(t, html, "<script")
	assert.Contains(t, html, "<p>ok</p>")

	// Non-admin PAT is refused before any work.
	_, err = toolContentPreview(context.Background(), Deps{},
		&webx.Principal{Source: webx.SourcePAT, PATID: "p", UserID: "u"}, PreviewInput{Content: "x"})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrScopeDenied))
}

func TestSiteDoctorTool(t *testing.T) {
	deps := Deps{Doctor: func(context.Context) (any, error) { return map[string]any{"ok": true}, nil }}
	out, err := toolSiteDoctor(context.Background(), deps, adminPAT("dev:observe"), struct{}{})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"ok": true}, out)

	_, err = toolSiteDoctor(context.Background(), Deps{}, adminPAT("dev:observe"), struct{}{})
	require.Error(t, err)

	_, err = toolSiteDoctor(context.Background(), deps,
		&webx.Principal{Source: webx.SourcePAT, PATID: "p", UserID: "u"}, struct{}{})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrScopeDenied))
}

func TestSiteIndexNowPushTool(t *testing.T) {
	var got struct {
		Host    string   `json:"host"`
		Key     string   `json:"key"`
		URLList []string `json:"urlList"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	deps := Deps{
		SiteURL: "https://example.com",
		IndexNow: renderx.IndexNowDeps{
			Endpoint: srv.URL, Key: "test-key-123", Host: "example.com", Client: srv.Client(),
		},
	}
	out, err := toolSiteIndexNowPush(context.Background(), deps, adminPAT("content:write"), IndexNowInput{
		URLs: []string{"/blog/a", "https://example.com/blog/b"},
	})
	require.NoError(t, err)
	m := out.(map[string]any)
	assert.Equal(t, 2, m["count"])
	assert.Equal(t, "example.com", got.Host)
	assert.Equal(t, "test-key-123", got.Key)
	assert.Equal(t, []string{"https://example.com/blog/a", "https://example.com/blog/b"}, got.URLList)

	// Missing config / bad input / non-admin.
	_, err = toolSiteIndexNowPush(context.Background(), Deps{SiteURL: "https://example.com"}, adminPAT("content:write"), IndexNowInput{URLs: []string{"/x"}})
	require.Error(t, err)
	_, err = toolSiteIndexNowPush(context.Background(), deps, adminPAT("content:write"), IndexNowInput{URLs: []string{"javascript:alert(1)"}})
	require.Error(t, err)
	_, err = toolSiteIndexNowPush(context.Background(), deps,
		&webx.Principal{Source: webx.SourcePAT, PATID: "p", UserID: "u"}, IndexNowInput{URLs: []string{"/x"}})
	require.Error(t, err)
}

var mcpCollectionSeq atomic.Int64

func mcpTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, pgmigrate.Up(context.Background(), pool, migrations.FS, "."))
	return pool
}

func TestContentMCPFlow(t *testing.T) {
	pool := mcpTestPool(t)
	ctx := context.Background()
	col := fmt.Sprintf("mcp%d-%d", time.Now().UnixNano(), mcpCollectionSeq.Add(1))
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM content_redirect WHERE collection=$1`, col)
		_, _ = pool.Exec(ctx, `DELETE FROM content_entry WHERE collection=$1`, col)
	})
	var changes []content.Change
	svc := content.NewService(pool, content.Hooks{
		OnChanged: func(_ context.Context, c content.Change) { changes = append(changes, c) },
	})
	deps := Deps{
		Service:     svc,
		Collections: []content.Collection{{Key: col, BasePath: "/blog", Tags: true}},
		DefaultLang: "en",
	}
	p := adminPAT()

	// ingest
	body := fmt.Sprintf("---\ntitle: MCP Entry\nslug: %s\ntags: [mcp]\nexternal_id: mcp-%d\ntemplate: comparison\ndata:\n  k: v\n---\n\n## body\n",
		col+"-entry", time.Now().UnixNano())
	res, err := toolContentIngest(ctx, deps, p, IngestInput{Collection: col, Body: body})
	require.NoError(t, err)
	ing := res.(map[string]any)
	id := ing["id"].(uuid.UUID)
	assert.Equal(t, col+"-entry", ing["slug"])
	assert.Equal(t, content.StatusDraft, ing["status"])
	assert.Equal(t, true, ing["created"])
	require.Len(t, changes, 1)

	// Idempotent re-delivery.
	res, err = toolContentIngest(ctx, deps, p, IngestInput{Collection: col, Body: body})
	require.NoError(t, err)
	assert.Equal(t, true, res.(map[string]any)["unchanged"])

	// list
	listRes, err := toolContentList(ctx, deps, adminPAT("content:read"), ListInput{Collection: col})
	require.NoError(t, err)
	items := listRes.(map[string]any)["items"].([]content.AdminRow)
	require.Len(t, items, 1)
	assert.Equal(t, id, items[0].ID)

	// scope narrowing: content:read PAT may list but may not ingest/publish.
	_, err = toolContentIngest(ctx, deps, adminPAT("content:read"), IngestInput{Collection: col, Body: body})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrScopeDenied))
	_, err = toolContentPublish(ctx, deps, adminPAT("content:read"), EntryRefInput{Collection: col, ID: id.String()})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrScopeDenied))

	// publish by id
	pubRes, err := toolContentPublish(ctx, deps, p, EntryRefInput{Collection: col, ID: id.String()})
	require.NoError(t, err)
	assert.Equal(t, content.StatusPublished, pubRes.(map[string]any)["status"])
	_, found, err := content.BySlugPublished(ctx, pool, col, "en", col+"-entry")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, content.ChangePublished, changes[len(changes)-1].Kind)

	// unpublish in place
	unpubRes, err := toolContentUnpublish(ctx, deps, p, EntryRefInput{Collection: col, ID: id.String()})
	require.NoError(t, err)
	assert.Equal(t, content.StatusDraft, unpubRes.(map[string]any)["status"])

	// publish by slug+lang, then delete by slug
	pubRes, err = toolContentPublish(ctx, deps, p, EntryRefInput{Collection: col, Slug: col + "-entry", Lang: "en"})
	require.NoError(t, err)
	assert.Equal(t, content.StatusPublished, pubRes.(map[string]any)["status"])
	delRes, err := toolContentDelete(ctx, deps, p, EntryRefInput{Collection: col, Slug: col + "-entry", Lang: "en"})
	require.NoError(t, err)
	assert.Equal(t, true, delRes.(map[string]any)["deleted"])
	_, found, err = content.AdminGetBySlug(ctx, pool, col, "en", col+"-entry")
	require.NoError(t, err)
	assert.False(t, found)
	assert.Equal(t, content.ChangeDeleted, changes[len(changes)-1].Kind)

	// Unknown collection is rejected.
	_, err = toolContentIngest(ctx, deps, p, IngestInput{Collection: "nope-" + col, Body: body})
	require.Error(t, err)
}

// keep the atomic import used in case the flow test is skipped
var _ = atomic.Int64{}

func TestContentToolErrorResultSanitizesUnknownErrors(t *testing.T) {
	res := contentToolErrorResult(errors.New(`ERROR: relation "secret_table" does not exist (SQLSTATE 42P01)`))
	require.NotNil(t, res)
	require.True(t, res.IsError)
	require.NotEmpty(t, res.Content)
	txt, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	assert.NotContains(t, txt.Text, "secret_table")
	assert.NotContains(t, txt.Text, "relation")
	assert.NotContains(t, txt.Text, "SQLSTATE")
	var te mcpx.ToolError
	require.NoError(t, json.Unmarshal([]byte(txt.Text), &te))
	assert.Equal(t, "E_INTERNAL", te.Code)
	assert.Equal(t, "internal tool error", te.Message)
	assert.False(t, te.Retryable)

	scopeRes := contentToolErrorResult(fmt.Errorf("%w: no principal", ErrScopeDenied))
	require.True(t, scopeRes.IsError)
	scopeTxt := scopeRes.Content[0].(*mcp.TextContent).Text
	assert.Contains(t, scopeTxt, "scope denied")
	var scopeErr mcpx.ToolError
	require.NoError(t, json.Unmarshal([]byte(scopeTxt), &scopeErr))
	assert.Equal(t, webx.CodeForbidden, scopeErr.Code)

	valRes := contentToolErrorResult(contentInputErr(errors.New("title is required")))
	require.True(t, valRes.IsError)
	valTxt := valRes.Content[0].(*mcp.TextContent).Text
	var valErr mcpx.ToolError
	require.NoError(t, json.Unmarshal([]byte(valTxt), &valErr))
	assert.Equal(t, webx.CodeValidation, valErr.Code)
	assert.Contains(t, valErr.Message, "title is required")

	limitErr := fmt.Errorf("%w: redirect_from has 17 entries (max 16)", content.ErrRedirectLimit)
	limitRes := contentToolErrorResult(contentInputErr(limitErr))
	require.True(t, limitRes.IsError)
	limitTxt := limitRes.Content[0].(*mcp.TextContent).Text
	var limitToolErr mcpx.ToolError
	require.NoError(t, json.Unmarshal([]byte(limitTxt), &limitToolErr))
	assert.Equal(t, "E_REDIRECT_LIMIT", limitToolErr.Code)
}
