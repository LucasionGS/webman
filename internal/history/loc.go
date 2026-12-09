package history

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// Loc is one path opened for safe access as root: its parent directory,
// reached without following any symlink, plus the final element. Every
// operation acts on that element relative to the open parent, so a path
// swapped after resolution can't redirect it, and no symlink is ever
// followed on the way, not even one that stays inside the managed directory.
type Loc struct {
	Path   string   // absolute path, for messages
	Name   string   // final element
	parent *os.File // the parent directory
	root   *os.Root // the same directory as an os.Root; single-element operations never follow symlinks
}

// Resolver opens a Loc for an absolute path. create makes missing parent
// directories (root-owned 0755). A missing parent without create returns an
// error matching fs.ErrNotExist. The caller closes the Loc.
type Resolver func(path string, create bool) (*Loc, error)

// WholeFS resolves paths beneath `/` with the same no-symlink rule but no
// other confinement. Used by tests and as the Store default.
func WholeFS(path string, create bool) (*Loc, error) {
	if !filepath.IsAbs(path) || path == "/" || filepath.Clean(path) != path {
		return nil, fmt.Errorf("invalid path %q", path)
	}
	base, err := os.Open("/")
	if err != nil {
		return nil, err
	}
	defer base.Close()
	return NewLoc(base, "/", strings.TrimPrefix(path, "/"), create)
}

// errNoSymlinks explains a resolution failure caused by a symlink.
func errNoSymlinks(path string, err error) error {
	if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EXDEV) || errors.Is(err, unix.ENOTDIR) {
		return fmt.Errorf("%s: a symlink or non-directory is in the way; webman never follows symlinks there: %w", path, err)
	}
	return &fs.PathError{Op: "open", Path: path, Err: err}
}

// OpenDirBeneath opens the directory rel (relative, clean; "" or "." = base
// itself) below base without following any symlink: openat2 with
// RESOLVE_BENEATH|RESOLVE_NO_SYMLINKS, or an element-by-element O_NOFOLLOW
// walk on kernels without openat2 (and whenever create is set, which makes
// missing elements as root-owned 0755 directories).
func OpenDirBeneath(base *os.File, basePath, rel string, create bool) (*os.File, error) {
	full := filepath.Join(basePath, rel)
	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC
	if rel == "" || rel == "." {
		fd, err := unix.Openat(int(base.Fd()), ".", flags, 0)
		if err != nil {
			return nil, errNoSymlinks(full, err)
		}
		return os.NewFile(uintptr(fd), full), nil
	}
	if !create {
		how := &unix.OpenHow{Flags: uint64(flags), Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS}
		for range 8 {
			fd, err := unix.Openat2(int(base.Fd()), rel, how)
			if err == unix.EAGAIN {
				continue // a concurrent rename; the kernel asks for a retry
			}
			if err == nil {
				return os.NewFile(uintptr(fd), full), nil
			}
			if err != unix.ENOSYS && err != unix.EPERM {
				return nil, errNoSymlinks(full, err)
			}
			break // no openat2 (kernel < 5.6, or filtered): walk instead
		}
	}

	fd, err := unix.Openat(int(base.Fd()), ".", flags, 0)
	if err != nil {
		return nil, errNoSymlinks(basePath, err)
	}
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." || part == ".." {
			_ = unix.Close(fd)
			return nil, fmt.Errorf("invalid path element %q in %s", part, full)
		}
		next, err := unix.Openat(fd, part, flags|unix.O_NOFOLLOW, 0)
		if err == unix.ENOENT && create {
			if err = unix.Mkdirat(fd, part, 0o755); err == nil || err == unix.EEXIST {
				next, err = unix.Openat(fd, part, flags|unix.O_NOFOLLOW, 0)
			}
		}
		_ = unix.Close(fd)
		if err != nil {
			return nil, errNoSymlinks(full, err)
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), full), nil
}

// NewLoc resolves rel below base (see OpenDirBeneath for the parent) and
// returns a Loc for its final element.
func NewLoc(base *os.File, basePath, rel string, create bool) (*Loc, error) {
	dir, name := filepath.Split(rel)
	if name == "" || name == "." || name == ".." {
		return nil, fmt.Errorf("invalid path %q", filepath.Join(basePath, rel))
	}
	parent, err := OpenDirBeneath(base, basePath, strings.TrimSuffix(dir, "/"), create)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(fmt.Sprintf("/proc/self/fd/%d", parent.Fd()))
	if err != nil {
		_ = parent.Close()
		return nil, err
	}
	return &Loc{Path: filepath.Join(basePath, rel), Name: name, parent: parent, root: root}, nil
}

// Close releases the Loc.
func (l *Loc) Close() error {
	_ = l.root.Close()
	return l.parent.Close()
}

