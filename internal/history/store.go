package history

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/LucasionGS/webman/internal/apperr"
)

// maxDiffSize is the largest file shown as text in a diff; bigger files count as binary.
const maxDiffSize = 1 << 20

// idPattern matches entry IDs. IDs from callers are checked against it before
// they are joined to Dir, so they can never escape it.
var idPattern = regexp.MustCompile(`^\d{8}-\d{6}-[a-z0-9][a-z0-9._-]{0,63}$`)

// ValidID reports whether id has the shape of an entry ID.
func ValidID(id string) bool { return idPattern.MatchString(id) && !strings.Contains(id, "..") }

// Store is the root-side snapshot store on the local filesystem. Only priv
// uses it, always as root.
type Store struct {
	Dir  string // DefaultDir in production
	Keep int    // entries kept by Prune; <= 0 = keep all
	// Resolve confines access to snapshotted paths (snapshot, restore and the
	// current state in diffs). nil = WholeFS. priv sets it from its policy.
	Resolve Resolver
}

// DefaultDir is the fixed, root-owned history directory. It is compiled in
// rather than configurable, so a caller of the helper can't point it elsewhere.
const DefaultDir = "/var/lib/webman/history"

// NewStore returns a Store rooted at dir.
func NewStore(dir string, keep int) *Store {
	return &Store{Dir: dir, Keep: keep}
}

// resolve opens the Loc for path.
func (s *Store) resolve(path string, create bool) (*Loc, error) {
	if s.Resolve != nil {
		return s.Resolve(path, create)
	}
	return WholeFS(path, create)
}

// Recorder snapshots paths for one transaction. Use Begin → Add (every path
// the transaction touches, before touching it) → Finish.
type Recorder struct {
	store  *Store
	entry  *Entry
	dir    string
	seen   map[string]bool
	budget int64 // bytes left for content copies; < 0 = unlimited
}

// ErrBudget means a snapshot copy exceeded the remaining snapshot budget
// (for example a file that grew after the size check).
var ErrBudget = errors.New("the snapshot is larger than the configured limit")

// SetBudget limits the total bytes Add may copy from now on; < 0 = unlimited.
func (r *Recorder) SetBudget(n int64) { r.budget = n }

// checkDir validates Dir: absolute, clean, and (when it exists) private to root.
func (s *Store) checkDir() (exists bool, err error) {
	if s.Dir == "" || !filepath.IsAbs(s.Dir) || filepath.Clean(s.Dir) != s.Dir {
		return false, apperr.BadArg("The history directory must be an absolute path, got %q.", s.Dir).
			WithHint("Set it with: webman config set history.dir /var/lib/webman/history")
	}
	if _, err := os.Lstat(s.Dir); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err := checkPrivateDir(s.Dir); err != nil {
		return false, apperr.Wrap(apperr.General, err, "The history directory %s is not private to root.", s.Dir).
			WithHint("Make it root-owned with mode 0700: sudo chown root:root %s && sudo chmod 700 %s", s.Dir, s.Dir)
	}
	return true, nil
}

// ensureDir creates Dir (0700) when missing and validates it.
func (s *Store) ensureDir() error {
	exists, err := s.checkDir()
	if err != nil || exists {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return apperr.Wrap(apperr.General, err, "Could not create the history directory %s.", s.Dir)
	}
	_, err = s.checkDir()
	return err
}

// sanitizeOp turns a transaction label into the ID suffix: [a-z0-9.-], at most 40 chars.
func sanitizeOp(op string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(op) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '-' {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('-')
		}
	}
	s := strings.Trim(sb.String(), ".-")
	for strings.Contains(s, "..") {
		s = strings.ReplaceAll(s, "..", ".")
	}
	if len(s) > 40 {
		s = strings.Trim(s[:40], ".-")
	}
	if s == "" {
		s = "change"
	}
	return s
}

// Begin creates the entry directory (0700) and returns a Recorder.
// validate and post are the transaction's commands as argv.
func (s *Store) Begin(op, summary, user string, validate, post [][]string) (*Recorder, error) {
	if err := s.ensureDir(); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	base := now.Format("20060102-150405") + "-" + sanitizeOp(op)
	id := base
	for n := 2; ; n++ {
		err := os.Mkdir(filepath.Join(s.Dir, id), 0o700)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, apperr.Wrap(apperr.General, err, "Could not create history entry %s.", id)
		}
		id = fmt.Sprintf("%s-%d", base, n)
	}
	dir := filepath.Join(s.Dir, id)
	if err := os.Mkdir(filepath.Join(dir, "files"), 0o700); err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Could not create history entry %s.", id)
	}
	r := &Recorder{
		store:  s,
		dir:    dir,
		seen:   map[string]bool{},
		budget: -1,
		entry: &Entry{
			ID: id, Time: now, Op: op, Summary: summary, User: user,
			Files: []FileSnapshot{}, Validate: validate, Post: post,
		},
	}
	if err := r.Flush(); err != nil {
		return nil, err
	}
	return r, nil
}

