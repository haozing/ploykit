package dims

import (
	"reflect"
	"testing"
)

func TestNormalize(t *testing.T) {
	cases := []struct {
		name    string
		in      []string
		want    []string
		wantErr bool
	}{
		{name: "empty", in: nil, want: []string{}},
		{name: "canonical order", in: []string{"device", "country"}, want: []string{"country", "device"}},
		{name: "case and spaces", in: []string{" Country ", "COUNTRY", "Device"}, want: []string{"country", "device"}},
		{name: "blanks ignored", in: []string{"", "  "}, want: []string{}},
		{name: "country only", in: []string{"country"}, want: []string{"country"}},
		{name: "unknown", in: []string{"browser"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Normalize(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestDimensionKeyTable pins the canonical dimension_key format.
func TestDimensionKeyTable(t *testing.T) {
	cases := []struct {
		name    string
		enabled []string
		values  map[string]string
		want    string
	}{
		{name: "no optional dims", enabled: nil, values: nil, want: ""},
		{name: "empty slice", enabled: []string{}, values: map[string]string{"country": "USA"}, want: ""},
		{name: "country only", enabled: []string{"country"}, values: map[string]string{"country": "USA"}, want: "country=USA"},
		{name: "device only", enabled: []string{"device"}, values: map[string]string{"device": "DESKTOP"}, want: "device=DESKTOP"},
		{name: "both canonical order", enabled: []string{"country", "device"}, values: map[string]string{"country": "USA", "device": "DESKTOP"}, want: "country=USA|device=DESKTOP"},
		{name: "both reversed input order", enabled: []string{"device", "country"}, values: map[string]string{"country": "USA", "device": "DESKTOP"}, want: "country=USA|device=DESKTOP"},
		{name: "value normalized", enabled: []string{"country", "device"}, values: map[string]string{"country": " usa ", "device": "desktop"}, want: "country=USA|device=DESKTOP"},
		{name: "country empty value", enabled: []string{"country"}, values: map[string]string{}, want: "country="},
		{name: "both empty values", enabled: []string{"country", "device"}, values: nil, want: "country=|device="},
		{name: "disabled dim value ignored", enabled: []string{"country"}, values: map[string]string{"country": "USA", "device": "MOBILE"}, want: "country=USA"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Key(tc.enabled, tc.values)
			if got != tc.want {
				t.Fatalf("Key(%v, %v) = %q, want %q", tc.enabled, tc.values, got, tc.want)
			}
		})
	}
}

// TestDimensionKeyNoCollisions checks that semantically different dimension
// configurations never share a dimension_key.
func TestDimensionKeyNoCollisions(t *testing.T) {
	scenarios := map[string]string{
		"none":                          Key(nil, nil),
		"country USA":                   Key([]string{"country"}, map[string]string{"country": "USA"}),
		"device DESKTOP":                Key([]string{"device"}, map[string]string{"device": "DESKTOP"}),
		"country+device USA DESKTOP":    Key([]string{"country", "device"}, map[string]string{"country": "USA", "device": "DESKTOP"}),
		"country empty":                 Key([]string{"country"}, map[string]string{"country": ""}),
		"country+device empty":          Key([]string{"country", "device"}, nil),
		"country value DESKTOP":         Key([]string{"country"}, map[string]string{"country": "DESKTOP"}),
		"device empty":                  Key([]string{"device"}, map[string]string{"device": ""}),
		"country+device USA deviceNone": Key([]string{"country", "device"}, map[string]string{"country": "USA", "device": ""}),
	}
	seen := make(map[string]string, len(scenarios))
	for name, key := range scenarios {
		if prev, dup := seen[key]; dup {
			t.Fatalf("collision: %q produced by both %q and %q", key, prev, name)
		}
		seen[key] = name
	}

	// Equivalent inputs must produce identical keys.
	if Key([]string{"device", "country"}, map[string]string{"country": "USA", "device": "DESKTOP"}) !=
		Key([]string{"country", "device"}, map[string]string{"country": "USA", "device": "DESKTOP"}) {
		t.Fatal("dimension order must not change the key")
	}
	if Key([]string{"country"}, map[string]string{"country": " usa "}) !=
		Key([]string{"country"}, map[string]string{"country": "USA"}) {
		t.Fatal("case/space normalization must be stable")
	}
}
