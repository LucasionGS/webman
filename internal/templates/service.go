package templates

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/system"
)

// cloneTimeout bounds the lazy clone of a source, so an unreachable host cannot hang a command.
const cloneTimeout = 60 * time.Second

// Listing is a template with its availability and whether a higher-priority source shadows it.
type Listing struct {
	Template     *Template    `json:"template"`
	Availability Availability `json:"availability"`
	Shadowed     bool         `json:"shadowed"` // another source wins for the bare name
}

// Problem is one validation finding.
type Problem struct {
	File    string `json:"file"`
	Message string `json:"message"`
	Fatal   bool   `json:"fatal"`
}

// Service is the templates API.
type Service struct {
	cfg        *config.Config
	paths      config.Paths
	exec       priv.Executor
	os         system.OSInfo
	builtin    fs.FS
	saveConfig func() error
}

// NewService creates the templates service. builtin is the embedded templates FS.
func NewService(cfg *config.Config, paths config.Paths, exec priv.Executor, os system.OSInfo, builtin fs.FS, saveConfig func() error) *Service {
	return &Service{cfg: cfg, paths: paths, exec: exec, os: os, builtin: builtin, saveConfig: saveConfig}
}

// sources builds the sources in resolution order: local, config sources, built-in.
// Config sources of an unknown type are skipped (Sources reports them).
func (s *Service) sources() []Source {
	out := []Source{NewDirSource(SourceLocal, KindLocal, s.paths.TemplatesDir)}
	for _, cs := range s.cfg.Templates.Sources {
		if src := s.configSource(cs); src != nil {
			out = append(out, src)
		}
	}
	return append(out, NewEmbedSource(s.builtin))
}

// configSource builds the Source for one config entry, nil for an unknown type.
func (s *Service) configSource(cs config.TemplateSource) Source {
	switch cs.Type {
	case KindGit:
		return NewGitSource(cs.Name, cs.URL, cs.Ref, s.cloneDir(cs.Name))
	case KindDir:
		return NewDirSource(cs.Name, KindDir, cs.Path)
	}
	return nil
}

func (s *Service) cloneDir(name string) string {
	return filepath.Join(s.paths.SourcesDir, name)
}

// List returns templates from all sources in resolution order.
func (s *Service) List(ctx context.Context) ([]Listing, error) {
	out := []Listing{}
	seen := map[string]bool{}
	for _, src := range s.sources() {
		list, err := src.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, t := range list {
			out = append(out, Listing{Template: t, Availability: s.Availability(t), Shadowed: seen[t.Name]})
			seen[t.Name] = true
		}
	}
	return out, nil
}

// Get resolves "name" (highest-priority source) or "source/name". Unknown is apperr.BadArgs.
func (s *Service) Get(ctx context.Context, ref string) (*Template, error) {
	srcName, name, forced := strings.Cut(ref, "/")
	if !forced {
		srcName, name = "", ref
	}
	if name == "" || (forced && srcName == "") {
		return nil, apperr.BadArg("Invalid template reference: %q.", ref).WithHint("Use NAME or SOURCE/NAME, e.g. static or builtin/static.")
	}
	if t, err := s.find(ctx, srcName, name); err != nil || t != nil {
		return t, err
	}
	// The default repository is cloned lazily: try that once before giving up.
	s.EnsureSources(ctx, nil)
	if t, err := s.find(ctx, srcName, name); err != nil || t != nil {
		return t, err
	}
	hint := "List the available templates with `webman template list`."
	if forced {
		for _, src := range s.sources() {
			if src.Name() == srcName {
				return nil, apperr.BadArg("Template not found: %s.", ref).WithHint("%s", hint)
			}
		}
		return nil, apperr.BadArg("Unknown template source: %s.", srcName).WithHint("List the sources with `webman template source list`.")
	}
	return nil, apperr.BadArg("Template not found: %s.", ref).WithHint("%s", hint)
}

// find looks name up in the sources in order (only srcName when it is not "").
func (s *Service) find(ctx context.Context, srcName, name string) (*Template, error) {
	for _, src := range s.sources() {
		if srcName != "" && src.Name() != srcName {
			continue
		}
		list, err := src.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, t := range list {
			if t.Name == name {
				return t, nil
			}
		}
	}
	return nil, nil
}

// Availability checks a template's requires against the host (system.CheckDeps).
func (s *Service) Availability(t *Template) Availability {
	av := Availability{Status: Available, MissingVhost: []string{}, MissingInit: []string{}, Hints: []string{}}
	hinted := map[string]bool{}
	missing := func(names []string) []string {
		out := []string{}
		for _, d := range system.CheckDeps(names) {
			if d.Installed {
				continue
			}
			out = append(out, d.Name)
			if h := s.os.InstallHint(d.Name); !hinted[h] {
				hinted[h] = true
				av.Hints = append(av.Hints, h)
			}
		}
		return out
	}
	av.MissingVhost = missing(t.Requires.Vhost)
	av.MissingInit = missing(t.Requires.Init)
	switch {
	case len(av.MissingVhost) > 0:
		av.Status = Unavailable
	case len(av.MissingInit) > 0:
		av.Status = VhostOnly
	}
	return av
}