// Add snapshots one path (lstat: kind, mode, uid/gid, symlink target, content copy). Adding the same path twice is a no-op.
func (r *Recorder) Add(path string) error {
	return r.add(path, false)
}

// AddSkipped records one path without copying its content (Op.SkipSnapshot,
// e.g. a log file). Restores and rollbacks leave such a path alone.
func (r *Recorder) AddSkipped(path string) error {
	return r.add(path, true)
}

// add records path, copying regular file content unless skip is set.
func (r *Recorder) add(path string, skip bool) error {
	if r.seen[path] {
		return nil
	}
	snap := FileSnapshot{Path: path, Skipped: skip}
	loc, err := r.store.resolve(path, false)
	var fi fs.FileInfo
	if err == nil {
		defer loc.Close()
		fi, err = loc.Lstat()
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		snap.Kind = KindMissing
	case err != nil:
		return apperr.Wrap(apperr.General, err, "Could not snapshot %s.", path).WithDetail(err.Error())
	default:
		snap.Mode = UnixMode(fi.Mode())
		snap.UID, snap.GID = Owner(fi)
		snap.Size = fi.Size()
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			snap.Kind = KindSymlink
			if snap.Target, err = loc.Readlink(); err != nil {
				return apperr.Wrap(apperr.General, err, "Could not snapshot %s.", path).WithDetail(err.Error())
			}
		case fi.IsDir():
			snap.Kind = KindDir
		case fi.Mode().IsRegular():
			snap.Kind = KindFile
			if skip {
				break
			}
			snap.Stored = "files/" + strconv.Itoa(len(r.entry.Files))
			if snap.Size, snap.SHA256, err = r.copyContent(loc, filepath.Join(r.dir, snap.Stored)); err != nil {
				if errors.Is(err, ErrBudget) {
					return apperr.Wrap(apperr.BadArgs, err, "Snapshotting %s would exceed the snapshot limit.", path).
						WithHint("The file grew since the size check. Retry, or skip the snapshot (--no-snapshot) if it can't be rolled back anyway.")
				}
				return apperr.Wrap(apperr.General, err, "Could not snapshot %s.", path).WithDetail(err.Error())
			}
		default:
			return apperr.Failed("%s is a special file (%s); webman only changes regular files, symlinks and directories.", path, fi.Mode().Type())
		}
	}
	r.seen[path] = true
	r.entry.Files = append(r.entry.Files, snap)
	return nil
}

// Discard deletes the entry directory of a transaction that never started
// changing files (a snapshot failed).
func (r *Recorder) Discard() error {
	if !ValidID(r.entry.ID) {
		return nil
	}
	return os.RemoveAll(r.dir)
}

// copyContent copies a regular file into the store (0600) within the
// remaining budget and returns its size and SHA-256.
func (r *Recorder) copyContent(loc *Loc, dst string) (int64, string, error) {
	in, err := loc.Open()
	if err != nil {
		return 0, "", err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, "", err
	}
	h := sha256.New()
	var n int64
	if r.budget >= 0 {
		n, err = io.CopyN(io.MultiWriter(out, h), in, r.budget+1)
		if err == io.EOF {
			err = nil
		}
		if err == nil && n > r.budget {
			err = ErrBudget
		}
		if err == nil {
			r.budget -= n
		}
	} else {
		n, err = io.Copy(io.MultiWriter(out, h), in)
	}
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return n, hex.EncodeToString(h.Sum(nil)), err
}

