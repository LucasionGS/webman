package views

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/history"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// historyKeys are the History view's bindings.
var historyKeys = struct {
	Up, Down, PageUp, PageDown, Rollback, Refresh key.Binding
}{
	Up:       key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
	Down:     key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
	PageUp:   key.NewBinding(key.WithKeys("pgup", "shift+up"), key.WithHelp("pgup", "scroll diff up")),
	PageDown: key.NewBinding(key.WithKeys("pgdown", "shift+down"), key.WithHelp("pgdn", "scroll diff down")),
	Rollback: key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "roll back")),
	Refresh:  key.NewBinding(key.WithKeys("R", "ctrl+r"), key.WithHelp("R", "refresh")),
}

// historyListMsg delivers the entry list.
type historyListMsg struct {
	entries []history.Entry
	err     error
}

// historyDetailMsg delivers the diff of one entry.
type historyDetailMsg struct {
	detail *history.Detail
	err    error
}

// History is the History view: recorded changes with diff; rollback via ConfirmMsg.
type History struct {
	ctx ui.Context

	entries []history.Entry
	cursor  int
	detail  *history.Detail
	scroll  int
	loading bool
	err     error
}

var _ ui.View = (*History)(nil)

// NewHistory creates the History view.
func NewHistory(ctx ui.Context) *History {
	return &History{ctx: ctx}
}

// ID implements ui.View.
func (v *History) ID() string { return "history" }

// Title implements ui.View.
func (v *History) Title() string { return "History" }

// Init implements ui.View.
func (v *History) Init() tea.Cmd {
	return v.reload()
}

// reload fetches the entries (the history dir is root-only, so sudo first).
func (v *History) reload() tea.Cmd {
	v.loading = true
	return func() tea.Msg {
		return ui.PrivMsg{Then: func() tea.Cmd {
			return func() tea.Msg {
				entries, err := v.ctx.App.History.List(v.ctx.Ctx)
				return historyListMsg{entries: entries, err: err}
			}
		}}
	}
}

// loadDetail fetches the diff of the selected entry.
func (v *History) loadDetail() tea.Cmd {
	if v.cursor >= len(v.entries) {
		return nil
	}
	id := v.entries[v.cursor].ID
	return func() tea.Msg {
		d, err := v.ctx.App.History.Get(v.ctx.Ctx, id)
		return historyDetailMsg{detail: d, err: err}
	}
}

// rollback asks for confirmation, then restores the selected entry.
func (v *History) rollback() tea.Cmd {
	if v.cursor >= len(v.entries) {
		return nil
	}
	e := v.entries[v.cursor]
	detail := ""
	if v.detail != nil && v.detail.ID == e.ID {
		var parts []string
		for _, d := range v.detail.Diffs {
			if d.Unified != "" {
				parts = append(parts, d.Unified)
			}
		}
		detail = strings.Join(parts, "\n")
	}
	return func() tea.Msg {
		return ui.ConfirmMsg{
			Question: fmt.Sprintf("Restore %d path(s) to their state before %s?", len(e.Files), e.ID),
			Detail:   detail,
			OnYes: func() tea.Cmd {
				return func() tea.Msg {
					return ui.PrivMsg{Then: func() tea.Cmd {
						return func() tea.Msg {
							entry, err := v.ctx.App.History.Rollback(v.ctx.Ctx, e.ID)
							if err != nil {
								return ui.ErrMsg{Err: err}
							}
							return tea.BatchMsg{
								func() tea.Msg { return ui.StatusMsg{Text: "Rolled back " + e.ID + " as " + entry.ID + "."} },
								func() tea.Msg { return ui.RefreshMsg{} },
							}
						}
					}}
				}
			},
		}
	}
}

