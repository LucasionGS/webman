package views

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// Wizard is the Setup view: first-run wizard (not in the sidebar): analysis values with evidence, each editable, then app.Init. Shown by the root when !App.IsConfigured().
type Wizard struct {
	ctx ui.Context
}

var _ ui.View = (*Wizard)(nil)

// NewWizard creates the Setup view.
func NewWizard(ctx ui.Context) *Wizard {
	return &Wizard{ctx: ctx}
}

// ID implements ui.View.
func (v *Wizard) ID() string { return "wizard" }

// Title implements ui.View.
func (v *Wizard) Title() string { return "Setup" }

// Init implements ui.View.
func (v *Wizard) Init() tea.Cmd {
	// TODO(builder)
	return nil
}

// Update implements ui.View.
func (v *Wizard) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	// TODO(builder)
	return v, nil
}

// Render implements ui.View.
func (v *Wizard) Render(width, height int) string {
	// TODO(builder)
	return "Setup"
}

// Keys implements ui.View.
func (v *Wizard) Keys() []key.Binding { return nil }

// Commands implements ui.View.
func (v *Wizard) Commands() []ui.Command { return nil }

// Capturing implements ui.View.
func (v *Wizard) Capturing() bool { return false }
