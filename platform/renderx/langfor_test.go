package renderx

import "testing"

func TestChooseLang(t *testing.T) {
	if got := chooseLang("zh-CN", nil, "/x"); got != "zh-CN" {
		t.Fatalf("nil LangFor changed lang: %q", got)
	}
	if got := chooseLang("zh-CN", func(string) string { return "" }, "/x"); got != "zh-CN" {
		t.Fatalf("empty override changed lang: %q", got)
	}
	if got := chooseLang("zh-CN", func(path string) string {
		if path == "/blog/lang/en/x" {
			return "en"
		}
		return ""
	}, "/blog/lang/en/x"); got != "en" {
		t.Fatalf("LangFor not applied: %q", got)
	}
}
