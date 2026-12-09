// Package config holds webman's persisted settings (config.yaml) and secrets
// (credentials.yaml), their defaults and where they live on disk. It imports
// only buildinfo and apperr, so every other package may import it.
//
// Empty strings / zero values in a loaded Config mean "unset": Defaults()
// fills them, and services treat any value still empty as "not configured".
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/buildinfo"
	"go.yaml.in/yaml/v3"
)

// SchemaVersion is the current config.yaml schema version. Bump it when a
// field changes meaning and add a migration in Load.
const SchemaVersion = 1

// Layout names for NginxConfig.Layout.
const (
	LayoutSites  = "sites"  // sites-available + sites-enabled symlinks
	LayoutConfD  = "confd"  // conf.d/*.conf, disabled = *.conf.disabled
	LayoutCustom = "custom" // any include dir, disabled = <file>.disabled
)

// Config is the content of config.yaml.
type Config struct {
	// Version is the schema version (SchemaVersion). 0 means the file has never been written by init.
	Version int `yaml:"version" json:"version"`

	Nginx     NginxConfig     `yaml:"nginx" json:"nginx"`
	Web       WebConfig       `yaml:"web" json:"web"`
	Logs      LogsConfig      `yaml:"logs" json:"logs"`
	PHP       PHPConfig       `yaml:"php" json:"php"`
	Certbot   CertbotConfig   `yaml:"certbot" json:"certbot"`
	DNS       DNSConfig       `yaml:"dns" json:"dns"`
	DB        DBConfig        `yaml:"db" json:"db"`
	Templates TemplatesConfig `yaml:"templates" json:"templates"`
	History   HistoryConfig   `yaml:"history" json:"history"`

	// Editor used by `config edit`, `site edit` and the TUI. "" = $VISUAL → $EDITOR → vim → nano → vi.
	Editor string `yaml:"editor" json:"editor"`
}

// NginxConfig describes where the nginx config lives and how vhosts are laid out.
type NginxConfig struct {
	Binary   string `yaml:"binary" json:"binary"`       // "" = look up `nginx` in PATH
	ConfDir  string `yaml:"conf_dir" json:"conf_dir"`   // e.g. /etc/nginx
	MainConf string `yaml:"main_conf" json:"main_conf"` // e.g. /etc/nginx/nginx.conf

	// Layout is one of LayoutSites, LayoutConfD, LayoutCustom.
	Layout string `yaml:"layout" json:"layout"`
	// AvailableDir holds vhost files for the sites layout, e.g. /etc/nginx/sites-available.
	AvailableDir string `yaml:"available_dir" json:"available_dir"`
	// EnabledDir holds the enable symlinks for the sites layout, e.g. /etc/nginx/sites-enabled.
	EnabledDir string `yaml:"enabled_dir" json:"enabled_dir"`
	// SitesDir holds vhost files for the confd/custom layouts, e.g. /etc/nginx/conf.d.
	SitesDir string `yaml:"sites_dir" json:"sites_dir"`
	// Naming is the vhost file name pattern; `{domain}` is replaced, e.g. "{domain}.conf" or "{domain}".
	Naming string `yaml:"naming" json:"naming"`

	Service string `yaml:"service" json:"service"` // systemd unit, e.g. nginx
}

// WebConfig holds web root and ownership settings for new sites.
type WebConfig struct {
	// Root is the parent of site web roots; `{domain}` may be used, e.g. /var/www/{domain}. A plain dir means <dir>/{domain}.
	Root  string `yaml:"root" json:"root"`
	User  string `yaml:"user" json:"user"`   // nginx worker user, e.g. www-data / http
	Group string `yaml:"group" json:"group"` // web group, e.g. www-data / http
}

// LogsConfig holds per-site log path patterns; `{domain}` is replaced.
type LogsConfig struct {
	AccessPattern string `yaml:"access_pattern" json:"access_pattern"` // e.g. /var/log/nginx/{domain}.access.log
	ErrorPattern  string `yaml:"error_pattern" json:"error_pattern"`   // e.g. /var/log/nginx/{domain}.error.log
}