// New scaffolds a new local template named name, copied from template ref
// (ref "" = a minimal skeleton). Returns its directory.
func (s *Service) New(ctx context.Context, name, from string) (string, error) {
	if !NamePattern.MatchString(name) {
		return "", apperr.BadArg("Invalid template name: %q.", name).WithHint("Use lowercase letters, digits and dashes, e.g. my-app.")
	}
	dir := filepath.Join(s.paths.TemplatesDir, name)
	if _, err := os.Stat(dir); err == nil {
		return "", apperr.BadArg("The local template %s already exists: %s.", name, dir).WithHint("Pick another name or edit it directly.")
	}
	var src *Template
	if from != "" {
		t, err := s.Get(ctx, from)
		if err != nil {
			return "", err
		}
		src = t
	}
	if err := os.MkdirAll(s.paths.TemplatesDir, 0o755); err != nil {
		return "", apperr.Wrap(apperr.General, err, "Failed to create %s.", s.paths.TemplatesDir)
	}
	var err error
	if src != nil {
		if err = copyTree(src.FS, dir); err == nil {
			err = renameManifest(dir, name)
		}
	} else {
		err = writeSkeleton(dir, name)
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", apperr.Wrap(apperr.General, err, "Failed to create the template in %s.", dir)
	}
	return dir, nil
}

var manifestName = regexp.MustCompile(`(?m)^name:.*$`)

// renameManifest sets `name:` in a copied manifest, keeping its comments.
func renameManifest(dir, name string) error {
	file := filepath.Join(dir, ManifestFile)
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return os.WriteFile(file, manifestName.ReplaceAll(data, []byte("name: "+name)), 0o644)
}

//#region Sources

// Sources lists the configured sources plus local and builtin.
func (s *Service) Sources(ctx context.Context) ([]SourceInfo, error) {
	out := []SourceInfo{}
	describe := func(info SourceInfo, src Source) {
		list, err := src.List(ctx)
		switch {
		case err != nil:
			info.Error = err.Error()
		default:
			info.Templates = len(list)
		}
		if pr, ok := src.(problemReporter); ok && info.Error == "" {
			if p := pr.Problems(); len(p) > 0 {
				info.Error = "skipped invalid templates: " + strings.Join(p, "; ")
			}
		}
		out = append(out, info)
	}
	describe(SourceInfo{Name: SourceLocal, Kind: KindLocal, Path: s.paths.TemplatesDir}, NewDirSource(SourceLocal, KindLocal, s.paths.TemplatesDir))
	for _, cs := range s.cfg.Templates.Sources {
		info := SourceInfo{Name: cs.Name, Kind: cs.Type, URL: cs.URL, Ref: cs.Ref}
		src := s.configSource(cs)
		switch cs.Type {
		case KindGit:
			info.Path = s.cloneDir(cs.Name)
			_, statErr := os.Stat(filepath.Join(info.Path, ".git"))
			info.Cloned = statErr == nil
		case KindDir:
			info.Path = cs.Path
		}
		if src == nil {
			info.Error = fmt.Sprintf("unknown source type %q (use git or dir)", cs.Type)
			out = append(out, info)
			continue
		}
		describe(info, src)
		if last := &out[len(out)-1]; last.Error == "" {
			switch {
			case cs.Type == KindGit && !last.Cloned:
				last.Error = "not cloned yet (run `webman template source update`)"
			case last.Templates == 0:
				last.Error = "no templates found (empty repository?)"
			}
		}
	}
	describe(SourceInfo{Name: SourceBuiltin, Kind: KindBuiltin}, NewEmbedSource(s.builtin))
	return out, nil
}

