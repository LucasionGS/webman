// Package tui is the Bubble Tea terminal UI: a root model with a sidebar,
// the active view in the main pane, a status/help bar, a command palette
// (ctrl+p), a help overlay (?) and modals (confirm, streaming task output).
// It owns everything that needs the terminal: tea.ExecProcess for sudo -v
// and the editor.
//
// tui imports app, tui/ui and tui/views. cli never imports tui; main wires tui.Run in.
package tui

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/tui/ui"
	"github.com/LucasionGS/webman/internal/tui/views"
)

// Run starts the TUI and blocks until the user quits. When the app is not
// configured it starts in the first-run wizard.
func Run(ctx context.Context, a *app.App) error {
	uctx := ui.Context{App: a, Theme: ui.NewTheme(true), Ctx: ctx}
	m := newModel(uctx)
	_, err := tea.NewProgram(m, tea.WithContext(ctx)).Run()
	return err
}

// model is the root model.
type model struct {
	ctx    ui.Context
	views  []ui.View
	active int
	wizard ui.View // non-nil while the first-run wizard is shown

	width, height int
	status        ui.StatusMsg

	// TODO(builder): palette, help overlay, modal state (confirm / task with spinner + output lines).
}

func newModel(ctx ui.Context) *model {
	m := &model{ctx: ctx, views: views.All(ctx)}
	if !ctx.App.IsConfigured() {
		m.wizard = views.NewWizard(ctx)
	}
	return m
}

// current returns the wizard while it is shown, else the active sidebar view.
func (m *model) current() ui.View {
	if m.wizard != nil {
		return m.wizard
	}
	return m.views[m.active]
}

// Init implements tea.Model.
func (m *model) Init() tea.Cmd {
	// TODO(builder): request background colour (theme), init current view.
	return m.current().Init()
}

// Update implements tea.Model: global keys (q/ctrl+c quit unless Capturing,
// tab/shift+tab and 1-9 switch views, ctrl+p palette, ? help), shared ui
// messages (StatusMsg, ErrMsg, ConfirmMsg, TaskMsg, PrivMsg, EditMsg,
// SwitchViewMsg), then delegate to the current view.
func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" || (msg.String() == "q" && !m.current().Capturing()) {
			return m, tea.Quit
		}
	}
	// TODO(builder)
	v, cmd := m.current().Update(msg)
	if m.wizard != nil {
		m.wizard = v
	} else {
		m.views[m.active] = v
	}
	return m, cmd
}

// View implements tea.Model.
func (m *model) View() tea.View {
	// TODO(builder): sidebar + main pane + status/help bar, modals on top; adapt to m.width/m.height.
	v := tea.NewView(m.current().Render(m.width, m.height))
	v.AltScreen = true
	return v
}