// PHPConfig holds PHP-FPM settings used by templates.
type PHPConfig struct {
	DefaultVersion string `yaml:"default_version" json:"default_version"` // "" = latest detected
	// SocketPattern is the FPM socket path; `{version}` is replaced, e.g. /run/php/php{version}-fpm.sock. Arch uses a fixed /run/php-fpm/php-fpm.sock.
	SocketPattern string `yaml:"socket_pattern" json:"socket_pattern"`
}

// CertbotConfig holds certbot defaults.
type CertbotConfig struct {
	Binary string `yaml:"binary" json:"binary"` // "" = look up `certbot` in PATH
	Email  string `yaml:"email" json:"email"`   // passed as -m; "" = ask (or fail without a TTY)
	Method string `yaml:"method" json:"method"` // "nginx" | "webroot"
}

// DNSConfig holds DNS provider defaults. Secrets live in Credentials.DNS.
type DNSConfig struct {
	Provider string `yaml:"provider" json:"provider"`   // registered dns provider name, e.g. "cloudflare"; "" = DNS disabled
	Proxied  bool   `yaml:"proxied" json:"proxied"`     // default proxied flag for new records (ignored when the provider can't proxy)
	TTL      int    `yaml:"ttl" json:"ttl"`             // 1 = automatic
	TargetIP string `yaml:"target_ip" json:"target_ip"` // "" = detect the public IPv4

	// Providers holds non-secret, provider-specific options keyed by provider
	// name, e.g. `providers: { cloudflare: { account_id: "..." } }`. Each
	// provider documents and decodes its own keys.
	Providers map[string]ProviderOptions `yaml:"providers,omitempty" json:"providers,omitempty"`
}

// ProviderOptions is a provider's own option block (config or credentials).
// Keys are provider-defined snake_case names.
type ProviderOptions map[string]string

// DBConfig holds engine-neutral database client defaults. Profiles (with
// their engine and engine options) live in Credentials.
type DBConfig struct {
	DefaultProfile string `yaml:"default_profile" json:"default_profile"` // "" = the first profile
	HistoryLimit   int    `yaml:"history_limit" json:"history_limit"`     // SQL history entries kept
	PageSize       int    `yaml:"page_size" json:"page_size"`             // default row page size
	// ProvisionProfile is the profile used by `site create --init` DB provisioning. "" = DefaultProfile.
	ProvisionProfile string `yaml:"provision_profile" json:"provision_profile"`
}

// TemplatesConfig holds template settings.
type TemplatesConfig struct {
	// Sources is the ordered list of extra template sources. Resolution order: local dir > Sources (in order) > built-in.
	Sources []TemplateSource `yaml:"sources" json:"sources"`
	Default string           `yaml:"default" json:"default"` // template used by `site create` without -t, e.g. "static"
}

// TemplateSource is one entry in TemplatesConfig.Sources.
type TemplateSource struct {
	Name string `yaml:"name" json:"name"`                     // unique, [a-z0-9-]+; used as the `source/` prefix
	Type string `yaml:"type" json:"type"`                     // "git" | "dir"
	URL  string `yaml:"url,omitempty" json:"url,omitempty"`   // git clone URL (type git)
	Ref  string `yaml:"ref,omitempty" json:"ref,omitempty"`   // branch or tag; "" = remote default branch
	Path string `yaml:"path,omitempty" json:"path,omitempty"` // directory (type dir); git sources use Paths.SourcesDir/<name>
}

// HistoryConfig holds snapshot settings.
type HistoryConfig struct {
	Dir  string `yaml:"dir" json:"dir"`   // root-owned, e.g. /var/lib/webman/history
	Keep int    `yaml:"keep" json:"keep"` // entries kept; older ones are pruned after each transaction
}

