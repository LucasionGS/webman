package parser

// Editor collects text splices against one File and produces new bytes.
// Edits are expressed against the ORIGINAL spans, so several edits can be
// queued from one parse. Overlapping edits make Bytes return an error.
// New text is indented to match its siblings and uses the file's line ending.
//
//	out, err := parser.NewEditor(f).
//		SetArgs(root, "/var/www/example.com/public").
//		Append(server.Block, "client_max_body_size 64m;").
//		Bytes()
type Editor struct {
	file  *File
	edits []splice
}

type splice struct {
	span Span   // replaced range; Start == End for inserts
	text string // replacement
}

// NewEditor starts editing f.
func NewEditor(f *File) *Editor {
	return &Editor{file: f}
}

// SetArgs replaces a directive's arguments, quoting values that need it (see Quote).
func (e *Editor) SetArgs(d *Directive, args ...string) *Editor {
	// TODO(builder): replace the span from the first arg to the last arg (or insert after the name).
	panic("not implemented")
}

// Replace replaces a node's full span with text (text is not re-indented).
func (e *Editor) Replace(n Node, text string) *Editor {
	e.edits = append(e.edits, splice{span: n.Span(), text: text})
	return e
}

// Remove deletes a node. If the node is the only thing on its line(s), the
// whole line including indentation and newline is removed.
func (e *Editor) Remove(n Node) *Editor {
	// TODO(builder)
	panic("not implemented")
}

// InsertBefore inserts statement text on its own line before n, at n's indentation.
func (e *Editor) InsertBefore(n Node, text string) *Editor {
	// TODO(builder)
	panic("not implemented")
}

// InsertAfter inserts statement text on its own line after n, at n's indentation.
func (e *Editor) InsertAfter(n Node, text string) *Editor {
	// TODO(builder)
	panic("not implemented")
}

// Append inserts statement text as the last child of a block, before its `}`,
// indented one level deeper than the block's directive (or like the last child).
func (e *Editor) Append(b *Block, text string) *Editor {
	// TODO(builder)
	panic("not implemented")
}

// AppendFile appends statement text at the end of the file on its own line.
func (e *Editor) AppendFile(text string) *Editor {
	// TODO(builder)
	panic("not implemented")
}

// Bytes applies all splices (sorted by position) and returns the new
// content. It re-parses the result and returns a *SyntaxError if the edit
// produced an invalid file.
func (e *Editor) Bytes() ([]byte, error) {
	// TODO(builder)
	panic("not implemented")
}

// Quote returns v as an nginx argument, quoting with "..." only when it
// contains whitespace, `;`, `{`, `}`, `#`, quotes or is empty.
func Quote(v string) string {
	// TODO(builder)
	panic("not implemented")
}

// Statement formats `name arg1 arg2;` using Quote for each arg.
func Statement(name string, args ...string) string {
	// TODO(builder)
	panic("not implemented")
}
