package system

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"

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
	if p, err := exec.LookPath(name); err == nil {
		return p, true
	}
	if filepath.Base(name) != name {
		return "", false
	}
	for _, dir := range []string{"/usr/local/sbin", "/usr/sbin", "/sbin"} {
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return p, true
		}
	}
	return "", false
}

// Run runs a command as the current user and captures its output. A non-zero
// exit is not an error (check CommandResult.OK); err is set only when the
// command cannot be started or ctx is cancelled.
func Run(ctx context.Context, opts RunOptions, name string, args ...string) (*CommandResult, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = opts.Dir
	if len(opts.Env) > 0 {
		cmd.Env = append(os.Environ(), opts.Env...)
	}
	if opts.Stdin != nil {
		cmd.Stdin = bytes.NewReader(opts.Stdin)
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	var sinkWriter io.WriteCloser
	if opts.Sink != nil {
		sinkWriter = progress.Writer(opts.Sink)
		cmd.Stdout = io.MultiWriter(&stdout, sinkWriter)
		cmd.Stderr = io.MultiWriter(&stderr, sinkWriter)
	}

	err := cmd.Run()
	if sinkWriter != nil {
		_ = sinkWriter.Close()
	}
	res := &CommandResult{Argv: append([]string{name}, args...), Stdout: stdout.String(), Stderr: stderr.String()}
	if err == nil {
		return res, nil
	}
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
		return res, nil
	}
	res.ExitCode = -1
	return res, err
}
