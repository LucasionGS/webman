package cli

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/buildinfo"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// House-style help:
//
//	webman 0.1.0 - Manage nginx sites, logs, certificates, DNS and databases.
//
//	Usage: webman <command> [options]
//
//	Commands:
//	  site <command>          Manage nginx sites
//	  ...
//
//	Options:
//	  -j, --json              Print the result as JSON
//
//	Run "webman help <command>" for more information on a command.

// help prints the full help for cmd to stdout.
func (e *Env) help(cmd *cobra.Command, args []string) {
	w := e.Out
	if cmd.HasParent() {
		fmt.Fprintln(w, describe(cmd))
	} else {
		fmt.Fprintf(w, "%s %s - %s\n", e.Name, buildinfo.Version, cmd.Short)
	}
	fmt.Fprintln(w)
	e.writeUsage(w, cmd)
}

// writeCommandUsage prints a one-line description, then the usage block (used after argument errors).
func (e *Env) writeCommandUsage(w io.Writer, cmd *cobra.Command) {
	if cmd.HasParent() {
		fmt.Fprintln(w, cmd.Short)
	}
	e.writeUsage(w, cmd)
}

// writeUsage prints the usage line, commands and options of cmd.
func (e *Env) writeUsage(w io.Writer, cmd *cobra.Command) {
	fmt.Fprintf(w, "Usage: %s\n", usageLine(cmd))

	var subs [][2]string
	for _, c := range cmd.Commands() {
		if !c.IsAvailableCommand() || c.Name() == "help" {
			continue
		}
		subs = append(subs, [2]string{commandLabel(c), c.Short})
	}
	local := flagRows(cmd.LocalNonPersistentFlags())
	if !cmd.HasParent() {
		local = append(local, flagRows(cmd.PersistentFlags())...)
	}
	width := 0
	for _, r := range append(append([][2]string{}, subs...), local...) {
		width = max(width, utf8.RuneCountInString(r[0]))
	}
	width += 3

	if len(subs) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Commands:")
		for _, r := range subs {
			fmt.Fprintf(w, "  %-*s%s\n", width, r[0], r[1])
		}
	}
	if len(local) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Options:")
		for _, r := range local {
			fmt.Fprintf(w, "  %-*s%s\n", width, r[0], r[1])
		}
	}
	if cmd.HasParent() {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Global options: -j/--json, -y/--yes, --no-input, --trace")
	}
	if len(subs) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "Run \"%s help %s<command>\" for more information on a command.\n", e.Name, pathAfterRoot(cmd))
	}
}

// describe returns Long, or Short.
func describe(cmd *cobra.Command) string {
	if cmd.Long != "" {
		return cmd.Long
	}
	return cmd.Short
}

// usageLine returns "webman site create <DOMAIN> [options]".
func usageLine(cmd *cobra.Command) string {
	parts := []string{}
	if cmd.HasParent() {
		parts = append(parts, cmd.Parent().CommandPath())
	}
	parts = append(parts, cmd.Use)
	line := strings.Join(parts, " ")
	if cmd.HasAvailableSubCommands() && !strings.Contains(cmd.Use, " ") {
		line += " <command>"
	}
	if cmd.HasAvailableLocalFlags() || !cmd.HasParent() {
		line += " [options]"
	}
	return line
}

// commandLabel returns "list|ls [--certs]": the Use line with aliases joined to the name.
func commandLabel(c *cobra.Command) string {
	name := strings.Join(append([]string{c.Name()}, c.Aliases...), "|")
	rest := strings.TrimPrefix(c.Use, c.Name())
	if c.HasAvailableSubCommands() && rest == "" {
		rest += " <command>"
	}
	return name + rest
}

// flagRows formats flags as "-n, --lines N" / description pairs.
func flagRows(fs *pflag.FlagSet) [][2]string {
	var rows [][2]string
	fs.VisitAll(func(f *pflag.Flag) {
		if f.Hidden {
			return
		}
		varname, usage := pflag.UnquoteUsage(f)
		label := "    --" + f.Name
		if f.Shorthand != "" {
			label = "-" + f.Shorthand + ", --" + f.Name
		}
		if varname != "" && f.Value.Type() != "bool" {
			label += " " + strings.ToUpper(varname)
		}
		rows = append(rows, [2]string{label, usage})
	})
	return rows
}

// pathAfterRoot returns "site " for `webman site`, "" for the root.
func pathAfterRoot(cmd *cobra.Command) string {
	if !cmd.HasParent() {
		return ""
	}
	path := cmd.CommandPath()
	if i := strings.Index(path, " "); i >= 0 {
		return path[i+1:] + " "
	}
	return ""
}

// missingArgName returns the n-th <ARG> placeholder from a Use line, e.g. "<SITE>".
func missingArgName(use string, n int) string {
	var req []string
	for _, f := range strings.Fields(use)[1:] {
		if strings.HasPrefix(f, "<") && f != "<command>" {
			req = append(req, f)
		}
	}
	if n < len(req) {
		return req[n]
	}
	return "argument"
}

// newHelpCmd is `webman help [command...]`.
func newHelpCmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "Show help for a command",
		RunE: func(cmd *cobra.Command, args []string) error {
			root := cmd.Root()
			target, rest, err := root.Find(args)
			if err != nil || len(rest) > 0 {
				name := strings.Join(args, " ")
				return apperr.BadArg("Command not found: %s.", name).
					WithHint("Run \"%s help\" to list the commands.", e.Name)
			}
			e.help(target, nil)
			return nil
		},
	}
}
