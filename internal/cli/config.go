package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/spf13/cobra"
)

// newConfigCmd is `webman config get|set|edit|path`.
//
// These commands read and write config.yaml through the config package
// directly instead of App, so a config that other services reject (a bad
// nginx layout, say) can still be inspected and repaired.
func newConfigCmd(e *Env) *cobra.Command {
	cmd := group("config", "Show or change webman settings")
	cmd.AddCommand(
		&cobra.Command{
			Use:   "get [KEY]",
			Short: "Print one setting, or all settings",
			Long:  "Print one setting's value, or every setting with no KEY. Keys are dotted, e.g. nginx.conf_dir.",
			Args:  Args(0, 1),
			RunE:  e.runConfigGet,
		},
		&cobra.Command{
			Use:   "set <KEY> <VALUE>",
			Short: "Change a setting",
			Long:  "Change a setting and save config.yaml. Lists (comma-separated) and booleans (true/false) are parsed for the key's type.",
			Args:  Args(2, 2),
			RunE:  e.runConfigSet,
		},
		&cobra.Command{
			Use:   "edit",
			Short: "Open config.yaml in your editor",
			Long:  "Open config.yaml in your editor. The file is checked when you save; if it is invalid you can edit it again or discard the changes.",
			Args:  Args(0, 0),
			RunE:  e.runConfigEdit,
		},
		&cobra.Command{
			Use:   "path",
			Short: "Print the config directory",
			Args:  Args(0, 0),
			RunE:  e.runConfigPath,
		},
	)
	return cmd
}

// loadConfig loads config.yaml. With needFile it fails when webman is not initialised yet.
func (e *Env) loadConfig(needFile bool) (config.Paths, *config.Config, error) {
	paths := config.ResolvePaths()
	if needFile && !config.Exists(paths) {
		return paths, nil, apperr.Failed("webman is not configured yet: %s does not exist.", paths.ConfigFile).
			WithHint("Run `%s init` first.", e.Name)
	}
	cfg, err := config.Load(paths)
	return paths, cfg, err
}

func (e *Env) runConfigGet(cmd *cobra.Command, args []string) error {
	_, cfg, err := e.loadConfig(false)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return e.printKeys(cfg.Keys())
	}
	info, err := cfg.Lookup(args[0])
	if err != nil {
		// A group name ("nginx") prints every setting under it.
		prefix := strings.TrimSuffix(args[0], ".") + "."
		var under []config.KeyInfo
		for _, k := range cfg.Keys() {
			if strings.HasPrefix(k.Key, prefix) {
				under = append(under, k)
			}
		}
		if len(under) == 0 {
			return err
		}
		return e.printKeys(under)
	}
	return e.Print.Result(info, func() { fmt.Fprintln(e.Out, info.Value) })
}

// printKeys prints settings as a KEY / VALUE table, or the KeyInfo list with --json.
func (e *Env) printKeys(keys []config.KeyInfo) error {
	return e.Print.Result(keys, func() {
		rows := make([][]string, len(keys))
		for i, k := range keys {
			value := k.Value
			if value == "" {
				value = `""`
			}
			rows[i] = []string{k.Key, value}
		}
		e.Print.Table([]string{"Key", "Value"}, rows)
	})
}

func (e *Env) runConfigSet(cmd *cobra.Command, args []string) error {
	paths, cfg, err := e.loadConfig(true)
	if err != nil {
		return err
	}
	if err := cfg.Set(args[0], args[1]); err != nil {
		return err
	}
	if err := config.Save(paths, cfg); err != nil {
		return err
	}
	info, err := cfg.Lookup(args[0])
	if err != nil {
		return err
	}
	return e.Print.Result(info, func() {
		value := info.Value
		if value == "" {
			value = `""`
		}
		e.Print.Done("Set %s to %s.", info.Key, value)
	})
}

func (e *Env) runConfigEdit(cmd *cobra.Command, args []string) error {
	paths, _, err := e.loadConfig(true)
	if err != nil {
		return err
	}
	if !e.Interactive() {
		return apperr.BadArg("Editing needs a terminal.").
			WithHint("Change settings with `%s config set <KEY> <VALUE>`, or write them through `%s api config.set`.", e.Name, e.Name)
	}
	original, err := os.ReadFile(paths.ConfigFile)
	if err != nil {
		return apperr.Wrap(apperr.General, err, "Failed to read %s.", paths.ConfigFile)
	}

	current := original
	for {
		edited, changed, err := e.EditBytes(filepath.Base(paths.ConfigFile), current)
		if err != nil {
			return err
		}
		if !changed && string(current) == string(original) {
			e.Print.Line("No changes.")
			return nil
		}
		current = edited
		if _, verr := config.Validate(edited); verr != nil {
			ae := apperr.From(verr)
			fmt.Fprintln(e.Err, ae.Message)
			if ae.Detail != "" {
				fmt.Fprintf(e.Err, "  %s\n", strings.ReplaceAll(strings.TrimSpace(ae.Detail), "\n", "\n  "))
			}
			again, perr := e.Prompt.Confirm("Edit again?")
			if perr != nil {
				return perr
			}
			if again {
				continue
			}
			return apperr.Failed("The config was not saved.").WithHint("Your edit was discarded and %s is unchanged.", paths.ConfigFile)
		}
		if err := writeFileAtomic(paths.ConfigFile, edited, 0o644); err != nil {
			return err
		}
		e.Print.Done("Saved %s.", paths.ConfigFile)
		return nil
	}
}

func (e *Env) runConfigPath(cmd *cobra.Command, args []string) error {
	paths := config.ResolvePaths()
	return e.Print.Result(paths, func() { fmt.Fprintln(e.Out, paths.Dir) })
}

// writeFileAtomic writes data next to path and renames it into place.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return apperr.Wrap(apperr.General, err, "Failed to write %s.", path)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return apperr.Wrap(apperr.General, err, "Failed to write %s.", path)
	}
	return nil
}
