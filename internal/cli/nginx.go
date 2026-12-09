package cli

import (
	"github.com/spf13/cobra"
)

// newNginxCmd is `webman nginx test|reload|restart|start|stop|status`.
func newNginxCmd(e *Env) *cobra.Command {
	cmd := group("nginx", "Test and control the nginx service")
	cmd.AddCommand(
		&cobra.Command{Use: "test", Short: "Check the nginx config (nginx -t)", Args: Args(0, 0), RunE: todo},
		&cobra.Command{Use: "reload", Short: "Reload nginx after testing the config", Args: Args(0, 0), RunE: todo},
		&cobra.Command{Use: "restart", Short: "Restart nginx after testing the config", Args: Args(0, 0), RunE: todo},
		&cobra.Command{Use: "start", Short: "Start nginx", Args: Args(0, 0), RunE: todo},
		&cobra.Command{Use: "stop", Short: "Stop nginx", Args: Args(0, 0), RunE: todo},
		&cobra.Command{Use: "status", Short: "Show the nginx service status", Args: Args(0, 0), RunE: todo},
	)
	return cmd
}
