// Package textx makes untrusted text safe to display.
package textx

import (
	"fmt"
	"strings"
	"unicode"
)

// hidden reports the characters that can disguise a text in a terminal:
// control characters, zero-width characters and bidirectional marks.
func hidden(r rune) bool {
	if r == '\n' || r == '\t' {
		return false
	}
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' || r == unicode.ReplacementChar
}

// HasHidden reports whether text holds characters that a review would miss.
func HasHidden(text string) bool { return strings.ContainsFunc(text, hidden) }

// Visible replaces those characters with their code.
func Visible(text string) string {
	if !HasHidden(text) {
		return text
	}
	var out strings.Builder
	for _, r := range text {
		if hidden(r) {
			fmt.Fprintf(&out, "<U+%04X>", r)
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}
