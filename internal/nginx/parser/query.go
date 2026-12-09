package parser

// Directives returns the direct child directives of a node list, skipping comments.
func Directives(nodes []Node) []*Directive {
	var out []*Directive
	for _, n := range nodes {
		if d, ok := n.(*Directive); ok {
			out = append(out, d)
		}
	}
	return out
}

// Find returns every directive named name anywhere in the file, depth-first in source order.
func (f *File) Find(name string) []*Directive {
	return find(f.Children, name)
}

// Find returns every directive named name inside d's block, recursively.
func (d *Directive) Find(name string) []*Directive {
	if d.Block == nil {
		return nil
	}
	return find(d.Block.Children, name)
}

func find(nodes []Node, name string) []*Directive {
	var out []*Directive
	Walk(nodes, func(d *Directive, _ int) bool {
		if d.Name == name {
			out = append(out, d)
		}
		return true
	})
	return out
}

// Child returns the first direct child directive named name, or nil.
func (d *Directive) Child(name string) *Directive {
	if d.Block == nil {
		return nil
	}
	for _, c := range Directives(d.Block.Children) {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Values returns Args[i].Value for all args.
func (d *Directive) Values() []string {
	out := make([]string, len(d.Args))
	for i, a := range d.Args {
		out[i] = a.Value
	}
	return out
}

// Arg returns the value of argument i, or "" when absent.
func (d *Directive) Arg(i int) string {
	if i < 0 || i >= len(d.Args) {
		return ""
	}
	return d.Args[i].Value
}

// Context returns the enclosing block names from the outside in, e.g. ["http", "server", "location"].
func (d *Directive) Context() []string {
	var out []string
	cur := d
	// The hop limit guards against a malformed IncludedBy chain; real include depth is far smaller.
	for hops := 0; cur != nil && hops < 256; hops++ {
		for p := cur.Parent; p != nil; p = p.Parent {
			out = append(out, p.Name)
		}
		if cur.File == nil {
			break
		}
		cur = topLevel(cur).File.IncludedBy
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// topLevel returns d's outermost enclosing directive within its file (d itself at top level).
func topLevel(d *Directive) *Directive {
	for d.Parent != nil {
		d = d.Parent
	}
	return d
}

// WalkFunc is called for each directive with its depth. Return false to skip its children.
type WalkFunc func(d *Directive, depth int) bool

// Walk visits every directive in nodes depth-first in source order.
func Walk(nodes []Node, fn WalkFunc) {
	walk(nodes, fn, 0)
}

func walk(nodes []Node, fn WalkFunc, depth int) {
	for _, n := range nodes {
		d, ok := n.(*Directive)
		if !ok {
			continue
		}
		if fn(d, depth) && d.Block != nil {
			walk(d.Block.Children, fn, depth+1)
		}
	}
}

// ServerBlocks returns every `server` block directive in the file (inside http or at top level of an included file).
//
// Server blocks of `stream` and `mail` are skipped. A file reached through
// an include is judged by the include's context (see Context).
func (f *File) ServerBlocks() []*Directive {
	var out []*Directive
	Walk(f.Children, func(d *Directive, _ int) bool {
		if d.Name != "server" || d.Block == nil {
			return true
		}
		if ctx := d.Context(); len(ctx) == 0 || (len(ctx) == 1 && ctx[0] == "http") {
			out = append(out, d)
		}
		return false
	})
	return out
}
