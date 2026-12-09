package parser

import (
	"fmt"
	"sort"
	"strings"
)

// Parse parses src. name is used for errors and Directive.File. Handles
// quoted args with escapes, `${var}` / `$var` in args, comments everywhere,
// `*_by_lua_block` style raw blocks (kept opaque), CRLF line endings, and a
// missing final newline. Returns a *SyntaxError on unbalanced braces or a
// missing `;`.
//
// Comments that sit between a directive's arguments are kept in File.Src but
// are not added to the AST, since they are inside the directive's span.
func Parse(name string, src []byte) (*File, error) {
	f := &File{Name: name, Src: src, lines: lineStarts(src)}
	p := &parser{file: f, src: src}
	children, _, err := p.parseNodes(nil, Span{})
	if err != nil {
		return nil, err
	}
	f.Children = children
	return f, nil
}

// Position converts a byte offset to a 1-based line/column.
func (f *File) Position(offset int) Pos {
	if f.lines == nil {
		f.lines = lineStarts(f.Src)
	}
	offset = max(0, min(offset, len(f.Src)))
	// Index of the last line start <= offset.
	i := sort.Search(len(f.lines), func(i int) bool { return f.lines[i] > offset }) - 1
	return Pos{Line: i + 1, Col: offset - f.lines[i] + 1}
}

// Text returns the source text of a span.
func (f *File) Text(s Span) string {
	return string(f.Src[s.Start:s.End])
}

// LineText returns the full text of a 1-based line without its newline (used as evidence snippets).
func (f *File) LineText(line int) string {
	if f.lines == nil {
		f.lines = lineStarts(f.Src)
	}
	if line < 1 || line > len(f.lines) {
		return ""
	}
	start := f.lines[line-1]
	end := len(f.Src)
	if line < len(f.lines) {
		end = f.lines[line] - 1 // drop the LF
	}
	return strings.TrimSuffix(string(f.Src[start:end]), "\r")
}

// lineStarts returns the byte offset of every line start in src.
func lineStarts(src []byte) []int {
	lines := []int{0}
	for i, c := range src {
		if c == '\n' {
			lines = append(lines, i+1)
		}
	}
	return lines
}

//#region Tokenizer

type tokenKind int

const (
	tokEOF tokenKind = iota
	tokWord
	tokSemicolon
	tokOpen
	tokClose
	tokComment
)

type token struct {
	kind  tokenKind
	sp    Span
	value string // word: unquoted with escapes resolved; comment: text after `#`
	quote byte
}

type parser struct {
	file *File
	src  []byte
	pos  int
}

