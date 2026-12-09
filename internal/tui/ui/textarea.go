package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// TextArea is a small multi-line editor (no wrapping; long lines scroll horizontally).
type TextArea struct {
	Lines    []string
	Row, Col int
	offset   int
}

// NewTextArea creates an empty text area.
func NewTextArea() *TextArea { return &TextArea{Lines: []string{""}} }

// Value returns the text.
func (a *TextArea) Value() string { return strings.Join(a.Lines, "\n") }

// SetValue replaces the text and moves the cursor to its end.
func (a *TextArea) SetValue(s string) {
	a.Lines = strings.Split(s, "\n")
	a.Row = len(a.Lines) - 1
	a.Col = len([]rune(a.Lines[a.Row]))
}

func (a *TextArea) line() []rune { return []rune(a.Lines[a.Row]) }

// AtTop reports whether the cursor is on the first line.
func (a *TextArea) AtTop() bool { return a.Row == 0 }

// AtBottom reports whether the cursor is on the last line.
func (a *TextArea) AtBottom() bool { return a.Row == len(a.Lines)-1 }

// Update applies an editing key or paste and reports whether it was handled.
func (a *TextArea) Update(msg tea.Msg) bool {
	if p, ok := msg.(tea.PasteMsg); ok {
		a.insertText(strings.ReplaceAll(p.Content, "\r", ""))
		return true
	}
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return false
	}
	l := a.line()
	switch s := k.String(); s {
	case "left":
		if a.Col > 0 {
			a.Col--
		} else if a.Row > 0 {
			a.Row--
			a.Col = len(a.line())
		}
	case "right":
		if a.Col < len(l) {
			a.Col++
		} else if a.Row < len(a.Lines)-1 {
			a.Row++
			a.Col = 0
		}
	case "up":
		if a.Row > 0 {
			a.Row--
			a.Col = min(a.Col, len(a.line()))
		}
	case "down":
		if a.Row < len(a.Lines)-1 {
			a.Row++
			a.Col = min(a.Col, len(a.line()))
		}
	case "home", "ctrl+a":
		a.Col = 0
	case "end", "ctrl+e":
		a.Col = len(l)
	case "enter":
		a.insertText("\n")
	case "backspace", "ctrl+h":
		switch {
		case a.Col > 0:
			a.Lines[a.Row] = string(append(l[:a.Col-1], l[a.Col:]...))
			a.Col--
		case a.Row > 0:
			prev := []rune(a.Lines[a.Row-1])
			a.Lines[a.Row-1] = string(prev) + string(l)
			a.Lines = append(a.Lines[:a.Row], a.Lines[a.Row+1:]...)
			a.Row--
			a.Col = len(prev)
		}
	case "delete", "ctrl+d":
		switch {
		case a.Col < len(l):
			a.Lines[a.Row] = string(append(l[:a.Col], l[a.Col+1:]...))
		case a.Row < len(a.Lines)-1:
			a.Lines[a.Row] = string(l) + a.Lines[a.Row+1]
			a.Lines = append(a.Lines[:a.Row+1], a.Lines[a.Row+2:]...)
		}
	case "ctrl+u":
		a.Lines[a.Row] = string(l[a.Col:])
		a.Col = 0
	case "ctrl+k":
		a.Lines[a.Row] = string(l[:a.Col])
	default:
		if k.Text == "" || k.Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
			return false
		}
		a.insertText(k.Text)
	}
	return true
}

func (a *TextArea) insertText(s string) {
	l := a.line()
	head, tail := string(l[:a.Col]), string(l[a.Col:])
	parts := strings.Split(s, "\n")
	if len(parts) == 1 {
		a.Lines[a.Row] = head + s + tail
		a.Col += len([]rune(s))
		return
	}
	newLines := []string{head + parts[0]}
	newLines = append(newLines, parts[1:len(parts)-1]...)
	last := parts[len(parts)-1]
	newLines = append(newLines, last+tail)
	a.Lines = append(a.Lines[:a.Row], append(newLines, a.Lines[a.Row+1:]...)...)
	a.Row += len(parts) - 1
	a.Col = len([]rune(last))
}

// View renders h lines at width w, with the cursor drawn when focused.
func (a *TextArea) View(w, h int, focused bool) []string {
	a.offset = KeepVisible(a.offset, a.Row, h)
	a.offset = max(0, min(a.offset, len(a.Lines)-h))
	var out []string
	for i := a.offset; i < min(len(a.Lines), a.offset+h); i++ {
		l := []rune(a.Lines[i])
		start := 0
		if i == a.Row && a.Col >= w {
			start = a.Col - w + 1
		}
		if !(focused && i == a.Row) {
			out = append(out, Truncate(string(l[min(start, len(l)):]), w))
			continue
		}
		before := string(l[start:a.Col])
		cur, after := " ", ""
		if a.Col < len(l) {
			cur, after = string(l[a.Col]), string(l[a.Col+1:])
		}
		out = append(out, Truncate(before+lipgloss.NewStyle().Reverse(true).Render(cur)+after, w+2))
	}
	for len(out) < h {
		out = append(out, "")
	}
	return out
}
