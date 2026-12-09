package tui

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/tui/ui"
)

// fallbackEditors are tried in order when no editor is configured.
var fallbackEditors = []string{"nvim", "vim", "nano", "vi"}

// editCmd writes the content to a temp file and opens the editor on it with
// tea.ExecProcess, so the TUI is suspended while the editor owns the
// terminal. The edited bytes go to msg.OnDone.
func (m *model) editCmd(msg ui.EditMsg) tea.Cmd {
	argv, err := m.editorCommand()
	if err != nil {
		return ui.Err(err)
	}
	dir, err := os.MkdirTemp("", "webman-edit-")
	if err != nil {
		return ui.Err(apperr.Wrap(apperr.General, err, "Failed to create a temporary file for the editor."))
	}
	path := filepath.Join(dir, filepath.Base(msg.Name))
	if err := os.WriteFile(path, msg.Content, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return ui.Err(apperr.Wrap(apperr.General, err, "Failed to write the temporary file %s.", path))
	}
	c := exec.Command(argv[0], append(argv[1:], path)...)
	return tea.ExecProcess(c, func(runErr error) tea.Msg {
		defer os.RemoveAll(dir)
		if runErr != nil {
			return ui.ErrMsg{Err: apperr.Wrap(apperr.General, runErr, "The editor %s exited with an error.", argv[0]).
				WithHint("Your changes were not applied. Set another editor with `webman config set editor <command>`.")}
		}
		edited, err := os.ReadFile(path)
		if err != nil {
			return ui.ErrMsg{Err: apperr.Wrap(apperr.General, err, "Failed to read back the edited file.")}
		}
		return msg.OnDone(edited, !bytes.Equal(edited, msg.Content), nil)
	})
}

// editorCommand resolves the editor argv: $VISUAL, $EDITOR, the `editor`
// setting, then nvim, vim, nano, vi (same order as the CLI).
func (m *model) editorCommand() ([]string, error) {
	candidates := []struct{ source, value string }{
		{"$VISUAL", os.Getenv("VISUAL")},
		{"$EDITOR", os.Getenv("EDITOR")},
		{"the editor setting", m.ctx.App.Config.Editor},
	}
	for _, c := range candidates {
		argv := strings.Fields(c.value)
		if len(argv) == 0 {
			continue
		}
		path, err := exec.LookPath(argv[0])
		if err != nil {
			return nil, apperr.Missing(fmt.Sprintf("The editor %q (from %s)", argv[0], c.source),
				"Install it, or choose another with `webman config set editor <command>`.")
		}
		argv[0] = path
		return argv, nil
	}
	for _, name := range fallbackEditors {
		if path, err := exec.LookPath(name); err == nil {
			return []string{path}, nil
		}
	}
	return nil, apperr.Missing("A text editor", "Install nvim, vim or nano, or set $EDITOR, or run `webman config set editor <command>`.")
}
