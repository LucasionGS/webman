package views

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// Databases is the Databases view: profile → db → table tree, row grid with paging/sort, inline edit with SQL preview (ConfirmMsg), SQL editor with history. Hides actions per db.Capabilities.
type Databases struct {
	ctx ui.Context
}

var _ ui.View = (*Databases)(nil)

// NewDatabases creates the Databases view.
func NewDatabases(ctx ui.Context) *Databases {
	return &Databases{ctx: ctx}
}

// ID implements ui.View.
func (v *Databases) ID() string { return "databases" }

// Title implements ui.View.
func (v *Databases) Title() string { return "Databases" }

// Init implements ui.View.
func (v *Databases) Init() tea.Cmd {
	// TODO(builder)
	return nil
}

// Update implements ui.View.
func (v *Databases) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	// TODO(builder)
	return v, nil
}

// Render implements ui.View.
func (v *Databases) Render(width, height int) string {
	// TODO(builder)
	return "Databases"
}

// Keys implements ui.View.
func (v *Databases) Keys() []key.Binding { return nil }

// Commands implements ui.View.
func (v *Databases) Commands() []ui.Command { return nil }

// Capturing implements ui.View.
func (v *Databases) Capturing() bool { return false }
