package priv

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strconv"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/history"
)

// lookupUID resolves a user name (or numeric uid); "" returns def.
func lookupUID(name string, def int) (int, error) {
	if name == "" {
		return def, nil
	}
	if n, err := strconv.Atoi(name); err == nil && n >= 0 {
		return n, nil
	}
	u, err := user.Lookup(name)
	if err != nil {
		return 0, apperr.BadArg("Unknown user %q.", name)
	}
	return strconv.Atoi(u.Uid)
}

// lookupGID resolves a group name (or numeric gid); "" returns def.
func lookupGID(name string, def int) (int, error) {
	if name == "" {
		return def, nil
	}
	if n, err := strconv.Atoi(name); err == nil && n >= 0 {
		return n, nil
	}
	g, err := user.LookupGroup(name)
	if err != nil {
		return 0, apperr.BadArg("Unknown group %q.", name)
	}
	return strconv.Atoi(g.Gid)
}

// checkOp validates one op against the policy without touching anything.
func (pol *policy) checkOp(op Op) error {
	if err := pol.checkWrite(op.Path); err != nil {
		return err
	}
	a, _ := pol.anchor(op.Path, true)
	switch op.Kind {
	case OpMkdir, OpChown:
		return checkMode(op.Path, op.Mode, true)
	case OpWrite:
		if err := checkMode(op.Path, op.Mode, false); err != nil {
			return err
		}
	case OpSymlink:
		if ra, _ := pol.anchor(op.Target, false); checkPathSyntax(op.Target) != nil || checkDotfiles(op.Target) != nil || ra == "" {
			return apperr.BadArg("Symlink target %q for %s must be an absolute, clean path inside the directories webman manages.", op.Target, op.Path)
		}
	case OpRename:
		if err := pol.checkWrite(op.Target); err != nil {
			return err
		}
		if ta, _ := pol.anchor(op.Target, true); ta != a || op.Target == ta {
			return apperr.BadArg("Cannot rename %s to %s: they are in different managed directories.", op.Path, op.Target)
		}
	case OpRemove:
	default:
		return apperr.BadArg("Unknown file operation %q.", op.Kind)
	}
	if op.Path == a {
		return apperr.BadArg("Refusing to %s %s itself.", op.Kind, op.Path)
	}
	return nil
}

// applyOp performs one op as root through a Loc: the parent directory is
// reached without following any symlink and the element is changed relative
// to it. Owners and modes are set on open descriptors.
func (pol *policy) applyOp(op Op) error {
	if err := pol.checkOp(op); err != nil {
		return err
	}
	loc, err := pol.open(op.Path, true, true)
	if err != nil {
		return err
	}
	defer loc.Close()
	cur, statErr := loc.Lstat()
	exists := statErr == nil
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return statErr
	}

	switch op.Kind {
	case OpWrite:
		if exists && cur.IsDir() {
			return apperr.Failed("Cannot write %s: it is a directory.", op.Path)
		}
		mode, defUID, defGID := fs.FileMode(0o644), 0, 0
		if exists && cur.Mode().IsRegular() {
			mode = cur.Mode().Perm()
			defUID, defGID = history.Owner(cur)
		}
		if op.Mode != 0 {
			mode = op.Mode
		}
		uid, gid, err := owners(op, defUID, defGID)
		if err != nil {
			return err
		}
		return loc.WriteFile(op.Content, history.UnixMode(mode), uid, gid)

	case OpSymlink:
		if exists && cur.IsDir() {
			return apperr.Failed("Cannot create the symlink %s: a directory is in the way.", op.Path)
		}
		uid, gid, err := owners(op, 0, 0)
		if err != nil {
			return err
		}
		return loc.Symlink(op.Target, uid, gid)

	case OpRemove:
		if !exists {
			return nil
		}
		if cur.IsDir() {
			if !op.Recursive {
				return apperr.Failed("Cannot remove %s: it is a directory and the removal is not recursive.", op.Path)
			}
			return loc.RemoveAll()
		}
		return loc.Remove()

	case OpMkdir:
		if exists && !cur.IsDir() {
			return apperr.Failed("Cannot create the directory %s: a file is in the way.", op.Path)
		}
		mode, defUID, defGID := fs.FileMode(0o755), 0, 0
		if exists {
			mode = cur.Mode() & (fs.ModePerm | fs.ModeSetgid | fs.ModeSticky)
			defUID, defGID = history.Owner(cur)
		}
		if op.Mode != 0 {
			mode = op.Mode
		}
		uid, gid, err := owners(op, defUID, defGID)
		if err != nil {
			return err
		}
		if !exists {
			if err := loc.Mkdir(0o700); err != nil {
				return err
			}
		}
		return loc.SetMeta(history.UnixMode(mode), uid, gid)

	case OpRename:
		if !exists {
			return apperr.Failed("Cannot rename %s: it does not exist.", op.Path)
		}
		dst, err := pol.open(op.Target, true, true)
		if err != nil {
			return err
		}
		defer dst.Close()
		if fi, err := dst.Lstat(); err == nil && fi.IsDir() {
			return apperr.Failed("Cannot rename %s to %s: a directory is in the way.", op.Path, op.Target)
		}
		return loc.Rename(dst)

	case OpChown:
		if !exists {
			return apperr.Failed("Cannot change the owner of %s: it does not exist.", op.Path)
		}
		defUID, defGID := history.Owner(cur)
		uid, gid, err := owners(op, defUID, defGID)
		if err != nil {
			return err
		}
		mode := history.UnixMode(cur.Mode())
		if op.Mode != 0 {
			mode = history.UnixMode(op.Mode)
		}
		if !cur.IsDir() && mode&0o6000 != 0 {
			mode &^= 0o6000 // chown would clear these anyway; never re-add setuid/setgid to a file
		}
		return loc.SetMeta(mode, uid, gid)
	}
	return apperr.BadArg("Unknown file operation %q.", op.Kind)
}