// writePrivate atomically writes a file inside the (private) history dir.
func writePrivate(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	f, err := os.Open(tmp)
	if err == nil {
		err = f.Sync()
		_ = f.Close()
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// Flush writes entry.json with the snapshots recorded so far, so an
// interrupted transaction can still be restored by hand.
func (r *Recorder) Flush() error {
	data, err := json.MarshalIndent(r.entry, "", "  ")
	if err != nil {
		return err
	}
	if err := writePrivate(filepath.Join(r.dir, "entry.json"), append(data, '\n')); err != nil {
		return apperr.Wrap(apperr.General, err, "Could not write history entry %s.", r.entry.ID)
	}
	return nil
}

// Entry returns the entry being recorded.
func (r *Recorder) Entry() *Entry { return r.entry }

// Restore puts every snapshotted path back exactly (content, mode, owner,
// symlink target; paths that were missing are removed; created dirs removed if empty).
func (r *Recorder) Restore() error {
	return r.RestoreFrom(r.entry.Files, func(i int) ([]byte, error) {
		return readStored(r.dir, r.entry.Files, i)
	})
}

// RestoreFrom puts the given snapshots back (used by Restore, and by a
// rollback with another entry's snapshots), every path through the Store's
// Resolver. Three passes:
//  1. remove, newest first, paths that were missing (directories only when empty);
//  2. recreate, in order, directories (root-owned 0700 for now), files and
//     symlinks (with their final owner and mode);
//  3. set the final owner and mode of directories, deepest first, after all
//     their children exist, so no other account owns a directory while
//     root is still writing into it.
//
// Paths recorded without content (AddSkipped) are left alone, with a note
// added to this recorder's entry. It keeps going after an error and returns
// all errors joined.
func (r *Recorder) RestoreFrom(files []FileSnapshot, read func(i int) ([]byte, error)) error {
	var errs []error
	for _, f := range files {
		if f.Skipped {
			r.entry.Notes = append(r.entry.Notes, fmt.Sprintf("Left %s alone: it was not snapshotted.", f.Path))
		}
	}
	for i := len(files) - 1; i >= 0; i-- {
		f := files[i]
		if f.Kind != KindMissing || f.Skipped {
			continue
		}
		if err := r.removeMissing(f.Path); err != nil {
			errs = append(errs, fmt.Errorf("restore %s: %w", f.Path, err))
		}
	}
	var dirs []FileSnapshot
	for i, f := range files {
		if f.Skipped {
			continue
		}
		if f.Kind == KindDir {
			dirs = append(dirs, f)
		}
		if err := r.restoreOne(f, i, read); err != nil {
			errs = append(errs, fmt.Errorf("restore %s: %w", f.Path, err))
		}
	}
	sort.SliceStable(dirs, func(i, j int) bool {
		return strings.Count(dirs[i].Path, "/") > strings.Count(dirs[j].Path, "/")
	})
	for _, f := range dirs {
		loc, err := r.store.resolve(f.Path, false)
		if err == nil {
			err = loc.SetMeta(f.Mode, f.UID, f.GID)
			_ = loc.Close()
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("restore %s: %w", f.Path, err))
		}
	}
	return errors.Join(errs...)
}

// removeMissing removes a path that did not exist in the snapshot.
func (r *Recorder) removeMissing(path string) error {
	loc, err := r.store.resolve(path, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer loc.Close()
	fi, err := loc.Lstat()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	err = loc.Remove()
	if err != nil && fi.IsDir() && (errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST)) {
		return nil // holds files the transaction did not create; leave it
	}
	return err
}

// restoreOne recreates a single non-missing snapshot (directory metadata is set later).
func (r *Recorder) restoreOne(f FileSnapshot, i int, read func(i int) ([]byte, error)) error {
	if f.Kind == KindMissing {
		return nil
	}
	loc, err := r.store.resolve(f.Path, true)
	if err != nil {
		return err
	}
	defer loc.Close()
	cur, err := loc.Lstat()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	exists := err == nil
	switch f.Kind {
	case KindDir:
		if exists && !cur.IsDir() {
			if err := loc.Remove(); err != nil {
				return err
			}
			exists = false
		}
		if !exists {
			return loc.Mkdir(0o700)
		}
		return nil
	case KindSymlink:
		if exists && cur.Mode()&fs.ModeSymlink != 0 {
			if t, err := loc.Readlink(); err == nil && t == f.Target {
				return loc.Lchown(f.UID, f.GID)
			}
		}
		if exists && cur.IsDir() {
			if err := loc.Remove(); err != nil {
				return err
			}
		}
		return loc.Symlink(f.Target, f.UID, f.GID)
	case KindFile:
		data, err := read(i)
		if err != nil {
			return err
		}
		if exists && cur.Mode().IsRegular() {
			if same, _ := sameContent(loc, f.SHA256); same {
				return loc.SetMeta(f.Mode, f.UID, f.GID)
			}
		}
		if exists && cur.IsDir() {
			if err := loc.Remove(); err != nil {
				return err
			}
		}
		return loc.WriteFile(data, f.Mode, f.UID, f.GID)
	}
	return fmt.Errorf("unknown snapshot kind %q", f.Kind)
}

// sameContent reports whether the file at loc hashes to sum.
func sameContent(loc *Loc, sum string) (bool, error) {
	f, err := loc.Open()
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == sum, nil
}

// readStored reads the saved content of files[i] in an entry dir and verifies its hash.
func readStored(dir string, files []FileSnapshot, i int) ([]byte, error) {
	if i < 0 || i >= len(files) || files[i].Kind != KindFile {
		return nil, fmt.Errorf("snapshot %d has no stored content", i)
	}
	data, err := os.ReadFile(filepath.Join(dir, "files", strconv.Itoa(i)))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != files[i].SHA256 {
		return nil, fmt.Errorf("stored copy of %s is corrupt (checksum mismatch)", files[i].Path)
	}
	return data, nil
}

// Finish sets the status, writes entry.json and prunes old entries. Pruning
// is best effort; only a failure to save the entry is returned.
func (r *Recorder) Finish(status string) error {
	r.entry.Status = status
	if err := r.Flush(); err != nil {
		return err
	}
	_ = r.store.Prune()
	return nil
}

// Lock takes an exclusive lock on the store (creating Dir when missing), so
// concurrent transactions run one at a time. Call the returned func to unlock.
func (s *Store) Lock(ctx context.Context) (func(), error) {
	if err := s.ensureDir(); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(s.Dir, ".lock"), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Could not open the history lock.")
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()
			return nil, apperr.Wrap(apperr.General, err, "Could not lock the history directory.")
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

// readEntry decodes <Dir>/<id>/entry.json and checks its file list.
func (s *Store) readEntry(id string) (*Entry, error) {
	data, err := os.ReadFile(filepath.Join(s.Dir, id, "entry.json"))
	if err != nil {
		return nil, err
	}
	var e Entry
	if err := json.Unmarshal(data, &e); err != nil {
		return nil, fmt.Errorf("history entry %s is corrupt: %w", id, err)
	}
	if e.ID != id {
		return nil, fmt.Errorf("history entry %s has a mismatched ID %q", id, e.ID)
	}
	for _, f := range e.Files {
		if !filepath.IsAbs(f.Path) || filepath.Clean(f.Path) != f.Path {
			return nil, fmt.Errorf("history entry %s names an invalid path %q", id, f.Path)
		}
	}
	if e.Status == "" {
		e.Status = StatusFailed
	}
	return &e, nil
}

// List returns all entries, newest first. Entries without a status (crashed mid-transaction) are listed with status "failed".
func (s *Store) List() ([]Entry, error) {
	exists, err := s.checkDir()
	if err != nil || !exists {
		return []Entry{}, err
	}
	dirents, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Could not read the history directory %s.", s.Dir)
	}
	entries := []Entry{}
	for _, d := range dirents {
		if !d.IsDir() || !ValidID(d.Name()) {
			continue
		}
		e, err := s.readEntry(d.Name())
		if err != nil {
			continue // a half-created or foreign directory; not an entry
		}
		entries = append(entries, *e)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if !entries[i].Time.Equal(entries[j].Time) {
			return entries[i].Time.After(entries[j].Time)
		}
		return entries[i].ID > entries[j].ID
	})
	return entries, nil
}

