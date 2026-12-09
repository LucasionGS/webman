package ui

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/webserver"
)

// NginxControl returns a command that runs a service action (reload,
// restart, start, stop) in the task modal, like `webman nginx <action>`.
func NginxControl(ctx Context, action webserver.Action) tea.Cmd {
	title := strings.ToUpper(string(action)[:1]) + string(action)[1:] + " nginx"
	return Msg(TaskMsg{
		Title: title,
		Run: func(c context.Context, sink progress.Sink) error {
			sink.Step(title + "...")
			out, err := ctx.App.Web.Control(c, action)
			if err != nil {
				return err
			}
			if out.ExitCode != 0 {
				return apperr.Failed("`%s` failed with exit code %d.", strings.Join(out.Argv, " "), out.ExitCode).WithDetail(out.Output)
			}
			return nil
		},
	})
}

// NginxTest returns a command that runs `nginx -t` in the task modal.
func NginxTest(ctx Context) tea.Cmd {
	return Msg(TaskMsg{
		Title: "Test the nginx config",
		Run: func(c context.Context, sink progress.Sink) error {
			sink.Step("Running the config test...")
			res, err := ctx.App.Web.Test(c)
			if err != nil {
				return err
			}
			if !res.OK {
				return apperr.Invalid(res.Output, "The nginx config test failed.")
			}
			return nil
		},
		Done: func(err error) tea.Msg {
			if err != nil {
				return ErrMsg{Err: err}
			}
			return StatusMsg{Text: "The nginx config is valid."}
		},
	})
}
