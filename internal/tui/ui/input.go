package ui

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// Input is a single-line text input with a reverse-video block cursor. It
// replaces bubbles/textinput, which pulls in a clipboard dependency.
type Input struct {
	value []rune
	pos   int
	// Width is the number of cells the input occupies when rendered.
	Width int
	// Placeholder is shown while the value is empty.
	Placeholder string
	// Mask replaces every character when rendered (passwords); 0 = show the text.
	Mask rune
}

// NewInput creates an input holding value, with the cursor at its end.
func NewInput(value string, width int) *Input {
	i := &Input{Width: max(8, width)}
	i.SetValue(value)
	return i
}

// Value returns the current text.
func (i *Input) Value() string { return string(i.value) }

// SetValue replaces the text and moves the cursor to its end.
func (i *Input) SetValue(s string) {
	i.value = []rune(strings.ReplaceAll(s, "\n", " "))
	i.pos = len(i.value)
}

// Update applies a key press or paste to the input and reports whether it was an editing key.
func (i *Input) Update(msg tea.Msg) bool {
	switch msg := msg.(type) {
	case tea.PasteMsg:
		i.insert([]rune(strings.ReplaceAll(msg.Content, "\n", " ")))
		return true
	case tea.KeyPressMsg:
		switch msg.String() {
		case "left", "ctrl+b":
			i.pos = max(0, i.pos-1)
		case "right", "ctrl+f":
			i.pos = min(len(i.value), i.pos+1)
		case "home", "ctrl+a":
			i.pos = 0
		case "end", "ctrl+e":
			i.pos = len(i.value)
		case "backspace", "ctrl+h":
			if i.pos > 0 {
				i.value = append(i.value[:i.pos-1], i.value[i.pos:]...)
				i.pos--
			}
		case "delete", "ctrl+d":
			if i.pos < len(i.value) {
				i.value = append(i.value[:i.pos], i.value[i.pos+1:]...)
			}
		case "ctrl+u":
			i.value = i.value[i.pos:]
			i.pos = 0
		case "ctrl+k":
			i.value = i.value[:i.pos]
		case "ctrl+w", "alt+backspace":
			start := i.pos
			for start > 0 && unicode.IsSpace(i.value[start-1]) {
				start--
			}
			for start > 0 && !unicode.IsSpace(i.value[start-1]) {
				start--
			}
			i.value = append(i.value[:start], i.value[i.pos:]...)
			i.pos = start
		default:
			if msg.Text == "" || msg.Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
				return false
			}
			i.insert([]rune(msg.Text))
		}
		return true
	}
	return false
}

func (i *Input) insert(r []rune) {
	out := make([]rune, 0, len(i.value)+len(r))
	out = append(out, i.value[:i.pos]...)
	out = append(out, r...)
	out = append(out, i.value[i.pos:]...)
	i.value = out
	i.pos += len(r)
}

// View renders the input at its width, scrolling horizontally to keep the cursor visible.
func (i *Input) View(t *Theme) string {
	w := max(2, i.Width)
	if len(i.value) == 0 {
		return lipgloss.NewStyle().Reverse(true).Render(" ") + t.Muted.Render(Truncate(i.Placeholder, w-1))
	}
	shown := i.value
	if i.Mask != 0 {
		shown = []rune(strings.Repeat(string(i.Mask), len(i.value)))
	}
	start := 0
	if i.pos >= w {
		start = i.pos - w + 1
	}
	end := min(len(shown), start+w)
	before := string(shown[start:i.pos])
	cursor := " "
	after := ""
	if i.pos < len(shown) {
		cursor = string(shown[i.pos])
		after = string(shown[i.pos+1 : end])
	}
	return before + lipgloss.NewStyle().Reverse(true).Render(cursor) + after
}
