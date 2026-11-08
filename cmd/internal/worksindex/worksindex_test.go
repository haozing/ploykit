package worksindex

// Contract tests for the static works catalog reader (docs/12 §5.6): missing
// catalog degrades to an empty list (never an error — the pages have their own
// empty states), unknown slug is notFound (caller maps to honest 404), and the
// DTO round-trip keeps the Go→TS camelCase field contract.

import (
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"testing/fstest"
)

// testLog 写入 io.Discard：断言走返回值，日志噪音不进测试输出。
var testLog = slog.New(slog.NewTextHandler(io.Discard, nil))

func catalogFS() fstest.MapFS {
	detail := `{
	  "slug": "sunset-cottage",
	  "title": "Sunset Cottage",
	  "author": "Cabin Player #4821",
	  "tags": ["cozy", "sunset"],
	  "remixCount": 7,
	  "derivedFrom": null,
	  "projectDocUrl": "/assets/works/sunset-cottage/project_doc.json",
	  "fullImage": "/assets/works/sunset-cottage/full.png",
	  "productImage": "/assets/works/sunset-cottage/product.png",
	  "stickers": [
	    {"index": 1, "label": "Sofa", "thumb": "/assets/works/sunset-cottage/thumbs/01.png", "renderMode": "billboard"},
	    {"index": 2, "label": "Rug", "thumb": "/assets/works/sunset-cottage/thumbs/02.png", "renderMode": "decal"}
	  ],
	  "print": {"boardWidthsMm": [300, 420, 500, 600], "paperPrintRoute": "home-a4", "whiteEdgeMm": 2, "factoryPdf": true}
	}`
	return fstest.MapFS{
		"index.json":                {Data: []byte(`{"works":[{"slug":"sunset-cottage","title":"Sunset Cottage","author":"Cabin Player #4821","tags":["cozy"],"remixCount":7,"cover":"/assets/works/sunset-cottage/cover.webp","templateId":"room_shell_B"}]}`)},
		"sunset-cottage/index.json": {Data: []byte(detail)},
	}
}

func TestListMissingCatalogIsNilNotError(t *testing.T) {
	reg := NewFS(fstest.MapFS{}, testLog)
	if got := reg.List(); got != nil {
		t.Fatalf("missing catalog: List = %v, want nil (empty-state degradation contract)", got)
	}
}

func TestListEmptyCatalogIsNil(t *testing.T) {
	reg := NewFS(fstest.MapFS{"index.json": {Data: []byte(`{"works":[]}`)}}, testLog)
	if got := reg.List(); len(got) != 0 {
		t.Fatalf("empty catalog: List = %v, want empty", got)
	}
}

func TestListSkipsSluglessEntries(t *testing.T) {
	reg := NewFS(fstest.MapFS{"index.json": {Data: []byte(`{"works":[{"title":"no slug"},{"slug":"ok"}]}`)}}, testLog)
	got := reg.List()
	if len(got) != 1 || got[0].Slug != "ok" {
		t.Fatalf("List = %+v, want only the slugged entry", got)
	}
}

func TestGetRoundTrip(t *testing.T) {
	reg := NewFS(catalogFS(), testLog)
	w, ok := reg.Get("sunset-cottage")
	if !ok {
		t.Fatal("Get(sunset-cottage) not found")
	}
	if w.Title != "Sunset Cottage" || len(w.Stickers) != 2 || w.Print == nil || !*w.Print.FactoryPDF {
		t.Fatalf("Get = %+v", w)
	}
	if w.DerivedFrom != nil {
		t.Fatalf("DerivedFrom = %v, want nil for original work", w.DerivedFrom)
	}
}

func TestGetRejectsPathFragmentsAndUnknown(t *testing.T) {
	reg := NewFS(catalogFS(), testLog)
	for _, slug := range []string{"", "../etc", "a/b", "nope"} {
		if _, ok := reg.Get(slug); ok {
			t.Fatalf("Get(%q) found, want reject", slug)
		}
	}
}

func TestDTOEmitsCamelCaseContract(t *testing.T) {
	reg := NewFS(catalogFS(), testLog)
	items := reg.List()
	if len(items) != 1 {
		t.Fatalf("List = %+v", items)
	}
	m := DTO(items[0])
	for _, key := range []string{"slug", "title", "author", "tags", "remixCount", "cover"} {
		if _, ok := m[key]; !ok {
			t.Fatalf("DTO missing %q (frontend contract in web/src/lib/works.ts): %v", key, m)
		}
	}
	w, _ := reg.Get("sunset-cottage")
	m = DTO(w)
	if _, ok := m["projectDocUrl"]; !ok {
		t.Fatalf("DTO missing projectDocUrl: %s", mustJSON(m, t))
	}
	if _, ok := m["derivedFrom"]; !ok {
		t.Fatalf("DTO missing derivedFrom (null must survive): %s", mustJSON(m, t))
	}
}

func mustJSON(v any, t *testing.T) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
