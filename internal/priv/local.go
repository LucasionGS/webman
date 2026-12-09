package priv

import (
	"context"
	"io"
	"os/exec"

	"github.com/LucasionGS/webman/internal/history"
	"github.com/LucasionGS/webman/internal/progress"
)

// Local executes privileged work in-process. Used when webman runs as root
// and by the `__priv` helper (ServeHelper) on the root side of sudo.
type Local struct {
	opts  Options
	store *history.Store
}

// NewLocal creates a Local executor.
func NewLocal(opts Options) *Local {
	return &Local{opts: opts, store: history.NewStore(opts.HistoryDir, opts.HistoryKeep)}
}

var _ Executor = (*Local)(nil)

// IsRoot implements Executor.
func (l *Local) IsRoot() bool { return true }

// NeedsAuth implements Executor.
func (l *Local) NeedsAuth(ctx context.Context) bool { return false }

// AuthCmd implements Executor.
func (l *Local) AuthCmd() *exec.Cmd { return nil }

// Apply implements Executor: Begin snapshot → Add every tx.Paths() → apply ops
// (atomic temp+rename writes keeping mode/owner, chown by name) → validate →
// Restore + Finish(StatusRestored) on failure → post → Finish(StatusApplied).
func (l *Local) Apply(ctx context.Context, tx *Transaction) (*Result, error) {
	// TODO(builder)
	panic("not implemented")
}

// Run implements Executor. Rejects names not in AllowedCommands with apperr.BadArgs.
func (l *Local) Run(ctx context.Context, cmd Command, sink progress.Sink) (*CommandOutput, error) {
	// TODO(builder)
	panic("not implemented")
}

// ReadFile implements Executor.
func (l *Local) ReadFile(ctx context.Context, path string) ([]byte, error) {
	// TODO(builder)
	panic("not implemented")
}

// Stat implements Executor.
func (l *Local) Stat(ctx context.Context, path string) (*FileInfo, error) {
	// TODO(builder)
	panic("not implemented")
}

// ReadDir implements Executor.
func (l *Local) ReadDir(ctx context.Context, path string) ([]FileInfo, error) {
	// TODO(builder)
	panic("not implemented")
}

// Glob implements Executor.
func (l *Local) Glob(ctx context.Context, pattern string) ([]string, error) {
	// TODO(builder)
	panic("not implemented")
}

// Open implements Executor.
func (l *Local) Open(ctx context.Context, path string) (io.ReadCloser, error) {
	// TODO(builder)
	panic("not implemented")
}

// Follow implements Executor (poll-based tail -F; reopen on inode change or truncation).
func (l *Local) Follow(ctx context.Context, path string, offset int64) (io.ReadCloser, error) {
	// TODO(builder)
	panic("not implemented")
}

// HistoryList implements history.Backend.
func (l *Local) HistoryList(ctx context.Context) ([]history.Entry, error) {
	return l.store.List()
}

// HistoryGet implements history.Backend.
func (l *Local) HistoryGet(ctx context.Context, id string) (*history.Detail, error) {
	return l.store.Get(id)
}

// HistoryRollback implements history.Backend: builds a Transaction that
// restores the entry's snapshot (with the stored validate/post), applies it
// with RollbackOf set, then marks the old entry rolled back.
func (l *Local) HistoryRollback(ctx context.Context, id string) (*history.Entry, error) {
	// TODO(builder)
	panic("not implemented")
}
