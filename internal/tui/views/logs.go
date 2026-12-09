package views

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// Logs is the Logs view: live tail with a filter bar (logs.Filter) and a stats tab (top paths/IPs/status). SwitchViewMsg.Arg selects the site.
type Logs struct {
	ctx ui.Context
}

var _ ui.View = (*Logs)(nil)

// NewLogs creates the Logs view.
func NewLogs(ctx ui.Context) *Logs {
	return &Logs{ctx: ctx}
}

// ID implements ui.View.
func (v *Logs) ID() string { return "logs" }

// Title implements ui.View.
func (v *Logs) Title() string { return "Logs" }

// Init implements ui.View.
func (v *Logs) Init() tea.Cmd {
	// TODO(builder)
	return nil
}

// Update implements ui.View.
func (v *Logs) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	// TODO(builder)
	return v, nil
}

// Render implements ui.View.
func (v *Logs) Render(width, height int) string {
	// TODO(builder)
	return "Logs"
}

// Keys implements ui.View.
func (v *Logs) Keys() []key.Binding { return nil }

// Commands implements ui.View.
func (v *Logs) Commands() []ui.Command { return nil }

// Capturing implements ui.View.
func (v *Logs) Capturing() bool { return false }
