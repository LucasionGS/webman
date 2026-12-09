package analyze

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/LucasionGS/webman/internal/priv"
)

// reader reads host files for the analysis: as the current user, or through
// the priv executor (which falls back to sudo on permission errors) when
// Options.UseSudo is set. Every method is read-only.
type reader struct {
	ctx  context.Context
	exec priv.Executor
	sudo bool
}

func (r *reader) readFile(path string) ([]byte, error) {
	if r.sudo {
		return r.exec.ReadFile(r.ctx, path)
	}
	return os.ReadFile(path)
}

func (r *reader) readDir(path string) ([]priv.FileInfo, error) {
	if r.sudo {
		return r.exec.ReadDir(r.ctx, path)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	out := make([]priv.FileInfo, 0, len(entries))
	for _, e := range entries {
		info := priv.FileInfo{Path: filepath.Join(path, e.Name()), Name: e.Name(), IsDir: e.IsDir()}
		if e.Type()&os.ModeSymlink != 0 {
			if target, err := os.Stat(info.Path); err == nil {
				info.IsDir = target.IsDir()
			}
		}
		out = append(out, info)
	}
	return out, nil
}

func (r *reader) glob(pattern string) []string {
	var paths []string
	var err error
	if r.sudo {
		paths, err = r.exec.Glob(r.ctx, pattern)
	} else {
		paths, err = filepath.Glob(pattern)
	}
	if err != nil {
		return nil
	}
	sort.Strings(paths)
	return paths
}

// exists reports whether path exists (following symlinks).
func (r *reader) exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// isDir reports whether path is a directory.
func (r *reader) isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// isSocket reports whether path is a unix socket.
func (r *reader) isSocket(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode()&os.ModeSocket != 0
}

// names returns the entry names of a directory (files only), "" entries skipped.
func (r *reader) fileNames(dir string) []string {
	entries, err := r.readDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir && !strings.HasPrefix(e.Name, ".") {
			out = append(out, e.Name)
		}
	}
	sort.Strings(out)
	return out
}
