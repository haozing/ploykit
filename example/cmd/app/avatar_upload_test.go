package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

func avatarUploadRequest(t *testing.T, data []byte, declaredType string) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="file"; filename="payload.html"`)
	h.Set("Content-Type", declaredType)
	part, err := mw.CreatePart(h)
	require.NoError(t, err)
	_, err = part.Write(data)
	require.NoError(t, err)
	require.NoError(t, mw.Close())
	r := httptest.NewRequest(http.MethodPost, "/api/uploads/avatar", &buf)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	return r
}

func avatarRequestAs(r *http.Request, p *webx.Principal) *http.Request {
	return r.WithContext(webx.WithPrincipal(r.Context(), p))
}

func TestAvatarUploadRequiresHumanAndSniffsContent(t *testing.T) {
	t.Setenv("UPLOADS_DIR", t.TempDir())
	mux := webx.NewMux()
	_, err := mountUploadsRoutes(mux)
	require.NoError(t, err)

	session := &webx.Principal{UserID: "user-1", Source: webx.SourceSession}
	pat := &webx.Principal{UserID: "user-1", Source: webx.SourcePAT,
		Scope: &webx.CredentialScope{Permissions: []string{"tasks:read"}}}

	pngBytes := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), []byte("fixture")...)

	t.Run("restricted PAT cannot use avatar upload", func(t *testing.T) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, avatarRequestAs(avatarUploadRequest(t, pngBytes, "image/png"), pat))
		assert.Equal(t, http.StatusForbidden, rec.Code)
	})

	t.Run("spoofed content-type rejected by sniffing", func(t *testing.T) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, avatarRequestAs(avatarUploadRequest(t, []byte("<html><script>alert(1)</script></html>"), "image/png"), session))
		assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	})

	t.Run("real PNG with misleading filename/content-type stores sniffed extension", func(t *testing.T) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, avatarRequestAs(avatarUploadRequest(t, pngBytes, "text/html"), session))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var out struct {
			Key string `json:"key"`
			URL string `json:"url"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		assert.True(t, strings.HasPrefix(out.Key, "avatars/user-1/"))
		assert.True(t, strings.HasSuffix(out.Key, ".png"), "extension comes from sniffed type, got %q", out.Key)
		assert.NotContains(t, out.Key, ".html")
		_, statErr := os.Stat(filepath.Join(os.Getenv("UPLOADS_DIR"), out.Key))
		assert.NoError(t, statErr, "stored object exists")

		// Two uploads in the same second must not overwrite each other.
		rec2 := httptest.NewRecorder()
		mux.ServeHTTP(rec2, avatarRequestAs(avatarUploadRequest(t, pngBytes, "image/png"), session))
		require.Equal(t, http.StatusOK, rec2.Code, rec2.Body.String())
		var out2 struct {
			Key string `json:"key"`
		}
		require.NoError(t, json.Unmarshal(rec2.Body.Bytes(), &out2))
		assert.NotEqual(t, out.Key, out2.Key, "avatar keys must be unique per upload")
	})
}
