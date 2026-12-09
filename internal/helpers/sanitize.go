package helpers

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const maxCreditRunes = 64

var (
	inlineSpaceRe = regexp.MustCompile(`\s+`)
	creditEscaper = strings.NewReplacer(
		`\`, `\\`,
		`*`, `\*`,
		`_`, `\_`,
		`~`, `\~`,
		"`", "\\`",
		`|`, `\|`,
		`[`, `\[`,
		`]`, `\]`,
		`(`, `\(`,
		`)`, `\)`,
		`<`, `\<`,
		`>`, `\>`,
		`@`, "@\u200b",
	)
)

// sanitizeCredit collapses whitespace, clamps length, escapes Discord markdown
// characters, and inserts a zero-width space after "@" so untrusted usernames
// cannot trigger mentions (@everyone, @here, <@id>) or inject markdown links.
func sanitizeCredit(raw string) string {
	collapsed := strings.TrimSpace(inlineSpaceRe.ReplaceAllString(raw, " "))
	if collapsed == "" {
		return ""
	}

	clamped := TruncateRunes(collapsed, maxCreditRunes)
	return creditEscaper.Replace(clamped)
}

// TruncateRunes truncates s to at most max UTF-8 runes without splitting
// multi-byte characters, appending "..." when max > 3 and truncation occurs.
// Callers must pass max >= 0.
func TruncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}

	if max <= 3 {
		return string([]rune(s)[:max])
	}

	return string([]rune(s)[:max-3]) + "..."
}
