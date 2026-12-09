package system

import (
	"context"
	"os/exec"

	"github.com/LucasionGS/webman/internal/progress"
)

// CommandResult is the outcome of an external command.
type CommandResult struct {
	Argv     []string `json:"argv"`
	ExitCode int      `json:"exit_code"` // -1 when the command could not start
	Stdout   string   `json:"stdout"`
	Stderr   string   `json:"stderr"`
}

// OK reports whether the command exited with 0.
func (r *CommandResult) OK() bool { return r != nil && r.ExitCode == 0 }

// Combined returns stdout followed by stderr.
func (r *CommandResult) Combined() string { return r.Stdout + r.Stderr }

// RunOptions tune Run. The zero value captures output and inherits the environment.
type RunOptions struct {
	Dir   string        // working directory; "" = current
	Env   []string      // extra KEY=VALUE pairs appended to the environment
	Stdin []byte        // nil = no stdin
	Sink  progress.Sink // when set, output lines are streamed to Sink.Output as well as captured
}

// Which returns the absolute path of a binary in PATH, also checking
// /usr/sbin and /sbin (nginx often lives there and is not in a user's PATH).
func Which(name string) (string, bool) {
	// TODO(builder): exec.LookPath, then /usr/local/sbin, /usr/sbin, /sbin.
	p, err := exec.LookPath(name)
	return p, err == nil
}

// Run runs a command as the current user and captures its output. A non-zero
// exit is not an error (check CommandResult.OK); err is set only when the
// command cannot be started or ctx is cancelled.
func Run(ctx context.Context, opts RunOptions, name string, args ...string) (*CommandResult, error) {
	// TODO(builder): exec.CommandContext, capture, stream to opts.Sink via progress.Writer.
	panic("not implemented")
}
