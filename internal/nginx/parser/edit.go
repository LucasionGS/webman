package parser

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"
)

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
	err   error // first invalid edit, returned by Bytes

	eol  string // the file's line ending
	unit string // the file's indentation step
}

type splice struct {
	span Span   // replaced range; Start == End for inserts
	text string // replacement

	// Inserts queued at the same place with the same framing are merged into
	// one splice, so two Appends to a one-line block yield one new body.
	group  string // merge key; empty = never merged
	prefix string
	suffix string
}

// NewEditor starts editing f.
func NewEditor(f *File) *Editor {
	if f.lines == nil {
		f.lines = lineStarts(f.Src)
	}
	return &Editor{file: f, eol: lineEnding(f.Src), unit: indentUnit(f)}
}

// SetArgs replaces a directive's arguments, quoting values that need it (see Quote).
func (e *Editor) SetArgs(d *Directive, args ...string) *Editor {
	if !e.owns(d) {
		return e
	}
	joined := joinArgs(args)
	switch {
	case len(d.Args) == 0 && len(args) == 0:
		return e
	case len(d.Args) == 0:
		return e.add(Span{d.NameSpan.End, d.NameSpan.End}, " "+joined)
	case len(args) == 0:
		return e.add(Span{d.NameSpan.End, d.Args[len(d.Args)-1].Sp.End}, "")
	}
	return e.add(Span{d.Args[0].Sp.Start, d.Args[len(d.Args)-1].Sp.End}, joined)
}

// AddArgs appends arguments after a directive's last argument (e.g. a new `server_name` value).
func (e *Editor) AddArgs(d *Directive, args ...string) *Editor {
	if !e.owns(d) || len(args) == 0 {
		return e
	}
	at := d.NameSpan.End
	if len(d.Args) > 0 {
		at = d.Args[len(d.Args)-1].Sp.End
	}
	return e.add(Span{at, at}, " "+joinArgs(args))
}

// RemoveArgs deletes every argument whose value is one of values, along with the whitespace before it.
func (e *Editor) RemoveArgs(d *Directive, values ...string) *Editor {
	if !e.owns(d) {
		return e
	}
	prev := d.NameSpan.End
	for _, a := range d.Args {
		for _, v := range values {
			if a.Value == v {
				e.add(Span{prev, a.Sp.End}, "")
				break
			}
		}
		prev = a.Sp.End
	}
	return e
}

// Replace replaces a node's full span with text (text is not re-indented).
func (e *Editor) Replace(n Node, text string) *Editor {
	e.edits = append(e.edits, splice{span: n.Span(), text: text})
	return e
}

// Remove deletes a node. If the node is the only thing on its line(s), the
// whole line including indentation and newline is removed. A comment
// trailing the node on its last line (`ssl_certificate ...; # managed by
// Certbot`) is removed with it.
func (e *Editor) Remove(n Node) *Editor {
	if !e.owns(n) {
		return e
	}
	sp := n.Span()
	end := e.trailingCommentEnd(sp.End)
	lineStart := e.lineStart(sp.Start)
	before := e.blank(lineStart, sp.Start)
	after := e.blank(end, e.lineEnd(end))
	switch {
	case before && after: // Alone on its line(s): drop them entirely.
		return e.add(Span{lineStart, e.nextLine(end)}, "")
	case !before: // Content before it: take the whitespace in between.
		return e.add(Span{e.contentEnd(lineStart, sp.Start), end}, "")
	default: // Content after it: take the whitespace up to that content.
		return e.add(Span{sp.Start, e.contentStart(end)}, "")
	}
}

// InsertBefore inserts statement text on its own line before n, at n's indentation.
func (e *Editor) InsertBefore(n Node, text string) *Editor {
	if !e.owns(n) {
		return e
	}
	sp := n.Span()
	lineStart := e.lineStart(sp.Start)
	indent := e.indentOf(sp.Start)
	if e.blank(lineStart, sp.Start) {
		return e.insert(lineStart, lineStart, "", e.format(text, indent), "")
	}
	// `a; b;` → put the text between them, each on its own line.
	at := e.contentEnd(lineStart, sp.Start)
	return e.insert(at, sp.Start, e.eol, e.format(text, indent), indent)
}

