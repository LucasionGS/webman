package tui

import (
	tea "charm.land/bubbletea/v2"
)

// privAuthMsg asks the root to run `sudo -v` in the real terminal, then then().
type privAuthMsg struct{ then func() tea.Cmd }

// privDoneMsg is delivered when `sudo -v` returned.
type privDoneMsg struct {
	then func() tea.Cmd
	err  error
}

// privCmd makes sure sudo credentials are cached before then() runs. When
// the executor would ask for a password, the root suspends the TUI and runs
// `sudo -v` through tea.ExecProcess so the prompt appears in the real
// terminal. Otherwise then() runs straight away.
func (m *model) privCmd(then func() tea.Cmd) tea.Cmd {
	a := m.ctx.App
	ctx := m.ctx.Ctx
	return func() tea.Msg {
		if a.Priv.NeedsAuth(ctx) && a.Priv.AuthCmd() != nil {
			return privAuthMsg{then: then}
		}
		return runThen(then)()
	}
}

// authCmd suspends the TUI to run `sudo -v`.
func (m *model) authCmd(then func() tea.Cmd) tea.Cmd {
	c := m.ctx.App.Priv.AuthCmd()
	if c == nil {
		return runThen(then)
	}
	return tea.ExecProcess(c, func(err error) tea.Msg { return privDoneMsg{then: then, err: err} })
}

// runThen runs a continuation command and returns its message.
func runThen(then func() tea.Cmd) tea.Cmd {
	return func() tea.Msg {
		if then == nil {
			return nil
		}
		if cmd := then(); cmd != nil {
			return cmd()
		}
		return nil
	}
}
