package views

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// Settings is the Settings view: config keys (config.Keys) editable inline; DNS provider and DB profile setup.
type Settings struct {
	ctx ui.Context
}

var _ ui.View = (*Settings)(nil)

// NewSettings creates the Settings view.
func NewSettings(ctx ui.Context) *Settings {
	return &Settings{ctx: ctx}
}

// ID implements ui.View.
func (v *Settings) ID() string { return "settings" }

// Title implements ui.View.
func (v *Settings) Title() string { return "Settings" }

// Init implements ui.View.
func (v *Settings) Init() tea.Cmd {
	// TODO(builder)
	return nil
}

// Update implements ui.View.
func (v *Settings) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	// TODO(builder)
	return v, nil
}

// Render implements ui.View.
func (v *Settings) Render(width, height int) string {
	// TODO(builder)
	return "Settings"
}

// Keys implements ui.View.
func (v *Settings) Keys() []key.Binding { return nil }

// Commands implements ui.View.
func (v *Settings) Commands() []ui.Command { return nil }

// Capturing implements ui.View.
func (v *Settings) Capturing() bool { return false }
