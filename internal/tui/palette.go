package tui

import (
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/LucasionGS/webman/internal/tui/ui"
	"github.com/LucasionGS/webman/internal/webserver"
)

type overlayKind int

const (
	overlayNone overlayKind = iota
	overlayPalette
	overlayHelp
)

// paletteEntry is one command palette row.
type paletteEntry struct {
	title string
	run   func() tea.Cmd
}

// palette is the ctrl+p command palette: fuzzy search over views and actions.
type palette struct {
	input   *ui.Input
	entries []paletteEntry
	shown   []int // indexes into entries, best match first
	cursor  int
}

// openPalette builds the entries (views, the current view's commands, global actions) and shows the palette.
func (m *model) openPalette() {
	p := &palette{input: ui.NewInput("", 40)}
	p.input.Placeholder = "Type to search views and actions"
	for _, v := range m.views {
		id := v.ID()
		p.entries = append(p.entries, paletteEntry{title: "Go to " + v.Title(), run: func() tea.Cmd {
			return ui.Msg(ui.SwitchViewMsg{ID: id})
		}})
	}
	for _, c := range m.current().Commands() {
		p.entries = append(p.entries, paletteEntry{title: c.Title, run: c.Run})
	}
	for _, a := range []struct {
		title  string
		action webserver.Action
	}{
		{"Nginx: reload", webserver.ActionReload},
		{"Nginx: restart", webserver.ActionRestart},
		{"Nginx: start", webserver.ActionStart},
		{"Nginx: stop", webserver.ActionStop},
	} {
		action := a.action
		p.entries = append(p.entries, paletteEntry{title: a.title, run: func() tea.Cmd { return ui.NginxControl(m.ctx, action) }})
	}
	p.entries = append(p.entries,
		paletteEntry{title: "Nginx: test config", run: func() tea.Cmd { return ui.NginxTest(m.ctx) }},
		paletteEntry{title: "Help: show keys", run: func() tea.Cmd {
			m.overlay = overlayHelp
			return nil
		}},
		paletteEntry{title: "Quit", run: func() tea.Cmd { return tea.Quit }},
	)
	p.refilter()
	m.palette = p
	m.overlay = overlayPalette
}

// refilter recomputes the matches for the current query.
func (p *palette) refilter() {
	type scored struct{ idx, score int }
	var matches []scored
	for i, e := range p.entries {
		if score, ok := ui.Fuzzy(p.input.Value(), e.title); ok {
			matches = append(matches, scored{i, score})
		}
	}
	sort.SliceStable(matches, func(a, b int) bool { return matches[a].score > matches[b].score })
	p.shown = p.shown[:0]
	for _, s := range matches {
		p.shown = append(p.shown, s.idx)
	}
	p.cursor = 0
}

// paletteKey handles a key press while the palette is open.
func (m *model) paletteKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.palette
	switch msg.String() {
	case "esc", "ctrl+p":
		m.overlay = overlayNone
	case "enter":
		m.overlay = overlayNone
		if p.cursor < len(p.shown) {
			if run := p.entries[p.shown[p.cursor]].run; run != nil {
				return run()
			}
		}
	case "up", "ctrl+k", "shift+tab":
		p.cursor = max(0, p.cursor-1)
	case "down", "ctrl+j", "tab":
		p.cursor = min(len(p.shown)-1, p.cursor+1)
	default:
		if p.input.Update(msg) {
			p.refilter()
		}
	}
	return nil
}

// renderPalette draws the palette for the main pane of the given size.
func (m *model) renderPalette(w, h int) string {
	t := m.ctx.Theme
	p := m.palette
	boxW := max(30, min(64, w-4))
	inner := boxW - 6
	rows := max(3, min(10, h-8))
	p.input.Width = inner - 2

	lines := []string{t.Title.Render("Command palette"), t.Accent.Render("> ") + p.input.View(t), ""}
	start := max(0, p.cursor-rows+1)
	if len(p.shown) == 0 {
		lines = append(lines, t.Muted.Render("No matches."))
	}
	for i := start; i < min(len(p.shown), start+rows); i++ {
		title := ui.PadRight(p.entries[p.shown[i]].title, inner)
		if i == p.cursor {
			title = t.Selected.Render(title)
		}
		lines = append(lines, title)
	}
	lines = append(lines, "", t.Muted.Render(fmt.Sprintf("%d of %d  enter runs  esc closes", len(p.shown), len(p.entries))))
	box := t.Modal.Width(boxW).Render(strings.Join(lines, "\n"))
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, box)
}

// renderHelp draws the help overlay: global keys, then the current view's keys.
func (m *model) renderHelp(w, h int) string {
	t := m.ctx.Theme
	boxW := max(30, min(64, w-4))
	row := func(k, d string) string { return t.Key.Render(ui.PadRight(k, 12)) + d }

	lines := []string{t.Title.Render("Keys"), "", t.Header.Render("Everywhere"),
		row("tab", "next view (shift+tab: previous)"),
		row("1-9", "jump to a view"),
		row("ctrl+p", "command palette"),
		row("?", "this help"),
		row("q, ctrl+c", "quit"),
		row("esc", "dismiss an error or close a dialog"),
	}
	if keys := m.current().Keys(); len(keys) > 0 {
		lines = append(lines, "", t.Header.Render(m.current().Title()))
		for _, k := range keys {
			if !k.Enabled() {
				continue
			}
			lines = append(lines, row(k.Help().Key, k.Help().Desc))
		}
	}
	room := h - 6
	if len(lines) > room {
		lines = lines[:room]
	}
	lines = append(lines, "", t.Muted.Render("Press ? or esc to close."))
	box := t.Modal.Width(boxW).Render(strings.Join(lines, "\n"))
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, box)
}
