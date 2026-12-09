package cli

import (
	"github.com/spf13/cobra"
)

// newTemplateCmd is `webman template ...`.
func newTemplateCmd(e *Env) *cobra.Command {
	cmd := group("template", "Manage project templates")

	var newOpts struct{ From string }
	newCmd := &cobra.Command{Use: "new <NAME>", Short: "Create a local template", Args: Args(1, 1), RunE: todo}
	newCmd.Flags().StringVar(&newOpts.From, "from", "", "Copy an existing `TEMPLATE`")

	var add struct {
		Ref  string
		Path string
	}
	addCmd := &cobra.Command{Use: "add <NAME> [URL]", Short: "Add a git source (or a directory with --path)", Args: Args(1, 2), RunE: todo}
	addCmd.Flags().StringVar(&add.Ref, "ref", "", "Git branch or tag `REF`")
	addCmd.Flags().StringVar(&add.Path, "path", "", "Use a local `DIR` instead of git")

	sourceCmd := group("source", "Manage template sources")
	sourceCmd.AddCommand(
		&cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List template sources", Args: Args(0, 0), RunE: todo},
		addCmd,
		&cobra.Command{Use: "remove <NAME>", Aliases: []string{"rm"}, Short: "Remove a source", Args: Args(1, 1), RunE: todo},
		&cobra.Command{Use: "update [NAME]", Short: "Pull git sources", Args: Args(0, 1), RunE: todo},
	)

	cmd.AddCommand(
		&cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List templates and whether they can be used here", Args: Args(0, 0), RunE: todo},
		&cobra.Command{Use: "show <TEMPLATE>", Short: "Show a template's manifest and availability", Args: Args(1, 1), RunE: todo},
		newCmd,
		&cobra.Command{Use: "validate <DIR>", Short: "Check a template directory", Args: Args(1, 1), RunE: todo},
		sourceCmd,
	)
	return cmd
}
