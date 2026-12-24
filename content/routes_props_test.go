package content

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestListPropsCarriesTagsEnabled(t *testing.T) {
	opts := RouteOptions{DefaultLang: "en", SiteLang: "en", SiteURL: "https://example.test"}
	for _, tags := range []bool{true, false} {
		props := listProps(nil, 1, 1, "en", opts, Collection{Key: "notes", BasePath: "/notes", PageSize: 12, Tags: tags}, []string{"en"})
		assert.Equal(t, tags, props["tagsEnabled"], "list page props expose the collection's tag-page switch")
	}
}
