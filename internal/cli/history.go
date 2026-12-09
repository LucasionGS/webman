package cli

import (
	"github.com/spf13/cobra"
)

// newHistoryCmd is `webman history [ID]`.
func newHistoryCmd(e *Env) *cobra.Command {
	var opts struct{ Diff bool }
	cmd := &cobra.Command{
		Use:   "history [ID]",
		Short: "List recorded changes, or show one with its diff",
		Args:  Args(0, 1),
		RunE:  todo, // TODO(builder): app.History.List / Get.
	}
	cmd.Flags().BoolVarP(&opts.Diff, "diff", "d", false, "Show diffs when listing")
	return cmd
}

// newRollbackCmd is `webman rollback [ID]` (asks unless -y).
func newRollbackCmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "rollback [ID]",
		Short: "Restore the files of a recorded change (default: the latest)",
		Args:  Args(0, 1),
		RunE:  todo, // TODO(builder): show diff summary, Confirm, app.History.Rollback.
	}
}
