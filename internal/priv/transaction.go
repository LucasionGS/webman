// Package priv performs everything that needs root: applying file
// transactions (with snapshot, validation and automatic restore), privileged
// reads and allowlisted commands.
//
// When the process is root, the Local executor does the work in-process.
// Otherwise the Sudo executor runs `sudo [-n] <self> __priv`, writes one JSON
// Request on its stdin and reads a JSON Response (or a raw byte stream for
// Open/Follow) from its stdout. The `__priv` cobra command calls ServeHelper.
//
// priv imports history, system, apperr and progress. It never imports a
// domain package; domain services build Transactions and hand them to an Executor.
package priv

import (
	"io/fs"
)

// OpKind is the kind of a file operation.
type OpKind string

const (
	OpWrite   OpKind = "write"   // atomically write Content to Path (temp + rename), creating parent dirs
	OpSymlink OpKind = "symlink" // create or replace Path as a symlink to Target
	OpRemove  OpKind = "remove"  // remove Path (file or symlink; dirs only with Recursive)
	OpMkdir   OpKind = "mkdir"   // create Path and parents; set Mode/Owner/Group on the leaf
	OpRename  OpKind = "rename"  // rename Path to Target (enable/disable in the conf.d layout)
	OpChown   OpKind = "chown"   // change Owner/Group (and Mode when set) of an existing Path
)

// Op is one file operation. Fields not used by a kind are ignored.
//
// JSON shape (Content is base64, as encoding/json does for []byte):
//
//	{"kind":"write","path":"/etc/nginx/sites-available/example.com","content":"c2VydmVy...","mode":420}
//	{"kind":"symlink","path":"/etc/nginx/sites-enabled/example.com","target":"/etc/nginx/sites-available/example.com"}
//	{"kind":"rename","path":"/etc/nginx/conf.d/a.conf","target":"/etc/nginx/conf.d/a.conf.disabled"}
type Op struct {
	Kind      OpKind      `json:"kind"`
	Path      string      `json:"path"`
	Content   []byte      `json:"content,omitempty"`   // OpWrite
	Target    string      `json:"target,omitempty"`    // OpSymlink target, OpRename destination
	Mode      fs.FileMode `json:"mode,omitempty"`      // 0 = keep the existing mode (0644 files / 0755 dirs when new)
	Owner     string      `json:"owner,omitempty"`     // "" = keep the existing owner (root when new)
	Group     string      `json:"group,omitempty"`     // "" = keep the existing group (root when new)
	Recursive bool        `json:"recursive,omitempty"` // OpRemove of a directory
	// SkipSnapshot records Path without saving its content (e.g. removing a
	// log file). It is still policy-checked; a failed validation or a rollback
	// leaves it alone with a note in the entry.
	SkipSnapshot bool `json:"skip_snapshot,omitempty"`
}

// Command is an allowlisted privileged command. Name must be a key of
// AllowedCommands; the helper resolves it to an absolute path itself and
// never runs a shell.
type Command struct {
	Name string   `json:"name"` // e.g. "nginx", "systemctl", "certbot"
	Args []string `json:"args,omitempty"`
	Dir  string   `json:"dir,omitempty"` // working directory; "" = /
}

// Argv returns Name followed by Args.
func (c Command) Argv() []string { return append([]string{c.Name}, c.Args...) }

// CommandFromArgv builds a Command from an argv slice (as stored in history).
func CommandFromArgv(argv []string) Command {
	if len(argv) == 0 {
		return Command{}
	}
	return Command{Name: argv[0], Args: append([]string(nil), argv[1:]...)}
}

// AllowedCommands is the allowlist of command names the helper will run as
// root. Extension point: a new privileged tool is a new entry here.
var AllowedCommands = map[string]bool{
	"nginx":      true,
	"systemctl":  true,
	"certbot":    true,
	"journalctl": true,
}

