// Package history records a snapshot of every path a privileged transaction
// touches, so changes can be listed, diffed and rolled back.
//
// Two halves:
//   - Store works directly on the filesystem and is used only by the root
//     side of priv (the `__priv` helper or an in-process executor running as root).
//   - Service is the user-facing API. It talks to the root side through the
//     Backend interface, which priv.Executor implements.
//
// history must not import priv (priv imports history). Commands are stored as
// plain argv slices for that reason.
//
// On-disk layout (Dir is DefaultDir, root-owned, mode 0700):
//
//	<Dir>/<ID>/entry.json     Entry
//	<Dir>/<ID>/files/<n>      content of Files[n] when it was a regular file
package history

import (
	"context"
	"strings"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
)

// Entry statuses.
const (
	StatusApplied    = "applied"     // transaction applied and validated
	StatusRestored   = "restored"    // validation failed; the snapshot was restored automatically
	StatusFailed     = "failed"      // applying failed midway; the snapshot was restored
	StatusRolledBack = "rolled-back" // a later rollback restored this entry's snapshot
)

// Entry is one recorded transaction.
type Entry struct {
	// ID is sortable and unique: "<UTC yyyymmdd-hhmmss>-<op>", e.g. "20261209-144501-site.enable".
	ID      string    `json:"id"`
	Time    time.Time `json:"time"`
	Op      string    `json:"op"`      // transaction label, e.g. "site.enable"
	Summary string    `json:"summary"` // human sentence, e.g. "Enable site example.com"
	User    string    `json:"user"`    // invoking user ($SUDO_USER under sudo)
	Status  string    `json:"status"`  // one of the Status* constants

	Files []FileSnapshot `json:"files"`

	// Validate and Post are the transaction's validate/post commands as argv, replayed on rollback.
	Validate [][]string `json:"validate,omitempty"`
	Post     [][]string `json:"post,omitempty"`

	RollbackOf string `json:"rollback_of,omitempty"` // ID of the entry this rollback restored; "" for normal changes

	// Partial is true when the transaction ran with NoSnapshot: the contents of
	// directories it removed recursively were not saved and can't be restored.
	Partial bool `json:"partial,omitempty"`

	// Notes are remarks from applying or restoring, e.g. paths a rollback left alone.
	Notes []string `json:"notes,omitempty"`
}

// File kinds for FileSnapshot.Kind.
const (
	KindFile    = "file"
	KindSymlink = "symlink"
	KindDir     = "dir"
	KindMissing = "missing" // the path did not exist before the transaction
)

// FileSnapshot is the state of one path before the transaction.
type FileSnapshot struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"` // Kind* constant
	Mode   uint32 `json:"mode"` // unix permission bits incl. setuid/setgid/sticky (see UnixMode)
	UID    int    `json:"uid"`
	GID    int    `json:"gid"`
	Target string `json:"target,omitempty"` // symlink target (KindSymlink)
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256,omitempty"` // of the content (KindFile)
	Stored string `json:"stored,omitempty"` // relative path of the saved content inside the entry dir, e.g. "files/0"
	// Skipped is true when the content was deliberately not saved
	// (Op.SkipSnapshot, e.g. logs); restores and rollbacks leave the path alone.
	Skipped bool `json:"skipped,omitempty"`
}

// Detail is an entry plus per-file before/after content for diffs.
type Detail struct {
	Entry
	Diffs []FileDiff `json:"diffs"`
}

// FileDiff compares a snapshot with the path's current state.
type FileDiff struct {
	Path    string `json:"path"`
	Before  string `json:"before"`  // snapshot content ("" when missing/symlink/dir/binary)
	After   string `json:"after"`   // current content
	Unified string `json:"unified"` // unified diff Before → After; "" when equal
	Binary  bool   `json:"binary"`  // content not shown
}

// Backend is the root side of history, implemented by priv.Executor.
type Backend interface {
	// HistoryList returns all entries, newest first.
	HistoryList(ctx context.Context) ([]Entry, error)
	// HistoryGet returns one entry with diffs against the current files.
	HistoryGet(ctx context.Context, id string) (*Detail, error)
	// HistoryRollback restores an entry's snapshot as a new transaction (itself
	// snapshotted, validated and post-processed) and returns the new entry.
	// A failed validation restores the pre-rollback state and returns an apperr.Validation error.
	HistoryRollback(ctx context.Context, id string) (*Entry, error)
}

// Service is the user-facing history API used by cli, tui and api.
type Service struct {
	backend Backend
}

// NewService creates a Service over a Backend (the priv executor).
func NewService(b Backend) *Service {
	return &Service{backend: b}
}

// List returns all entries, newest first.
func (s *Service) List(ctx context.Context) ([]Entry, error) {
	return s.backend.HistoryList(ctx)
}

// Get returns one entry with diffs. id "" or "latest" means the newest entry.
func (s *Service) Get(ctx context.Context, id string) (*Detail, error) {
	id, err := s.Resolve(ctx, id, false)
	if err != nil {
		return nil, err
	}
	return s.backend.HistoryGet(ctx, id)
}

// Rollback restores the snapshot of entry id. id "" means the newest entry that is not itself rolled back.
func (s *Service) Rollback(ctx context.Context, id string) (*Entry, error) {
	id, err := s.Resolve(ctx, id, true)
	if err != nil {
		return nil, err
	}
	return s.backend.HistoryRollback(ctx, id)
}

// Resolve turns a user-given ID into a full entry ID. "" and "latest" mean the
// newest entry (for a rollback: the newest applied one), and a unique prefix
// of an ID matches that entry.
func (s *Service) Resolve(ctx context.Context, id string, rollback bool) (string, error) {
	entries, err := s.backend.HistoryList(ctx)
	if err != nil {
		return "", err
	}
	if id == "" || id == "latest" {
		for _, e := range entries {
			if !rollback || e.Status == StatusApplied {
				return e.ID, nil
			}
		}
		if rollback {
			return "", apperr.BadArg("There is no applied change to roll back.").WithHint("Run `webman history` to list recorded changes.")
		}
		return "", apperr.BadArg("No changes have been recorded yet.")
	}
	var matches []string
	for _, e := range entries {
		if e.ID == id {
			return id, nil
		}
		if strings.HasPrefix(e.ID, id) {
			matches = append(matches, e.ID)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return "", apperr.BadArg("No history entry with ID %q.", id).WithHint("Run `webman history` to list IDs.")
	}
	return "", apperr.BadArg("The ID %q matches %d entries.", id, len(matches)).WithHint("Use more of the ID, e.g. %s.", matches[0])
}

// UnifiedDiff returns a unified diff from a to b with the given file labels. Returns "" when equal.
func UnifiedDiff(a, b, labelA, labelB string) string {
	if a == b {
		return ""
	}
	return formatUnified(diffLines(splitLines(a), splitLines(b)), labelA, labelB)
}
