package pg

import "testing"

func TestEscapeLike(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"empty stays empty — the `$1 = ''` no-filter checks keep working", "", ""},
		{"plain term is untouched", "alice", "alice"},
		{"percent becomes literal", "100%", `100\%`},
		{"underscore becomes literal", "under_score", `under\_score`},
		{"the escape character itself is escaped first", `a\b`, `a\\b`},
		{"a lone backslash cannot escape the wildcard the query appends", `\`, `\\`},
		{"everything at once", `50%_off\`, `50\%\_off\\`},
		{"a term made of wildcards only", "%%%___", `\%\%\%\_\_\_`},
		{"spaces and unicode pass through", "研究 计划", "研究 计划"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := EscapeLike(c.in); got != c.want {
				t.Errorf("EscapeLike(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// The reason the escape character is handled first: `a\b` must become a
// literal backslash followed by `b`, not an escaped `b` that swallows the
// next character of the term.
func TestEscapeLike_BackslashDoesNotSwallowTheNextCharacter(t *testing.T) {
	if got, want := EscapeLike(`a\%b`), `a\\\%b`; got != want {
		t.Errorf("EscapeLike(`a\\%%b`) = %q, want %q", got, want)
	}
}
