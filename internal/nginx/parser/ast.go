// Package parser is a lossless nginx config parser. A File keeps the
// original bytes; nodes record byte spans into them. Edits are text splices
// over those spans (Editor), so comments, blank lines and indentation outside
// the edited span are preserved byte-for-byte. Unedited files round-trip
// exactly: File.Src is the output.
//
// parser is pure: it imports only the standard library. Includes are read
// through the Loader interface so callers can route reads through priv.
package parser

import "fmt"

// Span is a half-open byte range [Start, End) into File.Src.
type Span struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// Len returns End - Start.
func (s Span) Len() int { return s.End - s.Start }

// Pos is a 1-based line and column (column in bytes).
type Pos struct {
	Line int `json:"line"`
	Col  int `json:"col"`
}

// Node is a statement inside a File or Block: *Directive or *Comment.
type Node interface {
	// Span returns the node's full byte range (a directive includes its
	// trailing `;` or its block's closing `}`; leading indentation and the
	// trailing newline are not included).
	Span() Span
	node()
}

// File is a parsed config file.
type File struct {
	Name     string `json:"name"` // path or label, used in errors and evidence
	Src      []byte `json:"-"`    // original bytes; never modified in place
	Children []Node `json:"-"`    // top-level statements

	// IncludedBy is the include directive that loaded this file (set by ParseTree/ParseDump); nil for the main file.
	IncludedBy *Directive `json:"-"`

	lines []int // byte offsets of line starts, built by Parse
}

// Directive is a simple (`name args;`) or block (`name args { ... }`) directive.
type Directive struct {
	Name     string `json:"name"`
	NameSpan Span   `json:"name_span"`
	Args     []Arg  `json:"args"`
	Block    *Block `json:"block,omitempty"` // nil for simple directives
	Sp       Span   `json:"span"`            // whole statement
	Line     int    `json:"line"`            // 1-based line of Name

	// Parent is the enclosing block directive (nil at top level). File is the file it was parsed from.
	Parent *Directive `json:"-"`
	File   *File      `json:"-"`
}

// Span implements Node.
func (d *Directive) Span() Span { return d.Sp }
func (*Directive) node()        {}

// Arg is one directive argument.
type Arg struct {
	Value string `json:"value"` // unquoted, escapes resolved
	Raw   string `json:"raw"`   // exactly as written, including quotes
	Quote byte   `json:"quote"` // 0, '"' or '\''
	Sp    Span   `json:"span"`
}

// Block is the `{ ... }` body of a block directive.
type Block struct {
	Open     Span   `json:"open"`  // the `{`
	Close    Span   `json:"close"` // the `}`
	Children []Node `json:"-"`
	Raw      bool   `json:"raw,omitempty"` // opaque body (e.g. `content_by_lua_block`); Children is nil

	dir *Directive // the block directive that owns this block
}

// Directive returns the block directive that owns b.
func (b *Block) Directive() *Directive { return b.dir }

// Comment is a `#` comment running to the end of the line.
type Comment struct {
	Text   string `json:"text"` // without the leading `#`, untrimmed
	Sp     Span   `json:"span"` // from `#` to before the newline
	Line   int    `json:"line"`
	Inline bool   `json:"inline"` // follows a statement on the same line
}

// Span implements Node.
func (c *Comment) Span() Span { return c.Sp }
func (*Comment) node()        {}

// SyntaxError is a parse failure with a position.
type SyntaxError struct {
	File string
	Pos  Pos
	Msg  string
}

// Error implements error in the `file:line:col: msg` form.
func (e *SyntaxError) Error() string {
	return fmt.Sprintf("%s:%d:%d: %s", e.File, e.Pos.Line, e.Pos.Col, e.Msg)
}
