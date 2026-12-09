package cli

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
)

// fallbackEditors are tried in order when no editor is configured.
var fallbackEditors = []string{"nvim", "vim", "nano", "vi"}

// EditBytes writes content to a temp file named after name (keeping its
// extension for syntax highlighting), opens the editor ($VISUAL → $EDITOR →
// config editor → nvim → vim → nano → vi) attached to the terminal and
// returns the edited bytes. changed is false when the content is identical.
// Without Interactive() it returns apperr.BadArgs ("Editing needs a terminal.").
//
// Used by `site edit` (visudo-style loop: on apperr.Validation, print the
// detail and ask "Edit again? [y/N]") and `config edit`.
func (e *Env) EditBytes(name string, content []byte) (edited []byte, changed bool, err error) {
	if !e.Interactive() {
		return nil, false, apperr.BadArg("Editing needs a terminal.").
			WithHint("Run it in a terminal without --no-input, or change the file through `%s api`.", e.Name)
	}
	argv, err := e.editorCommand()
	if err != nil {
		return nil, false, err
	}

	dir, err := os.MkdirTemp("", "webman-edit-")
	if err != nil {
		return nil, false, apperr.Wrap(apperr.General, err, "Failed to create a temporary file for the editor.")
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, filepath.Base(name))
	if err := os.WriteFile(path, content, 0o600); err != nil {
		return nil, false, apperr.Wrap(apperr.General, err, "Failed to write the temporary file %s.", path)
	}

	cmd := exec.Command(argv[0], append(argv[1:], path)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, false, apperr.Wrap(apperr.General, err, "The editor %s exited with an error.", argv[0]).
			WithHint("Your changes were not applied. Set another editor with `%s config set editor <command>`.", e.Name)
	}

	edited, err = os.ReadFile(path)
	if err != nil {
		return nil, false, apperr.Wrap(apperr.General, err, "Failed to read back the edited file.")
	}
	return edited, !bytes.Equal(edited, content), nil
}

// editorCommand resolves the editor to run as an argv. A value may carry
// arguments ("code --wait"); it is split on spaces, without shell quoting.
func (e *Env) editorCommand() ([]string, error) {
	candidates := []struct{ source, value string }{
		{"$VISUAL", os.Getenv("VISUAL")},
		{"$EDITOR", os.Getenv("EDITOR")},
		{"the editor setting", e.configEditor()},
	}
	for _, c := range candidates {
		argv := strings.Fields(c.value)
		if len(argv) == 0 {
			continue
		}
		path, err := exec.LookPath(argv[0])
		if err != nil {
			return nil, apperr.Missing(fmt.Sprintf("The editor %q (from %s)", argv[0], c.source),
				fmt.Sprintf("Install it, or choose another with `%s config set editor <command>`.", e.Name))
		}
		argv[0] = path
		return argv, nil
	}
	for _, name := range fallbackEditors {
		if path, err := exec.LookPath(name); err == nil {
			return []string{path}, nil
		}
	}
	return nil, apperr.Missing("A text editor", fmt.Sprintf("Install nvim, vim or nano, or set $EDITOR, or run `%s config set editor <command>`.", e.Name))
}

// configEditor returns the `editor` setting, or "" when unset or unreadable.
func (e *Env) configEditor() string {
	if e.app != nil {
		return e.app.Config.Editor
	}
	cfg, err := config.Load(config.ResolvePaths())
	if err != nil {
		return ""
	}
	return cfg.Editor
}
