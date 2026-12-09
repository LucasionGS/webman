package parser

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
	// TODO(builder): os.ReadFile
	panic("not implemented")
}

// Glob implements Loader.
func (OSLoader) Glob(pattern string) ([]string, error) {
	// TODO(builder): filepath.Glob + sort
	panic("not implemented")
}

// Tree is a config parsed from its main file with all includes followed.
type Tree struct {
	Root  *File            // the main file (nginx.conf)
	Files map[string]*File // every parsed file by absolute path, including Root
	Order []string         // file paths in the order nginx reads them

	Includes []Include // every include directive and what it resolved to
	Errors   []error   // non-fatal problems (unreadable include, syntax error in an included file)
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
	// TODO(builder)
	panic("not implemented")
}

// ParseTree parses mainPath and follows `include` directives recursively
// (relative patterns resolve against prefix, usually the conf dir). Include
// cycles and unreadable files are recorded in Tree.Errors, not returned.
func ParseTree(mainPath, prefix string, l Loader) (*Tree, error) {
	// TODO(builder)
	panic("not implemented")
}

// ParseDump parses `nginx -T` output, which concatenates every file after a
// `# configuration file <path>:` header line, into a Tree with the same shape as ParseTree.
//
// Example:
// # configuration file /etc/nginx/nginx.conf:
// user http;
// ...
func ParseDump(dump []byte) (*Tree, error) {
	// TODO(builder)
	panic("not implemented")
}

// ServerBlocks returns every server block across the tree, in read order.
func (t *Tree) ServerBlocks() []*Directive {
	// TODO(builder)
	panic("not implemented")
}
