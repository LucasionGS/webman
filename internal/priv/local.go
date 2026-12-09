package priv

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/system"

	"github.com/LucasionGS/webman/internal/history"
	"github.com/LucasionGS/webman/internal/progress"
)

// Local executes privileged work in-process. Used when webman runs as root
// and by the `__priv` helper (ServeHelper) on the root side of sudo.
type Local struct {
	opts   Options
	store  *history.Store
	pol    *policy
	user   string // recorded in history entries
	helper bool   // serving an unprivileged caller: reads are clamped to the read roots
}

// NewLocal creates a Local executor.
func NewLocal(opts Options) *Local {
	return &Local{
		opts:  opts,
		store: history.NewStore(opts.HistoryDir, opts.HistoryKeep),
		pol:   newPolicy(opts.Roots, opts.HistoryDir),
		user:  system.CurrentUser(),
	}
}

var _ Executor = (*Local)(nil)

// IsRoot implements Executor.
func (l *Local) IsRoot() bool { return true }

// NeedsAuth implements Executor.
func (l *Local) NeedsAuth(ctx context.Context) bool { return false }

// AuthCmd implements Executor.
func (l *Local) AuthCmd() *exec.Cmd { return nil }

// argvs converts commands to argv slices for history.
func argvs(cmds []Command) [][]string {
	var out [][]string
	for _, c := range cmds {
		out = append(out, c.Argv())
	}
	return out
}

// preflight checks commands before anything changes, so a missing nginx or a
// disallowed command fails without touching files.
func (l *Local) preflight(cmds ...[]Command) error {
	for _, list := range cmds {
		for _, c := range list {
			if _, err := resolveCommand(c, l.opts.OS); err != nil {
				return err
			}
		}
	}
	return nil
}

// Apply implements Executor: Begin snapshot → Add every tx.Paths() → apply ops
// (atomic temp+rename writes keeping mode/owner, chown by name) → validate →
// Restore + Finish(StatusRestored) on failure → post → Finish(StatusApplied).
func (l *Local) Apply(ctx context.Context, tx *Transaction) (*Result, error) {
	if tx == nil {
		return nil, apperr.BadArg("Missing transaction.")
	}
	if l.pol.err != nil {
		return nil, l.pol.err
	}
	for _, op := range tx.Ops {
		if err := l.pol.checkOp(op); err != nil {
			return nil, err
		}
	}
	for _, p := range tx.Snapshot {
		if err := l.pol.checkWrite(p); err != nil {
			return nil, err
		}
	}
	if err := l.preflight(tx.Validate, tx.Post); err != nil {
		return nil, err
	}
	res := &Result{Validate: []CommandOutput{}, Post: []CommandOutput{}}
	if len(tx.Ops) == 0 && len(tx.Snapshot) == 0 {
		return l.commit(ctx, nil, nil, tx.Validate, tx.Post, res)
	}

	unlock, err := l.store.Lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	rec, err := l.store.Begin(tx.Op, tx.Summary, l.user, argvs(tx.Validate), argvs(tx.Post))
	if err != nil {
		return nil, err
	}
	res.HistoryID = rec.Entry().ID
	paths, err := snapshotPaths(tx)
	if err == nil {
		for _, p := range paths {
			if err = rec.Add(p); err != nil {
				break
			}
		}
	}
	if err == nil {
		err = rec.Flush()
	}
	if err != nil {
		_ = rec.Finish(history.StatusFailed)
		return nil, err
	}

	return l.commit(ctx, rec, func() error {
		for _, op := range tx.Ops {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := l.pol.applyOp(op); err != nil {
				if apperr.As(err) != nil {
					return err
				}
				return apperr.Wrap(apperr.General, err, "Could not %s %s.", op.Kind, op.Path)
			}
		}
		return nil
	}, tx.Validate, tx.Post, res)
}

// commit runs change, then the validate commands, restoring rec's snapshot
// when either fails, then finishes the entry and runs the post commands.
// rec and change are nil for a transaction without file operations.
func (l *Local) commit(ctx context.Context, rec *history.Recorder, change func() error, validate, post []Command, res *Result) (*Result, error) {
	undo := func(status string, cause error) error {
		if rec == nil {
			return cause
		}
		rerr := rec.Restore()
		_ = rec.Finish(status)
		if rerr != nil {
			return apperr.Failed("The change failed and could not be fully undone.").
				WithDetail(fmt.Sprintf("%v\n\nRestore errors:\n%v", cause, rerr)).
				WithHint("Inspect it with `webman history %s`.", rec.Entry().ID)
		}
		return cause
	}

	if change != nil {
		if err := change(); err != nil {
			return res, undo(history.StatusFailed, err)
		}
	}
	for _, c := range validate {
		out, err := runCommand(ctx, c, l.opts.OS, nil)
		if out != nil {
			res.Validate = append(res.Validate, *out)
		}
		if err != nil {
			return res, undo(history.StatusRestored, err)
		}
		if out.ExitCode != 0 {
			msg := fmt.Sprintf("`%s` failed", strings.Join(out.Argv, " "))
			if rec != nil {
				msg += ", so the change was undone"
			}
			return res, undo(history.StatusRestored, apperr.Invalid(strings.TrimRight(out.Output, "\n"), "%s.", msg))
		}
	}
	if rec != nil {
		if err := rec.Finish(history.StatusApplied); err != nil {
			return res, apperr.Wrap(apperr.General, err, "The change was applied, but its history entry could not be saved.")
		}
	}
	for _, c := range post {
		out, err := runCommand(ctx, c, l.opts.OS, nil)
		if err != nil {
			out = &CommandOutput{Argv: c.Argv(), ExitCode: -1, Output: err.Error()}
		}
		res.Post = append(res.Post, *out)
		if out.ExitCode != 0 {
			res.PostFailed = true
		}
	}
	return res, nil
}