// AddSource adds a git (url) or dir (path) source at the end of the list, saves config and clones git sources.
func (s *Service) AddSource(ctx context.Context, src config.TemplateSource, sink progress.Sink) error {
	sink = progress.Or(sink)
	switch {
	case !NamePattern.MatchString(src.Name):
		return apperr.BadArg("Invalid source name: %q.", src.Name).WithHint("Use lowercase letters, digits and dashes.")
	case src.Name == SourceLocal || src.Name == SourceBuiltin:
		return apperr.BadArg("The source name %q is reserved.", src.Name)
	}
	for _, existing := range s.cfg.Templates.Sources {
		if existing.Name == src.Name {
			return apperr.BadArg("A template source named %s already exists.", src.Name).WithHint("Remove it first with `webman template source remove %s`.", src.Name)
		}
	}
	switch src.Type {
	case KindGit:
		if src.URL == "" {
			return apperr.BadArg("A git source needs a URL.").WithHint("Use `webman template source add <NAME> <URL>`.")
		}
		sink.Step(fmt.Sprintf("Cloning %s...", src.URL))
		if err := NewGitSource(src.Name, src.URL, src.Ref, s.cloneDir(src.Name)).Update(ctx); err != nil {
			return err
		}
	case KindDir:
		abs, err := filepath.Abs(src.Path)
		if err != nil {
			return apperr.Wrap(apperr.BadArgs, err, "Invalid directory: %s.", src.Path)
		}
		if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
			return apperr.BadArg("Not a directory: %s.", src.Path)
		}
		src.Path = abs
	default:
		return apperr.BadArg("Unknown source type: %q.", src.Type).WithHint("Use git or dir.")
	}
	s.cfg.Templates.Sources = append(s.cfg.Templates.Sources, src)
	if err := s.saveConfig(); err != nil {
		s.cfg.Templates.Sources = s.cfg.Templates.Sources[:len(s.cfg.Templates.Sources)-1]
		return err
	}
	return nil
}

// RemoveSource removes a source from config and deletes its clone.
func (s *Service) RemoveSource(ctx context.Context, name string) error {
	if name == SourceLocal || name == SourceBuiltin {
		return apperr.BadArg("The %s source cannot be removed.", name)
	}
	idx := -1
	for i, cs := range s.cfg.Templates.Sources {
		if cs.Name == name {
			idx = i
		}
	}
	if idx < 0 {
		return apperr.BadArg("Unknown template source: %s.", name).WithHint("List the sources with `webman template source list`.")
	}
	removed := s.cfg.Templates.Sources[idx]
	s.cfg.Templates.Sources = append(append([]config.TemplateSource{}, s.cfg.Templates.Sources[:idx]...), s.cfg.Templates.Sources[idx+1:]...)
	if err := s.saveConfig(); err != nil {
		s.cfg.Templates.Sources = append(s.cfg.Templates.Sources[:idx], append([]config.TemplateSource{removed}, s.cfg.Templates.Sources[idx:]...)...)
		return err
	}
	if removed.Type == KindGit {
		if err := os.RemoveAll(s.cloneDir(name)); err != nil {
			return apperr.Wrap(apperr.General, err, "The source was removed, but its clone %s could not be deleted.", s.cloneDir(name))
		}
	}
	return nil
}

// UpdateSources pulls git sources (names empty = all).
func (s *Service) UpdateSources(ctx context.Context, names []string, sink progress.Sink) error {
	sink = progress.Or(sink)
	var targets []config.TemplateSource
	if len(names) == 0 {
		for _, cs := range s.cfg.Templates.Sources {
			if cs.Type == KindGit {
				targets = append(targets, cs)
			}
		}
	}
	for _, name := range names {
		found := false
		for _, cs := range s.cfg.Templates.Sources {
			if cs.Name != name {
				continue
			}
			found = true
			if cs.Type != KindGit {
				return apperr.BadArg("The source %s is a directory, so there is nothing to update.", name)
			}
			targets = append(targets, cs)
		}
		if !found {
			return apperr.BadArg("Unknown template source: %s.", name).WithHint("List the sources with `webman template source list`.")
		}
	}
	var failed []string
	var first error
	for _, cs := range targets {
		sink.Step(fmt.Sprintf("Updating template source %s...", cs.Name))
		if err := s.configSource(cs).Update(ctx); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failed = append(failed, cs.Name)
			if first == nil {
				first = err
			}
			sink.Output(apperr.From(err).Message)
		}
	}
	switch len(failed) {
	case 0:
		return nil
	case 1:
		return first
	}
	return apperr.Failed("Failed to update %d template sources: %s.", len(failed), strings.Join(failed, ", "))
}

// EnsureSources clones git sources that were never cloned (first use of the
// default repository). Failures are returned as warnings, never as errors,
// so an unreachable source cannot break listing or resolving templates.
func (s *Service) EnsureSources(ctx context.Context, sink progress.Sink) []string {
	sink = progress.Or(sink)
	warnings := []string{}
	for _, cs := range s.cfg.Templates.Sources {
		if cs.Type != KindGit {
			continue
		}
		if _, err := os.Stat(filepath.Join(s.cloneDir(cs.Name), ".git")); err == nil {
			continue
		}
		sink.Step(fmt.Sprintf("Cloning template source %s...", cs.Name))
		cloneCtx, cancel := context.WithTimeout(ctx, cloneTimeout)
		err := s.configSource(cs).Update(cloneCtx)
		cancel()
		if err != nil {
			msg := fmt.Sprintf("Template source %s is unreachable: %s", cs.Name, apperr.From(err).Message)
			if d := apperr.From(err).Detail; d != "" {
				msg += " (" + strings.ReplaceAll(d, "\n", "; ") + ")"
			}
			warnings = append(warnings, msg)
		}
	}
	return warnings
}

//#endregion
