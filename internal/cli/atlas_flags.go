//go:build windows || linux || (darwin && cgo)

package cli

import (
	"strings"
	"unicode/utf8"
)

// splitFlag returns the flag emoji (two regional indicator letters) s
// starts with, and the rest of s, trimmed.
func splitFlag(s string) (flag, rest string) {
	a, n := utf8.DecodeRuneInString(s)
	b, m := utf8.DecodeRuneInString(s[n:])
	if !isRegional(a) || !isRegional(b) {
		return "", s
	}
	return s[:n+m], strings.TrimSpace(s[n+m:])
}

func isRegional(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

// flagCode turns a flag emoji back into its ISO country code.
func flagCode(flag string) string {
	var b strings.Builder
	for _, r := range flag {
		b.WriteRune('A' + r - 0x1F1E6)
	}
	return b.String()
}