// Defaults returns a Config with every default filled in. Detected values
// from `webman init` overwrite these.
func Defaults() *Config {
	return &Config{
		Version: SchemaVersion,
		Nginx: NginxConfig{
			ConfDir:      "/etc/nginx",
			MainConf:     "/etc/nginx/nginx.conf",
			Layout:       LayoutSites,
			AvailableDir: "/etc/nginx/sites-available",
			EnabledDir:   "/etc/nginx/sites-enabled",
			Naming:       "{domain}",
			Service:      "nginx",
		},
		Web: WebConfig{
			Root: "/var/www/{domain}",
		},
		Logs: LogsConfig{
			AccessPattern: "/var/log/nginx/{domain}.access.log",
			ErrorPattern:  "/var/log/nginx/{domain}.error.log",
		},
		PHP: PHPConfig{
			SocketPattern: "/run/php/php{version}-fpm.sock",
		},
		Certbot: CertbotConfig{
			Method: "nginx",
		},
		DNS: DNSConfig{
			TTL: 1,
		},
		DB: DBConfig{
			HistoryLimit: 500,
			PageSize:     50,
		},
		Templates: TemplatesConfig{
			Sources: []TemplateSource{
				{Name: "default", Type: "git", URL: buildinfo.DefaultTemplateRepo},
			},
			Default: "static",
		},
		History: HistoryConfig{
			Dir:  "/var/lib/webman/history",
			Keep: 50,
		},
	}
}

// Exists reports whether config.yaml exists at p.
func Exists(p Paths) bool {
	_, err := os.Stat(p.ConfigFile)
	return err == nil
}

// Load reads config.yaml from p and fills unset fields from Defaults(). A
// missing file is not an error: it returns Defaults() with Version 0 so
// callers can tell webman is not initialised yet.
func Load(p Paths) (*Config, error) {
	cfg := Defaults()
	data, err := os.ReadFile(p.ConfigFile)
	if errors.Is(err, fs.ErrNotExist) {
		cfg.Version = 0
		return cfg, nil
	}
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to read %s.", p.ConfigFile)
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to parse %s.", p.ConfigFile).
			WithHint("Fix the YAML syntax with `webman config edit`, or delete the file and run `webman init` again.")
	}
	return cfg, nil
}

// Save writes cfg to p.ConfigFile (mode 0644), creating p.Dir if needed.
func Save(p Paths, cfg *Config) error {
	if cfg.Version == 0 {
		cfg.Version = SchemaVersion
	}
	return writeYAML(p.Dir, p.ConfigFile, cfg, 0o644)
}

func writeYAML(dir, file string, v any, mode os.FileMode) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return apperr.Wrap(apperr.General, err, "Failed to create %s.", dir)
	}
	data, err := yaml.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode %s: %w", file, err)
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return apperr.Wrap(apperr.General, err, "Failed to write %s.", file)
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, file); err != nil {
		return apperr.Wrap(apperr.General, err, "Failed to write %s.", file)
	}
	return nil
}

// SiteFileName applies Nginx.Naming to a domain, e.g. "example.com.conf".
func (c *Config) SiteFileName(domain string) string {
	return expand(c.Nginx.Naming, "{domain}", domain)
}

// SiteRoot returns the web root for a domain from Web.Root.
func (c *Config) SiteRoot(domain string) string {
	return expandDir(c.Web.Root, domain)
}

// AccessLog returns the access log path for a domain from Logs.AccessPattern.
func (c *Config) AccessLog(domain string) string {
	return expand(c.Logs.AccessPattern, "{domain}", domain)
}

// ErrorLog returns the error log path for a domain from Logs.ErrorPattern.
func (c *Config) ErrorLog(domain string) string {
	return expand(c.Logs.ErrorPattern, "{domain}", domain)
}

// PHPSocket returns the FPM socket path for a PHP version ("" = PHP.DefaultVersion).
func (c *Config) PHPSocket(version string) string {
	if version == "" {
		version = c.PHP.DefaultVersion
	}
	return expand(c.PHP.SocketPattern, "{version}", version)
}

func expandDir(pattern, domain string) string {
	if pattern == "" {
		return ""
	}
	if !containsPlaceholder(pattern, "{domain}") {
		return filepath.Join(pattern, domain)
	}
	return expand(pattern, "{domain}", domain)
}