// Lstat lstat()s the element.
func (l *Loc) Lstat() (fs.FileInfo, error) { return l.root.Lstat(l.Name) }

// Readlink reads the element as a symlink.
func (l *Loc) Readlink() (string, error) { return l.root.Readlink(l.Name) }

// Remove removes the element (a file, symlink or empty directory).
func (l *Loc) Remove() error { return l.root.Remove(l.Name) }

// RemoveAll removes the element and, for a directory, everything below it (symlinks are removed, not followed).
func (l *Loc) RemoveAll() error { return l.root.RemoveAll(l.Name) }

// Mkdir creates the element as a directory.
func (l *Loc) Mkdir(perm fs.FileMode) error { return l.root.Mkdir(l.Name, perm) }

// Lchown sets the owner without following a symlink.
func (l *Loc) Lchown(uid, gid int) error { return l.root.Lchown(l.Name, uid, gid) }

// Sync fsyncs the parent directory so a rename in it is durable.
func (l *Loc) Sync() error {
	if err := l.parent.Sync(); err != nil && !errors.Is(err, unix.EINVAL) {
		return err
	}
	return nil
}

// Open opens the element read-only with O_NOFOLLOW. Only regular files and
// directories are returned (a FIFO or device is refused).
func (l *Loc) Open() (*os.File, error) {
	fd, err := unix.Openat(int(l.parent.Fd()), l.Name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errNoSymlinks(l.Path, err)
	}
	f := os.NewFile(uintptr(fd), l.Path)
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() && !fi.IsDir() {
		err = fmt.Errorf("%s is not a regular file or directory", l.Path)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// Sub returns the element (a directory) as an os.Root, for walking a tree
// that is about to be removed. Inside it, entries are only listed.
func (l *Loc) Sub() (*os.Root, error) {
	fd, err := unix.Openat(int(l.parent.Fd()), l.Name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errNoSymlinks(l.Path, err)
	}
	defer unix.Close(fd)
	return os.OpenRoot(fmt.Sprintf("/proc/self/fd/%d", fd))
}

// tempName returns a hidden, random sibling name.
func (l *Loc) tempName() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "." + l.Name + ".webman-" + hex.EncodeToString(b)
}

// WriteFile replaces the element with data: a temp file in the same
// directory gets owner and mode on its descriptor (unix bits, see UnixMode),
// is fsynced and renamed over the element, then the directory is fsynced.
// An existing symlink is replaced, not followed.
func (l *Loc) WriteFile(data []byte, mode uint32, uid, gid int) error {
	tmp := l.tempName()
	fd, err := unix.Openat(int(l.parent.Fd()), tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return &fs.PathError{Op: "create", Path: l.Path, Err: err}
	}
	f := os.NewFile(uintptr(fd), tmp)
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
			_ = l.root.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		return err
	}
	// chown clears setuid/setgid, so set the mode afterwards.
	if err := f.Chown(uid, gid); err != nil {
		return err
	}
	if err := f.Chmod(FileMode(mode)); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := l.root.Rename(tmp, l.Name); err != nil {
		return err
	}
	ok = true
	return l.Sync()
}

// Symlink creates or replaces the element as a symlink to target (temp link + rename).
func (l *Loc) Symlink(target string, uid, gid int) error {
	tmp := l.tempName()
	if err := l.root.Symlink(target, tmp); err != nil {
		return err
	}
	if err := l.root.Lchown(tmp, uid, gid); err != nil {
		_ = l.root.Remove(tmp)
		return err
	}
	if err := l.root.Rename(tmp, l.Name); err != nil {
		_ = l.root.Remove(tmp)
		return err
	}
	return l.Sync()
}

// SetMeta sets owner and mode on an O_NOFOLLOW descriptor of the element
// (fchown/fchmod). A symlink only gets its owner (lchown); symlinks have no
// mode on Linux.
func (l *Loc) SetMeta(mode uint32, uid, gid int) error {
	li, err := l.Lstat()
	if err != nil {
		return err
	}
	if li.Mode()&fs.ModeSymlink != 0 {
		return l.Lchown(uid, gid)
	}
	f, err := l.Open()
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Chown(uid, gid); err != nil {
		return err
	}
	return f.Chmod(FileMode(mode))
}

// Rename moves the element to dst (renameat between the two open parents).
func (l *Loc) Rename(dst *Loc) error {
	if err := unix.Renameat(int(l.parent.Fd()), l.Name, int(dst.parent.Fd()), dst.Name); err != nil {
		return &os.LinkError{Op: "rename", Old: l.Path, New: dst.Path, Err: err}
	}
	if err := dst.Sync(); err != nil {
		return err
	}
	return l.Sync()
}
