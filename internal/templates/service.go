package templates

import (
	"context"
	"io/fs"

	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/system"
)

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

// List returns templates from all sources in resolution order.
func (s *Service) List(ctx context.Context) ([]Listing, error) {
	// TODO(builder)
	panic("not implemented")
}

// Get resolves "name" (highest-priority source) or "source/name". Unknown is apperr.BadArgs.
func (s *Service) Get(ctx context.Context, ref string) (*Template, error) {
	// TODO(builder)
	panic("not implemented")
}

// Availability checks a template's requires against the host (system.CheckDeps).
func (s *Service) Availability(t *Template) Availability {
	// TODO(builder)
	panic("not implemented")
}

// Validate checks a template directory: manifest fields, deps known in
// system.Deps, the vhost template parses and renders with sample data, and
// the result parses with nginx/parser.
func (s *Service) Validate(ctx context.Context, dir string) ([]Problem, error) {
	// TODO(builder)
	panic("not implemented")
}

// New scaffolds a new local template named name, copied from template ref
// (ref "" = a minimal skeleton). Returns its directory.
func (s *Service) New(ctx context.Context, name, from string) (string, error) {
	// TODO(builder)
	panic("not implemented")
}

//#region Sources

// Sources lists the configured sources plus local and builtin.
func (s *Service) Sources(ctx context.Context) ([]SourceInfo, error) {
	// TODO(builder)
	panic("not implemented")
}

// AddSource adds a git (url) or dir (path) source at the end of the list, saves config and clones git sources.
func (s *Service) AddSource(ctx context.Context, src config.TemplateSource, sink progress.Sink) error {
	// TODO(builder)
	panic("not implemented")
}

// RemoveSource removes a source from config and deletes its clone.
func (s *Service) RemoveSource(ctx context.Context, name string) error {
	// TODO(builder)
	panic("not implemented")
}

// UpdateSources pulls git sources (names empty = all).
func (s *Service) UpdateSources(ctx context.Context, names []string, sink progress.Sink) error {
	// TODO(builder)
	panic("not implemented")
}

//#endregion
