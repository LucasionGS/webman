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
	"syscall"
)

// Resolver returns the os.Root through which path must be accessed and the
// path relative to it. Every read and change of a snapshotted path goes
// through the returned root, so a symlink planted on the way can never lead
// outside it. The caller closes the root.
type Resolver func(path string) (root *os.Root, rel string, err error)

// WholeFS resolves every absolute path against `/` (no confinement). Used by
// tests and as the Store default.
func WholeFS(path string) (*os.Root, string, error) {
	if !filepath.IsAbs(path) || path == "/" {
		return nil, "", fmt.Errorf("invalid path %q", path)
	}
	r, err := os.OpenRoot("/")
	return r, strings.TrimPrefix(path, "/"), err
}

// UnixMode converts an fs.FileMode to unix permission bits, including
// setuid (04000), setgid (02000) and sticky (01000).
func UnixMode(m fs.FileMode) uint32 {
	u := uint32(m.Perm())
	if m&fs.ModeSetuid != 0 {
		u |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		u |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		u |= 0o1000
	}
	return u
}

// FileMode converts unix permission bits (see UnixMode) back to an fs.FileMode.
func FileMode(u uint32) fs.FileMode {
	m := fs.FileMode(u & 0o777)
	if u&0o4000 != 0 {
		m |= fs.ModeSetuid
	}
	if u&0o2000 != 0 {
		m |= fs.ModeSetgid
	}
	if u&0o1000 != 0 {
		m |= fs.ModeSticky
	}
	return m
}

// Owner returns the uid and gid of a file.
func Owner(fi fs.FileInfo) (uid, gid int) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid), int(st.Gid)
	}
	return 0, 0
}

// sameFile reports whether two stat results name the same inode.
func sameFile(a, b fs.FileInfo) bool {
	sa, ok1 := a.Sys().(*syscall.Stat_t)
	sb, ok2 := b.Sys().(*syscall.Stat_t)
	return ok1 && ok2 && sa.Dev == sb.Dev && sa.Ino == sb.Ino
}

// errSymlink means the final path element is a symlink where a file was expected.
var errSymlink = errors.New("is a symlink")

// OpenNoFollow opens rel inside root read-only and verifies, after opening,
// that the final element is not a symlink (os.Root follows symlinks that stay
// inside the root, so the opened inode is compared with an lstat). FIFOs and
// devices are refused.
func OpenNoFollow(root *os.Root, rel string) (*os.File, error) {
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err == nil {
		var li fs.FileInfo
		if li, err = root.Lstat(rel); err == nil && !sameFile(fi, li) {
			err = fmt.Errorf("%s: %w", rel, errSymlink)
		}
	}
	if err == nil && !fi.Mode().IsRegular() && !fi.IsDir() {
		err = fmt.Errorf("%s is not a regular file or directory", rel)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// tempRel returns a hidden, random sibling name for rel.
func tempRel(rel string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return filepath.Join(filepath.Dir(rel), "."+filepath.Base(rel)+".webman-"+hex.EncodeToString(b))
}

// WriteFileAt replaces rel inside root with data: it writes a temp file in
// the same directory, sets owner and mode on the open file (unix bits, see
// UnixMode), fsyncs it and renames it over rel, then fsyncs the directory.
// An existing symlink at rel is replaced, not followed.
func WriteFileAt(root *os.Root, rel string, data []byte, mode uint32, uid, gid int) error {
	tmp := tempRel(rel)
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
			_ = root.Remove(tmp)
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
	if err := root.Rename(tmp, rel); err != nil {
		return err
	}
	ok = true
	return SyncDirAt(root, filepath.Dir(rel))
}

// SymlinkAt creates or replaces rel inside root as a symlink to target (temp link + rename).
func SymlinkAt(root *os.Root, target, rel string, uid, gid int) error {
	tmp := tempRel(rel)
	if err := root.Symlink(target, tmp); err != nil {
		return err
	}
	if err := root.Lchown(tmp, uid, gid); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	if err := root.Rename(tmp, rel); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	return SyncDirAt(root, filepath.Dir(rel))
}

// SyncDirAt fsyncs a directory inside root so a rename in it is durable.
func SyncDirAt(root *os.Root, rel string) error {
	d, err := root.Open(rel)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) {
		return err
	}
	return nil
}

// SetMetaAt sets owner and mode of rel inside root on an open descriptor
// (fchown/fchmod), so a path swapped after a check can't redirect it. A
// symlink only gets its owner (lchown); symlinks have no mode on Linux.
func SetMetaAt(root *os.Root, rel string, mode uint32, uid, gid int) error {
	li, err := root.Lstat(rel)
	if err != nil {
		return err
	}
	if li.Mode()&fs.ModeSymlink != 0 {
		return root.Lchown(rel, uid, gid)
	}
	f, err := OpenNoFollow(root, rel)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Chown(uid, gid); err != nil {
		return err
	}
	return f.Chmod(FileMode(mode))
}

// checkPrivateDir verifies that dir and every ancestor are owned by root (or
// by the current user, for dir itself) and not writable by group or others,
// so nobody else can plant or alter history entries.
func checkPrivateDir(dir string) error {
	euid := os.Geteuid()
	p := dir
	for {
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		uid, _ := Owner(fi)
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s is a symlink", p)
		case !fi.IsDir():
			return fmt.Errorf("%s is not a directory", p)
		case uid != 0 && uid != euid:
			return fmt.Errorf("%s is owned by uid %d", p, uid)
		case fi.Mode().Perm()&0o022 != 0 && fi.Mode()&fs.ModeSticky == 0:
			return fmt.Errorf("%s is writable by group or others", p)
		case p == dir && fi.Mode().Perm()&0o077 != 0:
			return fmt.Errorf("%s must have mode 0700", p)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return nil
		}
		p = parent
	}
}