// Update implements ui.View.
func (v *History) Update(msg tea.Msg) (ui.View, tea.Cmd) {
	switch msg := msg.(type) {
	case ui.RefreshMsg:
		return v, v.reload()
	case historyListMsg:
		v.loading = false
		v.err = msg.err
		if msg.err != nil {
			return v, func() tea.Msg { return ui.ErrMsg{Err: msg.err} }
		}
		v.entries = msg.entries
		v.cursor = min(v.cursor, max(0, len(v.entries)-1))
		v.detail, v.scroll = nil, 0
		return v, v.loadDetail()
	case historyDetailMsg:
		if msg.err != nil {
			return v, func() tea.Msg { return ui.ErrMsg{Err: msg.err} }
		}
		if v.cursor < len(v.entries) && msg.detail != nil && msg.detail.ID == v.entries[v.cursor].ID {
			v.detail, v.scroll = msg.detail, 0
		}
	case tea.KeyPressMsg:
		switch {
		case key.Matches(msg, historyKeys.Up):
			if v.cursor > 0 {
				v.cursor--
				v.detail = nil
				return v, v.loadDetail()
			}
		case key.Matches(msg, historyKeys.Down):
			if v.cursor < len(v.entries)-1 {
				v.cursor++
				v.detail = nil
				return v, v.loadDetail()
			}
		case key.Matches(msg, historyKeys.PageUp):
			v.scroll = max(0, v.scroll-10)
		case key.Matches(msg, historyKeys.PageDown):
			v.scroll += 10
		case key.Matches(msg, historyKeys.Rollback):
			return v, v.rollback()
		case key.Matches(msg, historyKeys.Refresh):
			return v, v.reload()
		}
	}
	return v, nil
}

// Render implements ui.View.
func (v *History) Render(width, height int) string {
	t := v.ctx.Theme
	switch {
	case v.err != nil:
		return t.Error.Render("Could not load the history: " + v.err.Error())
	case v.loading && len(v.entries) == 0:
		return t.Muted.Render("Loading history...")
	case len(v.entries) == 0:
		return t.Muted.Render("No changes recorded yet.")
	}

	// Top: the entry list, at most a third of the height.
	listHeight := max(3, min(len(v.entries), height/3))
	start := max(0, min(v.cursor-listHeight/2, len(v.entries)-listHeight))
	var lines []string
	lines = append(lines, t.Header.Render(fmt.Sprintf("%-32s %-16s %-12s %s", "ID", "TIME", "STATUS", "SUMMARY")))
	for i := start; i < min(len(v.entries), start+listHeight); i++ {
		e := v.entries[i]
		row := fmt.Sprintf("%-32s %-16s %-12s %s", e.ID, e.Time.Local().Format("2006-01-02 15:04"), e.Status, e.Summary)
		row = historyTruncate(row, width)
		if i == v.cursor {
			row = t.Selected.Render(row)
		}
		lines = append(lines, row)
	}
	lines = append(lines, "")

	// Bottom: the diff of the selected entry against the current files.
	diffHeight := max(1, height-len(lines))
	var diff []string
	switch {
	case v.detail == nil:
		diff = []string{t.Muted.Render("Loading diff...")}
	default:
		for _, d := range v.detail.Diffs {
			if d.Unified == "" {
				continue
			}
			for _, l := range strings.Split(strings.TrimRight(d.Unified, "\n"), "\n") {
				l = historyTruncate(l, width)
				switch {
				case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
					diff = append(diff, t.Title.Render(l))
				case strings.HasPrefix(l, "@@"):
					diff = append(diff, t.Accent.Render(l))
				case strings.HasPrefix(l, "+"):
					diff = append(diff, t.OK.Render(l))
				case strings.HasPrefix(l, "-"):
					diff = append(diff, t.Error.Render(l))
				default:
					diff = append(diff, l)
				}
			}
		}
		if len(diff) == 0 {
			diff = []string{t.Muted.Render("The current files match the snapshot of this change.")}
		}
	}
	v.scroll = max(0, min(v.scroll, len(diff)-diffHeight))
	lines = append(lines, diff[v.scroll:min(len(diff), v.scroll+diffHeight)]...)
	return strings.Join(lines, "\n")
}

// historyTruncate cuts s to width runes.
func historyTruncate(s string, width int) string {
	r := []rune(s)
	if width <= 0 || len(r) <= width {
		return s
	}
	return string(r[:max(0, width-1)]) + "…"
}

// Keys implements ui.View.
func (v *History) Keys() []key.Binding {
	k := historyKeys
	return []key.Binding{k.Up, k.Down, k.PageUp, k.PageDown, k.Rollback, k.Refresh}
}

// Commands implements ui.View.
func (v *History) Commands() []ui.Command {
	return []ui.Command{
		{Title: "History: roll back selected change", Run: v.rollback},
		{Title: "History: refresh", Run: v.reload},
	}
}

// Capturing implements ui.View.
func (v *History) Capturing() bool { return false }
