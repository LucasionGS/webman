package views

import (
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// placeholder is a view whose service is not built yet: it says what is coming.
type placeholder struct {
	ctx   ui.Context
	id    string
	title string
	lead  string
	items []string
}

var _ ui.View = (*placeholder)(nil)

func newPlaceholder(ctx ui.Context, id, title, lead string, items ...string) *placeholder {
	return &placeholder{ctx: ctx, id: id, title: title, lead: lead, items: items}
}

// ID implements ui.View.
func (v *placeholder) ID() string { return v.id }

// Title implements ui.View.
func (v *placeholder) Title() string { return v.title }

// Init implements ui.View.
func (v *placeholder) Init() tea.Cmd { return nil }

// Update implements ui.View.
func (v *placeholder) Update(msg tea.Msg) (ui.View, tea.Cmd) { return v, nil }

// Render implements ui.View.
func (v *placeholder) Render(width, height int) string {
	t := v.ctx.Theme
	lines := []string{t.Title.Render(v.title), "", t.Muted.Render("Coming in a later milestone."), ""}
	lines = append(lines, ui.Wrap(v.lead, width)...)
	lines = append(lines, "")
	for _, it := range v.items {
		lines = append(lines, ui.Wrap("  • "+it, width)...)
	}
	return strings.Join(lines, "\n")
}

// Keys implements ui.View.
func (v *placeholder) Keys() []key.Binding { return nil }

// Commands implements ui.View.
func (v *placeholder) Commands() []ui.Command { return nil }

// Capturing implements ui.View.
func (v *placeholder) Capturing() bool { return false }