func (p *parser) errorAt(offset int, format string, args ...any) *SyntaxError {
	return &SyntaxError{File: p.file.Name, Pos: p.file.Position(offset), Msg: fmt.Sprintf(format, args...)}
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

// next scans one token following nginx's ngx_conf_read_token rules: `#`
// starts a comment only at the start of a token, a quoted token must be
// followed by whitespace, `;`, `{` or `)`, and inside a bare word only
// whitespace, `;` and `{` (unless it follows `$`) end the word.
func (p *parser) next() (token, error) {
	src := p.src
	for p.pos < len(src) && isSpace(src[p.pos]) {
		p.pos++
	}
	start := p.pos
	if start >= len(src) {
		return token{kind: tokEOF, sp: Span{start, start}}, nil
	}

	switch c := src[start]; c {
	case ';':
		p.pos++
		return token{kind: tokSemicolon, sp: Span{start, p.pos}}, nil
	case '{':
		p.pos++
		return token{kind: tokOpen, sp: Span{start, p.pos}}, nil
	case '}':
		p.pos++
		return token{kind: tokClose, sp: Span{start, p.pos}}, nil
	case '#':
		end := start
		for end < len(src) && src[end] != '\n' {
			end++
		}
		if end > start && src[end-1] == '\r' {
			end--
		}
		p.pos = end
		return token{kind: tokComment, sp: Span{start, end}, value: string(src[start+1 : end])}, nil
	case '"', '\'':
		i := start + 1
		for i < len(src) && src[i] != c {
			if src[i] == '\\' {
				i++
			}
			i++
		}
		if i >= len(src) {
			return token{}, p.errorAt(start, "unterminated %s-quoted string", quoteName(c))
		}
		p.pos = i + 1
		if p.pos < len(src) {
			if n := src[p.pos]; !isSpace(n) && n != ';' && n != '{' && n != ')' {
				return token{}, p.errorAt(p.pos, "unexpected %q after quoted string; separate arguments with whitespace", string(n))
			}
		}
		return token{kind: tokWord, sp: Span{start, p.pos}, value: unescape(src[start+1 : i]), quote: c}, nil
	}

	i := start
	variable := false
	for i < len(src) {
		c := src[i]
		if c == '{' && variable {
			i++
			continue
		}
		variable = false
		if c == '\\' {
			i += 2
			continue
		}
		if c == '$' {
			variable = true
			i++
			continue
		}
		if isSpace(c) || c == ';' || c == '{' {
			break
		}
		i++
	}
	i = min(i, len(src))
	p.pos = i
	return token{kind: tokWord, sp: Span{start, i}, value: unescape(src[start:i])}, nil
}

func quoteName(c byte) string {
	if c == '"' {
		return "double"
	}
	return "single"
}

// unescape resolves the escapes nginx resolves in every token: `\"`, `\'`,
// `\\`, `\t`, `\r` and `\n`. Any other backslash is kept, so regexes like
// `\.php$` pass through unchanged.
func unescape(raw []byte) string {
	if !strings.ContainsRune(string(raw), '\\') {
		return string(raw)
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '\\' && i+1 < len(raw) {
			switch raw[i+1] {
			case '"', '\'', '\\':
				b.WriteByte(raw[i+1])
				i++
				continue
			case 't':
				b.WriteByte('\t')
				i++
				continue
			case 'r':
				b.WriteByte('\r')
				i++
				continue
			case 'n':
				b.WriteByte('\n')
				i++
				continue
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

//#endregion

//#region Statements

// parseNodes parses statements until EOF (parent == nil) or the `}` closing
// parent's block. It returns the children and the span of the closing brace.
func (p *parser) parseNodes(parent *Directive, open Span) ([]Node, Span, error) {
	var children []Node
	for {
		t, err := p.next()
		if err != nil {
			return nil, Span{}, err
		}
		switch t.kind {
		case tokEOF:
			if parent != nil {
				opened := p.file.Position(open.Start)
				return nil, Span{}, p.errorAt(t.sp.Start, "unexpected end of file, expecting \"}\" to close %q block opened at line %d:%d", parent.Name, opened.Line, opened.Col)
			}
			return children, Span{}, nil
		case tokClose:
			if parent == nil {
				return nil, Span{}, p.errorAt(t.sp.Start, "unexpected \"}\" without a matching \"{\"")
			}
			return children, t.sp, nil
		case tokComment:
			children = append(children, &Comment{
				Text:   t.value,
				Sp:     t.sp,
				Line:   p.file.Position(t.sp.Start).Line,
				Inline: p.hasContentBefore(t.sp.Start),
			})
		case tokSemicolon:
			return nil, Span{}, p.errorAt(t.sp.Start, "unexpected \";\" without a directive name")
		case tokOpen:
			return nil, Span{}, p.errorAt(t.sp.Start, "unexpected \"{\" without a directive name")
		case tokWord:
			d, err := p.parseDirective(t, parent)
			if err != nil {
				return nil, Span{}, err
			}
			children = append(children, d)
		}
	}
}

// parseDirective parses the rest of a statement whose name token is name.
func (p *parser) parseDirective(name token, parent *Directive) (*Directive, error) {
	d := &Directive{
		Name:     name.value,
		NameSpan: name.sp,
		Line:     p.file.Position(name.sp.Start).Line,
		Parent:   parent,
		File:     p.file,
	}
	last := name.sp.End
	for {
		t, err := p.next()
		if err != nil {
			return nil, err
		}
		switch t.kind {
		case tokWord:
			d.Args = append(d.Args, Arg{
				Value: t.value,
				Raw:   string(p.src[t.sp.Start:t.sp.End]),
				Quote: t.quote,
				Sp:    t.sp,
			})
			last = t.sp.End
		case tokComment:
			// A comment between arguments: kept in Src, not in the AST.
		case tokSemicolon:
			d.Sp = Span{name.sp.Start, t.sp.End}
			return d, nil
		case tokOpen:
			b := &Block{Open: t.sp, dir: d}
			d.Block = b
			if isRawBlock(d.Name) {
				close, err := p.skipLua(d, t.sp)
				if err != nil {
					return nil, err
				}
				b.Close, b.Raw = close, true
			} else {
				children, close, err := p.parseNodes(d, t.sp)
				if err != nil {
					return nil, err
				}
				b.Children, b.Close = children, close
			}
			d.Sp = Span{name.sp.Start, b.Close.End}
			return d, nil
		case tokClose:
			return nil, p.errorAt(last, "missing \";\" after directive %q (found \"}\" at line %d)", d.Name, p.file.Position(t.sp.Start).Line)
		case tokEOF:
			return nil, p.errorAt(last, "missing \";\" after directive %q (unexpected end of file)", d.Name)
		}
	}
}

// hasContentBefore reports whether anything but whitespace precedes offset on its line.
func (p *parser) hasContentBefore(offset int) bool {
	for i := offset - 1; i >= 0 && p.src[i] != '\n'; i-- {
		if !isSpace(p.src[i]) {
			return true
		}
	}
	return false
}

//#endregion

//#region Raw Lua blocks

// isRawBlock reports whether a block directive holds Lua code instead of
// nginx statements (OpenResty's `content_by_lua_block`, `init_by_lua_block`...).
func isRawBlock(name string) bool {
	return strings.HasSuffix(name, "_by_lua_block") || name == "lua_block"
}

// skipLua scans Lua source from after `{` to the matching `}`, skipping Lua
// strings, long brackets and comments, and leaves p.pos after the `}`.
func (p *parser) skipLua(d *Directive, open Span) (Span, error) {
	src := p.src
	depth := 1
	i := open.End
	for i < len(src) {
		c := src[i]
		switch {
		case c == '-' && i+1 < len(src) && src[i+1] == '-':
			i += 2
			if end, ok := longBracketEnd(src, i); ok {
				if end < 0 {
					return Span{}, p.errorAt(i-2, "unterminated Lua long comment in %q block", d.Name)
				}
				i = end
				continue
			}
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '[':
			if end, ok := longBracketEnd(src, i); ok {
				if end < 0 {
					return Span{}, p.errorAt(i, "unterminated Lua long string in %q block", d.Name)
				}
				i = end
				continue
			}
			i++
		case c == '"' || c == '\'':
			start := i
			i++
			for i < len(src) && src[i] != c {
				if src[i] == '\\' {
					i++
				}
				i++
			}
			if i >= len(src) {
				return Span{}, p.errorAt(start, "unterminated Lua string in %q block", d.Name)
			}
			i++
		case c == '{':
			depth++
			i++
		case c == '}':
			depth--
			i++
			if depth == 0 {
				p.pos = i
				return Span{i - 1, i}, nil
			}
		default:
			i++
		}
	}
	opened := p.file.Position(open.Start)
	return Span{}, p.errorAt(len(src), "unexpected end of file, expecting \"}\" to close %q block opened at line %d:%d", d.Name, opened.Line, opened.Col)
}

// longBracketEnd checks for a Lua long bracket (`[[`, `[==[`) at i. ok is
// false when there is none; end is the offset after the closing bracket, or
// -1 when it is never closed.
func longBracketEnd(src []byte, i int) (end int, ok bool) {
	if i >= len(src) || src[i] != '[' {
		return 0, false
	}
	j := i + 1
	for j < len(src) && src[j] == '=' {
		j++
	}
	if j >= len(src) || src[j] != '[' {
		return 0, false
	}
	closing := "]" + strings.Repeat("=", j-i-1) + "]"
	k := strings.Index(string(src[j+1:]), closing)
	if k < 0 {
		return -1, true
	}
	return j + 1 + k + len(closing), true
}

//#endregion
