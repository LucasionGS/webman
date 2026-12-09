package templates

import (
	"context"
	"io/fs"
)

// Source kinds.
const (
	KindLocal   = "local"   // Paths.TemplatesDir
	KindGit     = "git"     // cloned repo
	KindDir     = "dir"     // any directory
	KindBuiltin = "builtin" // embedded
)

// Reserved source names.
const (
	SourceLocal   = "local"
	SourceBuiltin = "builtin"
)

// Source provides templates. Extension point: a new kind of source (HTTP
// tarball, IPM package) implements Source and is built in Service.sources().
type Source interface {
	// Name is the source name used in "source/name" refs.
	Name() string
	// Kind is one of the Kind* constants.
	Kind() string
	// List returns the templates in the source. A source that is not
	// available yet (git source never cloned) returns an empty list.
	List(ctx context.Context) ([]*Template, error)
	// Update refreshes the source (git clone or pull). No-op for others.
	Update(ctx context.Context) error
}

// Template is a resolved template.
type Template struct {
	Manifest
	Source string `json:"source"` // source name
	Ref    string `json:"ref"`    // "source/name"
	Path   string `json:"path"`   // directory on disk; "" for builtin
	FS     fs.FS  `json:"-"`      // rooted at the template directory
}

// Availability status values.
const (
	Available   = "available"
	VhostOnly   = "vhost-only"  // init deps missing
	Unavailable = "unavailable" // vhost deps missing
)

// Availability is a template's dependency status on this host.
type Availability struct {
	Status       string   `json:"status"`        // Available | VhostOnly | Unavailable
	MissingVhost []string `json:"missing_vhost"` // dep names
	MissingInit  []string `json:"missing_init"`
	Hints        []string `json:"hints"` // install commands for the missing deps
}

// SourceInfo describes a configured source for `template source list`.
type SourceInfo struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	URL       string `json:"url,omitempty"`
	Ref       string `json:"ref,omitempty"`
	Path      string `json:"path"`
	Templates int    `json:"templates"`
	Cloned    bool   `json:"cloned"` // git only
	Error     string `json:"error,omitempty"`
}

// NewEmbedSource is the built-in source over the embedded FS (the repo's
// templates/ dir). Only directories containing template.yaml are templates.
func NewEmbedSource(fsys fs.FS) Source {
	// TODO(builder)
	panic("not implemented")
}

// NewDirSource is a source over a directory (local templates and type "dir").
func NewDirSource(name, kind, dir string) Source {
	// TODO(builder)
	panic("not implemented")
}

// NewGitSource is a source cloned from url@ref into dir with the `git` binary
// (missing git is apperr.MissingDep). Update clones when absent, else fetches and resets.
func NewGitSource(name, url, ref, dir string) Source {
	// TODO(builder)
	panic("not implemented")
}
