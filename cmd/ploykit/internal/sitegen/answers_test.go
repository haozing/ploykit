package sitegen

import (
	"strings"
	"testing"
)

func TestParseAnswersStrictAndDefaults(t *testing.T) {
	valid := []byte(`
name: MySite
description: Practical guides.
domain: example.com
lang: en
collections:
  - key: guides
    tags: true
    templates: [article, comparison, alternative]
integrations:
  llms_txt: true
`)
	a, err := ParseAnswers(valid)
	if err != nil {
		t.Fatalf("ParseAnswers: %v", err)
	}
	if a.DefaultLang != "en" || a.Theme != "default" || a.Collections[0].Base != "/guides" || a.Collections[0].PageSize != 12 {
		t.Fatalf("unexpected defaults: %+v", a)
	}
	if a.Description != "Practical guides." || !a.Integrations.LlmsTxt {
		t.Fatalf("description/llms_txt not parsed: %+v", a)
	}
	disabled, err := ParseAnswers([]byte("name: X\ndomain: x.com\nlang: en\nintegrations:\n  llms_txt: false\ncollections:\n  - key: guides\n"))
	if err != nil || disabled.Integrations.LlmsTxt {
		t.Fatalf("llms_txt false should remain disabled: %+v err=%v", disabled, err)
	}
	if _, err := ParseAnswers([]byte("name: X\ndomain: x.com\nlang: en\nbogus: 1\ncollections:\n  - key: guides\n")); err == nil {
		t.Fatal("expected unknown field error")
	}
	for _, bad := range []string{
		"domain: x.com\nlang: en\ncollections:\n  - key: guides\n",
		"name: X\nlang: en\ncollections:\n  - key: guides\n",
		"name: X\ndomain: x.com\nlang: en\n",
		"name: X\ndomain: x.com\nlang: en\ncollections:\n  - key: Bad Key\n",
		"name: X\ndomain: x.com\nlang: en\nintegrations:\n  ga4: not-a-ga4\ncollections:\n  - key: guides\n",
		"name: X\ndomain: x.com\nlang: en\ncollections:\n  - key: guides\n    templates: [Bad Template]\n",
	} {
		if _, err := ParseAnswers([]byte(bad)); err == nil {
			t.Errorf("expected error for:\n%s", bad)
		}
	}
	dup := `name: X
domain: x.com
lang: en
collections:
  - key: guides
  - key: guides
`
	if _, err := ParseAnswers([]byte(dup)); err == nil {
		t.Error("expected duplicate collection error")
	}
}

func TestMergeSiteYAML(t *testing.T) {
	current := []byte(`# user comment
name: UserSite
domain: user.example
lang: en
theme: custom
collections:
  - key: guides
    base: /guides
    pageSize: 20
    tags: true
    templates: [article, comparison]
integrations:
  ga4: "G-ABCD1234"
  indexnow: true
pages: [home]
`)
	defaults := []byte(`name: DefaultSite
domain: example.com
lang: en
default_lang: en
collections:
  - key: guides
    base: /guides
    pageSize: 12
    tags: true
    templates: [article]
integrations:
  ga4: ""
  indexnow: false
  gsc_verification: token-xyz
pages: [home, about, docs]
`)
	merged, report, err := MergeSiteYAML(current, defaults)
	if err != nil {
		t.Fatalf("MergeSiteYAML: %v", err)
	}
	if got := strings.Join(report.Added, ","); !(strings.Contains(got, "default_lang") && strings.Contains(got, "integrations.gsc_verification")) {
		t.Errorf("added fields = %q", got)
	}
	if got := strings.Join(report.Removed, ","); got != "theme" {
		t.Errorf("removed fields = %q", got)
	}
	a, err := ParseAnswers(merged)
	if err != nil {
		t.Fatalf("merged invalid: %v\n%s", err, merged)
	}
	if a.Name != "UserSite" || a.Domain != "user.example" {
		t.Errorf("user values not preserved: %+v", a)
	}
	if a.Collections[0].PageSize != 20 || len(a.Collections[0].Templates) != 2 {
		t.Errorf("user collections not preserved: %+v", a.Collections[0])
	}
	if a.Integrations.IndexNow != true || a.Integrations.GA4 != "G-ABCD1234" {
		t.Errorf("user integrations not preserved: %+v", a.Integrations)
	}
	if a.Integrations.GSCVerification != "token-xyz" {
		t.Errorf("new nested default not added: %+v", a.Integrations)
	}
	if a.DefaultLang != "en" {
		t.Errorf("new top-level default not added: %+v", a)
	}
	if a.Theme != "default" {
		t.Errorf("removed field should normalize back to default: %q", a.Theme)
	}
	if len(a.Pages) != 1 || a.Pages[0] != "home" {
		t.Errorf("user pages should be preserved: %+v", a.Pages)
	}
	if !strings.Contains(string(merged), "# user comment") {
		t.Errorf("user top comment not preserved:\n%s", merged)
	}
}

func TestMergeSiteYAMLInvalidResult(t *testing.T) {
	current := []byte("name: X\ndomain: x.com\nlang: en\ncollections:\n  - key: guides\n")
	defaults := []byte("name: Y\ndomain: y.com\nlang: en\n")
	if _, _, err := MergeSiteYAML(current, defaults); err == nil {
		t.Fatal("expected error when merged document has no collections")
	}
}
