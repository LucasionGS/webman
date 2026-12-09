// Package cli is the stable, scriptable command-line interface. Commands
// parse flags, call app services (never files, sudo or nginx directly),
// then render a table/sentences, or the service's result struct with --json.
//
// Conventions (see STRUCTURE.md "CLI contract"):
//   - One file per area (site.go, db.go...) with a newXCmd(env) constructor
//     listed in NewRoot. Subcommand RunE functions are named runXY.
//   - Missing/invalid args → apperr.BadArgs with WithUsage() (exit 2).
//   - Nothing blocks without a TTY: confirmations need --yes, editors and
//     follow modes need a TTY or an explicit flag, sudo uses -n.
//
// cli imports app (and through it the service types), api, apperr, progress,
// system and buildinfo. It never imports tui; main passes Options.RunTUI.
package cli

import (
	"context"
	"io"
	"os"
	"strings"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Options configure the CLI entry point.
type Options struct {
	// Name is argv[0]'s base name ("webman" or "wm"); used in help and usage.
	Name string
	Args []string

	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer

	// RunTUI starts the TUI. Set by main from tui.Run so cli never imports tui.
	RunTUI func(ctx context.Context, a *app.App) error
}

// GlobalFlags are the persistent flags on every command.
type GlobalFlags struct {
	JSON    bool // -j, --json: print the result as JSON on stdout
	Yes     bool // -y, --yes: answer yes to confirmations
	NoInput bool // --no-input: never prompt, open an editor or ask for a sudo password
	Trace   bool // --trace: print error causes and panic stack traces
}

// Execute builds the root command, runs it and returns the process exit code.
func Execute(ctx context.Context, opts Options) int {
	if opts.Name == "" {
		opts.Name = "webman"
	}
	if opts.Stdin == nil {
		opts.Stdin = os.Stdin
	}
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = os.Stderr
	}

	env := newEnv(opts)
	root := NewRoot(env)
	root.SetArgs(opts.Args)
	root.SetIn(opts.Stdin)
	root.SetOut(opts.Stdout)
	root.SetErr(opts.Stderr)

	cmd, err := root.ExecuteContextC(ctx)
	code := env.handleError(cmd, err)
	if env.app != nil {
		_ = env.app.Close()
	}
	return code
}

// NewRoot builds the full command tree.
func NewRoot(env *Env) *cobra.Command {
	root := &cobra.Command{
		Use:           env.Name,
		Short:         "Manage nginx sites, logs, certificates, DNS and databases.",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          noArgs,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			env.setup()
			return nil
		},
		RunE: env.runRoot,
	}
	root.CompletionOptions.DisableDefaultCmd = true
	cobra.EnableCommandSorting = false // keep the order of AddCommand calls in help
	root.SetHelpCommand(newHelpCmd(env))
	root.SetHelpFunc(env.help)
	root.SetUsageFunc(func(cmd *cobra.Command) error {
		env.writeUsage(env.Err, cmd)
		return nil
	})
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		msg := err.Error()
		if msg != "" {
			msg = strings.ToUpper(msg[:1]) + msg[1:]
		}
		return apperr.Wrap(apperr.BadArgs, err, "%s.", strings.TrimSuffix(msg, ".")).WithUsage()
	})

	pf := root.PersistentFlags()
	pf.BoolVarP(&env.Flags.JSON, "json", "j", false, "Print the result as JSON")
	pf.BoolVarP(&env.Flags.Yes, "yes", "y", false, "Answer yes to every confirmation")
	pf.BoolVar(&env.Flags.NoInput, "no-input", false, "Never prompt, open an editor or ask for a sudo password")
	pf.BoolVar(&env.Flags.Trace, "trace", false, "Print error causes and stack traces")
	pf.BoolP("help", "h", false, "Show help")
	pf.SortFlags = false

	root.AddCommand(
		newTUICmd(env),
		newInitCmd(env),
		newAnalyzeCmd(env),
		newConfigCmd(env),
		newSiteCmd(env),
		newNginxCmd(env),
		newLogCmd(env),
		newCertCmd(env),
		newDNSCmd(env),
		newDBCmd(env),
		newTemplateCmd(env),
		newHistoryCmd(env),
		newRollbackCmd(env),
		newAPICmd(env),
		newCompletionsCmd(env),
		newVersionCmd(env),
		newUpdateSelfCmd(env),
		newPrivCmd(env),
	)
	return root
}

// runRoot: no args + interactive → TUI (or the init wizard when unconfigured); otherwise help.
func (e *Env) runRoot(cmd *cobra.Command, args []string) error {
	if !e.Interactive() || e.Flags.JSON || e.RunTUI == nil {
		e.help(cmd, args)
		return nil
	}
	a, err := e.App()
	if err != nil {
		return err
	}
	if !a.IsConfigured() {
		initCmd, _, err := cmd.Root().Find([]string{"init"})
		if err != nil || initCmd == nil || initCmd.RunE == nil {
			return apperr.Failed("webman is not configured yet.").WithHint("Run `%s init`.", e.Name)
		}
		e.Print.Step("webman is not configured yet. Starting the setup...")
		return initCmd.RunE(initCmd, nil)
	}
	return e.RunTUI(cmd.Context(), a)
}

// noArgs rejects positional args on commands that take none, reporting an unknown command.
func noArgs(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	err := apperr.BadArg("Command not found: %s.", args[0])
	if !cmd.HasParent() {
		return err.WithHint("Run \"%s help\" to list the commands.", cmd.Name())
	}
	return err.WithUsage()
}

// group returns a parent command whose RunE prints its help, or fails on an unknown subcommand.
func group(use, short string, aliases ...string) *cobra.Command {
	return &cobra.Command{
		Use:     use,
		Short:   short,
		Aliases: aliases,
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
}

// Args returns a validator requiring between min and max positional args
// (max -1 = unlimited). The error names the missing argument from the Use line.
func Args(min, max int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) < min {
			return apperr.BadArg("Missing argument: %s.", missingArgName(cmd.Use, len(args))).WithUsage()
		}
		if max >= 0 && len(args) > max {
			return apperr.BadArg("Too many arguments: %s.", args[max]).WithUsage()
		}
		return nil
	}
}

// todo is the RunE of commands a builder has not implemented yet.
func todo(cmd *cobra.Command, args []string) error {
	return apperr.Failed("`%s` is not implemented yet.", cmd.CommandPath())
}

// boolFlagChanged reports whether a flag was explicitly set (for "nil = use config" options).
func boolFlagChanged(fs *pflag.FlagSet, name string) bool {
	f := fs.Lookup(name)
	return f != nil && f.Changed
}
