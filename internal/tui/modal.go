package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

type modalKind int

const (
	modalNone modalKind = iota
	modalConfirm
	modalInput
	modalInfo
	modalTask
)

// modal is the dialog on top of the main pane: confirm, text input, info or running task.
type modal struct {
	kind   modalKind
	title  string
	text   string
	detail string
	scroll int

	onYes, onNo func() tea.Cmd
	input       *ui.Input
	onInput     func(string) tea.Cmd
}

func (m *model) openConfirm(msg ui.ConfirmMsg) {
	m.modal = &modal{kind: modalConfirm, title: "Confirm", text: msg.Question, detail: msg.Detail, onYes: msg.OnYes, onNo: msg.OnNo}
}

func (m *model) openInput(msg ui.InputMsg) {
	m.modal = &modal{kind: modalInput, title: msg.Title, text: msg.Prompt, input: ui.NewInput(msg.Initial, 40), onInput: msg.OnDone}
}

// modalKey handles a key press while a modal is open.
func (m *model) modalKey(msg tea.KeyPressMsg) tea.Cmd {
	md := m.modal
	key := msg.String()
	switch md.kind {
	case modalConfirm:
		switch key {
		case "y", "Y":
			m.modal = nil
			if md.onYes != nil {
				return md.onYes()
			}
		case "n", "N":
			m.modal = nil
			if md.onNo != nil {
				return md.onNo()
			}
		case "esc":
			m.modal = nil
		case "up", "k":
			md.scroll = max(0, md.scroll-1)
		case "down", "j":
			md.scroll++
		case "pgup":
			md.scroll = max(0, md.scroll-10)
		case "pgdown":
			md.scroll += 10
		}
	case modalInput:
		switch key {
		case "enter":
			m.modal = nil
			if md.onInput != nil {
				return md.onInput(md.input.Value())
			}
		case "esc":
			m.modal = nil
		default:
			md.input.Update(msg)
		}
	case modalInfo:
		m.modal = nil
	case modalTask:
		if key == "esc" && m.task != nil && !m.task.cancelled {
			m.task.cancel()
			m.task.cancelled = true
		}
	}
	return nil
}

// renderModal draws the modal box for the main pane of the given size.
func (m *model) renderModal(w, h int) string {
	t := m.ctx.Theme
	md := m.modal
	boxW := max(30, min(76, w-4))
	inner := boxW - 6 // border + padding
	var lines []string

	switch md.kind {
	case modalConfirm:
		lines = append(lines, t.Title.Render("Confirm"), "")
		for _, l := range ui.Wrap(md.text, inner) {
			lines = append(lines, l)
		}
		if md.detail != "" {
			detail := strings.Split(strings.TrimRight(md.detail, "\n"), "\n")
			room := max(3, h-len(lines)-9)
			var wrapped []string
			for _, l := range detail {
				if strings.HasPrefix(l, "+") || strings.HasPrefix(l, "-") || strings.HasPrefix(l, "@") {
					wrapped = append(wrapped, ui.Truncate(l, inner))
				} else {
					wrapped = append(wrapped, ui.Wrap(l, inner)...)
				}
			}
			detail = wrapped
			shown, off := ui.Window(detail, md.scroll, room)
			md.scroll = off
			lines = append(lines, "")
			for _, l := range shown {
				lines = append(lines, m.detailLine(l))
			}
			if len(detail) > room {
				lines = append(lines, t.Muted.Render(fmt.Sprintf("(%d-%d of %d lines, up/down scrolls)", off+1, off+len(shown), len(detail))))
			}
		}
		lines = append(lines, "", t.Key.Render("y")+" yes   "+t.Key.Render("n")+" no   "+t.Muted.Render("esc cancel"))
	case modalInput:
		lines = append(lines, t.Title.Render(md.title), "")
		lines = append(lines, ui.Wrap(md.text, inner)...)
		md.input.Width = inner
		lines = append(lines, md.input.View(t), "", t.Key.Render("enter")+" ok   "+t.Muted.Render("esc cancel"))
	case modalInfo:
		lines = append(lines, t.Title.Render(md.title), "")
		lines = append(lines, ui.Wrap(md.text, inner)...)
		lines = append(lines, "", t.Muted.Render("Press any key to close."))
	case modalTask:
		lines = append(lines, m.spinnerFrame()+" "+t.Title.Render(md.title), "")
		room := max(3, min(12, h-9))
		var out []string
		if m.task != nil {
			out = m.task.lines
		}
		if len(out) > room {
			out = out[len(out)-room:]
		}
		for _, l := range out {
			l = ui.Truncate(l, inner)
			if strings.HasPrefix(l, "  ") {
				l = t.Muted.Render(l)
			}
			lines = append(lines, l)
		}
		hint := "esc cancels"
		if m.task != nil && m.task.cancelled {
			hint = "cancelling..."
		}
		lines = append(lines, "", t.Muted.Render(hint))
	}
	box := t.Modal.Width(boxW).Render(strings.Join(lines, "\n"))
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, box)
}

// detailLine colours a diff line (+ green, - red, @@ accent).
func (m *model) detailLine(l string) string {
	t := m.ctx.Theme
	switch {
	case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
		return t.Title.Render(l)
	case strings.HasPrefix(l, "@@"):
		return t.Accent.Render(l)
	case strings.HasPrefix(l, "+"):
		return t.OK.Render(l)
	case strings.HasPrefix(l, "-"):
		return t.Error.Render(l)
	}
	return l
}
