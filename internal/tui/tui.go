// Package tui is the Bubble Tea terminal UI: a root model with a sidebar,
// the active view in the main pane, a status/help bar, a command palette
// (ctrl+p), a help overlay (?) and modals (confirm, text input, streaming
// task output). It owns everything that needs the terminal: tea.ExecProcess
// for sudo -v and the editor.
//
// tui imports app, tui/ui and tui/views. cli never imports tui; main wires tui.Run in.
package tui

import (
	"context"
	"os"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/tui/ui"
	"github.com/LucasionGS/webman/internal/tui/views"
	"github.com/charmbracelet/x/term"
)

// Layout constants.
const (
	SIDEBAR_WIDTH   = 18 // sidebar cells including its right border column
	NARROW_WIDTH    = 80 // below this the sidebar collapses into a header line
	STATUS_DURATION = 6 * time.Second
)

// Run starts the TUI and blocks until the user quits. When the app is not
// configured it starts in the first-run wizard.
func Run(ctx context.Context, a *app.App) error {
	color := hasColor()
	theme := ui.NewTheme(true)
	if !color {
		theme = ui.NewPlainTheme()
	}
	uctx := ui.Context{App: a, Theme: theme, Ctx: ctx}
	m := newModel(uctx)
	m.color = color
	_, err := tea.NewProgram(m, tea.WithContext(ctx)).Run()
	return err
}

// hasColor reports whether the output is a colour terminal (not NO_COLOR, not TERM=dumb, a TTY).
func hasColor() bool {
	if _, ok := os.LookupEnv("NO_COLOR"); ok {
		return false
	}
	if t := os.Getenv("TERM"); t == "dumb" || t == "" {
		return false
	}
	return term.IsTerminal(os.Stdout.Fd())
}

// model is the root model.
type model struct {
	ctx    ui.Context
	views  []ui.View
	active int
	wizard ui.View // non-nil while the first-run wizard is shown
	color  bool

	width, height int

	// Status bar and error banner
	status   ui.StatusMsg
	statusID int
	banner   *apperr.Error

	// Overlays
	overlay overlayKind
	palette *palette
	modal   *modal

	// Running long operation
	spin spinner.Model
	task *taskRun
	next int // id source for tasks
}

func newModel(ctx ui.Context) *model {
	m := &model{ctx: ctx, views: views.All(ctx), spin: spinner.New(spinner.WithSpinner(spinner.MiniDot))}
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

// setCurrent stores the view returned by an Update.
func (m *model) setCurrent(v ui.View) {
	if m.wizard != nil {
		m.wizard = v
	} else {
		m.views[m.active] = v
	}
}

// Init implements tea.Model.
func (m *model) Init() tea.Cmd {
	cmds := []tea.Cmd{safe(m.current().Init())}
	if m.color {
		cmds = append(cmds, tea.RequestBackgroundColor)
	}
	return tea.Batch(cmds...)
}

// Update implements tea.Model: global keys, shared ui messages (StatusMsg,
// ErrMsg, ConfirmMsg, InputMsg, InfoMsg, TaskMsg, PrivMsg, EditMsg,
// SwitchViewMsg, WizardDoneMsg), then delegates to the current view.
func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case tea.BackgroundColorMsg:
		if m.color {
			*m.ctx.Theme = *ui.NewTheme(msg.IsDark())
		}
		return m, nil
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case tea.PasteMsg:
		return m.handlePaste(msg)

	// Shared messages
	case ui.StatusMsg:
		return m, m.setStatus(msg)
	case statusClearMsg:
		if msg.id == m.statusID {
			m.status = ui.StatusMsg{}
		}
		return m, nil
	case ui.ErrMsg:
		return m, m.setError(msg.Err)
	case ui.ConfirmMsg:
		m.openConfirm(msg)
		return m, nil
	case ui.InputMsg:
		m.openInput(msg)
		return m, nil
	case ui.InfoMsg:
		m.modal = &modal{kind: modalInfo, title: msg.Title, text: msg.Text}
		return m, nil
	case ui.PrivMsg:
		return m, safe(m.privCmd(msg.Then))
	case privAuthMsg:
		return m, m.authCmd(msg.then)
	case privDoneMsg:
		if msg.err != nil {
			return m, m.setError(apperr.Wrap(apperr.NeedsSudo, msg.err, "Could not get sudo credentials.").
				WithHint("Run `sudo -v` in a terminal, or add the NOPASSWD sudoers line from the README."))
		}
		return m, safe(runThen(msg.then))
	case ui.EditMsg:
		return m, m.editCmd(msg)
	case ui.SwitchViewMsg:
		return m, m.switchByID(msg)
	case ui.WizardDoneMsg:
		m.wizard = nil
		text := msg.Text
		if text == "" {
			text = "webman is configured."
		}
		return m, tea.Batch(m.setStatus(ui.StatusMsg{Text: text}), safe(m.views[m.active].Init()))

	// Long operations
	case ui.TaskMsg:
		return m, safe(m.privCmd(func() tea.Cmd { return ui.Msg(taskStartMsg{def: msg}) }))
	case taskStartMsg:
		return m, m.startTask(msg.def)
	case taskEvent:
		return m, m.taskEvent(msg)
	case spinner.TickMsg:
		if m.task == nil {
			return m, nil
		}
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd
	}

	return m, m.updateCurrent(msg)
}

