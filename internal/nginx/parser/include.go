package parser

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Loader reads files for include resolution. Paths are absolute.
type Loader interface {
	ReadFile(path string) ([]byte, error)
	// Glob expands a filepath.Match pattern; results sorted like nginx does (lexically).
	Glob(pattern string) ([]string, error)
}

// OSLoader reads from the local filesystem with the current user's permissions.
type OSLoader struct{}

// ReadFile implements Loader.
func (OSLoader) ReadFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

// Glob implements Loader.
func (OSLoader) Glob(pattern string) ([]string, error) {
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	return matches, nil
}

// Tree is a config parsed from its main file with all includes followed.
type Tree struct {
	Root  *File            // the main file (nginx.conf)
	Files map[string]*File // every parsed file by absolute path, including Root
	Order []string         // file paths in the order nginx reads them

	Includes []Include // every include directive and what it resolved to
	Errors   []error   // non-fatal problems (unreadable include, syntax error in an included file)

	byDirective map[*Directive]int // index into Includes
}

// Include is one resolved include directive.
type Include struct {
	Directive *Directive `json:"-"`
	From      string     `json:"from"` // file containing the directive
	Line      int        `json:"line"`
	Pattern   string     `json:"pattern"` // as written, made absolute against the prefix
	Context   []string   `json:"context"` // block context of the directive, e.g. ["http"]
	Files     []string   `json:"files"`   // matched files
}

// IncludedFrom returns the include that pulled in path, or nil for the root.
func (t *Tree) IncludedFrom(path string) *Include {
	f := t.Files[path]
	if f == nil || f.IncludedBy == nil {
		return nil
	}
	return t.includeOf(f.IncludedBy)
}

// includeOf returns the resolved include for an `include` directive, or nil.
func (t *Tree) includeOf(d *Directive) *Include {
	if i, ok := t.byDirective[d]; ok {
		return &t.Includes[i]
	}
	return nil
}

// ParseTree parses mainPath and follows `include` directives recursively
// (relative patterns resolve against prefix, usually the conf dir). Include
// cycles and unreadable files are recorded in Tree.Errors, not returned.
//
// Like nginx, a glob that matches nothing is not an error, a glob's `*` does
// not match a leading `.` in a file name, and an include without glob
// characters must name an existing file. A file included from several places
// is parsed once; its IncludedBy is the first include that reached it.
func ParseTree(mainPath, prefix string, l Loader) (*Tree, error) {
	if prefix == "" {
		prefix = filepath.Dir(mainPath)
	}
	src, err := l.ReadFile(mainPath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", mainPath, err)
	}
	root, err := Parse(mainPath, src)
	if err != nil {
		return nil, err
	}
	b := newTreeBuilder(root, prefix)
	b.glob = l.Glob
	b.load = func(path string) (*File, error) {
		src, err := l.ReadFile(path)
		if err != nil {
			return nil, err
		}
		return Parse(path, src)
	}
	b.visit(root)
	return b.tree, nil
}

// ParseDump parses `nginx -T` output, which concatenates every file after a
// `# configuration file <path>:` header line, into a Tree with the same shape as ParseTree.
//
// Example:
// # configuration file /etc/nginx/nginx.conf:
// user http;
// ...
//
// Text before the first header (nginx's "syntax is ok" lines) is ignored.
// Relative include patterns resolve against the main file's directory.
func ParseDump(dump []byte) (*Tree, error) {
	sections := splitDump(dump)
	if len(sections) == 0 {
		return nil, errors.New("no \"# configuration file <path>:\" header found; pass the output of `nginx -T`")
	}
	contents := make(map[string][]byte, len(sections))
	var paths []string
	for _, s := range sections {
		if _, dup := contents[s.path]; dup {
			continue
		}
		contents[s.path] = s.body
		paths = append(paths, s.path)
	}

	root, err := Parse(paths[0], contents[paths[0]])
	if err != nil {
		return nil, err
	}
	b := newTreeBuilder(root, filepath.Dir(paths[0]))
	sorted := append([]string(nil), paths...)
	sort.Strings(sorted)
	b.glob = func(pattern string) ([]string, error) {
		var out []string
		for _, p := range sorted {
			ok, err := filepath.Match(pattern, p)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, p)
			}
		}
		return out, nil
	}
	b.load = func(path string) (*File, error) {
		body, ok := contents[path]
		if !ok {
			return nil, errors.New("file is not in the nginx -T output")
		}
		return Parse(path, body)
	}
	b.visit(root)

	// Keep sections no include reached (unusual, but the dump is the source of truth).
	for _, p := range paths {
		if _, seen := b.tree.Files[p]; seen {
			continue
		}
		f, err := b.load(p)
		if err != nil {
			b.tree.Errors = append(b.tree.Errors, err)
			continue
		}
		b.tree.Files[p] = f
		b.visit(f)
	}
	return b.tree, nil
}

