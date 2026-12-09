package cli

import (
	"bufio"
	"fmt"
	"io"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
)

// Prompter asks questions on the terminal. When Enabled is false (no TTY or
// --no-input) it never blocks: confirmations fail with a BadArgs error
// telling the user to pass --yes, and inputs fall back to their defaults.
type Prompter struct {
	In      io.Reader
	Out     io.Writer // prompts go to stderr so stdout stays clean
	Yes     bool      // --yes
	Enabled bool      // Env.Interactive()

	reader *bufio.Reader
}

// Confirm asks "<question> [y/N]: ". Only "y"/"yes" is yes. --yes answers yes without asking.
func (p *Prompter) Confirm(question string) (bool, error) {
	if p.Yes {
		return true, nil
	}
	if !p.Enabled {
		return false, apperr.BadArg("Confirmation needed: %s", question).
			WithHint("Pass --yes to confirm without a prompt.")
	}
	fmt.Fprintf(p.Out, "%s [y/N]: ", question)
	line, err := p.readLine()
	if err != nil {
		return false, err
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}

// Input asks for a line with a default shown in brackets. Non-interactive:
// returns def, or BadArgs naming flagHint (e.g. "--email") when def is "".
func (p *Prompter) Input(prompt, def, flagHint string) (string, error) {
	if !p.Enabled {
		if def == "" {
			return "", apperr.BadArg("Missing value: %s.", prompt).WithHint("Pass it with %s.", flagHint)
		}
		return def, nil
	}
	if def != "" {
		fmt.Fprintf(p.Out, "%s [%s]: ", prompt, def)
	} else {
		fmt.Fprintf(p.Out, "%s: ", prompt)
	}
	line, err := p.readLine()
	if err != nil {
		return "", err
	}
	if v := strings.TrimSpace(line); v != "" {
		return v, nil
	}
	return def, nil
}

// Password reads a secret without echo. Non-interactive is BadArgs naming flagHint.
func (p *Prompter) Password(prompt, flagHint string) (string, error) {
	// TODO(builder): disable echo (charmbracelet/x/term is already a dependency), read, restore.
	panic("not implemented")
}

// Select shows numbered options and returns the chosen index (def when the answer is empty or non-interactive).
func (p *Prompter) Select(prompt string, options []string, def int) (int, error) {
	// TODO(builder)
	panic("not implemented")
}

func (p *Prompter) readLine() (string, error) {
	if p.reader == nil {
		p.reader = bufio.NewReader(p.In)
	}
	line, err := p.reader.ReadString('\n')
	if err != nil && line == "" {
		return "", apperr.Wrap(apperr.General, err, "Failed to read input.")
	}
	return line, nil
}
