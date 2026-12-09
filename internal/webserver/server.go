// Package webserver is the server-neutral contract for vhost management. Only
// nginx implements Server today; another server (Caddy, Apache) is added by
// implementing Server in its own package and selecting it in app.New.
//
// Site lives here (not in nginx) so logs, certs, templates, cli and tui can
// use it without importing nginx. webserver imports only priv and apperr.
package webserver

import (
	"context"
	"strings"
	"time"

	"github.com/LucasionGS/webman/internal/priv"
)

// Site is one vhost as seen by webman.
type Site struct {
	// Name identifies the site: the file name with the naming pattern removed,
	// normally the primary domain, e.g. "example.com".
	Name        string `json:"name"`
	File        string `json:"file"`                   // config file path
	EnabledPath string `json:"enabled_path,omitempty"` // enable symlink (sites layout); "" otherwise
	Enabled     bool   `json:"enabled"`

	ServerNames []string `json:"server_names"` // all server_name values of all server blocks
	Listen      []string `json:"listen"`       // raw listen values, e.g. "443 ssl", "[::]:80"
	Root        string   `json:"root"`         // first `root`; "" for pure proxies

	// TLS
	SSL               bool   `json:"ssl"`
	SSLCertificate    string `json:"ssl_certificate,omitempty"`
	SSLCertificateKey string `json:"ssl_certificate_key,omitempty"`

	// Logs
	AccessLogs []LogRef `json:"access_logs"` // empty = inherits the http-level log
	ErrorLogs  []LogRef `json:"error_logs"`

	ProxyPass []string `json:"proxy_pass,omitempty"` // upstream targets
	PHP       bool     `json:"php"`                  // uses fastcgi_pass

	// Template is read from the marker comment webman writes on line 1 of
	// sites it creates: `# webman: template=<source/name>`. "" = unknown.
	Template string `json:"template,omitempty"`

	// Warning is a problem with the site's files that needs fixing by hand, e.g.
	// both `a.conf` and `a.conf.disabled` exist. "" = none.
	Warning string `json:"warning,omitempty"`
}

// LogRef is one access_log / error_log directive.
type LogRef struct {
	Path   string `json:"path"`             // "off" is never stored; such directives are skipped
	Format string `json:"format,omitempty"` // log_format name for access logs; "" = combined. For error logs: the level.
}

// MarkerPrefix starts the first-line marker comment on sites webman creates.
const MarkerPrefix = "# webman: "

// Domains returns ServerNames without wildcards, regexes and "_".
func (s *Site) Domains() []string {
	var out []string
	seen := map[string]bool{}
	for _, name := range s.ServerNames {
		if name == "" || name == "_" || strings.ContainsAny(name, "*~$") || strings.HasPrefix(name, ".") || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// CreateRequest creates a vhost from already-rendered content.
type CreateRequest struct {
	Name    string `json:"name"`    // site name / primary domain
	Content []byte `json:"content"` // full config file content (rendered template)
	Enable  bool   `json:"enable"`
	// Extra ops (web root mkdir, log dir mkdir...) applied in the same transaction.
	Extra []priv.Op `json:"extra,omitempty"`
}

// RemoveOptions tune RemoveSite.
type RemoveOptions struct {
	KeepLogs bool `json:"keep_logs"` // keep the site's log files (default removes the site's own log dir/files)
}

// Action is a service control action.
type Action string

const (
	ActionReload  Action = "reload"
	ActionRestart Action = "restart"
	ActionStart   Action = "start"
	ActionStop    Action = "stop"
)

// TestResult is the outcome of a config test (`nginx -t`).
type TestResult struct {
	OK     bool   `json:"ok"`
	Output string `json:"output"`
}

// Status is the server's runtime state.
type Status struct {
	Server    string    `json:"server"` // Server.Name()
	Installed bool      `json:"installed"`
	Binary    string    `json:"binary"`
	Version   string    `json:"version"`
	Unit      string    `json:"unit"`
	Running   bool      `json:"running"`
	Enabled   bool      `json:"enabled"` // unit enabled at boot
	PID       int       `json:"pid"`
	Since     time.Time `json:"since"`
	// Counts
	SiteCount    int `json:"site_count"`
	EnabledSites int `json:"enabled_sites"`
}

// Server manages one web server's vhosts and process.
//
// Errors: an unknown site is apperr.BadArgs ("Site not found: x." with a
// hint to run `webman site list`); a failed config test after a change is
// apperr.Validation (the change was restored); missing binary is apperr.MissingDep.
type Server interface {
	// Name is the server identifier, e.g. "nginx".
	Name() string

	// Sites returns all vhosts, enabled and disabled, sorted by name.
	Sites(ctx context.Context) ([]Site, error)
	// Site finds a site by name or by any of its server_names.
	Site(ctx context.Context, name string) (*Site, error)
	// ReadSite returns the raw config file of a site.
	ReadSite(ctx context.Context, name string) ([]byte, error)
	// WriteSite replaces a site's config file (validated, reloaded, recorded in history).
	WriteSite(ctx context.Context, name string, content []byte) (*priv.Result, error)
	// CreateSite writes a new vhost (fails with BadArgs if it exists).
	CreateSite(ctx context.Context, req CreateRequest) (*Site, *priv.Result, error)
	// EnableSite enables a site. Enabling an enabled site is a no-op with a nil Result.
	EnableSite(ctx context.Context, name string) (*priv.Result, error)
	// DisableSite disables a site. Disabling a disabled site is a no-op with a nil Result.
	DisableSite(ctx context.Context, name string) (*priv.Result, error)
	// RemoveSite deletes a site's config (and enable link, and its logs unless KeepLogs).
	RemoveSite(ctx context.Context, name string, opts RemoveOptions) (*priv.Result, error)

	// LogFormats returns named access log formats defined in the config (name → format string), including "combined".
	LogFormats(ctx context.Context) (map[string]string, error)
	// DefaultLogs returns the server-wide access/error logs used by sites that don't set their own.
	DefaultLogs(ctx context.Context) (access []LogRef, errors []LogRef, err error)

	// Test runs the config test. A failing config is OK=false, not an error.
	Test(ctx context.Context) (*TestResult, error)
	// Control runs a service action through systemd (or the binary's signals when systemd is absent).
	Control(ctx context.Context, action Action) (*priv.CommandOutput, error)
	// Status reports the runtime state.
	Status(ctx context.Context) (*Status, error)
}
