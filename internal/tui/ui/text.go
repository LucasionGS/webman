package ui

import (
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/textx"
	"github.com/charmbracelet/x/ansi"
)

// Truncate cuts s to at most w cells, ending with an ellipsis when it was cut.
func Truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	return ansi.Truncate(s, w, "…")
}

// PadRight pads s with spaces up to w cells (or truncates it).
func PadRight(s string, w int) string {
	s = Truncate(s, w)
	if n := w - lipgloss.Width(s); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}

// Safe makes untrusted plain text (log data, paths, user agents) printable: control characters become visible escapes.
func Safe(s string) string { return textx.Safe(s) }

// SafeStyled is Safe for text that may carry colour: SGR sequences pass, every other escape is neutralised.
func SafeStyled(s string) string { return textx.SafeStyled(s) }

// Plain removes ANSI styling from s.
func Plain(s string) string { return ansi.Strip(s) }

// Fit clips or pads s to exactly h lines, each truncated to w cells (not padded).
func Fit(s string, w, h int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > h {
		lines = lines[:h]
	}
	for i, l := range lines {
		lines[i] = Truncate(l, w)
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}

// Wrap breaks s into lines of at most w cells.
func Wrap(s string, w int) []string {
	if w <= 0 {
		return nil
	}
	var out []string
	for _, l := range strings.Split(s, "\n") {
		out = append(out, strings.Split(ansi.Wrap(l, w, ""), "\n")...)
	}
	return out
}

// Window returns the slice of lines visible at offset in a pane of height h
// and the offset clamped to the valid range.
func Window(lines []string, offset, h int) ([]string, int) {
	offset = max(0, min(offset, len(lines)-h))
	return lines[offset:min(len(lines), offset+h)], offset
}

// KeepVisible returns the scroll offset that keeps cursor visible in a window of h rows.
func KeepVisible(offset, cursor, h int) int {
	if cursor < offset {
		return cursor
	}
	if cursor >= offset+h {
		return cursor - h + 1
	}
	return offset
}

// YesNo formats a bool as "yes" or "no".
func YesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

// ErrorParts splits an error into the readable message, the multi-line
// detail (e.g. `nginx -t` output) and the hint of an apperr.Error.
func ErrorParts(err error) (message, detail, hint string) {
	ae := apperr.From(err)
	return ae.Message, strings.TrimRight(ae.Detail, "\n"), ae.Hint
}

// Fuzzy reports whether query matches text as a case-insensitive subsequence
// and scores the match (higher is better): consecutive and word-start matches
// score more, long gaps less.
func Fuzzy(query, text string) (score int, ok bool) {
	q := []rune(strings.ToLower(strings.TrimSpace(query)))
	if len(q) == 0 {
		return 0, true
	}
	t := []rune(strings.ToLower(text))
	qi, last := 0, -2
	for i, r := range t {
		if qi >= len(q) || r != q[qi] {
			continue
		}
		score += 10
		if i == last+1 {
			score += 15
		}
		if i == 0 || !unicode.IsLetter(t[i-1]) && !unicode.IsDigit(t[i-1]) {
			score += 12
		}
		last = i
		qi++
	}
	if qi < len(q) {
		return 0, false
	}
	return score - len(t)/8, true
}

// PlainWidth is the display width of s ignoring ANSI styling.
func PlainWidth(s string) int { return lipgloss.Width(s) }