// owners resolves an op's Owner/Group with defaults.
func owners(op Op, defUID, defGID int) (int, int, error) {
	uid, err := lookupUID(op.Owner, defUID)
	if err != nil {
		return 0, 0, err
	}
	gid, err := lookupGID(op.Group, defGID)
	if err != nil {
		return 0, 0, err
	}
	return uid, gid, nil
}

// walkRemoved calls fn for every path below each directory the transaction
// removes recursively (parents first), except for ops with SkipSnapshot.
// Entries are only listed here; each is resolved strictly when snapshotted.
func (pol *policy) walkRemoved(tx *Transaction, fn func(path string, d fs.DirEntry) error) error {
	for _, op := range tx.Ops {
		if op.Kind != OpRemove || !op.Recursive || op.SkipSnapshot {
			continue
		}
		loc, err := pol.open(op.Path, true, false)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		fi, err := loc.Lstat()
		if err != nil || !fi.IsDir() {
			_ = loc.Close()
			continue
		}
		sub, err := loc.Sub()
		_ = loc.Close()
		if err != nil {
			return err
		}
		err = fs.WalkDir(sub.FS(), ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if p == "." {
				return nil
			}
			return fn(filepath.Join(op.Path, p), d)
		})
		_ = sub.Close()
		if err != nil {
			return apperr.Wrap(apperr.General, err, "Could not read %s.", op.Path)
		}
	}
	return nil
}

// snapPath is one path to snapshot.
type snapPath struct {
	path string
	skip bool  // Op.SkipSnapshot: record without content
	size int64 // regular file size when known from a directory walk; -1 = look it up
}

// snapshotPaths lists everything to snapshot for tx in order: missing
// ancestors inside managed directories (top-down) before each path, and,
// unless tx.NoSnapshot, the contents of directories removed recursively.
func (pol *policy) snapshotPaths(tx *Transaction) ([]snapPath, error) {
	var out []snapPath
	seen := map[string]bool{}
	add := func(p string, skip bool, size int64) {
		if !seen[p] {
			seen[p] = true
			out = append(out, snapPath{path: p, skip: skip, size: size})
		}
	}
	skipped := map[string]bool{}
	for _, op := range tx.Ops {
		if op.SkipSnapshot {
			skipped[op.Path] = true
		}
	}
	for _, p := range tx.Paths() {
		var missing []string
		for dir := filepath.Dir(p); pol.checkWrite(dir) == nil; dir = filepath.Dir(dir) {
			if _, err := os.Lstat(dir); err == nil {
				break
			}
			missing = append(missing, dir)
		}
		for i := len(missing) - 1; i >= 0; i-- {
			add(missing[i], false, 0)
		}
		add(p, skipped[p], -1)
	}
	if tx.NoSnapshot {
		return out, nil
	}
	err := pol.walkRemoved(tx, func(p string, d fs.DirEntry) error {
		var size int64
		if d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				size = fi.Size()
			}
		}
		add(p, false, size)
		return nil
	})
	return out, err
}

// snapshotSize returns the bytes a snapshot of paths would copy: every
// regular file the transaction overwrites or removes, except skipped ones.
func (pol *policy) snapshotSize(paths []snapPath) int64 {
	var total int64
	for _, sp := range paths {
		if sp.skip {
			continue
		}
		if sp.size >= 0 {
			total += sp.size
			continue
		}
		loc, err := pol.open(sp.path, true, false)
		if err != nil {
			continue
		}
		if fi, err := loc.Lstat(); err == nil && fi.Mode().IsRegular() {
			total += fi.Size()
		}
		_ = loc.Close()
	}
	return total
}

// checkSnapshotSize refuses a snapshot larger than budget.
func checkSnapshotSize(total, budget int64) error {
	if total > budget {
		return apperr.BadArg("This change would need a %s snapshot, over the limit of %s.", mib(total), mib(budget)).
			WithHint("Pass --no-snapshot to remove a directory without a snapshot (that removal can't be rolled back), or raise max_snapshot_bytes in %s (the limit is also at most half the free space).", HelperConfigFile)
	}
	return nil
}

// mib formats a byte count.
func mib(n int64) string {
	return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
}
