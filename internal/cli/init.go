package cli

import (
	"github.com/spf13/cobra"
)

// newInitCmd is `webman init [-y]`: analyze, show each detected value with
// evidence, ask to accept/edit (pre-filled), write config.yaml, offer suggestions.
// -y accepts every detected value and no suggestions that change the system
// unless --accept is given.
func newInitCmd(e *Env) *cobra.Command {
	var opts struct {
		Accept []string // suggestion IDs to apply
		Sudo   bool
	}
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Detect the nginx setup and write the webman config",
		Args:  Args(0, 0),
		RunE:  todo, // TODO(builder): app.Init.
	}
	cmd.Flags().StringSliceVar(&opts.Accept, "accept", nil, "Apply these suggestion `IDS` (e.g. create-sites-layout)")
	cmd.Flags().BoolVar(&opts.Sudo, "sudo", true, "Use sudo to read the full config with nginx -T")
	return cmd
}

// newAnalyzeCmd is `webman analyze [-j]` (read-only).
func newAnalyzeCmd(e *Env) *cobra.Command {
	var opts struct{ Sudo bool }
	cmd := &cobra.Command{
		Use:   "analyze",
		Short: "Show the detected nginx setup with evidence (read-only)",
		Args:  Args(0, 0),
		RunE:  todo, // TODO(builder): app.Analyzer.Run.
	}
	cmd.Flags().BoolVar(&opts.Sudo, "sudo", true, "Use sudo to read the full config with nginx -T")
	return cmd
}
