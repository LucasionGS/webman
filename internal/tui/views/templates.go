package views

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// Templates is the Templates view: templates with availability and missing deps; source management.
type Templates struct {
	ctx ui.Context
}

var _ ui.View = (*Templates)(nil)

// NewTemplates creates the Templates view.
func NewTemplates(ctx ui.Context) *Templates {
	return &Templates{ctx: ctx}
}

// ID implements ui.View.
func (v *Templates) ID() string { return "templates" }

// Title implements ui.View.
func (v *Templates) Title() string { return "Templates" }

// Init implements ui.View.
func (v *Templates) Init() tea.Cmd {
	// TODO(builder)
	return nil
}

// Update implements ui.View.
func (v *Templates) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	// TODO(builder)
	return v, nil
}

// Render implements ui.View.
func (v *Templates) Render(width, height int) string {
	// TODO(builder)
	return "Templates"
}

// Keys implements ui.View.
func (v *Templates) Keys() []key.Binding { return nil }

// Commands implements ui.View.
func (v *Templates) Commands() []ui.Command { return nil }

// Capturing implements ui.View.
func (v *Templates) Capturing() bool { return false }
