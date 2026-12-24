package pg

import "strings"

// EscapeLike makes s match literally inside a LIKE / ILIKE pattern: it
// prefixes the pattern metacharacters (`%`, `_`) and the escape character
// itself with a backslash — PostgreSQL's default LIKE escape, so the query
// side needs no ESCAPE clause.
//
// Splice the result between the wildcards the query adds
// (`'%' || $1 || '%'`); never escape the wildcards themselves. Without it a
// search box is a pattern box: `%` matches everything, `_` matches any
// character (an admin looking for a literal underscore gets every row that
// has one anywhere), and a term strung out of many `%` pairs turns every
// scanned row into a far more expensive pattern match — on an anonymous,
// unthrottled endpoint that is a cheap way to burn database CPU (zhanoo.com
// walkthrough, 2026-12-13: the public site search took `%` and `_` verbatim).
//
// Escaping is all this helper does. The term's length cap stays with the
// caller, because the right cap is per search box.
func EscapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	return strings.ReplaceAll(s, `_`, `\_`)
}
