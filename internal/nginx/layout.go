package nginx

import (
	"context"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/priv"
)

// Layout is the strategy for where vhost files live and how they are
// enabled/disabled. Extension point: a new layout implements Layout and is
// added to Layouts under its config.Nginx.Layout name.
type Layout interface {
	// Name is the config.Nginx.Layout value, e.g. "sites".
	Name() string
	// Files lists vhost files with their enabled state, sorted by site name.
	Files(ctx context.Context, exec priv.Executor) ([]SiteFile, error)
	// Path returns where a site's config file lives when it is disabled and when it is enabled
	// (the same path for the sites layout; .conf vs .conf.disabled for confd).
	Path(name string) (disabled, enabled string)
	// Create adds ops that write a new site file to tx, enabled or not.
	Create(tx *priv.Transaction, name string, content []byte, enable bool)
	// Enable adds ops that enable an existing site to tx.
	Enable(tx *priv.Transaction, f SiteFile)
	// Disable adds ops that disable a site to tx.
	Disable(tx *priv.Transaction, f SiteFile)
	// Remove adds ops that delete a site (file and enable link) to tx.
	Remove(tx *priv.Transaction, f SiteFile)
}

// SiteFile is a vhost file found by a Layout.
type SiteFile struct {
	Name        string `json:"name"`         // site name (Naming pattern stripped)
	Path        string `json:"path"`         // current file path
	EnabledPath string `json:"enabled_path"` // symlink path (sites layout), "" otherwise
	Enabled     bool   `json:"enabled"`
}

// LayoutFactory builds a Layout from config.
type LayoutFactory func(cfg *config.Config) Layout

// Layouts is the registry of layout strategies by name.
var Layouts = map[string]LayoutFactory{
	config.LayoutSites:  func(cfg *config.Config) Layout { return &SitesLayout{cfg: cfg} },
	config.LayoutConfD:  func(cfg *config.Config) Layout { return &DirLayout{cfg: cfg, name: config.LayoutConfD} },
	config.LayoutCustom: func(cfg *config.Config) Layout { return &DirLayout{cfg: cfg, name: config.LayoutCustom} },
}

// NewLayout returns the Layout for cfg.Nginx.Layout.
func NewLayout(cfg *config.Config) (Layout, error) {
	f, ok := Layouts[cfg.Nginx.Layout]
	if !ok {
		return nil, apperr.BadArg("Unknown nginx layout: %q.", cfg.Nginx.Layout).
			WithHint("Set it to sites, confd or custom with `webman config set nginx.layout <layout>`.")
	}
	return f(cfg), nil
}

// SitesLayout: files in AvailableDir, enabled by a symlink in EnabledDir.
type SitesLayout struct {
	cfg *config.Config
}

// Name implements Layout.
func (l *SitesLayout) Name() string { return config.LayoutSites }

// Files implements Layout.
func (l *SitesLayout) Files(ctx context.Context, exec priv.Executor) ([]SiteFile, error) {
	// TODO(builder)
	panic("not implemented")
}

// Path implements Layout.
func (l *SitesLayout) Path(name string) (disabled, enabled string) {
	// TODO(builder)
	panic("not implemented")
}

// Create implements Layout.
func (l *SitesLayout) Create(tx *priv.Transaction, name string, content []byte, enable bool) {
	// TODO(builder)
	panic("not implemented")
}

// Enable implements Layout.
func (l *SitesLayout) Enable(tx *priv.Transaction, f SiteFile) {
	// TODO(builder)
	panic("not implemented")
}

// Disable implements Layout.
func (l *SitesLayout) Disable(tx *priv.Transaction, f SiteFile) {
	// TODO(builder)
	panic("not implemented")
}

// Remove implements Layout.
func (l *SitesLayout) Remove(tx *priv.Transaction, f SiteFile) {
	// TODO(builder)
	panic("not implemented")
}

// DirLayout: files in SitesDir; disabled files get a `.disabled` suffix
// (`a.conf` ↔ `a.conf.disabled`). Used by confd and custom.
type DirLayout struct {
	cfg  *config.Config
	name string
}

// Name implements Layout.
func (l *DirLayout) Name() string { return l.name }

// Files implements Layout.
func (l *DirLayout) Files(ctx context.Context, exec priv.Executor) ([]SiteFile, error) {
	// TODO(builder)
	panic("not implemented")
}

// Path implements Layout.
func (l *DirLayout) Path(name string) (disabled, enabled string) {
	// TODO(builder)
	panic("not implemented")
}

// Create implements Layout.
func (l *DirLayout) Create(tx *priv.Transaction, name string, content []byte, enable bool) {
	// TODO(builder)
	panic("not implemented")
}

// Enable implements Layout.
func (l *DirLayout) Enable(tx *priv.Transaction, f SiteFile) {
	// TODO(builder)
	panic("not implemented")
}

// Disable implements Layout.
func (l *DirLayout) Disable(tx *priv.Transaction, f SiteFile) {
	// TODO(builder)
	panic("not implemented")
}

// Remove implements Layout.
func (l *DirLayout) Remove(tx *priv.Transaction, f SiteFile) {
	// TODO(builder)
	panic("not implemented")
}
