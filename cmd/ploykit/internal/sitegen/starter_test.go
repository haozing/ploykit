package sitegen

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/haozing/ploykit/content"
	"github.com/haozing/ploykit/templates"
)

// TestStarterContentExamplesParseAndUseDeclaredTemplates guards the shipped
// comparison/alternative starter content: each Markdown file must ingest
// cleanly (front matter + Entry.Data), target a template declared in the
// collection's site.yaml templates, and exercise the shared GEO fields
// (faqs / key_facts / last_verified).
func TestStarterContentExamplesParseAndUseDeclaredTemplates(t *testing.T) {
	siteFS := templates.SiteFS()
	siteYAML, err := fs.ReadFile(siteFS, PathSiteYAML)
	if err != nil {
		t.Fatal(err)
	}
	answers, err := ParseAnswers(siteYAML)
	if err != nil {
		t.Fatalf("ParseAnswers: %v", err)
	}
	declared := map[string]bool{}
	for _, col := range answers.Collections {
		for _, tpl := range col.Templates {
			declared[tpl] = true
		}
	}
	for _, want := range []string{"comparison", "alternative"} {
		if !declared[want] {
			t.Errorf("site.yaml default collection templates should declare %q", want)
		}
	}

	entries, err := fs.ReadDir(siteFS, "content-starters")
	if err != nil {
		t.Fatalf("template missing content-starters/: %v", err)
	}
	seenTemplates := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		name := "content-starters/" + entry.Name()
		data, err := fs.ReadFile(siteFS, name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		front, body, err := content.ParseIngest("text/markdown", data)
		if err != nil {
			t.Errorf("%s: ParseIngest: %v", name, err)
			continue
		}
		if err := content.ValidateFront(&front, answers.DefaultLang); err != nil {
			t.Errorf("%s: ValidateFront: %v", name, err)
			continue
		}
		if strings.TrimSpace(body) == "" {
			t.Errorf("%s: starter body is empty", name)
		}
		if !declared[front.Template] {
			t.Errorf("%s: template %q is not declared in site.yaml collections", name, front.Template)
		}
		seenTemplates[front.Template] = true
		for _, key := range []string{"faqs", "key_facts", "last_verified"} {
			if _, ok := front.Data[key]; !ok {
				t.Errorf("%s: data.%s missing", name, key)
			}
		}
		switch front.Template {
		case "comparison":
			if _, ok := front.Data["rows"]; !ok {
				t.Errorf("%s: comparison starter missing data.rows", name)
			}
		case "alternative":
			for _, key := range []string{"alternative_to", "summary", "best_for", "considerations"} {
				if _, ok := front.Data[key]; !ok {
					t.Errorf("%s: alternative starter missing data.%s", name, key)
				}
			}
		}
	}
	if !seenTemplates["comparison"] || !seenTemplates["alternative"] {
		t.Errorf("content-starters should cover comparison and alternative templates, got %v", seenTemplates)
	}
}
