package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/LucasionGS/webman/internal/buildinfo"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// View implements tea.Model.
func (m *model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.WindowTitle = "webman"
	return v
}

// render lays out the sidebar (or the narrow header), main pane, banner, status bar and help bar.
func (m *model) render() string {
	w, h := m.width, m.height
	if w == 0 || h == 0 {
		return ""
	}
	if w < 40 || h < 8 {
		return "Terminal too small: webman needs at least 40x8."
	}
	t := m.ctx.Theme
	narrow := w < NARROW_WIDTH

	banner := m.renderBanner(w)
	bannerH := 0
	if banner != "" {
		bannerH = strings.Count(banner, "\n") + 1
	}
	headerH := 0
	if narrow {
		headerH = 1
	}
	mainH := h - 2 - bannerH - headerH
	sbW := 0
	if !narrow {
		sbW = SIDEBAR_WIDTH
	}
	// One column of padding on each side of the main pane.
	contentW := w - sbW - 2

	var body string
	switch {
	case m.modal != nil:
		body = m.renderModal(contentW, mainH)
	case m.overlay == overlayPalette:
		body = m.renderPalette(contentW, mainH)
	case m.overlay == overlayHelp:
		body = m.renderHelp(contentW, mainH)
	default:
		body = m.renderCurrent(contentW, mainH)
	}
	body = ui.Fit(body, contentW, mainH)

	var out []string
	if narrow {
		out = append(out, m.renderHeader(w))
	}
	bodyLines := strings.Split(body, "\n")
	if narrow {
		for _, l := range bodyLines {
			out = append(out, " "+l)
		}
	} else {
		side := m.renderSidebar(mainH)
		sep := t.Border.Render("│")
		for i, l := range bodyLines {
			out = append(out, side[i]+sep+" "+l)
		}
	}
	if banner != "" {
		out = append(out, banner)
	}
	out = append(out, m.renderStatus(w), m.renderHelpBar(w))
	return strings.Join(out, "\n")
}

// renderSidebar returns h lines of SIDEBAR_WIDTH-1 cells.
func (m *model) renderSidebar(h int) []string {
	t := m.ctx.Theme
	w := SIDEBAR_WIDTH - 1
	lines := []string{
		" " + t.Title.Render(ui.PadRight("webman", w-1)),
		" " + t.Muted.Render(ui.PadRight("v"+buildinfo.Version, w-1)),
		ui.PadRight("", w),
	}
	if m.wizard != nil {
		lines = append(lines, t.SidebarActive.Render(ui.PadRight(" ▸ Setup", w)))
	} else {
		for i, v := range m.views {
			label := fmt.Sprintf("%d %s", i+1, v.Title())
			if i == m.active {
				lines = append(lines, t.SidebarActive.Render(ui.PadRight(" ▸ "+label, w)))
			} else {
				lines = append(lines, t.SidebarItem.Render(ui.PadRight("   "+label, w)))
			}
		}
	}
	for len(lines) < h {
		lines = append(lines, ui.PadRight("", w))
	}
	return lines[:h]
}

// renderHeader is the one-line replacement for the sidebar on narrow terminals.
func (m *model) renderHeader(w int) string {
	t := m.ctx.Theme
	pos := "setup"
	title := "First-run setup"
	if m.wizard == nil {
		title = m.views[m.active].Title()
		pos = fmt.Sprintf("%d/%d", m.active+1, len(m.views))
	}
	head := " " + t.Title.Render("webman") + t.Muted.Render(" · ") + t.Accent.Render(title) + t.Muted.Render(" ("+pos+")")
	return ui.Truncate(head, w)
}

// renderStatus is the status bar: the transient message on the left, the version on the right.
func (m *model) renderStatus(w int) string {
	left := " " + ui.Plain(m.status.Text)
	if m.status.Error {
		left = " ✗ " + ui.Plain(m.status.Text)
	}
	if m.status.Text == "" {
		left = " Ready"
		if m.wizard != nil {
			left = " First-run setup"
		}
	}
	right := "webman " + buildinfo.Version + " "
	gap := w - len([]rune(left)) - len(right)
	if gap < 1 {
		return m.ctx.Theme.StatusBar.Render(ui.PadRight(left, w))
	}
	return m.ctx.Theme.StatusBar.Render(left + strings.Repeat(" ", gap) + right)
}

// renderHelpBar shows the view's key hints, then the global ones. Hints that do not fit are dropped from the end of the view's list.
func (m *model) renderHelpBar(w int) string {
	t := m.ctx.Theme
	hint := func(k, d string) string { return t.Key.Render(k) + " " + t.HelpBar.Render(d) }
	global := hint("?", "help")
	if m.wizard == nil {
		global += "  " + hint("ctrl+p", "palette") + "  " + hint("tab", "views")
	}
	global += "  " + hint("q", "quit")

	var parts []string
	for _, k := range m.current().Keys() {
		if k.Enabled() {
			parts = append(parts, m.hintFor(k, hint))
		}
	}
	line := " " + strings.Join(append(parts, global), "  ")
	for len(parts) > 0 && lipgloss.Width(line) > w {
		parts = parts[:len(parts)-1]
		line = " " + strings.Join(append(parts, global), "  ")
	}
	return ui.Truncate(line, w)
}

func (m *model) hintFor(k key.Binding, hint func(k, d string) string) string {
	return hint(k.Help().Key, k.Help().Desc)
}

// renderBanner is the dismissible error banner above the status bar, or "" when there is no error.
func (m *model) renderBanner(w int) string {
	if m.banner == nil {
		return ""
	}
	t := m.ctx.Theme
	inner := w - 4
	maxDetail := 6
	if w < NARROW_WIDTH {
		maxDetail = 3
	}
	lines := ui.Wrap(t.Error.Render("✗ ")+m.banner.Message, inner)
	if m.banner.Detail != "" {
		detail := strings.Split(strings.TrimRight(m.banner.Detail, "\n"), "\n")
		for i, l := range detail {
			if i == maxDetail {
				lines = append(lines, t.Muted.Render(fmt.Sprintf("  ... %d more lines", len(detail)-maxDetail)))
				break
			}
			lines = append(lines, t.Muted.Render("  "+ui.Truncate(l, inner-2)))
		}
	}
	if m.banner.Hint != "" {
		lines = append(lines, ui.Wrap(t.Accent.Render("→ ")+m.banner.Hint, inner)...)
	}
	lines = append(lines, t.Muted.Render("esc dismisses"))
	return t.Banner.Width(w).Render(strings.Join(lines, "\n"))
}

// renderCurrent draws the current view; a panic while rendering shows a message instead of killing the program.
func (m *model) renderCurrent(w, h int) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = m.ctx.Theme.Error.Render(fmt.Sprintf("The %s view failed to draw: %v", m.current().Title(), r))
		}
	}()
	return m.current().Render(w, h)
}
