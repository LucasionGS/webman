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

	"github.com/LucasionGS/webman/internal/apperr"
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
	return info
}

// statPath lstat()s a path as the current user.
func statPath(path string) (*FileInfo, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	info := toFileInfo(path, fi)
	if fi.Mode()&fs.ModeSymlink != 0 {
		info.Link, _ = os.Readlink(path)
	}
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
		info := toFileInfo(p, fi)
		if fi.Mode()&fs.ModeSymlink != 0 {
			info.Link, _ = os.Readlink(p)
		}
		out = append(out, info)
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
	open   func() (*os.File, error)    // (re)opens the file; re-validated every time
	lstat  func() (fs.FileInfo, error) // the path's current state, for rotation
	pr     *io.PipeReader
	pw     *io.PipeWriter
	cancel context.CancelFunc
}

// followFile follows a path as the current user.
func followFile(ctx context.Context, path string, offset int64) (io.ReadCloser, error) {
	return follow(ctx, offset, func() (*os.File, error) { return os.Open(path) }, func() (fs.FileInfo, error) { return os.Stat(path) })
}

// follow starts a follower from offset (-1 = current end). It polls, reopens
// through open when the path names another inode (rotation) and seeks to 0
// on truncation. A missing file is waited for; any other open error (for
// example the path turned into a symlink) ends the stream with that error.
func follow(ctx context.Context, offset int64, open func() (*os.File, error), lstat func() (fs.FileInfo, error)) (io.ReadCloser, error) {
	ctx, cancel := context.WithCancel(ctx)
	pr, pw := io.Pipe()
	f := &follower{open: open, lstat: lstat, pr: pr, pw: pw, cancel: cancel}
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
			fh, err := f.open()
			switch {
			case err == nil:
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
			case errors.Is(err, fs.ErrNotExist):
				pos = 0 // not there yet: once it appears, read it from the start
			default:
				f.pw.CloseWithError(err)
				return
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
			// Rotation: the path now names another file (or a symlink). Reopen it from the start.
			fi, err := f.lstat()
			if err == nil && inode(fi) != ino {
				_ = file.Close()
				file, pos = nil, 0
				continue
			}
			if err == nil && fi.Size() < pos {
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

// openRegular opens a regular file for reading through the read policy
// (anchor os.Root, final element not a symlink).
func (pol *policy) openRegular(path string) (*os.File, error) {
	root, rel, err := pol.open(path, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := history.OpenNoFollow(root, rel)
	if err != nil {
		return nil, err
	}
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, apperr.BadArg("%s is not a regular file.", path)
	}
	return f, nil
}

// lstatRooted lstat()s a path through the read policy.
func (pol *policy) lstatRooted(path string) (fs.FileInfo, error) {
	root, rel, err := pol.open(path, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Lstat(rel)
}

// statRooted returns FileInfo for a path through the read policy.
func (pol *policy) statRooted(path string) (*FileInfo, error) {
	root, rel, err := pol.open(path, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	fi, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	info := toFileInfo(path, fi)
	if fi.Mode()&fs.ModeSymlink != 0 {
		info.Link, _ = root.Readlink(rel)
	}
	return &info, nil
}

// readDirRooted lists a directory through the read policy.
func (pol *policy) readDirRooted(path string) ([]FileInfo, error) {
	root, rel, err := pol.open(path, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	d, err := history.OpenNoFollow(root, rel)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	entries, err := d.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	out := make([]FileInfo, 0, len(entries))
	for _, e := range entries {
		if checkDotfiles(e.Name()) != nil {
			continue
		}
		fi, err := root.Lstat(filepath.Join(rel, e.Name()))
		if err != nil {
			continue
		}
		info := toFileInfo(filepath.Join(path, e.Name()), fi)
		if fi.Mode()&fs.ModeSymlink != 0 {
			info.Link, _ = root.Readlink(filepath.Join(rel, e.Name()))
		}
		out = append(out, info)
	}
	return out, nil
}