type dumpSection struct {
	path string
	body []byte
}

const dumpHeader = "# configuration file "

// splitDump cuts `nginx -T` output into files. nginx writes each file's
// bytes followed by one extra LF, which is removed again here.
func splitDump(dump []byte) []dumpSection {
	var sections []dumpSection
	bodyStart := -1
	closeSection := func(end int) {
		if bodyStart < 0 {
			return
		}
		body := dump[bodyStart:max(bodyStart, end)]
		body = bytes.TrimSuffix(body, []byte("\n"))
		sections[len(sections)-1].body = body
	}
	for ls := 0; ls < len(dump); {
		le := bytes.IndexByte(dump[ls:], '\n')
		next := len(dump)
		if le >= 0 {
			le += ls
			next = le + 1
		} else {
			le = len(dump)
		}
		line := strings.TrimSuffix(string(dump[ls:le]), "\r")
		if strings.HasPrefix(line, dumpHeader) && strings.HasSuffix(line, ":") {
			closeSection(ls)
			path := strings.TrimSuffix(strings.TrimPrefix(line, dumpHeader), ":")
			sections = append(sections, dumpSection{path: path})
			bodyStart = next
		}
		ls = next
	}
	closeSection(len(dump))
	return sections
}

//#region Include resolution

type treeBuilder struct {
	tree   *Tree
	prefix string
	glob   func(pattern string) ([]string, error)
	load   func(path string) (*File, error)
	stack  []string // files currently being read, for cycle detection
}

func newTreeBuilder(root *File, prefix string) *treeBuilder {
	return &treeBuilder{
		tree: &Tree{
			Root:        root,
			Files:       map[string]*File{root.Name: root},
			byDirective: map[*Directive]int{},
		},
		prefix: prefix,
	}
}

// visit reads f's includes depth-first in source order, like nginx does.
func (b *treeBuilder) visit(f *File) {
	b.stack = append(b.stack, f.Name)
	b.tree.Order = append(b.tree.Order, f.Name)
	Walk(f.Children, func(d *Directive, _ int) bool {
		if d.Name == "include" && d.Block == nil {
			b.include(f, d)
			return false
		}
		return true
	})
	b.stack = b.stack[:len(b.stack)-1]
}

func (b *treeBuilder) include(f *File, d *Directive) {
	t := b.tree
	if len(d.Args) != 1 {
		t.Errors = append(t.Errors, &SyntaxError{File: f.Name, Pos: f.Position(d.NameSpan.Start), Msg: "\"include\" takes exactly one argument"})
		return
	}
	pattern := d.Args[0].Value
	if !filepath.IsAbs(pattern) {
		pattern = filepath.Join(b.prefix, pattern)
	}
	inc := Include{Directive: d, From: f.Name, Line: d.Line, Pattern: pattern, Context: d.Context(), Files: []string{}}

	var candidates []string
	isGlob := strings.ContainsAny(pattern, "*?[")
	if isGlob {
		matches, err := b.glob(pattern)
		if err != nil {
			t.Errors = append(t.Errors, fmt.Errorf("%s:%d: include %q: %w", f.Name, d.Line, pattern, err))
		}
		candidates = visibleMatches(pattern, matches)
	} else {
		candidates = []string{pattern}
	}

	t.byDirective[d] = len(t.Includes)
	t.Includes = append(t.Includes, inc)
	var files []string
	for _, path := range candidates {
		if i := indexOf(b.stack, path); i >= 0 {
			cycle := strings.Join(append(append([]string(nil), b.stack[i:]...), path), " -> ")
			t.Errors = append(t.Errors, fmt.Errorf("%s:%d: include cycle: %s", f.Name, d.Line, cycle))
			files = append(files, path)
			continue
		}
		if _, seen := t.Files[path]; seen {
			files = append(files, path)
			continue
		}
		child, err := b.load(path)
		if err != nil {
			var se *SyntaxError
			if errors.As(err, &se) {
				t.Errors = append(t.Errors, err)
			} else {
				t.Errors = append(t.Errors, fmt.Errorf("%s:%d: include %q: %w", f.Name, d.Line, path, err))
			}
			if isGlob {
				files = append(files, path)
			}
			continue
		}
		child.IncludedBy = d
		t.Files[path] = child
		files = append(files, path)
		b.visit(child)
	}
	t.Includes[t.byDirective[d]].Files = append(t.Includes[t.byDirective[d]].Files, files...)
}

