package contentcfg

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDefaultLangEnvFallback(t *testing.T) {
	t.Setenv("CONTENT_DEFAULT_LANG", "")
	t.Setenv("BLOG_DEFAULT_LANG", "")
	assert.Equal(t, "zh-CN", DefaultLang("zh-CN"), "unset falls back to the site language")

	t.Setenv("BLOG_DEFAULT_LANG", "EN")
	assert.Equal(t, "en", DefaultLang("zh-CN"), "legacy env is normalized")

	t.Setenv("CONTENT_DEFAULT_LANG", "ja")
	assert.Equal(t, "ja", DefaultLang("zh-CN"), "new env wins over legacy")

	t.Setenv("CONTENT_DEFAULT_LANG", "BAD LANG")
	assert.Equal(t, "zh-CN", DefaultLang("zh-CN"), "invalid value falls back to the site language")
}