// InsertAfter inserts statement text on its own line after n, at n's indentation.
func (e *Editor) InsertAfter(n Node, text string) *Editor {
	if !e.owns(n) {
		return e
	}
	sp := n.Span()
	end := e.trailingCommentEnd(sp.End)
	indent := e.indentOf(sp.Start)
	lineEnd := e.lineEnd(end)
	if !e.blank(end, lineEnd) {
		return e.insert(sp.End, e.contentStart(sp.End), e.eol, e.format(text, indent), indent)
	}
	if lineEnd == len(e.file.Src) { // Last line without a newline.
		return e.insert(lineEnd, lineEnd, e.eol, e.format(text, indent), "")
	}
	at := e.nextLine(end)
	return e.insert(at, at, "", e.format(text, indent), "")
}

// Append inserts statement text as the last child of a block, before its `}`,
// indented one level deeper than the block's directive (or like the last child).
func (e *Editor) Append(b *Block, text string) *Editor {
	if b == nil {
		e.fail(errors.New("Append: block is nil; only block directives can take children"))
		return e
	}
	if b.dir != nil && !e.owns(b.dir) {
		return e
	}
	if b.Raw {
		e.fail(fmt.Errorf("Append: the %q block holds raw Lua code, not nginx statements", b.dir.Name))
		return e
	}
	if b.Close.End > len(e.file.Src) || b.Close.Start < b.Open.End {
		e.fail(errors.New("Append: block does not belong to the edited file"))
		return e
	}
	outer := e.indentOf(b.Open.Start)
	indent := outer + e.unit
	for i := len(b.Children) - 1; i >= 0; i-- {
		if start := b.Children[i].Span().Start; e.blank(e.lineStart(start), start) {
			indent = e.indentOf(start)
			break
		}
	}
	closeLine := e.lineStart(b.Close.Start)
	if e.blank(closeLine, b.Close.Start) {
		return e.insert(closeLine, closeLine, "", e.format(text, indent), "")
	}
	// `{ ... }` on one line: open it up so the new statement gets its own line.
	at := e.contentEnd(closeLine, b.Close.Start)
	return e.insert(at, b.Close.Start, e.eol, e.format(text, indent), outer)
}

// AppendFile appends statement text at the end of the file on its own line.
func (e *Editor) AppendFile(text string) *Editor {
	src := e.file.Src
	indent := ""
	if c := e.file.Children; len(c) > 0 {
		if start := c[len(c)-1].Span().Start; e.blank(e.lineStart(start), start) {
			indent = e.indentOf(start)
		}
	}
	prefix := ""
	if len(src) > 0 && src[len(src)-1] != '\n' {
		prefix = e.eol
	}
	return e.insert(len(src), len(src), prefix, e.format(text, indent), "")
}

// Bytes applies all splices (sorted by position) and returns the new
// content. It re-parses the result and returns a *SyntaxError if the edit
// produced an invalid file.
func (e *Editor) Bytes() ([]byte, error) {
	if e.err != nil {
		return nil, e.err
	}
	edits := e.merged()
	src := e.file.Src
	var out bytes.Buffer
	out.Grow(len(src))
	last := 0
	for i, s := range edits {
		if s.span.Start < 0 || s.span.End > len(src) || s.span.Start > s.span.End {
			return nil, fmt.Errorf("edit span %d-%d is outside %s (%d bytes)", s.span.Start, s.span.End, e.file.Name, len(src))
		}
		if i > 0 && s.span.Start < edits[i-1].span.End {
			pos := e.file.Position(s.span.Start)
			return nil, fmt.Errorf("%s:%d:%d: overlapping edits; queue them from separate parses or combine them into one Replace", e.file.Name, pos.Line, pos.Col)
		}
		out.Write(src[last:s.span.Start])
		out.WriteString(s.text)
		last = s.span.End
	}
	out.Write(src[last:])
	result := out.Bytes()
	if _, err := Parse(e.file.Name, result); err != nil {
		return nil, err
	}
	return result, nil
}

