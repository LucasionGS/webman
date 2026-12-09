package cli

import (
	"github.com/spf13/cobra"
)

// newConfigCmd is `webman config get|set|edit|path`.
func newConfigCmd(e *Env) *cobra.Command {
	cmd := group("config", "Show or change webman settings")
	cmd.AddCommand(
		&cobra.Command{Use: "get [KEY]", Short: "Print one setting, or all settings", Args: Args(0, 1), RunE: todo},
		&cobra.Command{Use: "set <KEY> <VALUE>", Short: "Change a setting", Args: Args(2, 2), RunE: todo},
		&cobra.Command{Use: "edit", Short: "Open config.yaml in your editor", Args: Args(0, 0), RunE: todo},
		&cobra.Command{Use: "path", Short: "Print the config directory", Args: Args(0, 0), RunE: todo},
	)
	return cmd
}
