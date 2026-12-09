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
	"path/filepath"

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
	r := &Result{
		OS:          a.os,
		Servers:     []ServerRef{},
		Suggestions: []Suggestion{},
		Warnings:    []string{},
	}
	rd := &reader{ctx: ctx, exec: a.exec, sudo: opts.UseSudo}

	tree, mainConf, info := a.detectNginx(rd, r)
	blocks := collectBlocks(tree)
	for _, b := range blocks {
		r.Servers = append(r.Servers, b.ref)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	a.detectService(rd, r)
	a.detectLayout(rd, r, tree, blocks, mainConf)
	a.detectWebRoot(r, blocks, mainConf)
	a.detectLogs(r, blocks)
	a.detectOwnership(r, tree, info)
	a.detectPHP(rd, r, tree)
	a.detectCertbot(rd, r)
	a.detectMySQL(rd, r)
	return r, nil
}

// Apply writes every value of r into cfg (found or default). Callers apply user overrides afterwards.
func (r *Result) Apply(cfg *config.Config) {
	if r.Nginx.Binary.Found {
		// Only pin the binary when PATH alone would not find the same one.
		if p, ok := system.Which("nginx"); !ok || p != r.Nginx.Binary.Value {
			cfg.Nginx.Binary = r.Nginx.Binary.Value
		}
	}
	if conf := r.Nginx.ConfPath.Value; conf != "" {
		cfg.Nginx.MainConf = conf
		cfg.Nginx.ConfDir = filepath.Dir(conf)
	}
	setIf(&cfg.Nginx.Service, r.Nginx.Service.Value)

	setIf(&cfg.Nginx.Layout, r.Layout.Layout.Value)
	setIf(&cfg.Nginx.AvailableDir, r.Layout.AvailableDir.Value)
	setIf(&cfg.Nginx.EnabledDir, r.Layout.EnabledDir.Value)
	setIf(&cfg.Nginx.SitesDir, r.Layout.SitesDir.Value)
	setIf(&cfg.Nginx.Naming, r.Layout.Naming.Value)

	setIf(&cfg.Web.Root, r.WebRoot.Value)
	setIf(&cfg.Web.User, r.User.Value)
	setIf(&cfg.Web.Group, r.Group.Value)
	setIf(&cfg.Logs.AccessPattern, r.AccessPattern.Value)
	setIf(&cfg.Logs.ErrorPattern, r.ErrorPattern.Value)

	setIf(&cfg.PHP.SocketPattern, r.PHP.SocketPattern.Value)
	if r.Certbot.Binary.Found {
		if p, ok := system.Which("certbot"); !ok || p != r.Certbot.Binary.Value {
			cfg.Certbot.Binary = r.Certbot.Binary.Value
		}
	}
	if r.Certbot.Email.Found && cfg.Certbot.Email == "" {
		cfg.Certbot.Email = r.Certbot.Email.Value
	}
}

// setIf assigns v to dst unless v is empty.
func setIf(dst *string, v string) {
	if v != "" {
		*dst = v
	}
}