// merged returns the splices sorted by position with grouped inserts combined.
func (e *Editor) merged() []splice {
	var out []splice
	index := map[string]int{}
	for _, s := range e.edits {
		if s.group != "" {
			if i, ok := index[s.group]; ok {
				out[i].text += s.text
				continue
			}
			index[s.group] = len(out)
		}
		out = append(out, s)
	}
	for i := range out {
		out[i].text = out[i].prefix + out[i].text + out[i].suffix
	}
	// Stable: same-offset inserts keep queue order. Inserts sort before a replacement starting at the same offset.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].span.Start != out[j].span.Start {
			return out[i].span.Start < out[j].span.Start
		}
		return out[i].span.End < out[j].span.End
	})
	return out
}

// Quote returns v as an nginx argument, quoting with "..." only when it
// contains whitespace, `;`, `{`, `}`, `#`, quotes or is empty.
//
// A backslash is escaped only where nginx would otherwise read it as an
// escape, so regexes like `\.php$` keep their single backslash.
func Quote(v string) string {
	needs := v == "" || strings.ContainsAny(v, " \t\r\n;{}#\"'")
	for i := 0; i < len(v) && !needs; i++ {
		if v[i] == '\\' && (i+1 == len(v) || strings.IndexByte(`"'\trn`, v[i+1]) >= 0) {
			needs = true
		}
	}
	if !needs {
		return v
	}
	var b strings.Builder
	b.Grow(len(v) + 2)
	b.WriteByte('"')
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c == '"':
			b.WriteString(`\"`)
		case c == '\\' && (i+1 == len(v) || strings.IndexByte(`"'\trn`, v[i+1]) >= 0):
			b.WriteString(`\\`)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Statement formats `name arg1 arg2;` using Quote for each arg.
func Statement(name string, args ...string) string {
	if len(args) == 0 {
		return name + ";"
	}
	return name + " " + joinArgs(args) + ";"
}

func joinArgs(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = Quote(a)
	}
	return strings.Join(quoted, " ")
}

//#region Helpers

func (e *Editor) fail(err error) {
	if e.err == nil {
		e.err = err
	}
}

// owns checks that n was parsed from the edited file.
func (e *Editor) owns(n Node) bool {
	if n == nil {
		e.fail(errors.New("edit target is nil"))
		return false
	}
	if d, ok := n.(*Directive); ok && d.File != nil && d.File != e.file {
		e.fail(fmt.Errorf("directive %q at %s:%d belongs to another file than %s; use an Editor for that file", d.Name, d.File.Name, d.Line, e.file.Name))
		return false
	}
	if sp := n.Span(); sp.Start < 0 || sp.End > len(e.file.Src) || sp.Start > sp.End {
		e.fail(fmt.Errorf("node span %d-%d is outside %s", sp.Start, sp.End, e.file.Name))
		return false
	}
	return true
}

func (e *Editor) add(sp Span, text string) *Editor {
	e.edits = append(e.edits, splice{span: sp, text: text})
	return e
}

// insert queues body for [at, end) framed by prefix and suffix. Inserts with
// the same position and framing are merged by Bytes.
func (e *Editor) insert(at, end int, prefix, body, suffix string) *Editor {
	group := fmt.Sprintf("%d:%d:%q:%q", at, end, prefix, suffix)
	e.edits = append(e.edits, splice{span: Span{at, end}, text: body, group: group, prefix: prefix, suffix: suffix})
	return e
}

func (e *Editor) lineStart(offset int) int {
	return e.file.lines[e.file.Position(offset).Line-1]
}

// lineEnd returns the offset of the line's `\r\n`/`\n`, or len(Src).
func (e *Editor) lineEnd(offset int) int {
	src := e.file.Src
	i := bytes.IndexByte(src[offset:], '\n')
	if i < 0 {
		return len(src)
	}
	end := offset + i
	if end > offset && src[end-1] == '\r' {
		end--
	}
	return end
}

