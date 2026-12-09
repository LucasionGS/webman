package views

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// DNS is the DNS view: zones → records; columns and the proxied toggle follow dns.Capabilities.
type DNS struct {
	ctx ui.Context
}

var _ ui.View = (*DNS)(nil)

// NewDNS creates the DNS view.
func NewDNS(ctx ui.Context) *DNS {
	return &DNS{ctx: ctx}
}

// ID implements ui.View.
func (v *DNS) ID() string { return "dns" }

// Title implements ui.View.
func (v *DNS) Title() string { return "DNS" }

// Init implements ui.View.
func (v *DNS) Init() tea.Cmd {
	// TODO(builder)
	return nil
}

// Update implements ui.View.
func (v *DNS) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	// TODO(builder)
	return v, nil
}

// Render implements ui.View.
func (v *DNS) Render(width, height int) string {
	// TODO(builder)
	return "DNS"
}

// Keys implements ui.View.
func (v *DNS) Keys() []key.Binding { return nil }

// Commands implements ui.View.
func (v *DNS) Commands() []ui.Command { return nil }

// Capturing implements ui.View.
func (v *DNS) Capturing() bool { return false }
