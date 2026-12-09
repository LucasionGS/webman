package cli

import (
	"fmt"
	"runtime"

	"github.com/LucasionGS/webman/internal/buildinfo"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/spf13/cobra"
)

// VersionInfo is the `version --json` result.
type VersionInfo struct {
	Version  string `json:"version"`
	Platform string `json:"platform"`
	Go       string `json:"go"`
}

// newVersionCmd is `webman version`.
func newVersionCmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the webman version",
		Args:  Args(0, 0),
		RunE: func(cmd *cobra.Command, args []string) error {
			v := VersionInfo{Version: buildinfo.Version, Platform: buildinfo.Platform(), Go: runtime.Version()}
			return e.Print.Result(v, func() {
				fmt.Fprintf(e.Out, "%s %s (%s)\n", e.Name, v.Version, v.Platform)
			})
		},
	}
}

// newPrivCmd is the hidden `webman __priv` helper run through sudo.
func newPrivCmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:                priv.HelperCommand,
		Hidden:             true,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			code := priv.ServeHelper(cmd.Context(), e.In, e.Out, e.Err)
			if code != 0 {
				return exitCode(code)
			}
			return nil
		},
	}
}

// exitCode is an error that carries a code without a message (the helper already reported it).
type exitCode int

func (c exitCode) Error() string { return "" }

// newTUICmd is `webman tui`.
func newTUICmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "tui",
		Short: "Open the terminal UI (default when run without arguments in a terminal)",
		Args:  Args(0, 0),
		RunE: func(cmd *cobra.Command, args []string) error {
			// TODO(builder): refuse without a TTY (BadArgs: "The TUI needs a terminal."), then e.RunTUI.
			return todo(cmd, args)
		},
	}
}

// newCompletionsCmd is `webman completions bash|fish|zsh`.
func newCompletionsCmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:       "completions <SHELL>",
		Short:     "Print a shell completion script (bash, fish, zsh)",
		Args:      Args(1, 1),
		ValidArgs: []string{"bash", "fish", "zsh"},
		RunE:      todo, // TODO(builder): cobra GenBashCompletionV2 / GenFishCompletion / GenZshCompletion to stdout.
	}
}

// newUpdateSelfCmd is `webman update-self`.
func newUpdateSelfCmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "update-self",
		Short: "Update webman through IPM",
		Args:  Args(0, 0),
		RunE:  todo, // TODO(builder): milestone 7.
	}
}

// newAPICmd is `webman api [METHOD] [JSON]`. Without a method it lists methods.
// JSON may be "-" to read params from stdin. Output is always JSON.
func newAPICmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "api [METHOD] [JSON]",
		Short: "Call an internal API method by name (always JSON)",
		Args:  Args(0, 2),
		RunE:  todo, // TODO(builder): api.New(app) → List or Call; mutating methods need --yes or a TTY confirmation.
	}
}
