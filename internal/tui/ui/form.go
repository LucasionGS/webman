package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// FieldKind is the kind of a form field.
type FieldKind int

const (
	FieldText   FieldKind = iota // a one-line text input
	FieldChoice                  // one of Choices, changed with left/right
	FieldToggle                  // on or off, changed with space
)

// Field is one row of a Form.
type Field struct {
	Key      string
	Label    string
	Kind     FieldKind
	Input    *Input   // FieldText
	Choices  []string // FieldChoice
	Index    int      // FieldChoice: selected choice
	On       bool     // FieldToggle
	Hint     string   // shown dimmed after the field
	Secret   bool     // FieldText: show the text as dots
	Required bool     // FieldText: must not be empty
}

// Form is a small vertical form: tab and the arrow keys move between fields,
// enter moves on (and submits on the last field), ctrl+s submits, esc cancels.
type Form struct {
	Title  string
	Fields []*Field
	Focus  int
	Err    string // validation message shown under the form
	// Height limits the rendered lines; with more fields than fit, the fields scroll around Focus. 0 = no limit.
	Height int
}

// NewForm creates a form with the given fields.
func NewForm(title string, fields ...*Field) *Form {
	return &Form{Title: title, Fields: fields}
}

// Text builds a text field.
func Text(key, label, value, hint string) *Field {
	return &Field{Key: key, Label: label, Kind: FieldText, Input: NewInput(value, 40), Hint: hint}
}

// Choice builds a choice field preselecting def (when it is one of the choices).
func Choice(key, label string, choices []string, def string) *Field {
	f := &Field{Key: key, Label: label, Kind: FieldChoice, Choices: choices}
	for i, c := range choices {
		if c == def {
			f.Index = i
		}
	}
	return f
}

// Toggle builds an on/off field.
func Toggle(key, label string, on bool, hint string) *Field {
	return &Field{Key: key, Label: label, Kind: FieldToggle, On: on, Hint: hint}
}

// Field returns the field with the key, or nil.
func (f *Form) Field(key string) *Field {
	for _, fl := range f.Fields {
		if fl.Key == key {
			return fl
		}
	}
	return nil
}

// Value returns the text of a text field, the selected choice, or "true"/"false" for a toggle.
func (f *Form) Value(key string) string {
	fl := f.Field(key)
	switch {
	case fl == nil:
		return ""
	case fl.Kind == FieldText:
		return strings.TrimSpace(fl.Input.Value())
	case fl.Kind == FieldChoice && fl.Index < len(fl.Choices):
		return fl.Choices[fl.Index]
	case fl.Kind == FieldToggle && fl.On:
		return "true"
	}
	return "false"
}

// On returns the state of a toggle field.
func (f *Form) On(key string) bool { return f.Value(key) == "true" }

// Validate checks the required fields and returns the first problem ("" = fine).
func (f *Form) Validate() string {
	for _, fl := range f.Fields {
		if fl.Required && fl.Kind == FieldText && strings.TrimSpace(fl.Input.Value()) == "" {
			return fl.Label + " is required."
		}
	}
	return ""
}

// Update handles a key press or paste. submit is true when the form was completed, cancel when it was abandoned.
func (f *Form) Update(msg tea.Msg) (submit, cancel bool) {
	if len(f.Fields) == 0 {
		return false, false
	}
	fl := f.Fields[f.Focus]
	if p, ok := msg.(tea.PasteMsg); ok && fl.Kind == FieldText {
		fl.Input.Update(p)
		return false, false
	}
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return false, false
	}
	switch s := k.String(); s {
	case "esc":
		return false, true
	case "ctrl+s":
		return true, false
	case "tab", "down":
		f.Focus = (f.Focus + 1) % len(f.Fields)
	case "shift+tab", "up":
		f.Focus = (f.Focus + len(f.Fields) - 1) % len(f.Fields)
	case "enter":
		if f.Focus == len(f.Fields)-1 {
			return true, false
		}
		f.Focus++
	default:
		switch fl.Kind {
		case FieldText:
			fl.Input.Update(msg)
		case FieldChoice:
			switch s {
			case "left", "h":
				fl.Index = (fl.Index + len(fl.Choices) - 1) % len(fl.Choices)
			case "right", "l", "space":
				fl.Index = (fl.Index + 1) % len(fl.Choices)
			}
		case FieldToggle:
			if s == "space" || s == "left" || s == "right" {
				fl.On = !fl.On
			}
		}
	}
	return false, false
}

// View renders the form into lines of at most width cells.
func (f *Form) View(t *Theme, width int) []string {
	labelW := 8
	for _, fl := range f.Fields {
		labelW = max(labelW, len([]rune(fl.Label)))
	}
	var lines []string
	if f.Title != "" {
		lines = append(lines, t.Title.Render(f.Title), "")
	}
	lo, hi := 0, len(f.Fields)
	if f.Height > 0 {
		room := max(3, f.Height-len(lines)-2-min(2, len(f.Err)))
		if room < hi {
			lo = max(0, min(f.Focus-room/2, hi-room))
			hi = lo + room
		}
	}
	if lo > 0 {
		lines = append(lines, t.Muted.Render(fmt.Sprintf("  ↑ %d more", lo)))
	}
	for i := lo; i < hi; i++ {
		fl := f.Fields[i]
		focused := i == f.Focus
		label := PadRight(fl.Label, labelW)
		if focused {
			label = t.Accent.Render(label)
		} else {
			label = t.Muted.Render(label)
		}
		var body string
		switch fl.Kind {
		case FieldText:
			fl.Input.Mask = 0
			if fl.Secret {
				fl.Input.Mask = '•'
			}
			fl.Input.Width = max(10, width-labelW-4)
			if focused {
				body = fl.Input.View(t)
			} else {
				body = fl.Input.Value()
				if fl.Secret {
					body = strings.Repeat("•", len([]rune(body)))
				}
				if body == "" {
					body = t.Muted.Render(Truncate(fl.Hint, width-labelW-4))
				}
			}
		case FieldChoice:
			body = "‹ " + fl.Choices[fl.Index] + " ›"
		case FieldToggle:
			body = "[ ]"
			if fl.On {
				body = "[x]"
			}
		}
		line := label + "  " + body
		if fl.Kind != FieldText && fl.Hint != "" {
			line += "  " + t.Muted.Render(fl.Hint)
		}
		lines = append(lines, Truncate(line, width))
	}
	if hi < len(f.Fields) {
		lines = append(lines, t.Muted.Render(fmt.Sprintf("  ↓ %d more", len(f.Fields)-hi)))
	}
	if f.Err != "" {
		lines = append(lines, "")
		for _, l := range Wrap(f.Err, max(10, width-2)) {
			lines = append(lines, t.Error.Render("✗ "+l))
		}
	}
	lines = append(lines, "", t.Muted.Render("tab next field · enter next/submit · ctrl+s submit · esc cancel"))
	return lines
}
