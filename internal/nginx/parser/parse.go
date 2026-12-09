package parser

// Parse parses src. name is used for errors and Directive.File. Handles
// quoted args with escapes, `${var}` / `$var` in args, comments everywhere,
// `*_by_lua_block` style raw blocks (kept opaque), CRLF line endings, and a
// missing final newline. Returns a *SyntaxError on unbalanced braces or a
// missing `;`.
func Parse(name string, src []byte) (*File, error) {
	// TODO(builder): tokenizer + recursive descent; fill Parent/File/Line; build lines index.
	panic("not implemented")
}

// Position converts a byte offset to a 1-based line/column.
func (f *File) Position(offset int) Pos {
	// TODO(builder): binary search f.lines.
	panic("not implemented")
}

// Text returns the source text of a span.
func (f *File) Text(s Span) string {
	return string(f.Src[s.Start:s.End])
}

// LineText returns the full text of a 1-based line without its newline (used as evidence snippets).
func (f *File) LineText(line int) string {
	// TODO(builder)
	panic("not implemented")
}