// handleKey routes a key press: modal, palette/help, banner, then globals and the view.
func (m *model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		if m.task != nil && !m.task.cancelled {
			m.task.cancel()
			m.task.cancelled = true
			return m, nil
		}
		return m, tea.Quit
	}
	switch {
	case m.modal != nil:
		return m, m.modalKey(msg)
	case m.overlay == overlayPalette:
		return m, m.paletteKey(msg)
	case m.overlay == overlayHelp:
		if key == "esc" || key == "?" || key == "q" {
			m.overlay = overlayNone
		}
		return m, nil
	}
	if key == "esc" && m.banner != nil {
		m.banner = nil
		return m, nil
	}

	capturing := m.current().Capturing()
	if key == "ctrl+p" && m.wizard == nil {
		m.openPalette()
		return m, nil
	}
	if !capturing {
		switch key {
		case "q":
			return m, tea.Quit
		case "?":
			m.overlay = overlayHelp
			return m, nil
		}
		if m.wizard == nil {
			switch key {
			case "tab":
				return m, m.switchTo((m.active + 1) % len(m.views))
			case "shift+tab":
				return m, m.switchTo((m.active + len(m.views) - 1) % len(m.views))
			case "1", "2", "3", "4", "5", "6", "7", "8", "9":
				if i := int(key[0] - '1'); i < len(m.views) {
					return m, m.switchTo(i)
				}
			}
		}
	}
	return m, m.updateCurrent(msg)
}

// handlePaste sends pasted text to the focused text input.
func (m *model) handlePaste(msg tea.PasteMsg) (tea.Model, tea.Cmd) {
	switch {
	case m.modal != nil:
		if m.modal.input != nil {
			m.modal.input.Update(msg)
		}
	case m.overlay == overlayPalette:
		m.palette.input.Update(msg)
		m.palette.refilter()
	default:
		return m, m.updateCurrent(msg)
	}
	return m, nil
}

// updateCurrent delivers msg to the current view. A panic inside the view
// becomes an error banner instead of killing the program.
func (m *model) updateCurrent(msg tea.Msg) (cmd tea.Cmd) {
	defer func() {
		if r := recover(); r != nil {
			cmd = ui.Err(apperr.Failed("Internal error in the %s view: %v.", m.current().Title(), r).
				WithHint("Run webman with --trace and please report this issue."))
		}
	}()
	v, c := m.current().Update(msg)
	m.setCurrent(v)
	return safe(c)
}

// switchTo activates view i and loads its data.
func (m *model) switchTo(i int) tea.Cmd {
	m.leave()
	m.active = i
	m.banner = nil
	return safe(m.views[i].Init())
}

// leave tells the current view it is being left.
func (m *model) leave() {
	if l, ok := m.current().(ui.Leaver); ok {
		l.Leave()
	}
}

// switchByID activates the view with the message's ID and hands it the message.
func (m *model) switchByID(msg ui.SwitchViewMsg) tea.Cmd {
	for i, v := range m.views {
		if v.ID() != msg.ID {
			continue
		}
		init := m.switchTo(i)
		nv, cmd := m.views[i].Update(msg)
		m.views[i] = nv
		return safe(tea.Batch(init, cmd))
	}
	return m.setError(apperr.Failed("There is no view called %q.", msg.ID))
}

// statusClearMsg removes the status text with the given id.
type statusClearMsg struct{ id int }

// setStatus shows a transient status message.
func (m *model) setStatus(s ui.StatusMsg) tea.Cmd {
	m.statusID++
	m.status = s
	id := m.statusID
	return tea.Tick(STATUS_DURATION, func(time.Time) tea.Msg { return statusClearMsg{id: id} })
}

// setError shows err in the banner. Cancellations are ignored.
func (m *model) setError(err error) tea.Cmd {
	if err == nil || apperr.IsCanceled(err) {
		return nil
	}
	m.banner = apperr.From(err)
	return nil
}

// safe wraps a command so a panic inside a service call becomes an error
// banner instead of killing the program. Batched commands are wrapped too.
func safe(cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() (msg tea.Msg) {
		defer func() {
			if r := recover(); r != nil {
				msg = ui.ErrMsg{Err: apperr.Failed("Internal error: %v.", r).WithHint("Run webman with --trace and please report this issue.")}
			}
		}()
		msg = cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			wrapped := make(tea.BatchMsg, len(batch))
			for i, c := range batch {
				wrapped[i] = safe(c)
			}
			return wrapped
		}
		return msg
	}
}
