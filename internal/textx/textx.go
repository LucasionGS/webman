// Package textx makes untrusted text (log lines, request paths, user agents)
// safe to print to a terminal: control characters are shown as visible
// escapes instead of being interpreted, so data can't move the cursor, set the
// window title or write to the clipboard (OSC 52).
//
// textx imports nothing from webman.
package textx

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Safe returns s with everything a terminal could interpret replaced by a
// visible escape: C0 controls (tab, newline and carriage return as \t \n \r,
// the rest as \xHH), DEL, C1 controls (U+0080 to U+009F, as \xHH), bytes that
// are not valid UTF-8 (\xHH), and invisible or direction-changing Unicode
// (zero-width characters, bidi overrides, line and paragraph separators, as
// \uXXXX). Ordinary text, including non-ASCII, is returned unchanged.
func Safe(s string) string {
	return sanitize(s, false)
}

// SafeStyled is Safe for text that is allowed to carry colour: well formed SGR
// sequences (ESC [ params m) pass through, everything else is escaped. Use it
// for strings that mix data with styling; use Safe for plain data.
func SafeStyled(s string) string {
	return sanitize(s, true)
}

// sanitize implements Safe and SafeStyled.
func sanitize(s string, keepSGR bool) string {
	if !needsEscape(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 16)
	for i := 0; i < len(s); {
		if keepSGR && s[i] == 0x1b {
			if n := sgrLen(s[i:]); n > 0 {
				b.WriteString(s[i : i+n])
				i += n
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size <= 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case isInvisible(r):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

// needsEscape is the fast path: true when s holds anything sanitize would change.
func needsEscape(s string) bool {
	for i := 0; i < len(s); {
		c := s[i]
		if c < 0x20 || c == 0x7f {
			return true
		}
		if c < utf8.RuneSelf {
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size <= 1 || r <= 0x9f || isInvisible(r) {
			return true
		}
		i += size
	}
	return false
}

// isInvisible reports zero-width, bidi control and separator characters.
func isInvisible(r rune) bool {
	switch {
	case r >= 0x200b && r <= 0x200f, // zero-width space/joiners, LRM, RLM
		r >= 0x2028 && r <= 0x202e, // line and paragraph separators, bidi embeddings and overrides
		r >= 0x2060 && r <= 0x2064,
		r >= 0x2066 && r <= 0x2069, // bidi isolates
		r == 0xfeff:
		return true
	}
	return false
}

// sgrLen returns the length of the SGR sequence (ESC [ digits/;/: m) at the start of s, or 0.
func sgrLen(s string) int {
	if len(s) < 3 || s[0] != 0x1b || s[1] != '[' {
		return 0
	}
	for i := 2; i < len(s); i++ {
		switch c := s[i]; {
		case c == 'm':
			return i + 1
		case c >= '0' && c <= '9', c == ';', c == ':':
		default:
			return 0
		}
	}
	return 0
}