// nextLine returns the start of the line after offset's line, or len(Src).
func (e *Editor) nextLine(offset int) int {
	src := e.file.Src
	i := bytes.IndexByte(src[offset:], '\n')
	if i < 0 {
		return len(src)
	}
	return offset + i + 1
}

// blank reports whether src[from:to] is only whitespace.
func (e *Editor) blank(from, to int) bool {
	for _, c := range e.file.Src[from:to] {
		if !isSpace(c) {
			return false
		}
	}
	return true
}

// contentEnd returns the offset after the last non-whitespace byte in [from, to).
func (e *Editor) contentEnd(from, to int) int {
	for to > from && isSpace(e.file.Src[to-1]) {
		to--
	}
	return to
}

// contentStart returns the offset of the next non-whitespace byte at or after offset.
func (e *Editor) contentStart(offset int) int {
	src := e.file.Src
	for offset < len(src) && isSpace(src[offset]) {
		offset++
	}
	return offset
}

// trailingCommentEnd extends offset over a `# comment` following it on the same line.
func (e *Editor) trailingCommentEnd(offset int) int {
	src := e.file.Src
	i := offset
	for i < len(src) && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	if i < len(src) && src[i] == '#' {
		return e.lineEnd(i)
	}
	return offset
}

// indentOf returns the leading whitespace of offset's line.
func (e *Editor) indentOf(offset int) string {
	src := e.file.Src
	start := e.lineStart(offset)
	i := start
	for i < len(src) && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	return string(src[start:i])
}

// format re-indents statement text under indent: the text's own common
// indentation is removed, its nesting levels are re-expressed in the file's
// indent unit, and every line ends with the file's line ending.
func (e *Editor) format(text, indent string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}

	common := ""
	first := true
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		lead := leadingSpace(l)
		if first {
			common, first = lead, false
			continue
		}
		for !strings.HasPrefix(lead, common) {
			common = common[:len(common)-1]
		}
	}
	// The text's own indent step: a tab, or its smallest run of spaces.
	step := ""
	for _, l := range lines {
		lead := strings.TrimPrefix(leadingSpace(l), common)
		if lead == "" || strings.TrimSpace(l) == "" {
			continue
		}
		if lead[0] == '\t' {
			step = "\t"
			break
		}
		if step == "" || len(lead) < len(step) {
			step = lead
		}
	}

	var b strings.Builder
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			b.WriteString(e.eol)
			continue
		}
		l = strings.TrimRight(strings.TrimPrefix(l, common), " \t")
		lead := leadingSpace(l)
		b.WriteString(indent)
		if step != "" && lead != "" && strings.Count(lead, step)*len(step) == len(lead) {
			b.WriteString(strings.Repeat(e.unit, strings.Count(lead, step)))
			l = l[len(lead):]
		}
		b.WriteString(l)
		b.WriteString(e.eol)
	}
	return b.String()
}

func leadingSpace(s string) string {
	return s[:len(s)-len(strings.TrimLeft(s, " \t"))]
}

// lineEnding returns "\r\n" when the file's first line break is CRLF, else "\n".
func lineEnding(src []byte) string {
	if i := bytes.IndexByte(src, '\n'); i > 0 && src[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

// indentUnit returns the most common extra indentation of a block's first
// statement over its directive, defaulting to four spaces.
func indentUnit(f *File) string {
	counts := map[string]int{}
	e := &Editor{file: f}
	Walk(f.Children, func(d *Directive, _ int) bool {
		if d.Block == nil || d.Block.Raw || len(d.Block.Children) == 0 {
			return true
		}
		child := d.Block.Children[0].Span().Start
		if !e.blank(e.lineStart(child), child) {
			return true
		}
		outer, inner := e.indentOf(d.Sp.Start), e.indentOf(child)
		if len(inner) > len(outer) && strings.HasPrefix(inner, outer) {
			counts[inner[len(outer):]]++
		}
		return true
	})
	unit, best := "    ", 0
	for u, n := range counts {
		if n > best || (n == best && u < unit) {
			unit, best = u, n
		}
	}
	return unit
}

//#endregion
