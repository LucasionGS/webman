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
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/progress"
)

// Context is passed to every view constructor.
type Context struct {
	App   *app.App
	Theme *Theme
	// Ctx is cancelled when the TUI exits; long-running commands derive from it.
	Ctx context.Context
}

// Priv wraps a command that may call privileged services: the root first
// makes sure sudo credentials are cached (the password prompt appears in the
// real terminal), then runs then().
func Priv(then func() tea.Cmd) tea.Cmd {
	return func() tea.Msg { return PrivMsg{Then: then} }
}

// Guard runs fn and turns a panic into an error, so a bug in a service shows
// up in the error banner instead of killing the TUI.
func Guard(fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = apperr.Failed("Internal error: %v.", r).WithHint("Run webman with --trace and please report this issue.")
		}
	}()
	return fn()
}

// Err returns a command that reports err to the root (banner with the hint).
func Err(err error) tea.Cmd {
	return func() tea.Msg { return ErrMsg{Err: err} }
}

// Status returns a command that shows text in the status bar.
func Status(text string) tea.Cmd {
	return func() tea.Msg { return StatusMsg{Text: text} }
}

// Msg returns a command that delivers msg.
func Msg(msg tea.Msg) tea.Cmd {
	return func() tea.Msg { return msg }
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

// Leaver is implemented by views that hold resources (a running follow, a
// connection) that must be released when the user switches to another view.
type Leaver interface {
	Leave()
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

// ErrMsg reports a failed service call; the root shows it (message, detail and hint) in a dismissible banner.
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
	OnNo     func() tea.Cmd // optional; runs on "no" (not on esc)
}

// InputMsg asks the root to show a one-line text input modal; OnDone runs with the entered value.
type InputMsg struct {
	Title   string
	Prompt  string
	Initial string
	OnDone  func(value string) tea.Cmd
}

// InfoMsg asks the root to show a message modal that any key dismisses.
type InfoMsg struct {
	Title string
	Text  string
}

// WizardDoneMsg tells the root the first-run wizard finished and the normal views can be shown.
type WizardDoneMsg struct {
	Text string // status text, e.g. "Wrote /home/me/.config/webman/config.yaml."
}

// TaskMsg asks the root to run a long operation in the streaming output
// modal with a spinner. Run receives a Sink wired to the modal. The root makes
// sure sudo credentials are cached before Run starts.
type TaskMsg struct {
	Title string
	Run   func(ctx context.Context, sink progress.Sink) error
	// Done is sent after Run returns (may be nil). When it is set the view
	// reports the outcome itself; when nil the root shows a status line on
	// success and the error banner on failure.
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