// Transaction is a set of file operations applied as one unit:
// snapshot → ops in order → validate → (restore on failure) → post.
//
// JSON shape:
//
//	{"op":"site.enable","summary":"Enable site example.com",
//	 "ops":[{...}],"validate":[{"name":"nginx","args":["-t"]}],
//	 "post":[{"name":"systemctl","args":["reload","nginx"]}]}
type Transaction struct {
	Op      string `json:"op"`      // short label, used in the history ID, e.g. "site.enable"
	Summary string `json:"summary"` // human sentence for `webman history`

	Ops []Op `json:"ops"`

	// Validate commands run after the ops; any non-zero exit restores the snapshot (exit code 3).
	Validate []Command `json:"validate,omitempty"`
	// Post commands run after a successful validation, e.g. a reload. A failing post does not roll back.
	Post []Command `json:"post,omitempty"`

	// Snapshot extra paths that ops don't name directly (e.g. a directory removed recursively).
	Snapshot []string `json:"snapshot,omitempty"`

	// NoSnapshot skips saving the contents of directories removed recursively
	// (e.g. a large web root). The entry is marked partial: that content can't
	// be restored by a failed validation or a rollback.
	NoSnapshot bool `json:"no_snapshot,omitempty"`
}

// NewTransaction starts a transaction with a label and summary.
func NewTransaction(op, summary string) *Transaction {
	return &Transaction{Op: op, Summary: summary}
}

// Write adds an OpWrite. mode 0 keeps the existing mode.
func (t *Transaction) Write(path string, content []byte, mode fs.FileMode) *Transaction {
	t.Ops = append(t.Ops, Op{Kind: OpWrite, Path: path, Content: content, Mode: mode})
	return t
}

// WriteOwned adds an OpWrite with an explicit owner and group.
func (t *Transaction) WriteOwned(path string, content []byte, mode fs.FileMode, owner, group string) *Transaction {
	t.Ops = append(t.Ops, Op{Kind: OpWrite, Path: path, Content: content, Mode: mode, Owner: owner, Group: group})
	return t
}

// Symlink adds an OpSymlink making path point at target.
func (t *Transaction) Symlink(path, target string) *Transaction {
	t.Ops = append(t.Ops, Op{Kind: OpSymlink, Path: path, Target: target})
	return t
}

// Remove adds an OpRemove.
func (t *Transaction) Remove(path string, recursive bool) *Transaction {
	t.Ops = append(t.Ops, Op{Kind: OpRemove, Path: path, Recursive: recursive})
	return t
}

// Mkdir adds an OpMkdir.
func (t *Transaction) Mkdir(path string, mode fs.FileMode, owner, group string) *Transaction {
	t.Ops = append(t.Ops, Op{Kind: OpMkdir, Path: path, Mode: mode, Owner: owner, Group: group})
	return t
}

// Rename adds an OpRename from path to target.
func (t *Transaction) Rename(path, target string) *Transaction {
	t.Ops = append(t.Ops, Op{Kind: OpRename, Path: path, Target: target})
	return t
}

// Chown adds an OpChown. mode 0 keeps the mode.
func (t *Transaction) Chown(path, owner, group string, mode fs.FileMode) *Transaction {
	t.Ops = append(t.Ops, Op{Kind: OpChown, Path: path, Owner: owner, Group: group, Mode: mode})
	return t
}

// ValidateWith appends a validate command.
func (t *Transaction) ValidateWith(name string, args ...string) *Transaction {
	t.Validate = append(t.Validate, Command{Name: name, Args: args})
	return t
}

// Then appends a post command.
func (t *Transaction) Then(name string, args ...string) *Transaction {
	t.Post = append(t.Post, Command{Name: name, Args: args})
	return t
}

// Paths returns every path the transaction touches (Path, rename Target, Snapshot), deduplicated, in order.
func (t *Transaction) Paths() []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, op := range t.Ops {
		add(op.Path)
		if op.Kind == OpRename {
			add(op.Target)
		}
	}
	for _, p := range t.Snapshot {
		add(p)
	}
	return out
}

// Result is the outcome of Executor.Apply.
type Result struct {
	HistoryID string          `json:"history_id"` // "" when nothing was recorded (empty transaction)
	Validate  []CommandOutput `json:"validate"`   // output of each validate command
	Post      []CommandOutput `json:"post"`       // output of each post command
	// PostFailed is true when a post command failed. The change stays applied; the CLI warns.
	PostFailed bool `json:"post_failed"`
}

// CommandOutput is the captured result of one privileged command.
type CommandOutput struct {
	Argv     []string `json:"argv"`
	ExitCode int      `json:"exit_code"`
	Output   string   `json:"output"` // combined stdout + stderr
}
