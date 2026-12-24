package content

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAssetUploadPrefixesCoversValidCollections(t *testing.T) {
	got := AssetUploadPrefixes([]Collection{
		{Key: "blog", BasePath: "/blog"},
		{Key: "guides", BasePath: "/docs/guides"},
		{Key: "Bad Key"}, // invalid: skipped
	})
	assert.Equal(t, []string{
		"/api/content/blog/assets", "/api/content/blog/admin/assets",
		"/api/content/guides/assets", "/api/content/guides/admin/assets",
	}, got)
}
