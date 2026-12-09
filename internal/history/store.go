package history

// Store is the root-side snapshot store on the local filesystem. Only priv
// uses it, always as root.
type Store struct {
	Dir  string // config.History.Dir
	Keep int    // entries kept by Prune; <= 0 = keep all
}

// NewStore returns a Store rooted at dir.
func NewStore(dir string, keep int) *Store {
	return &Store{Dir: dir, Keep: keep}
}

// Recorder snapshots paths for one transaction. Use Begin → Add (every path
// the transaction touches, before touching it) → Finish.
type Recorder struct {
	store *Store
	entry *Entry
	dir   string
}

// Begin creates the entry directory (0700) and returns a Recorder.
// validate and post are the transaction's commands as argv.
func (s *Store) Begin(op, summary, user string, validate, post [][]string) (*Recorder, error) {
	// TODO(builder): MkdirAll(Dir, 0700), unique ID (append -2, -3 on collision), write entry.json with Status "" until Finish.
	panic("not implemented")
}

// Add snapshots one path (lstat: kind, mode, uid/gid, symlink target, content copy). Adding the same path twice is a no-op.
func (r *Recorder) Add(path string) error {
	// TODO(builder)
	panic("not implemented")
}

// Entry returns the entry being recorded.
func (r *Recorder) Entry() *Entry { return r.entry }

// Restore puts every snapshotted path back exactly (content, mode, owner,
// symlink target; paths that were missing are removed; created dirs removed if empty).
func (r *Recorder) Restore() error {
	// TODO(builder): restore in reverse order of Add.
	panic("not implemented")
}

// Finish sets the status, writes entry.json and prunes old entries.
func (r *Recorder) Finish(status string) error {
	// TODO(builder)
	panic("not implemented")
}

// List returns all entries, newest first. Entries without a status (crashed mid-transaction) are listed with status "failed".
func (s *Store) List() ([]Entry, error) {
	// TODO(builder)
	panic("not implemented")
}

// Get returns one entry with diffs against the current filesystem.
func (s *Store) Get(id string) (*Detail, error) {
	// TODO(builder)
	panic("not implemented")
}

// Load returns an entry and a function that reads the stored content of Files[i].
func (s *Store) Load(id string) (*Entry, func(i int) ([]byte, error), error) {
	// TODO(builder)
	panic("not implemented")
}

// MarkRolledBack sets an entry's status to StatusRolledBack.
func (s *Store) MarkRolledBack(id string) error {
	// TODO(builder)
	panic("not implemented")
}

// Prune deletes the oldest entries beyond Keep.
func (s *Store) Prune() error {
	// TODO(builder)
	panic("not implemented")
}
