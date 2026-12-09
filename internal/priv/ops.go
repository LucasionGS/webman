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
	isAnchor := anchor(op.Path, pol.writeRoots) == op.Path
	switch op.Kind {
	case OpWrite:
		return checkMode(op.Path, op.Mode, false)
	case OpChown:
		return checkMode(op.Path, op.Mode, true)
	case OpMkdir:
		return checkMode(op.Path, op.Mode, true)
	case OpSymlink:
		if checkPathSyntax(op.Target) != nil || checkDotfiles(op.Target) != nil || anchor(op.Target, pol.readRoots) == "" {
			return apperr.BadArg("Symlink target %q for %s must be an absolute, clean path inside the directories webman manages.", op.Target, op.Path)
		}
	case OpRename:
		if err := pol.checkWrite(op.Target); err != nil {
			return err
		}
		if anchor(op.Path, pol.writeRoots) != anchor(op.Target, pol.writeRoots) {
			return apperr.BadArg("Cannot rename %s to %s: they are in different managed directories.", op.Path, op.Target)
		}
	case OpRemove:
	default:
		return apperr.BadArg("Unknown file operation %q.", op.Kind)
	}
	if isAnchor {
		return apperr.BadArg("Refusing to %s %s itself.", op.Kind, op.Path)
	}
	return nil
}

// applyOp performs one op as root, relative to the os.Root of the path's
// anchor, so no symlink can redirect it outside. Owners and modes are set on
// open descriptors.
func (pol *policy) applyOp(op Op) error {
	if err := pol.checkOp(op); err != nil {
		return err
	}
	root, rel, err := pol.open(op.Path, true)
	if err != nil {
		return err
	}
	defer root.Close()
	cur, statErr := root.Lstat(rel)
	exists := statErr == nil
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return statErr
	}
	parent := filepath.Dir(rel)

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
		if err := root.MkdirAll(parent, 0o755); err != nil {
			return err
		}
		return history.WriteFileAt(root, rel, op.Content, history.UnixMode(mode), uid, gid)

	case OpSymlink:
		if exists && cur.IsDir() {
			return apperr.Failed("Cannot create the symlink %s: a directory is in the way.", op.Path)
		}
		uid, gid, err := owners(op, 0, 0)
		if err != nil {
			return err
		}
		if err := root.MkdirAll(parent, 0o755); err != nil {
			return err
		}
		return history.SymlinkAt(root, op.Target, rel, uid, gid)

	case OpRemove:
		if !exists {
			return nil
		}
		if cur.IsDir() {
			if !op.Recursive {
				return apperr.Failed("Cannot remove %s: it is a directory and the removal is not recursive.", op.Path)
			}
			return root.RemoveAll(rel)
		}
		return root.Remove(rel)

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
		if err := root.MkdirAll(rel, 0o755); err != nil {
			return err
		}
		return history.SetMetaAt(root, rel, history.UnixMode(mode), uid, gid)

	case OpRename:
		if !exists {
			return apperr.Failed("Cannot rename %s: it does not exist.", op.Path)
		}
		target, err := filepath.Rel(anchor(op.Path, pol.writeRoots), op.Target)
		if err != nil {
			return err
		}
		if fi, err := root.Lstat(target); err == nil && fi.IsDir() {
			return apperr.Failed("Cannot rename %s to %s: a directory is in the way.", op.Path, op.Target)
		}
		if err := root.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := root.Rename(rel, target); err != nil {
			return err
		}
		return history.SyncDirAt(root, filepath.Dir(target))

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
		return history.SetMetaAt(root, rel, mode, uid, gid)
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
// removes recursively (parents first), through the policy's roots.
func (pol *policy) walkRemoved(tx *Transaction, fn func(path string, d fs.DirEntry) error) error {
	for _, op := range tx.Ops {
		if op.Kind != OpRemove || !op.Recursive {
			continue
		}
		root, rel, err := pol.open(op.Path, true)
		if err != nil {
			return err
		}
		a := anchor(op.Path, pol.writeRoots)
		fi, err := root.Lstat(rel)
		if err != nil || !fi.IsDir() {
			_ = root.Close()
			continue
		}
		err = fs.WalkDir(root.FS(), rel, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return fn(filepath.Join(a, p), d)
		})
		_ = root.Close()
		if err != nil {
			return apperr.Wrap(apperr.General, err, "Could not read %s.", op.Path)
		}
	}
	return nil
}

// checkSnapshotSize refuses a transaction whose recursive removals would
// snapshot more than budget bytes.
func (pol *policy) checkSnapshotSize(tx *Transaction, budget int64) error {
	var total int64
	err := pol.walkRemoved(tx, func(p string, d fs.DirEntry) error {
		if d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if total > budget {
		return apperr.BadArg("Removing this would need a %s snapshot, over the limit of %s.", mib(total), mib(budget)).
			WithHint("Pass --no-snapshot to remove it without a snapshot; that removal can't be rolled back. The limit is max_snapshot_bytes in %s (and at most half the free space).", HelperConfigFile)
	}
	return nil
}

// mib formats a byte count.
func mib(n int64) string {
	return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
}

// snapshotPaths lists everything to snapshot for tx in order: missing
// ancestors inside managed directories (top-down) before each path, and,
// unless tx.NoSnapshot, the contents of directories removed recursively.
func (pol *policy) snapshotPaths(tx *Transaction) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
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
			add(missing[i])
		}
		add(p)
	}
	if tx.NoSnapshot {
		return out, nil
	}
	err := pol.walkRemoved(tx, func(p string, d fs.DirEntry) error {
		add(p)
		return nil
	})
	return out, err
}
