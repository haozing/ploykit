package videoapp

import "testing"

// withDeclaredMime is the one place a node asset's declared type meets the
// browser. The cases are the contract: a declared type replaces the type of
// a data URI, everything else is returned exactly as it came.
func TestWithDeclaredMime(t *testing.T) {
	cases := []struct {
		name     string
		uri      string
		declared string
		want     string
	}{
		{"replaces an empty stored type's fallback",
			"data:application/octet-stream;base64,PHN2Zy8+", "image/svg+xml",
			"data:image/svg+xml;base64,PHN2Zy8+"},
		{"replaces a WRONG stored type (the uploader sent image/png)",
			"data:image/png;base64,PHN2Zy8+", "image/svg+xml",
			"data:image/svg+xml;base64,PHN2Zy8+"},
		{"keeps a parameter after the type",
			"data:text/plain;charset=utf-8;base64,QQ==", "image/svg+xml",
			"data:image/svg+xml;charset=utf-8;base64,QQ=="},
		{"leaves the URI alone when the package declared nothing",
			"data:image/png;base64,QQ==", "",
			"data:image/png;base64,QQ=="},
		{"leaves a storage URL alone (it is served with its own headers)",
			"/api/video/files/video/ws-demo/assets/a.png", "image/svg+xml",
			"/api/video/files/video/ws-demo/assets/a.png"},
		{"leaves an absolute URL alone",
			"https://cdn.example.com/a.png", "image/png",
			"https://cdn.example.com/a.png"},
		{"leaves a data URI with no ';' untouched",
			"data:application/octet-stream", "image/svg+xml",
			"data:application/octet-stream"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := withDeclaredMime(tc.uri, tc.declared); got != tc.want {
				t.Fatalf("withDeclaredMime(%q, %q)\n got %q\nwant %q", tc.uri, tc.declared, got, tc.want)
			}
		})
	}
}
