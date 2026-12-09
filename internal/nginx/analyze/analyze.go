// Package analyze is the read-only first-run detection behind `webman
// analyze` and `webman init`. Every detected value carries the evidence it was
// derived from so the wizard and `--json` can show why.
//
// analyze imports nginx/parser, priv, system and config. It never writes;
// applying a Result to a Config is Result.Apply, and creating the sites
// layout is nginx.SetupSitesLayout (called by app.Init).
package analyze

import (
	"context"

	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/system"
)

// Evidence explains where a detected value came from.
type Evidence struct {
	Source string `json:"source"`           // file path, command ("nginx -V"), or "default" when nothing was found
	Line   int    `json:"line,omitempty"`   // 1-based line in Source; 0 for commands
	Detail string `json:"detail,omitempty"` // the line or output fragment, or a short explanation ("3 of 4 server blocks")
}

// Value is a detected setting with its evidence. Found=false means Value is the default.
type Value[T any] struct {
	Value    T          `json:"value"`
	Found    bool       `json:"found"`
	Evidence []Evidence `json:"evidence"`
}

// Result is the full analysis.
type Result struct {
	OS system.OSInfo `json:"os"`

	Nginx   NginxInfo   `json:"nginx"`
	Layout  LayoutInfo  `json:"layout"`
	Servers []ServerRef `json:"servers"` // every server block found

	// Paths for new sites
	WebRoot       Value[string] `json:"web_root"`       // config.Web.Root pattern, e.g. /var/www/{domain}
	AccessPattern Value[string] `json:"access_pattern"` // config.Logs.AccessPattern
	ErrorPattern  Value[string] `json:"error_pattern"`  // config.Logs.ErrorPattern

	// Ownership
	User  Value[string] `json:"user"`  // nginx `user` directive
	Group Value[string] `json:"group"` // web group

	PHP     PHPInfo     `json:"php"`
	Certbot CertbotInfo `json:"certbot"`
	MySQL   MySQLInfo   `json:"mysql"`

	// Suggestions are fixes the wizard offers, e.g. creating the sites layout on Arch.
	Suggestions []Suggestion `json:"suggestions"`
	// Warnings are non-fatal problems (unreadable include, nginx -T needed sudo and was skipped...).
	Warnings []string `json:"warnings"`
}

// NginxInfo is what `nginx -V` and the binary lookup report.
type NginxInfo struct {
	Installed   bool          `json:"installed"`
	InstallHint string        `json:"install_hint,omitempty"` // when not installed
	Binary      Value[string] `json:"binary"`
	Version     Value[string] `json:"version"`
	Prefix      Value[string] `json:"prefix"`     // --prefix
	ConfPath    Value[string] `json:"conf_path"`  // --conf-path
	AccessLog   Value[string] `json:"access_log"` // --http-log-path
	ErrorLog    Value[string] `json:"error_log"`  // --error-log-path
	Modules     []string      `json:"modules"`    // --with-*/--add-module names
	Service     Value[string] `json:"service"`    // systemd unit
	UsedDump    bool          `json:"used_dump"`  // parsed from `nginx -T` (true) or by following includes (false)
}

// LayoutInfo describes where vhosts live.
type LayoutInfo struct {
	Layout       Value[string] `json:"layout"`        // config.Layout* name
	AvailableDir Value[string] `json:"available_dir"` // sites layout
	EnabledDir   Value[string] `json:"enabled_dir"`   // sites layout
	SitesDir     Value[string] `json:"sites_dir"`     // confd/custom
	Included     Value[bool]   `json:"included"`      // the enabled/sites dir is included inside http{}
	Naming       Value[string] `json:"naming"`        // "{domain}" or "{domain}.conf"
}

// ServerRef is one server block found in the config.
type ServerRef struct {
	File        string   `json:"file"`
	Line        int      `json:"line"`
	ServerNames []string `json:"server_names"`
	Listen      []string `json:"listen"`
	Root        string   `json:"root,omitempty"`
	AccessLog   string   `json:"access_log,omitempty"`
	ErrorLog    string   `json:"error_log,omitempty"`
}

// PHPInfo lists PHP-FPM sockets.
type PHPInfo struct {
	Sockets       []PHPSocket   `json:"sockets"`
	Latest        Value[string] `json:"latest"`         // highest version found, e.g. "8.3"
	SocketPattern Value[string] `json:"socket_pattern"` // config.PHP.SocketPattern
}

// PHPSocket is one FPM socket.
type PHPSocket struct {
	Path    string `json:"path"`
	Version string `json:"version"` // "" when the socket name has no version (Arch)
}

// CertbotInfo describes certbot.
type CertbotInfo struct {
	Installed   bool          `json:"installed"`
	InstallHint string        `json:"install_hint,omitempty"`
	Binary      Value[string] `json:"binary"`
	Certs       int           `json:"certs"`       // lineages in /etc/letsencrypt/live
	RenewTimer  Value[bool]   `json:"renew_timer"` // certbot.timer / snap.certbot.renew.timer / cron
	Email       Value[string] `json:"email"`       // from /etc/letsencrypt/accounts when readable
}

// MySQLInfo describes MariaDB/MySQL on the host.
type MySQLInfo struct {
	Running  Value[bool]   `json:"running"`
	Socket   Value[string] `json:"socket"`
	Client   Value[string] `json:"client"`    // mariadb / mysql binary
	DumpTool Value[string] `json:"dump_tool"` // mariadb-dump / mysqldump binary
}

// Suggestion is an optional fix the wizard can apply.
type Suggestion struct {
	ID      string `json:"id"`      // stable ID, e.g. SuggestSitesLayout
	Message string `json:"message"` // e.g. "No sites-available/sites-enabled layout. Create it and include it in http{}?"
}

// Suggestion IDs.
const (
	SuggestSitesLayout = "create-sites-layout"
	SuggestInstall     = "install-nginx"
)

// Options tune Run.
type Options struct {
	// UseSudo allows `nginx -T` and reads through priv (may prompt). When
	// false, only files readable by the user are parsed and a warning is added.
	UseSudo bool
}

// Analyzer runs the detection.
type Analyzer struct {
	cfg  *config.Config
	exec priv.Executor
	os   system.OSInfo
}

// New creates an Analyzer. cfg supplies fallbacks (Defaults() before init).
func New(cfg *config.Config, exec priv.Executor, os system.OSInfo) *Analyzer {
	return &Analyzer{cfg: cfg, exec: exec, os: os}
}

// Run performs the full analysis. It never fails because nginx is missing:
// that is reported in Result.Nginx.Installed with an install hint.
func (a *Analyzer) Run(ctx context.Context, opts Options) (*Result, error) {
	// TODO(builder)
	panic("not implemented")
}

// Apply writes every value of r into cfg (found or default). Callers apply user overrides afterwards.
func (r *Result) Apply(cfg *config.Config) {
	// TODO(builder)
	panic("not implemented")
}
