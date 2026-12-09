package nginx

import (
	"context"
	"path/filepath"
	"sort"
	"strings"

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
	// Conflict is the second file when both `a.conf` and `a.conf.disabled` exist ("" = none). Path is then the live file.
	Conflict string `json:"conflict,omitempty"`
}

// ConflictError is the refusal for enabling or disabling a site whose live and disabled files both exist.
func (f SiteFile) ConflictError() error {
	return apperr.BadArg("Site %s has both %s and %s.", f.Name, filepath.Base(f.Path), filepath.Base(f.Conflict)).
		WithHint("Remove or rename one of them (the .disabled file is ignored by nginx), then try again.")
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

// DisabledSuffix is appended to a site file to disable it in the confd/custom layouts.
const DisabledSuffix = ".disabled"

// SiteNameFromFile strips the naming pattern (e.g. "{domain}.conf") from a
// file name. Names that don't match the pattern are returned unchanged.
func SiteNameFromFile(naming, file string) string {
	prefix, suffix, ok := strings.Cut(naming, "{domain}")
	if !ok {
		return file
	}
	if strings.HasPrefix(file, prefix) && strings.HasSuffix(file, suffix) && len(file) > len(prefix)+len(suffix) {
		return file[len(prefix) : len(file)-len(suffix)]
	}
	return file
}

// isIgnoredFile skips hidden files and editor/backup leftovers.
func isIgnoredFile(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasSuffix(name, "~") || strings.HasSuffix(name, ".bak") ||
		strings.HasSuffix(name, ".orig") || strings.HasSuffix(name, ".swp") || strings.HasSuffix(name, ".dpkg-dist") || strings.HasSuffix(name, ".dpkg-old")
}

// SitesLayout: files in AvailableDir, enabled by a symlink in EnabledDir.
type SitesLayout struct {
	cfg *config.Config
}

// Name implements Layout.
func (l *SitesLayout) Name() string { return config.LayoutSites }

// Files implements Layout.
func (l *SitesLayout) Files(ctx context.Context, exec priv.Executor) ([]SiteFile, error) {
	avail, enabled := l.cfg.Nginx.AvailableDir, l.cfg.Nginx.EnabledDir
	availEntries, err := exec.ReadDir(ctx, avail)
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to list %s.", avail).
			WithHint("Create the layout with `webman init --accept create-sites-layout`, or change `nginx.available_dir`.")
	}
	enabledEntries, err := exec.ReadDir(ctx, enabled)
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to list %s.", enabled).
			WithHint("Create the layout with `webman init --accept create-sites-layout`, or change `nginx.enabled_dir`.")
	}
	enabledByName := map[string]priv.FileInfo{}
	for _, e := range enabledEntries {
		if !isIgnoredFile(e.Name) {
			enabledByName[e.Name] = e
		}
	}
	var out []SiteFile
	seen := map[string]bool{}
	for _, e := range availEntries {
		if e.IsDir || isIgnoredFile(e.Name) {
			continue
		}
		f := SiteFile{Name: SiteNameFromFile(l.cfg.Nginx.Naming, e.Name), Path: filepath.Join(avail, e.Name)}
		if _, ok := enabledByName[e.Name]; ok {
			f.Enabled, f.EnabledPath = true, filepath.Join(enabled, e.Name)
		}
		seen[e.Name] = true
		out = append(out, f)
	}
	// Files that exist only in the enabled dir (copies or links to elsewhere) still count as sites.
	for name, e := range enabledByName {
		if seen[name] || e.IsDir {
			continue
		}
		path := filepath.Join(enabled, name)
		if e.Link != "" {
			path = e.Link
			if !filepath.IsAbs(path) {
				path = filepath.Join(enabled, path)
			}
		}
		out = append(out, SiteFile{Name: SiteNameFromFile(l.cfg.Nginx.Naming, name), Path: path, EnabledPath: filepath.Join(enabled, name), Enabled: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Path implements Layout.
func (l *SitesLayout) Path(name string) (disabled, enabled string) {
	p := filepath.Join(l.cfg.Nginx.AvailableDir, l.cfg.SiteFileName(name))
	return p, p
}

// enabledPathFor returns the symlink path for a site file.
func (l *SitesLayout) enabledPathFor(f SiteFile) string {
	if f.EnabledPath != "" {
		return f.EnabledPath
	}
	return filepath.Join(l.cfg.Nginx.EnabledDir, filepath.Base(f.Path))
}

// Create implements Layout.
func (l *SitesLayout) Create(tx *priv.Transaction, name string, content []byte, enable bool) {
	path, _ := l.Path(name)
	tx.Write(path, content, 0o644)
	if enable {
		tx.Symlink(filepath.Join(l.cfg.Nginx.EnabledDir, filepath.Base(path)), path)
	}
}

// Enable implements Layout.
func (l *SitesLayout) Enable(tx *priv.Transaction, f SiteFile) {
	tx.Symlink(l.enabledPathFor(f), f.Path)
}

// Disable implements Layout.
func (l *SitesLayout) Disable(tx *priv.Transaction, f SiteFile) {
	tx.Remove(l.enabledPathFor(f), false)
}

// Remove implements Layout.
func (l *SitesLayout) Remove(tx *priv.Transaction, f SiteFile) {
	if f.Enabled {
		tx.Remove(l.enabledPathFor(f), false)
	}
	// Only delete the file itself when it lives in the available dir, never a link target elsewhere.
	if f.Path != f.EnabledPath && filepath.Dir(f.Path) == filepath.Clean(l.cfg.Nginx.AvailableDir) {
		tx.Remove(f.Path, false)
	}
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
	dir := l.cfg.Nginx.SitesDir
	entries, err := exec.ReadDir(ctx, dir)
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to list %s.", dir).
			WithHint("Check `nginx.sites_dir` with `webman config get nginx.sites_dir`.")
	}
	var out []SiteFile
	live := map[string]int{} // base file name → index in out of the enabled file
	for _, e := range entries {
		if e.IsDir || isIgnoredFile(e.Name) {
			continue
		}
		base := strings.TrimSuffix(e.Name, DisabledSuffix)
		enabled := base == e.Name
		// nginx only includes *.conf from conf.d, so other files there are not vhosts.
		if l.name == config.LayoutConfD && !strings.HasSuffix(base, ".conf") {
			continue
		}
		out = append(out, SiteFile{Name: SiteNameFromFile(l.cfg.Nginx.Naming, base), Path: filepath.Join(dir, e.Name), Enabled: enabled})
		if enabled {
			live[base] = len(out) - 1
		}
	}
	// A live file and its .disabled twin are one site with a conflict: list it once, as the live file.
	kept := out[:0]
	for _, f := range out {
		if !f.Enabled {
			if i, ok := live[strings.TrimSuffix(filepath.Base(f.Path), DisabledSuffix)]; ok {
				out[i].Conflict = f.Path
				continue
			}
		}
		kept = append(kept, f)
	}
	out = kept
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Path implements Layout.
func (l *DirLayout) Path(name string) (disabled, enabled string) {
	enabled = filepath.Join(l.cfg.Nginx.SitesDir, l.cfg.SiteFileName(name))
	return enabled + DisabledSuffix, enabled
}

// Create implements Layout.
func (l *DirLayout) Create(tx *priv.Transaction, name string, content []byte, enable bool) {
	disabled, enabled := l.Path(name)
	if enable {
		tx.Write(enabled, content, 0o644)
		return
	}
	tx.Write(disabled, content, 0o644)
}

// Enable implements Layout.
func (l *DirLayout) Enable(tx *priv.Transaction, f SiteFile) {
	tx.Rename(f.Path, strings.TrimSuffix(f.Path, DisabledSuffix))
}

// Disable implements Layout.
func (l *DirLayout) Disable(tx *priv.Transaction, f SiteFile) {
	tx.Rename(f.Path, f.Path+DisabledSuffix)
}

// Remove implements Layout.
func (l *DirLayout) Remove(tx *priv.Transaction, f SiteFile) {
	tx.Remove(f.Path, false)
	if f.Conflict != "" {
		tx.Remove(f.Conflict, false)
	}
}