// notFound is the error for an unknown entry ID.
func notFound(id string) error {
	return apperr.BadArg("No history entry with ID %q.", id).WithHint("Run `webman history` to list IDs.")
}

// Load returns an entry and a function that reads the stored content of Files[i].
func (s *Store) Load(id string) (*Entry, func(i int) ([]byte, error), error) {
	if !ValidID(id) {
		return nil, nil, notFound(id)
	}
	exists, err := s.checkDir()
	if err != nil {
		return nil, nil, err
	}
	if !exists {
		return nil, nil, notFound(id)
	}
	e, err := s.readEntry(id)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, notFound(id)
	}
	if err != nil {
		return nil, nil, apperr.Wrap(apperr.General, err, "Could not read history entry %s.", id)
	}
	dir := filepath.Join(s.Dir, id)
	files := e.Files
	return e, func(i int) ([]byte, error) { return readStored(dir, files, i) }, nil
}

// Get returns one entry with diffs against the current filesystem.
func (s *Store) Get(id string) (*Detail, error) {
	e, read, err := s.Load(id)
	if err != nil {
		return nil, err
	}
	d := &Detail{Entry: *e, Diffs: []FileDiff{}}
	for i, f := range e.Files {
		d.Diffs = append(d.Diffs, s.fileDiff(e.ID, f, i, read))
	}
	return d, nil
}

// state is a comparable description of a path for diffs.
type state struct {
	text   string // content (regular text file) or a one-line description
	binary bool
	isFile bool
	meta   string
}

