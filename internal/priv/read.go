package priv

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/LucasionGS/webman/internal/history"
)

// followInterval is how often Follow polls for new data and rotation.
const followInterval = 250 * time.Millisecond

// toFileInfo converts an lstat result.
func toFileInfo(path string, fi fs.FileInfo) FileInfo {
	info := FileInfo{
		Path:    path,
		Name:    fi.Name(),
		Size:    fi.Size(),
		Mode:    fi.Mode(),
		ModTime: fi.ModTime(),
		IsDir:   fi.IsDir(),
	}
	info.UID, info.GID = history.Owner(fi)
	if fi.Mode()&fs.ModeSymlink != 0 {
		info.Link, _ = os.Readlink(path)
	}
	return info
}

// statPath lstat()s a path as the current user.
func statPath(path string) (*FileInfo, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	info := toFileInfo(path, fi)
	return &info, nil
}

// readDir lists a directory as the current user, lstat()ing each entry.
func readDir(path string) ([]FileInfo, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	out := make([]FileInfo, 0, len(entries))
	for _, e := range entries {
		p := filepath.Join(path, e.Name())
		fi, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue // removed meanwhile
		}
		if err != nil {
			return nil, err
		}
		out = append(out, toFileInfo(p, fi))
	}
	return out, nil
}

// globStrict expands a filepath.Match pattern like filepath.Glob, but
// returns permission errors instead of silently skipping unreadable
// directories, so the Sudo executor knows when to retry as root.
func globStrict(pattern string) ([]string, error) {
	if _, err := filepath.Match(pattern, ""); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(pattern) {
		return nil, errors.New("glob pattern must be absolute: " + pattern)
	}
	parts := strings.Split(strings.TrimPrefix(filepath.Clean(pattern), "/"), "/")
	paths := []string{"/"}
	for _, part := range parts {
		var next []string
		for _, base := range paths {
			if !strings.ContainsAny(part, `*?[\`) {
				p := filepath.Join(base, part)
				if _, err := os.Lstat(p); err == nil {
					next = append(next, p)
				} else if errors.Is(err, fs.ErrPermission) {
					return nil, err
				}
				continue
			}
			entries, err := os.ReadDir(base)
			if errors.Is(err, fs.ErrPermission) {
				return nil, err
			}
			if err != nil {
				continue
			}
			for _, e := range entries {
				if ok, _ := filepath.Match(part, e.Name()); ok {
					next = append(next, filepath.Join(base, e.Name()))
				}
			}
		}
		paths = next
		if len(paths) == 0 {
			break
		}
	}
	return paths, nil
}

// follower streams appended bytes of a file like `tail -F`.
type follower struct {
	path   string
	pr     *io.PipeReader
	pw     *io.PipeWriter
	cancel context.CancelFunc
}

// follow starts a follower from offset (-1 = current end). It polls, reopens
// the path when its inode changes (rotation) and seeks to 0 on truncation.
// It runs as the current user; the helper calls it as root.
func follow(ctx context.Context, path string, offset int64) (io.ReadCloser, error) {
	ctx, cancel := context.WithCancel(ctx)
	pr, pw := io.Pipe()
	f := &follower{path: path, pr: pr, pw: pw, cancel: cancel}
	go f.loop(ctx, offset)
	return f, nil
}

// Read implements io.Reader.
func (f *follower) Read(p []byte) (int, error) { return f.pr.Read(p) }

// Close stops following.
func (f *follower) Close() error {
	f.cancel()
	return f.pr.Close()
}

// loop copies data until ctx is cancelled or the reader is closed.
func (f *follower) loop(ctx context.Context, offset int64) {
	var file *os.File
	var ino uint64
	defer func() {
		if file != nil {
			_ = file.Close()
		}
	}()
	pos := offset
	buf := make([]byte, 64*1024)
	ticker := time.NewTicker(followInterval)
	defer ticker.Stop()

	for {
		if file == nil {
			if fh, err := os.Open(f.path); err == nil {
				file = fh
				if fi, err := fh.Stat(); err == nil {
					ino = inode(fi)
					if pos < 0 || pos > fi.Size() {
						pos = fi.Size()
					}
				}
				if _, err := fh.Seek(max(pos, 0), io.SeekStart); err != nil {
					pos = 0
				}
			} else if errors.Is(err, fs.ErrPermission) {
				f.pw.CloseWithError(err)
				return
			} else {
				pos = 0 // not there yet: once it appears, read it from the start
			}
		}
		if file != nil {
			for {
				n, err := file.Read(buf)
				if n > 0 {
					pos += int64(n)
					if _, werr := f.pw.Write(buf[:n]); werr != nil {
						return
					}
				}
				if err != nil {
					break
				}
			}
			// Rotation: the path now names another file (or none). Reopen it from the start.
			fi, err := os.Stat(f.path)
			if err != nil || inode(fi) != ino {
				if err == nil {
					_ = file.Close()
					file, pos = nil, 0
					continue
				}
			} else if fi.Size() < pos {
				pos = 0 // truncated in place
				_, _ = file.Seek(0, io.SeekStart)
			}
		}
		select {
		case <-ctx.Done():
			f.pw.CloseWithError(io.EOF)
			return
		case <-ticker.C:
		}
	}
}

// inode returns the inode number of fi.
func inode(fi fs.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Ino
	}
	return 0
}