// Run implements Executor. Rejects names not in AllowedCommands with apperr.BadArgs.
func (l *Local) Run(ctx context.Context, cmd Command, sink progress.Sink) (*CommandOutput, error) {
	return runCommand(ctx, cmd, l.opts.OS, sink)
}

// checkRead clamps reads when serving an unprivileged caller.
func (l *Local) checkRead(path string) error {
	if !l.helper {
		return checkPathSyntax(path)
	}
	return l.pol.checkRead(path)
}

// ReadFile implements Executor.
func (l *Local) ReadFile(ctx context.Context, path string) ([]byte, error) {
	if err := l.checkRead(path); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// Stat implements Executor.
func (l *Local) Stat(ctx context.Context, path string) (*FileInfo, error) {
	if err := l.checkRead(path); err != nil {
		return nil, err
	}
	return statPath(path)
}

// ReadDir implements Executor.
func (l *Local) ReadDir(ctx context.Context, path string) ([]FileInfo, error) {
	if err := l.checkRead(path); err != nil {
		return nil, err
	}
	return readDir(path)
}

// Glob implements Executor.
func (l *Local) Glob(ctx context.Context, pattern string) ([]string, error) {
	matches, err := globStrict(pattern)
	if err != nil || !l.helper {
		return matches, err
	}
	out := []string{}
	for _, m := range matches {
		if l.pol.checkRead(m) == nil {
			out = append(out, m)
		}
	}
	return out, nil
}

// Open implements Executor.
func (l *Local) Open(ctx context.Context, path string) (io.ReadCloser, error) {
	if err := l.checkRead(path); err != nil {
		return nil, err
	}
	return os.Open(path)
}

// Follow implements Executor (poll-based tail -F; reopen on inode change or truncation).
func (l *Local) Follow(ctx context.Context, path string, offset int64) (io.ReadCloser, error) {
	if err := l.checkRead(path); err != nil {
		return nil, err
	}
	return follow(ctx, path, offset)
}

// HistoryList implements history.Backend.
func (l *Local) HistoryList(ctx context.Context) ([]history.Entry, error) {
	if l.pol.err != nil {
		return nil, l.pol.err
	}
	return l.store.List()
}

// HistoryGet implements history.Backend.
func (l *Local) HistoryGet(ctx context.Context, id string) (*history.Detail, error) {
	if l.pol.err != nil {
		return nil, l.pol.err
	}
	return l.store.Get(id)
}

// HistoryRollback implements history.Backend: records a new entry that
// snapshots the entry's paths, restores the old snapshot, validates with the
// stored validate commands (undoing the rollback on failure), runs the stored
// post commands and marks the old entry rolled back.
func (l *Local) HistoryRollback(ctx context.Context, id string) (*history.Entry, error) {
	if l.pol.err != nil {
		return nil, l.pol.err
	}
	unlock, err := l.store.Lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	old, read, err := l.store.Load(id)
	if err != nil {
		return nil, err
	}
	for _, f := range old.Files {
		if err := l.pol.checkWrite(f.Path); err != nil {
			return nil, err
		}
	}
	validate, post := commandsOf(old.Validate), commandsOf(old.Post)
	if err := l.preflight(validate, post); err != nil {
		return nil, err
	}

	rec, err := l.store.Begin("rollback", fmt.Sprintf("Roll back %s: %s", old.ID, old.Summary), l.user, old.Validate, old.Post)
	if err != nil {
		return nil, err
	}
	rec.Entry().RollbackOf = old.ID
	for _, f := range old.Files {
		if err = rec.Add(f.Path); err != nil {
			break
		}
	}
	if err == nil {
		err = rec.Flush()
	}
	if err != nil {
		_ = rec.Finish(history.StatusFailed)
		return nil, err
	}

	_, err = l.commit(ctx, rec, func() error {
		if err := rec.RestoreFrom(old.Files, read); err != nil {
			return apperr.Wrap(apperr.General, err, "Could not restore the files of %s.", old.ID)
		}
		return nil
	}, validate, post, &Result{})
	if err != nil {
		return nil, err
	}
	if err := l.store.MarkRolledBack(old.ID); err != nil {
		return nil, err
	}
	e := *rec.Entry()
	return &e, nil
}

// commandsOf converts stored argv slices back to commands.
func commandsOf(argvs [][]string) []Command {
	var out []Command
	for _, a := range argvs {
		out = append(out, CommandFromArgv(a))
	}
	return out
}
