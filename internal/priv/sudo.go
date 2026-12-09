package priv

import (
	"context"
	"io"
	"os/exec"

	"github.com/LucasionGS/webman/internal/history"
	"github.com/LucasionGS/webman/internal/progress"
)

// Sudo forwards privileged work to `sudo [-n] <self> __priv`, one process per
// call. Unprivileged reads are tried directly first.
type Sudo struct {
	opts Options
}

// NewSudo creates a Sudo executor.
func NewSudo(opts Options) *Sudo {
	return &Sudo{opts: opts}
}

var _ Executor = (*Sudo)(nil)

// IsRoot implements Executor.
func (s *Sudo) IsRoot() bool { return false }

// NeedsAuth implements Executor (`sudo -n true`).
func (s *Sudo) NeedsAuth(ctx context.Context) bool {
	// TODO(builder)
	panic("not implemented")
}

// AuthCmd implements Executor (`sudo -v`, stdio left for the caller to attach).
func (s *Sudo) AuthCmd() *exec.Cmd {
	return exec.Command("sudo", "-v")
}

// call runs the helper with req on stdin and decodes frames until Done,
// forwarding {"line"} frames to sink. Maps a sudo password failure under -n
// to apperr.Sudo(...) (exit 4).
func (s *Sudo) call(ctx context.Context, req *Request, sink progress.Sink) (*Response, error) {
	// TODO(builder): exec sudo [-n] self __priv; stdin = JSON(req); stderr passthrough when Interactive.
	panic("not implemented")
}

// Apply implements Executor.
func (s *Sudo) Apply(ctx context.Context, tx *Transaction) (*Result, error) {
	// TODO(builder)
	panic("not implemented")
}

// Run implements Executor.
func (s *Sudo) Run(ctx context.Context, cmd Command, sink progress.Sink) (*CommandOutput, error) {
	// TODO(builder)
	panic("not implemented")
}

// ReadFile implements Executor.
func (s *Sudo) ReadFile(ctx context.Context, path string) ([]byte, error) {
	// TODO(builder): os.ReadFile; on fs.ErrPermission fall back to ReqReadFile.
	panic("not implemented")
}

// Stat implements Executor.
func (s *Sudo) Stat(ctx context.Context, path string) (*FileInfo, error) {
	// TODO(builder)
	panic("not implemented")
}

// ReadDir implements Executor.
func (s *Sudo) ReadDir(ctx context.Context, path string) ([]FileInfo, error) {
	// TODO(builder)
	panic("not implemented")
}

// Glob implements Executor.
func (s *Sudo) Glob(ctx context.Context, pattern string) ([]string, error) {
	// TODO(builder)
	panic("not implemented")
}

// Open implements Executor.
func (s *Sudo) Open(ctx context.Context, path string) (io.ReadCloser, error) {
	// TODO(builder)
	panic("not implemented")
}

// Follow implements Executor. Closing the reader kills the helper.
func (s *Sudo) Follow(ctx context.Context, path string, offset int64) (io.ReadCloser, error) {
	// TODO(builder)
	panic("not implemented")
}

// HistoryList implements history.Backend.
func (s *Sudo) HistoryList(ctx context.Context) ([]history.Entry, error) {
	// TODO(builder)
	panic("not implemented")
}

// HistoryGet implements history.Backend.
func (s *Sudo) HistoryGet(ctx context.Context, id string) (*history.Detail, error) {
	// TODO(builder)
	panic("not implemented")
}

// HistoryRollback implements history.Backend.
func (s *Sudo) HistoryRollback(ctx context.Context, id string) (*history.Entry, error) {
	// TODO(builder)
	panic("not implemented")
}
