package cli

import (
	"fmt"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/webserver"
	"github.com/spf13/cobra"
)

// newNginxCmd is `webman nginx test|reload|restart|start|stop|status`.
func newNginxCmd(e *Env) *cobra.Command {
	cmd := group("nginx", "Test and control the nginx service")

	control := func(action webserver.Action, short, doing, done string) *cobra.Command {
		return &cobra.Command{
			Use:   string(action),
			Short: short,
			Args:  Args(0, 0),
			RunE: func(cmd *cobra.Command, args []string) error {
				a, err := e.App()
				if err != nil {
					return err
				}
				e.Print.Step("%s...", doing)
				out, err := a.Web.Control(cmd.Context(), action)
				if err != nil {
					return err
				}
				if out.ExitCode != 0 {
					return apperr.Failed("`%s` failed with exit code %d.", strings.Join(out.Argv, " "), out.ExitCode).WithDetail(out.Output)
				}
				return e.Print.Result(out, func() { e.Print.Done("%s.", done) })
			},
		}
	}

	cmd.AddCommand(
		&cobra.Command{Use: "test", Short: "Check the nginx config (nginx -t)", Args: Args(0, 0), RunE: func(cmd *cobra.Command, args []string) error {
			a, err := e.App()
			if err != nil {
				return err
			}
			res, err := a.Web.Test(cmd.Context())
			if err != nil {
				return err
			}
			if e.Flags.JSON {
				if err := e.Print.JSONValue(res); err != nil {
					return err
				}
				if !res.OK {
					return exitCode(apperr.Validation)
				}
				return nil
			}
			if !res.OK {
				return apperr.Invalid(res.Output, "The nginx config test failed.")
			}
			if res.Output != "" {
				fmt.Fprintln(e.Out, res.Output)
			}
			e.Print.Done("The nginx config is valid.")
			return nil
		}},
		control(webserver.ActionReload, "Reload nginx after testing the config", "Reloading nginx", "Reloaded nginx"),
		control(webserver.ActionRestart, "Restart nginx after testing the config", "Restarting nginx", "Restarted nginx"),
		control(webserver.ActionStart, "Start nginx", "Starting nginx", "Started nginx"),
		control(webserver.ActionStop, "Stop nginx", "Stopping nginx", "Stopped nginx"),
		&cobra.Command{Use: "status", Short: "Show the nginx service status", Args: Args(0, 0), RunE: func(cmd *cobra.Command, args []string) error {
			a, err := e.App()
			if err != nil {
				return err
			}
			st, err := a.Web.Status(cmd.Context())
			if err != nil {
				return err
			}
			return e.Print.Result(st, func() { printServerStatus(e, st) })
		}},
	)
	return cmd
}

// printServerStatus renders a server status as key/value lines.
func printServerStatus(e *Env, st *webserver.Status) {
	if !st.Installed {
		e.Print.KeyValues([][2]string{{"Server", st.Server}, {"Installed", "no"}})
		return
	}
	state := "stopped"
	if st.Running {
		state = "running"
		if st.PID > 0 {
			state += fmt.Sprintf(" (pid %d)", st.PID)
		}
		if !st.Since.IsZero() {
			state += ", since " + st.Since.Local().Format("2006-01-02 15:04")
		}
	}
	e.Print.KeyValues([][2]string{
		{"Server", st.Server + " " + st.Version},
		{"Binary", st.Binary},
		{"Unit", st.Unit},
		{"State", state},
		{"Enabled at boot", siteYesNo(st.Enabled)},
		{"Sites", fmt.Sprintf("%d (%d enabled)", st.SiteCount, st.EnabledSites)},
	})
}

func siteYesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

// printTxResult reports the outcome of a transaction on stderr: a reload that
// did not happen, and how to undo the change.
func printTxResult(e *Env, res *priv.Result) {
	if res == nil {
		return
	}
	if res.PostFailed {
		e.Print.Warn("The change was applied, but nginx did not reload. Check the service with `%s nginx status`.", e.Name)
	}
	if res.HistoryID != "" {
		fmt.Fprintf(e.Err, "Undo with: %s rollback %s\n", e.Name, res.HistoryID)
	}
}

// siteCertDays formats a certificate's remaining days for tables.
func siteCertDays(days int) string {
	if days < 0 {
		return "expired"
	}
	return fmt.Sprintf("%dd", days)
}
