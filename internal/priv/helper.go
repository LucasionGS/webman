package priv

import (
	"context"
	"io"
)

// HelperCommand is the hidden subcommand name the Sudo executor invokes.
const HelperCommand = "__priv"

// ServeHelper is the body of `webman __priv`: it must run as root (else exit
// 4), reads one Request from stdin, executes it with a Local executor, writes
// Response frames (or raw bytes for open/follow) to stdout and returns the
// process exit code (apperr.CodeOf of the error, 0 on success).
func ServeHelper(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) int {
	// TODO(builder)
	panic("not implemented")
}
