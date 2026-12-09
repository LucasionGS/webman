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
	// TODO(builder): Walk.
	panic("not implemented")
}

// Find returns every directive named name inside d's block, recursively.
func (d *Directive) Find(name string) []*Directive {
	// TODO(builder)
	panic("not implemented")
}

// Child returns the first direct child directive named name, or nil.
func (d *Directive) Child(name string) *Directive {
	// TODO(builder)
	panic("not implemented")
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
	// TODO(builder): walk Parent, then continue from File.IncludedBy across include boundaries.
	panic("not implemented")
}

// WalkFunc is called for each directive with its depth. Return false to skip its children.
type WalkFunc func(d *Directive, depth int) bool

// Walk visits every directive in nodes depth-first in source order.
func Walk(nodes []Node, fn WalkFunc) {
	// TODO(builder)
	panic("not implemented")
}

// ServerBlocks returns every `server` block directive in the file (inside http or at top level of an included file).
func (f *File) ServerBlocks() []*Directive {
	// TODO(builder)
	panic("not implemented")
}
