package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/charmbracelet/x/term"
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
	if errors.Is(err, io.EOF) { // Ctrl+D answers no
		fmt.Fprintln(p.Out)
		return false, nil
	}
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
	if errors.Is(err, io.EOF) { // Ctrl+D takes the default
		fmt.Fprintln(p.Out)
		if def == "" {
			return "", apperr.BadArg("Missing value: %s.", prompt).WithHint("Pass it with %s.", flagHint)
		}
		return def, nil
	}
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
	if !p.Enabled {
		return "", apperr.BadArg("Missing value: %s.", prompt).WithHint("Pass it with %s.", flagHint)
	}
	fd := os.Stdin.Fd()
	if f, ok := p.In.(*os.File); ok {
		fd = f.Fd()
	}
	fmt.Fprintf(p.Out, "%s: ", prompt)
	secret, err := term.ReadPassword(fd)
	fmt.Fprintln(p.Out)
	if err != nil {
		return "", apperr.Wrap(apperr.General, err, "Failed to read input.")
	}
	return string(secret), nil
}

// Select shows numbered options and returns the chosen index (def when the answer is empty or non-interactive).
// A def outside the options means there is no default: non-interactive then fails with BadArgs, and an empty answer asks again.
func (p *Prompter) Select(prompt string, options []string, def int) (int, error) {
	hasDef := def >= 0 && def < len(options)
	if !p.Enabled {
		if !hasDef {
			return -1, apperr.BadArg("Missing choice: %s.", prompt).WithHint("Pass it as an option, or run in a terminal.")
		}
		return def, nil
	}
	fmt.Fprintln(p.Out, prompt)
	for i, o := range options {
		marker := " "
		if hasDef && i == def {
			marker = "*"
		}
		fmt.Fprintf(p.Out, " %s %d) %s\n", marker, i+1, o)
	}
	for {
		if hasDef {
			fmt.Fprintf(p.Out, "Choose [%d]: ", def+1)
		} else {
			fmt.Fprint(p.Out, "Choose: ")
		}
		line, err := p.readLine()
		if err != nil {
			if errors.Is(err, io.EOF) && hasDef {
				fmt.Fprintln(p.Out)
				return def, nil
			}
			return -1, err
		}
		answer := strings.TrimSpace(line)
		if answer == "" && hasDef {
			return def, nil
		}
		if n, convErr := strconv.Atoi(answer); convErr == nil && n >= 1 && n <= len(options) {
			return n - 1, nil
		}
		for i, o := range options {
			if answer != "" && strings.EqualFold(answer, o) {
				return i, nil
			}
		}
		fmt.Fprintf(p.Out, "Enter a number from 1 to %d.\n", len(options))
	}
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
