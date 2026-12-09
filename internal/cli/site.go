package cli

import (
	"github.com/spf13/cobra"
)

// newSiteCmd is `webman site ...`.
func newSiteCmd(e *Env) *cobra.Command {
	cmd := group("site", "Manage nginx sites")

	var list struct{ Certs bool }
	listCmd := &cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List sites", Args: Args(0, 0), RunE: todo}
	listCmd.Flags().BoolVarP(&list.Certs, "certs", "c", false, "Include certificate expiry")

	createCmd := newSiteCreateCmd(e)

	var remove struct {
		KeepLogs bool
	}
	removeCmd := &cobra.Command{Use: "remove <SITE>", Aliases: []string{"rm"}, Short: "Delete a site", Args: Args(1, 1), RunE: todo}
	removeCmd.Flags().BoolVar(&remove.KeepLogs, "keep-logs", false, "Keep the site's log files")

	cmd.AddCommand(
		listCmd,
		&cobra.Command{Use: "show <SITE>", Short: "Show a site's details", Args: Args(1, 1), RunE: todo},
		&cobra.Command{Use: "where <SITE>", Short: "Print the path of a site's config file", Args: Args(1, 1), RunE: todo},
		&cobra.Command{Use: "root <SITE>", Short: "Print a site's web root", Args: Args(1, 1), RunE: todo},
		&cobra.Command{Use: "logpath <SITE>", Short: "Print a site's log file paths", Args: Args(1, 1), RunE: todo},
		createCmd,
		&cobra.Command{Use: "edit <SITE>", Short: "Edit a site's config (validated, rolled back on error)", Args: Args(1, 1), RunE: todo},
		&cobra.Command{Use: "enable <SITE>", Short: "Enable a site", Args: Args(1, 1), RunE: todo},
		&cobra.Command{Use: "disable <SITE>", Short: "Disable a site", Args: Args(1, 1), RunE: todo},
		removeCmd,
	)
	return cmd
}