// describeSnapshot returns the state recorded in a snapshot.
func describeSnapshot(f FileSnapshot, i int, read func(i int) ([]byte, error)) state {
	meta := fmt.Sprintf("mode %04o, owner %d:%d\n", f.Mode, f.UID, f.GID)
	switch f.Kind {
	case KindMissing:
		return state{}
	case KindDir:
		return state{text: "(directory)\n", meta: meta}
	case KindSymlink:
		return state{text: "(symlink -> " + f.Target + ")\n", meta: meta}
	}
	if f.Skipped {
		return state{text: "(not snapshotted)\n", meta: meta}
	}
	if f.Size > maxDiffSize {
		return state{binary: true, isFile: true, text: f.SHA256, meta: meta}
	}
	data, err := read(i)
	if err != nil {
		return state{text: "(unreadable: " + err.Error() + ")\n", meta: meta}
	}
	return textState(data, meta)
}

// describeCurrent returns the current state of path, read through the Resolver.
func (s *Store) describeCurrent(path string) state {
	loc, err := s.resolve(path, false)
	if errors.Is(err, fs.ErrNotExist) {
		return state{}
	}
	if err != nil {
		return state{text: "(not readable: " + apperr.From(err).Message + ")\n"}
	}
	defer loc.Close()
	fi, err := loc.Lstat()
	if err != nil {
		return state{}
	}
	uid, gid := Owner(fi)
	meta := fmt.Sprintf("mode %04o, owner %d:%d\n", UnixMode(fi.Mode()), uid, gid)
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		t, _ := loc.Readlink()
		return state{text: "(symlink -> " + t + ")\n", meta: meta}
	case fi.IsDir():
		return state{text: "(directory)\n", meta: meta}
	case !fi.Mode().IsRegular():
		return state{text: "(special file)\n", meta: meta}
	}
	f, err := loc.Open()
	if err != nil {
		return state{text: "(unreadable: " + err.Error() + ")\n", meta: meta}
	}
	defer f.Close()
	if fi.Size() > maxDiffSize {
		h := sha256.New()
		_, _ = io.Copy(h, f)
		return state{binary: true, isFile: true, text: hex.EncodeToString(h.Sum(nil)), meta: meta}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxDiffSize+1))
	if err != nil {
		return state{text: "(unreadable: " + err.Error() + ")\n", meta: meta}
	}
	return textState(data, meta)
}

// textState classifies file content as text or binary.
func textState(data []byte, meta string) state {
	if !utf8.Valid(data) || strings.IndexByte(string(data), 0) >= 0 {
		sum := sha256.Sum256(data)
		return state{binary: true, isFile: true, text: hex.EncodeToString(sum[:]), meta: meta}
	}
	return state{text: string(data), isFile: true, meta: meta}
}

// fileDiff compares snapshot i of an entry with the path's current state.
func (s *Store) fileDiff(id string, f FileSnapshot, i int, read func(i int) ([]byte, error)) FileDiff {
	before := describeSnapshot(f, i, read)
	after := s.describeCurrent(f.Path)
	d := FileDiff{Path: f.Path}
	labelA, labelB := f.Path+" (before "+id+")", f.Path+" (current)"
	if before.binary || after.binary {
		d.Binary = true
		if before.text != after.text || before.isFile != after.isFile {
			d.Unified = fmt.Sprintf("--- %s\n+++ %s\nBinary or large files differ\n", labelA, labelB)
		}
	} else {
		if before.isFile {
			d.Before = before.text
		}
		if after.isFile {
			d.After = after.text
		}
		d.Unified = UnifiedDiff(before.text, after.text, labelA, labelB)
	}
	if d.Unified == "" && before.meta != after.meta && before.meta != "" && after.meta != "" {
		d.Unified = UnifiedDiff(before.meta, after.meta, labelA, labelB)
	}
	return d
}

// MarkRolledBack sets an entry's status to StatusRolledBack.
func (s *Store) MarkRolledBack(id string) error {
	e, _, err := s.Load(id)
	if err != nil {
		return err
	}
	e.Status = StatusRolledBack
	r := &Recorder{store: s, entry: e, dir: filepath.Join(s.Dir, id)}
	return r.Flush()
}

// Prune deletes the oldest entries beyond Keep.
func (s *Store) Prune() error {
	if s.Keep <= 0 {
		return nil
	}
	entries, err := s.List()
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries[min(len(entries), s.Keep):] {
		if !ValidID(e.ID) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(s.Dir, e.ID)); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
