// Package ui holds what the TUI root and every view share: the View
// interface, the Context handed to views, shared messages, the theme and
// reusable components. It imports app (for service access) and charm
// libraries; it never imports tui or tui/views.
package ui

import (
	"context"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/progress"
)

// Context is passed to every view constructor.
type Context struct {
	App   *app.App
	Theme *Theme
	// Ctx is cancelled when the TUI exits; long-running commands derive from it.
	Ctx context.Context
}

// View is one sidebar entry (Dashboard, Sites, Logs...). Views talk to
// services only through Context.App, always inside a tea.Cmd (never in
// Update or Render, which must not block).
//
// Extension point: a new view implements View and is added to views.All.
type View interface {
	// ID is a stable identifier, e.g. "sites".
	ID() string
	// Title is the sidebar label.
	Title() string
	// Init loads the view's data when it is first shown.
	Init() tea.Cmd
	// Update handles a message while the view is active (and broadcasts like Refresh/Resize).
	Update(msg tea.Msg) (View, tea.Cmd)
	// Render draws the main pane at the given size.
	Render(width, height int) string
	// Keys are the bindings shown in the help bar and `?` overlay.
	Keys() []key.Binding
	// Commands are the view's entries in the command palette.
	Commands() []Command
	// Capturing reports whether the view is consuming text input (global keys like q are then not intercepted).
	Capturing() bool
}

// Command is a command palette entry.
type Command struct {
	Title string // e.g. "Sites: enable selected"
	Run   func() tea.Cmd
}

//#region Messages shared between the root and views

// StatusMsg shows a transient message in the status bar.
type StatusMsg struct {
	Text  string
	Error bool
}

// ErrMsg reports a failed service call; the root shows it (message + hint) in the status bar or a modal for Validation errors.
type ErrMsg struct{ Err error }

// RefreshMsg asks the active view to reload its data.
type RefreshMsg struct{}

// SwitchViewMsg activates a view by ID (e.g. Dashboard → Logs for a site), with an optional argument.
type SwitchViewMsg struct {
	ID  string
	Arg string // e.g. a site name
}

// ConfirmMsg asks the root to show a [y/N] modal and, on yes, run OnYes.
type ConfirmMsg struct {
	Question string
	Detail   string // e.g. SQL preview or diff
	OnYes    func() tea.Cmd
}

// TaskMsg asks the root to run a long operation in the streaming output
// modal with a spinner. Run receives a Sink wired to the modal.
type TaskMsg struct {
	Title string
	Run   func(ctx context.Context, sink progress.Sink) error
	// Done is sent after Run returns (may be nil).
	Done func(err error) tea.Msg
}

// PrivMsg asks the root to make sure sudo credentials are cached (run
// App.Priv.AuthCmd via tea.ExecProcess when NeedsAuth) before Then runs.
type PrivMsg struct {
	Then func() tea.Cmd
}

// EditMsg asks the root to open the editor on content via tea.ExecProcess
// and deliver the result to OnDone (visudo-style re-edit is the view's job).
type EditMsg struct {
	Name    string
	Content []byte
	OnDone  func(edited []byte, changed bool, err error) tea.Msg
}

//#endregion
