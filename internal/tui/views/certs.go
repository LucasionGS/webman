package views

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// Certs is the Certs view: certificate list with expiry; issue/renew/delete through TaskMsg.
type Certs struct {
	ctx ui.Context
}

var _ ui.View = (*Certs)(nil)

// NewCerts creates the Certs view.
func NewCerts(ctx ui.Context) *Certs {
	return &Certs{ctx: ctx}
}

// ID implements ui.View.
func (v *Certs) ID() string { return "certs" }

// Title implements ui.View.
func (v *Certs) Title() string { return "Certs" }

// Init implements ui.View.
func (v *Certs) Init() tea.Cmd {
	// TODO(builder)
	return nil
}

// Update implements ui.View.
func (v *Certs) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	// TODO(builder)
	return v, nil
}

// Render implements ui.View.
func (v *Certs) Render(width, height int) string {
	// TODO(builder)
	return "Certs"
}

// Keys implements ui.View.
func (v *Certs) Keys() []key.Binding { return nil }

// Commands implements ui.View.
func (v *Certs) Commands() []ui.Command { return nil }

// Capturing implements ui.View.
func (v *Certs) Capturing() bool { return false }
