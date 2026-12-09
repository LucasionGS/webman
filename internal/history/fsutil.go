package history

import (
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
