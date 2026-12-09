package views

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// History is the History view: recorded changes with diff; rollback via ConfirmMsg.
type History struct {
	ctx ui.Context
}

var _ ui.View = (*History)(nil)

// NewHistory creates the History view.
func NewHistory(ctx ui.Context) *History {
	return &History{ctx: ctx}
}

// ID implements ui.View.
func (v *History) ID() string { return "history" }

// Title implements ui.View.
func (v *History) Title() string { return "History" }

// Init implements ui.View.
func (v *History) Init() tea.Cmd {
	// TODO(builder)
	return nil
}

// Update implements ui.View.
func (v *History) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	// TODO(builder)
	return v, nil
}

// Render implements ui.View.
func (v *History) Render(width, height int) string {
	// TODO(builder)
	return "History"
}

// Keys implements ui.View.
func (v *History) Keys() []key.Binding { return nil }

// Commands implements ui.View.
func (v *History) Commands() []ui.Command { return nil }

// Capturing implements ui.View.
func (v *History) Capturing() bool { return false }
