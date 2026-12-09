package priv

import (
	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/history"
	"github.com/LucasionGS/webman/internal/update/release"
)

// RequestKind selects the helper operation.
type RequestKind string

const (
	ReqApply    RequestKind = "apply"        // Transaction → Result
	ReqRun      RequestKind = "run"          // Command → CommandOutput; output is also streamed as {"line":...} frames
	ReqReadFile RequestKind = "read_file"    // Path → Data
	ReqStat     RequestKind = "stat"         // Path → Info
	ReqReadDir  RequestKind = "read_dir"     // Path → Infos
	ReqGlob     RequestKind = "glob"         // Pattern → Paths
	ReqOpen     RequestKind = "open"         // Path → raw bytes on stdout (no JSON)
	ReqFollow   RequestKind = "follow"       // Path, Offset → raw bytes on stdout until killed (no JSON)
	ReqHistList RequestKind = "history_list" // → Entries
	ReqHistGet  RequestKind = "history_get"  // ID → Detail
	ReqRollback RequestKind = "rollback"     // ID → Entry
	// ReqSelfUpdate replaces the helper's own executable with the release
	// tagged Tag (Tag → Update; steps are streamed as {"step":...} frames).
	// Only the tag comes from the caller: the release source is compiled in
	// and the target is the helper's resolved executable.
	ReqSelfUpdate RequestKind = "self_update"
)

// Request is the single JSON document the helper reads from stdin.
type Request struct {
	Kind RequestKind `json:"kind"`

	Transaction *Transaction `json:"transaction,omitempty"`
	Command     *Command     `json:"command,omitempty"`
	Path        string       `json:"path,omitempty"`
	Pattern     string       `json:"pattern,omitempty"`
	Offset      int64        `json:"offset,omitempty"`
	ID          string       `json:"id,omitempty"`
	Tag         string       `json:"tag,omitempty"` // ReqSelfUpdate: release tag, e.g. v0.2.0

	// Roots and LogPatterns are Options.Roots and Options.LogPatterns; the
	// helper only accepts them inside its own allow list (see newPolicy).
	Roots       []string `json:"roots,omitempty"`
	LogPatterns []string `json:"log_patterns,omitempty"`
	User        string   `json:"user"` // invoking user; the helper prefers sudo's SUDO_USER
}

// Response is written by the helper to stdout as newline-delimited JSON
// frames. Zero or more {"line": "..."} frames (ReqRun streaming) or
// {"step": "..."} frames (ReqSelfUpdate progress) are followed
// by exactly one final frame with Done=true. For ReqOpen/ReqFollow the helper
// writes raw bytes instead and reports errors as one Response on stderr.
// The helper's exit code equals apperr.CodeOf(the error).
type Response struct {
	Line string `json:"line,omitempty"` // streamed output line (not final)
	Step string `json:"step,omitempty"` // streamed progress sentence (not final)
	Done bool   `json:"done,omitempty"` // final frame

	Error *apperr.Error `json:"error,omitempty"`
	// Errno classifies a filesystem error ("not_exist", "permission", "exist")
	// so errors.Is(err, fs.ErrNotExist) still works on the caller's side.
	Errno string `json:"errno,omitempty"`

	Result  *Result            `json:"result,omitempty"`
	Output  *CommandOutput     `json:"output,omitempty"`
	Data    []byte             `json:"data,omitempty"`
	Info    *FileInfo          `json:"info,omitempty"`
	Infos   []FileInfo         `json:"infos,omitempty"`
	Paths   []string           `json:"paths,omitempty"`
	Entries []history.Entry    `json:"entries,omitempty"`
	Detail  *history.Detail    `json:"detail,omitempty"`
	Entry   *history.Entry     `json:"entry,omitempty"`
	Update  *release.Installed `json:"update,omitempty"`
}
