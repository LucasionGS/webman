package cli

import (
	"context"
	"io"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/system"
)

// Env is shared by every command: global flags, I/O, output/prompt helpers
// and the lazily built App.
type Env struct {
	Name  string // "webman" or "wm"
	Flags GlobalFlags

	In  io.Reader
	Out io.Writer
	Err io.Writer

	Print  *Printer  // built in setup() after flags are parsed
	Prompt *Prompter // built in setup()

	RunTUI func(ctx context.Context, a *app.App) error

	tty bool
	app *app.App
}

func newEnv(opts Options) *Env {
	e := &Env{
		Name:   opts.Name,
		In:     opts.Stdin,
		Out:    opts.Stdout,
		Err:    opts.Stderr,
		RunTUI: opts.RunTUI,
		tty:    system.Interactive(),
	}
	e.setup()
	return e
}

// setup (re)builds Print and Prompt from the parsed global flags.
func (e *Env) setup() {
	e.Print = &Printer{Out: e.Out, Err: e.Err, JSON: e.Flags.JSON}
	e.Prompt = &Prompter{In: e.In, Out: e.Err, Yes: e.Flags.Yes, Enabled: e.Interactive()}
}

// Interactive reports whether prompts, editors, sudo password prompts and the TUI are allowed:
// stdin and stdout are a TTY and --no-input is not set.
func (e *Env) Interactive() bool {
	return e.tty && !e.Flags.NoInput
}

// App returns the App, building it on first use. Commands that don't need
// config (version, help, completions, __priv) never call it.
func (e *Env) App() (*app.App, error) {
	if e.app != nil {
		return e.app, nil
	}
	a, err := app.New(app.Options{Interactive: e.Interactive()})
	if err != nil {
		return nil, err
	}
	e.app = a
	return a, nil
}
