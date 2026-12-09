package priv

import (
	"context"
	"io"
	"io/fs"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/LucasionGS/webman/internal/history"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/system"
	"github.com/LucasionGS/webman/internal/update/release"
)

// Executor runs privileged work. Every service that changes or reads
// root-owned state takes an Executor. It also implements history.Backend.
//
// Read methods first try the operation as the current user and only fall
// back to sudo on a permission error, so readable logs never prompt.
type Executor interface {
	history.Backend

	// IsRoot reports whether work runs in-process as root (no sudo).
	IsRoot() bool
	// NeedsAuth reports whether the next sudo call would ask for a password
	// (`sudo -n true` fails). Always false for root.
	NeedsAuth(ctx context.Context) bool
	// AuthCmd returns `sudo -v` for the TUI to run via tea.ExecProcess (and the
	// CLI before a batch) so the password prompt gets the terminal. nil for root.
	AuthCmd() *exec.Cmd

	// Apply snapshots, applies, validates and post-processes a transaction.
	// A failed validation restores the snapshot and returns apperr.Validation
	// (exit 3) with the validator output as Detail. Without a TTY and without
	// cached sudo credentials it returns apperr.NeedsSudo (exit 4).
	Apply(ctx context.Context, tx *Transaction) (*Result, error)

	// Run runs an allowlisted command as root, streaming output lines to sink
	// (nil = capture only). A non-zero exit is reported in CommandOutput, not as an error.
	Run(ctx context.Context, cmd Command, sink progress.Sink) (*CommandOutput, error)

	// ReadFile reads a file, using sudo only if needed.
	ReadFile(ctx context.Context, path string) ([]byte, error)
	// Stat lstat()s a path. A missing path returns an error matching fs.ErrNotExist.
	Stat(ctx context.Context, path string) (*FileInfo, error)
	// ReadDir lists a directory's entries.
	ReadDir(ctx context.Context, path string) ([]FileInfo, error)
	// Glob expands a filepath.Match pattern.
	Glob(ctx context.Context, pattern string) ([]string, error)
	// Open streams a file's bytes (logs, .gz files are returned raw). The caller closes it.
	Open(ctx context.Context, path string) (io.ReadCloser, error)
	// Follow streams bytes appended to a file from offset (-1 = current end),
	// surviving rotation like `tail -F`, until ctx is cancelled or the reader is closed.
	Follow(ctx context.Context, path string, offset int64) (io.ReadCloser, error)

	// SelfUpdate replaces the webman executable that runs as root (the
	// helper's own resolved executable) with the release tagged tag, from
	// the compiled-in release source. Nothing is recorded in history.
	SelfUpdate(ctx context.Context, tag string, sink progress.Sink) (*release.Installed, error)
}

// FileInfo is a JSON-safe subset of fs.FileInfo.
type FileInfo struct {
	Path    string      `json:"path"`
	Name    string      `json:"name"`
	Size    int64       `json:"size"`
	Mode    fs.FileMode `json:"mode"`
	ModTime time.Time   `json:"mod_time"`
	IsDir   bool        `json:"is_dir"`
	Link    string      `json:"link,omitempty"` // symlink target; "" for non-links
	UID     int         `json:"uid"`
	GID     int         `json:"gid"`
}

// Options configure an Executor.
type Options struct {
	// Self is the path of the webman binary for `sudo <Self> __priv`. "" = os.Executable().
	Self string
	// Interactive allows sudo to prompt for a password (a TTY is available and --no-input is not set).
	// When false, sudo is called with -n and a password request fails with apperr.NeedsSudo.
	Interactive bool
	// Roots are configured directories (nginx dirs, web root; build them with
	// RootsFromPatterns). They only add write roots inside the invoking user's
	// home; DefaultRoots are always managed. Passed to the helper with every request.
	Roots []string
	// LogPatterns are the config's log path patterns. A pattern with a
	// `{domain}` element below /var/log adds its directory as a write root.
	LogPatterns []string
	// OS is used for install hints in errors.
	OS system.OSInfo
}

// RootsFromPatterns turns config paths and path patterns into roots: each
// pattern is cut before its first element containing a `{placeholder}`, e.g.
// "/var/www/{domain}" → "/var/www" and "/var/log/nginx/{domain}.access.log" →
// "/var/log/nginx". Empty and relative values are skipped.
func RootsFromPatterns(patterns ...string) []string {
	var out []string
	for _, p := range patterns {
		if !filepath.IsAbs(p) {
			continue
		}
		parts := strings.Split(filepath.Clean(p), "/")
		for i, part := range parts {
			if strings.Contains(part, "{") {
				parts = parts[:i]
				break
			}
		}
		root := strings.Join(parts, "/")
		if root != "" && !slices.Contains(out, root) {
			out = append(out, root)
		}
	}
	return out
}

// New returns a Local executor when running as root, otherwise a Sudo executor.
func New(opts Options) Executor {
	if system.IsRoot() {
		return NewLocal(opts)
	}
	return NewSudo(opts)
}
