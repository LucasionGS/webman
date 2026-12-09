package views

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// Dashboard is the Dashboard view: nginx status, site count, certs expiring, 5xx-rate sparkline (app.Dashboard).
type Dashboard struct {
	ctx ui.Context
}

var _ ui.View = (*Dashboard)(nil)

// NewDashboard creates the Dashboard view.
func NewDashboard(ctx ui.Context) *Dashboard {
	return &Dashboard{ctx: ctx}
}

// ID implements ui.View.
func (v *Dashboard) ID() string { return "dashboard" }

// Title implements ui.View.
func (v *Dashboard) Title() string { return "Dashboard" }

// Init implements ui.View.
func (v *Dashboard) Init() tea.Cmd {
	// TODO(builder)
	return nil
}

// Update implements ui.View.
func (v *Dashboard) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	// TODO(builder)
	return v, nil
}

// Render implements ui.View.
func (v *Dashboard) Render(width, height int) string {
	// TODO(builder)
	return "Dashboard"
}

// Keys implements ui.View.
func (v *Dashboard) Keys() []key.Binding { return nil }

// Commands implements ui.View.
func (v *Dashboard) Commands() []ui.Command { return nil }

// Capturing implements ui.View.
func (v *Dashboard) Capturing() bool { return false }