// visibleMatches sorts glob matches and drops names starting with `.` unless
// the pattern's own last element does, matching glob(3) without GLOB_PERIOD.
func visibleMatches(pattern string, matches []string) []string {
	out := []string{}
	dotPattern := strings.HasPrefix(filepath.Base(pattern), ".")
	for _, m := range matches {
		if !dotPattern && strings.HasPrefix(filepath.Base(m), ".") {
			continue
		}
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

//#endregion

// ServerBlocks returns every server block across the tree, in read order.
func (t *Tree) ServerBlocks() []*Directive {
	var out []*Directive
	for _, path := range t.Order {
		out = append(out, t.Files[path].ServerBlocks()...)
	}
	return out
}

// Expand returns the directives of nodes with every `include` replaced by
// the top-level directives of the files it resolved to, recursively, in the
// order nginx reads them.
func (t *Tree) Expand(nodes []Node) []*Directive {
	return t.expand(nodes, map[*File]bool{})
}

func (t *Tree) expand(nodes []Node, active map[*File]bool) []*Directive {
	var out []*Directive
	for _, d := range Directives(nodes) {
		inc := t.includeOf(d)
		if inc == nil {
			out = append(out, d)
			continue
		}
		for _, path := range inc.Files {
			f := t.Files[path]
			if f == nil || active[f] {
				continue
			}
			active[f] = true
			out = append(out, t.expand(f.Children, active)...)
			delete(active, f)
		}
	}
	return out
}

// Children returns the direct child directives of block directive d with includes expanded (see Expand).
func (t *Tree) Children(d *Directive) []*Directive {
	if d.Block == nil {
		return nil
	}
	return t.Expand(d.Block.Children)
}

// Effective returns the directives named name that apply inside block
// directive d: those in d's own block (includes expanded), else those of the
// nearest enclosing block, across include boundaries, up to the main file's
// top level. This is nginx's inheritance rule for directives like `root`,
// `access_log`, `error_log` and `ssl_certificate`.
func (t *Tree) Effective(d *Directive, name string) []*Directive {
	for cur := d; ; {
		if m := named(t.Children(cur), name); len(m) > 0 {
			return m
		}
		up := enclosing(cur)
		if up == nil {
			return named(t.Expand(rootFile(cur).Children), name)
		}
		cur = up
	}
}

// ServerNames returns every `server_name` value of a server block, including names set in included files.
func (t *Tree) ServerNames(server *Directive) []string {
	var out []string
	for _, d := range named(t.Children(server), "server_name") {
		out = append(out, d.Values()...)
	}
	return out
}

func named(ds []*Directive, name string) []*Directive {
	var out []*Directive
	for _, d := range ds {
		if d.Name == name {
			out = append(out, d)
		}
	}
	return out
}

// enclosing returns the block directive around d, following includes outward, or nil at the main file's top level.
func enclosing(d *Directive) *Directive {
	if d.Parent != nil {
		return d.Parent
	}
	for inc := d.File.IncludedBy; inc != nil; inc = topLevel(inc).File.IncludedBy {
		if inc.Parent != nil {
			return inc.Parent
		}
	}
	return nil
}

// rootFile returns the file at the outer end of d's include chain.
func rootFile(d *Directive) *File {
	f := topLevel(d).File
	for f.IncludedBy != nil {
		f = topLevel(f.IncludedBy).File
	}
	return f
}
