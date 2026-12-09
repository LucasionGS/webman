package views

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// Sites is the Sites view: table: name, enabled, cert days, template. Keys: e edit, E enable/disable, d details, x remove, n new (site create form), l logs.
type Sites struct {
	ctx ui.Context
}

var _ ui.View = (*Sites)(nil)

// NewSites creates the Sites view.
func NewSites(ctx ui.Context) *Sites {
	return &Sites{ctx: ctx}
}

// ID implements ui.View.
func (v *Sites) ID() string { return "sites" }

// Title implements ui.View.
func (v *Sites) Title() string { return "Sites" }

// Init implements ui.View.
func (v *Sites) Init() tea.Cmd {
	// TODO(builder)
	return nil
}

// Update implements ui.View.
func (v *Sites) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	// TODO(builder)
	return v, nil
}

// Render implements ui.View.
func (v *Sites) Render(width, height int) string {
	// TODO(builder)
	return "Sites"
}

// Keys implements ui.View.
func (v *Sites) Keys() []key.Binding { return nil }

// Commands implements ui.View.
func (v *Sites) Commands() []ui.Command { return nil }

// Capturing implements ui.View.
func (v *Sites) Capturing() bool { return false }
