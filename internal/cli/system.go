package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"reflect"
	"runtime"
	"strings"

	"github.com/LucasionGS/webman/internal/api"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/buildinfo"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/spf13/cobra"
)

// VersionInfo is the `version --json` result.
type VersionInfo = api.VersionInfo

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
			if !e.Interactive() {
				return apperr.BadArg("The TUI needs a terminal.").
					WithHint("Run `%s tui` in a terminal, or use the commands in `%s help`.", e.Name, e.Name)
			}
			if e.RunTUI == nil {
				return apperr.Failed("This build has no terminal UI.")
			}
			a, err := e.App()
			if err != nil {
				return err
			}
			return e.RunTUI(cmd.Context(), a)
		},
	}
}

// completionHints say where to put the generated script, per shell. They are
// written as a comment at the top of the script.
var completionHints = map[string]string{
	"bash": "# Install (bash), either system-wide or for your user:\n#   %[1]s completions bash | sudo tee /etc/bash_completion.d/%[1]s >/dev/null\n#   mkdir -p ~/.local/share/bash-completion/completions && %[1]s completions bash > ~/.local/share/bash-completion/completions/%[1]s\n",
	"fish": "# Install (fish):\n#   %[1]s completions fish > ~/.config/fish/completions/%[1]s.fish\n",
	"zsh":  "# Install (zsh): save it as _%[1]s in a directory on your $fpath, then restart the shell.\n#   mkdir -p ~/.zfunc && %[1]s completions zsh > ~/.zfunc/_%[1]s\n#   Add `fpath+=~/.zfunc` before `compinit` in ~/.zshrc.\n",
}

// newCompletionsCmd is `webman completions bash|fish|zsh`.
func newCompletionsCmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:       "completions <SHELL>",
		Short:     "Print a shell completion script (bash, fish, zsh)",
		Long:      "Print a shell completion script (bash, fish or zsh) to stdout. The first lines of the script say where to save it.",
		Args:      Args(1, 1),
		ValidArgs: []string{"bash", "fish", "zsh"},
		RunE: func(cmd *cobra.Command, args []string) error {
			shell := args[0]
			root := cmd.Root()
			var buf bytes.Buffer
			var err error
			switch shell {
			case "bash":
				err = root.GenBashCompletionV2(&buf, true)
			case "fish":
				err = root.GenFishCompletion(&buf, true)
			case "zsh":
				err = root.GenZshCompletion(&buf)
			default:
				return apperr.BadArg("Unsupported shell: %s.", shell).
					WithHint("Supported shells: bash, fish, zsh.").WithUsage()
			}
			if err != nil {
				return apperr.Wrap(apperr.General, err, "Failed to generate the %s completion script.", shell)
			}
			script := buf.String()
			hint := fmt.Sprintf(completionHints[shell], root.Name())
			if strings.HasPrefix(script, "#!") || strings.HasPrefix(script, "#compdef") { // these must stay the first line
				first, rest, _ := strings.Cut(script, "\n")
				script = first + "\n" + hint + rest
			} else {
				script = hint + script
			}
			_, err = io.WriteString(e.Out, script)
			return err
		},
	}
}

// newUpdateSelfCmd is `webman update-self`.
func newUpdateSelfCmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "update-self",
		Short: "Update webman through IPM",
		Args:  Args(0, 0),
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := exec.LookPath("ipm"); err != nil {
				return apperr.Missing("ipm", "Install IPM, then run: ipm install webman")
			}
			e.Print.Line("webman is installed through IPM. Update it with:")
			e.Print.Line("  ipm install webman")
			return nil
		},
	}
}

// newAPICmd is `webman api [METHOD] [JSON]`. Without a method it lists methods.
// JSON may be "-" to read params from stdin. Output is always JSON.
func newAPICmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "api [METHOD] [JSON]",
		Short: "Call an internal API method by name (always JSON)",
		Long:  "Call an internal API method by name with JSON params (or \"-\" to read them from stdin) and print the JSON result. With no METHOD, list the methods. Methods that change state ask for confirmation, or need --yes.",
		Args:  Args(0, 2),
		RunE:  e.runAPI,
	}
}

func (e *Env) runAPI(cmd *cobra.Command, args []string) error {
	a, err := e.App()
	if err != nil {
		return err
	}
	reg := api.New(a)
	out := &Printer{Out: e.Out, Err: e.Err, JSON: true}

	if len(args) == 0 {
		methods := reg.List()
		if e.Flags.JSON {
			return out.JSONValue(methods)
		}
		rows := make([][]string, len(methods))
		for i, m := range methods {
			desc := m.Description
			if m.Mutating {
				desc += " (changes state)"
			}
			rows[i] = []string{m.Name, api.Shape(reflect.TypeOf(m.Params)), desc}
		}
		e.Print.Table([]string{"Method", "Params", "Description"}, rows)
		return nil
	}

	name := args[0]
	var raw json.RawMessage
	fromStdin := len(args) == 2 && args[1] == "-"
	switch {
	case fromStdin:
		data, err := io.ReadAll(e.In)
		if err != nil {
			return apperr.Wrap(apperr.General, err, "Failed to read params from stdin.")
		}
		raw = data
	case len(args) == 2:
		raw = json.RawMessage(args[1])
	}
	if len(bytes.TrimSpace(raw)) > 0 && !json.Valid(raw) {
		return apperr.BadArg("The params are not valid JSON.").
			WithHint("Pass one JSON object, for example '{\"site\": \"example.com\"}'.")
	}

	if m := reg.Get(name); m != nil && m.Mutating && !e.Flags.Yes {
		if fromStdin {
			return apperr.BadArg("Confirmation needed: %s changes state.", name).
				WithHint("Params came from stdin, so there is nothing to ask on. Pass --yes.")
		}
		ok, err := e.Prompt.Confirm(fmt.Sprintf("%s changes state. Call it?", name))
		if err != nil {
			return err
		}
		if !ok {
			return apperr.Failed("Cancelled.")
		}
	}

	result, err := reg.Call(cmd.Context(), name, raw)
	if err != nil {
		return err
	}
	return out.JSONValue(result)
}
