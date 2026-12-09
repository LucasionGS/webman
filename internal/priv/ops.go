package priv

import (
	"errors"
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
	switch op.Kind {
	case OpWrite, OpChown:
		return checkMode(op.Path, op.Mode, false)
	case OpMkdir:
		return checkMode(op.Path, op.Mode, true)
	case OpSymlink:
		if err := checkPathSyntax(op.Target); err != nil {
			return apperr.BadArg("Symlink target %q for %s must be an absolute, clean path.", op.Target, op.Path)
		}
	case OpRename:
		return pol.checkWrite(op.Target)
	case OpRemove:
	default:
		return apperr.BadArg("Unknown file operation %q.", op.Kind)
	}
	return nil
}

// applyOp performs one op as root. The policy is checked again right before
// the change, since an earlier op may have changed the directories on the way.
func (pol *policy) applyOp(op Op) error {
	if err := pol.checkOp(op); err != nil {
		return err
	}
	cur, statErr := os.Lstat(op.Path)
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
		if err := os.MkdirAll(filepath.Dir(op.Path), 0o755); err != nil {
			return err
		}
		return history.WriteFileAtomic(op.Path, op.Content, history.UnixMode(mode), uid, gid)

	case OpSymlink:
		if exists && cur.IsDir() {
			return apperr.Failed("Cannot create the symlink %s: a directory is in the way.", op.Path)
		}
		uid, gid, err := owners(op, 0, 0)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(op.Path), 0o755); err != nil {
			return err
		}
		return history.SymlinkAtomic(op.Target, op.Path, uid, gid)

	case OpRemove:
		if !exists {
			return nil
		}
		if cur.IsDir() {
			if !op.Recursive {
				return apperr.Failed("Cannot remove %s: it is a directory and the removal is not recursive.", op.Path)
			}
			return os.RemoveAll(op.Path)
		}
		return os.Remove(op.Path)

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
		if err := os.MkdirAll(op.Path, 0o755); err != nil {
			return err
		}
		return history.SetMeta(op.Path, history.UnixMode(mode), uid, gid)

	case OpRename:
		if !exists {
			return apperr.Failed("Cannot rename %s: it does not exist.", op.Path)
		}
		if fi, err := os.Lstat(op.Target); err == nil && fi.IsDir() {
			return apperr.Failed("Cannot rename %s to %s: a directory is in the way.", op.Path, op.Target)
		}
		if err := os.MkdirAll(filepath.Dir(op.Target), 0o755); err != nil {
			return err
		}
		if err := os.Rename(op.Path, op.Target); err != nil {
			return err
		}
		return history.SyncDir(filepath.Dir(op.Target))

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
		return history.SetMeta(op.Path, mode, uid, gid)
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

// snapshotPaths lists everything to snapshot for tx in order: missing
// ancestors (top-down) before each path, and the contents of directories
// removed recursively (parents first).
func snapshotPaths(tx *Transaction) ([]string, error) {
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
		for dir := filepath.Dir(p); dir != "/" && dir != "."; dir = filepath.Dir(dir) {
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
	for _, op := range tx.Ops {
		if op.Kind != OpRemove || !op.Recursive {
			continue
		}
		fi, err := os.Lstat(op.Path)
		if err != nil || !fi.IsDir() {
			continue
		}
		err = filepath.WalkDir(op.Path, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			add(p)
			return nil
		})
		if err != nil {
			return nil, apperr.Wrap(apperr.General, err, "Could not snapshot %s.", op.Path)
		}
	}
	return out, nil
}
