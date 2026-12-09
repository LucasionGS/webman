package history

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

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

// tempName returns a hidden, random sibling name for path.
func tempName(path string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".webman-"+hex.EncodeToString(b))
}

// WriteFileAtomic replaces path with data: it writes a temp file in the same
// directory, sets owner and mode (unix bits, see UnixMode), fsyncs it and
// renames it over path, then fsyncs the directory. An existing symlink at
// path is replaced, not followed. The parent directory must exist.
func WriteFileAtomic(path string, data []byte, mode uint32, uid, gid int) error {
	tmp := tempName(path)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
			_ = os.Remove(tmp)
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
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ok = true
	return SyncDir(filepath.Dir(path))
}

// SymlinkAtomic creates or replaces path as a symlink to target (temp link + rename).
func SymlinkAtomic(target, path string, uid, gid int) error {
	tmp := tempName(path)
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	if err := os.Lchown(tmp, uid, gid); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return SyncDir(filepath.Dir(path))
}

// SyncDir fsyncs a directory so a rename in it is durable.
func SyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) {
		return err
	}
	return nil
}

// SetMeta sets owner and mode of path without following a final symlink
// (the mode is skipped for symlinks, which have none on Linux).
func SetMeta(path string, mode uint32, uid, gid int) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if err := os.Lchown(path, uid, gid); err != nil {
		return err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return nil
	}
	return os.Chmod(path, FileMode(mode))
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
