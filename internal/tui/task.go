package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// taskStartMsg starts a task once sudo credentials are cached.
type taskStartMsg struct{ def ui.TaskMsg }

// taskEvent is one step, output line or the final result of a running task.
type taskEvent struct {
	id   int
	step bool
	line string
	done bool
	err  error
}

// taskRun is the long operation shown in the task modal.
type taskRun struct {
	id        int
	def       ui.TaskMsg
	events    chan taskEvent
	cancel    context.CancelFunc
	lines     []string // steps are prefixed with "> ", output with two spaces
	cancelled bool
}

// startTask runs the task in a goroutine and opens the task modal. Progress
// reaches Update through a channel, one event per command, so nothing blocks
// the UI.
func (m *model) startTask(def ui.TaskMsg) tea.Cmd {
	m.next++
	ctx, cancel := context.WithCancel(m.ctx.Ctx)
	t := &taskRun{id: m.next, def: def, events: make(chan taskEvent, 512), cancel: cancel}
	m.task = t
	m.modal = &modal{kind: modalTask, title: def.Title}

	sink := progress.Funcs{
		OnStep:   func(msg string) { t.events <- taskEvent{id: t.id, step: true, line: msg} },
		OnOutput: func(line string) { t.events <- taskEvent{id: t.id, line: line} },
	}
	go func() {
		var err error
		defer func() {
			if r := recover(); r != nil {
				err = apperr.Failed("The operation crashed: %v.", r).WithHint("Run webman with --trace and please report this issue.")
			}
			t.events <- taskEvent{id: t.id, done: true, err: err}
		}()
		err = def.Run(ctx, sink)
	}()
	return tea.Batch(m.spin.Tick, waitTask(t))
}

// waitTask delivers the next event of a task.
func waitTask(t *taskRun) tea.Cmd {
	return func() tea.Msg { return <-t.events }
}

// taskEvent applies an event to the running task.
func (m *model) taskEvent(ev taskEvent) tea.Cmd {
	t := m.task
	if t == nil || t.id != ev.id {
		return nil
	}
	if !ev.done {
		prefix := "  "
		if ev.step {
			prefix = "> "
		}
		t.lines = append(t.lines, prefix+ev.line)
		return waitTask(t)
	}

	t.cancel()
	m.task = nil
	m.modal = nil
	switch {
	case t.def.Done != nil:
		err := ev.err
		return func() tea.Msg { return t.def.Done(err) }
	case ev.err != nil && t.cancelled:
		return m.setStatus(ui.StatusMsg{Text: t.def.Title + ": cancelled."})
	case ev.err != nil:
		return m.setError(ev.err)
	}
	return m.setStatus(ui.StatusMsg{Text: fmt.Sprintf("%s: done.", t.def.Title)})
}

// spinnerFrame renders the current spinner frame.
func (m *model) spinnerFrame() string {
	return m.ctx.Theme.Accent.Render(m.spin.View())
}
