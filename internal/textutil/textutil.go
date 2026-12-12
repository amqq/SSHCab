// Package textutil shortens text without splitting UTF-8 characters, so
// cut strings stay valid in JSON, the database and the log.
package textutil

import "unicode/utf8"

// Clip returns s cut to at most n bytes at a character boundary.
func Clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 0 {
		return ""
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// Cut returns s cut to at most n bytes at a character boundary, followed
// by "…" when something was removed.
func Cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return Clip(s, n) + "…"
}

// Tail returns the last n bytes of s, starting at a character boundary,
// preceded by "…" when something was removed.
func Tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 0 {
		return "…"
	}
	from := len(s) - n
	for from < len(s) && !utf8.RuneStart(s[from]) {
		from++
	}
	return "…" + s[from:]
}
