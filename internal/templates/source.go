package templates

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/system"
	"go.yaml.in/yaml/v3"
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

// NamePattern is what template and source names must match.
var NamePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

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

// problemReporter is implemented by sources that skip unreadable templates
// and want to tell the user why (shown as SourceInfo.Error).
type problemReporter interface {
	Problems() []string
}

//#region Directory-backed sources

// fsSource lists templates in an fs.FS: every top-level directory that holds a template.yaml.
type fsSource struct {
	name, kind string
	fsys       fs.FS
	dir        string // on-disk directory for Template.Path; "" = embedded
	problems   []string
}

// NewEmbedSource is the built-in source over the embedded FS (the repo's
// templates/ dir). Only directories containing template.yaml are templates.
func NewEmbedSource(fsys fs.FS) Source {
	return &fsSource{name: SourceBuiltin, kind: KindBuiltin, fsys: fsys}
}

// NewDirSource is a source over a directory (local templates and type "dir").
func NewDirSource(name, kind, dir string) Source {
	return &fsSource{name: name, kind: kind, fsys: os.DirFS(dir), dir: dir}
}

// Name implements Source.
func (s *fsSource) Name() string { return s.name }

// Kind implements Source.
func (s *fsSource) Kind() string { return s.kind }

// Update implements Source (nothing to refresh).
func (s *fsSource) Update(ctx context.Context) error { return nil }

// Problems implements problemReporter: templates skipped by the last List.
func (s *fsSource) Problems() []string { return s.problems }

// List implements Source. Broken templates are skipped and reported by Problems.
func (s *fsSource) List(ctx context.Context) ([]*Template, error) {
	s.problems = nil
	entries, err := fs.ReadDir(s.fsys, ".")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []*Template{}, nil
		}
		return nil, apperr.Wrap(apperr.General, err, "Failed to read the template source %s.", s.name)
	}
	out := []*Template{}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if _, err := fs.Stat(s.fsys, path.Join(e.Name(), ManifestFile)); err != nil {
			continue
		}
		t, err := loadTemplate(s.fsys, e.Name(), s.name, s.dir)
		if err != nil {
			s.problems = append(s.problems, err.Error())
			continue
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// loadTemplate reads <dir>/template.yaml from fsys. root is the on-disk base directory ("" = embedded).
func loadTemplate(fsys fs.FS, dir, source, root string) (*Template, error) {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		return nil, err
	}
	return loadTemplateFS(sub, dir, source, filepath.Join(root, dir), root == "")
}

// loadTemplateFS reads template.yaml from a template-rooted FS.
func loadTemplateFS(sub fs.FS, dir, source, diskPath string, embedded bool) (*Template, error) {
	data, err := fs.ReadFile(sub, ManifestFile)
	if err != nil {
		return nil, apperr.Failed("%s: cannot read %s.", dir, ManifestFile)
	}
	t := &Template{Source: source, FS: sub}
	if err := yaml.Unmarshal(data, &t.Manifest); err != nil {
		return nil, apperr.Failed("%s: invalid %s: %v", dir, ManifestFile, err)
	}
	if t.Name == "" {
		t.Name = dir
	}
	if t.Name != dir {
		return nil, apperr.Failed("%s: the manifest name %q does not match the directory name.", dir, t.Name)
	}
	t.Ref = source + "/" + t.Name
	if !embedded {
		t.Path = diskPath
	}
	return t, nil
}

//#endregion

//#region Git source

// gitSource is a template repository cloned with the `git` binary. The
// templates are the top-level directories of the clone.
type gitSource struct {
	name, url, ref, dir string
	inner               *fsSource
}

// NewGitSource is a source cloned from url@ref into dir with the `git` binary
// (missing git is apperr.MissingDep). Update clones when absent, else fetches and resets.
func NewGitSource(name, url, ref, dir string) Source {
	return &gitSource{name: name, url: url, ref: ref, dir: dir, inner: &fsSource{name: name, kind: KindGit, fsys: os.DirFS(dir), dir: dir}}
}

// Name implements Source.
func (g *gitSource) Name() string { return g.name }

// Kind implements Source.
func (g *gitSource) Kind() string { return KindGit }

// Problems implements problemReporter.
func (g *gitSource) Problems() []string { return g.inner.Problems() }

func (g *gitSource) cloned() bool {
	fi, err := os.Stat(filepath.Join(g.dir, ".git"))
	return err == nil && fi.IsDir()
}

// List implements Source. A source that was never cloned is empty.
func (g *gitSource) List(ctx context.Context) ([]*Template, error) {
	if !g.cloned() {
		return []*Template{}, nil
	}
	return g.inner.List(ctx)
}

// Update implements Source: shallow clone when absent, else fetch + hard reset.
func (g *gitSource) Update(ctx context.Context) error {
	if _, ok := system.Which("git"); !ok {
		return apperr.Missing("git", system.DetectOS().InstallHint("git"))
	}
	if !g.cloned() {
		if err := os.MkdirAll(filepath.Dir(g.dir), 0o755); err != nil {
			return apperr.Wrap(apperr.General, err, "Failed to create %s.", filepath.Dir(g.dir))
		}
		// A leftover directory from an interrupted clone would make git refuse to clone.
		if err := os.RemoveAll(g.dir); err != nil {
			return apperr.Wrap(apperr.General, err, "Failed to clean up %s.", g.dir)
		}
		args := []string{"clone", "--depth", "1", "--quiet"}
		if g.ref != "" {
			args = append(args, "--branch", g.ref)
		}
		args = append(args, "--", g.url, g.dir)
		return g.git(ctx, "", args...)
	}
	ref := g.ref
	if ref == "" {
		ref = "HEAD"
	}
	if err := g.git(ctx, g.dir, "fetch", "--depth", "1", "--quiet", "origin", ref); err != nil {
		// A remote that is still empty has no HEAD to fetch; that is not a failure.
		if ae := apperr.As(err); g.ref == "" && ae != nil && strings.Contains(ae.Detail, "couldn't find remote ref") {
			return nil
		}
		return err
	}
	return g.git(ctx, g.dir, "reset", "--hard", "--quiet", "FETCH_HEAD")
}

// git runs a git command without ever prompting for credentials.
func (g *gitSource) git(ctx context.Context, dir string, args ...string) error {
	res, err := system.Run(ctx, system.RunOptions{Dir: dir, Env: []string{"GIT_TERMINAL_PROMPT=0"}}, "git", args...)
	if err != nil {
		return apperr.Wrap(apperr.General, err, "Failed to run git for the template source %s.", g.name)
	}
	if !res.OK() {
		return apperr.Failed("git %s failed for the template source %s.", args[0], g.name).
			WithDetail(strings.TrimSpace(res.Combined())).
			WithHint("Check the URL %s and your network, then run `webman template source update %s`.", g.url, g.name)
	}
	return nil
}

//#endregion
