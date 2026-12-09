// Package app wires every service together. *App is the single internal API
// handed to cli, tui and api: they call its service fields and workflow
// methods and never touch files, sudo or nginx directly.
//
// app may import every domain package. Nothing below app imports it.
package app

import (
	"github.com/LucasionGS/webman/internal/certs"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/db"
	"github.com/LucasionGS/webman/internal/dns"
	"github.com/LucasionGS/webman/internal/history"
	"github.com/LucasionGS/webman/internal/logs"
	"github.com/LucasionGS/webman/internal/nginx"
	"github.com/LucasionGS/webman/internal/nginx/analyze"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/system"
	"github.com/LucasionGS/webman/internal/templates"
	"github.com/LucasionGS/webman/internal/update"
	"github.com/LucasionGS/webman/internal/webserver"
	builtin "github.com/LucasionGS/webman/templates"

	// Providers and engines register themselves in init().
	_ "github.com/LucasionGS/webman/internal/db/mysql"
	_ "github.com/LucasionGS/webman/internal/dns/cloudflare"
)

// Options configure New.
type Options struct {
	// Paths overrides config.ResolvePaths() (tests, --config). Zero value = resolve.
	Paths *config.Paths
	// Interactive is true when a TTY is available and --no-input is not set.
	// It lets sudo prompt for a password; otherwise sudo runs with -n.
	Interactive bool
}

// App holds the loaded config and every service.
type App struct {
	Paths       config.Paths
	Config      *config.Config
	Credentials *config.Credentials
	OS          system.OSInfo
	Interactive bool

	Priv      priv.Executor
	History   *history.Service
	Web       webserver.Server // the active web server (nginx)
	Nginx     *nginx.Nginx     // nginx-specific extras (layout setup, tree); nil if another server is active
	Analyzer  *analyze.Analyzer
	Logs      *logs.Service
	Certs     *certs.Service
	DNS       *dns.Service
	DB        *db.Service
	Templates *templates.Service
	Update    *update.Service
}

// New loads config and credentials and builds every service. Building is
// cheap and does no I/O beyond reading the two YAML files; services connect
// or shell out lazily.
func New(opts Options) (*App, error) {
	paths := config.ResolvePaths()
	if opts.Paths != nil {
		paths = *opts.Paths
	}
	cfg, err := config.Load(paths)
	if err != nil {
		return nil, err
	}
	creds, err := config.LoadCredentials(paths)
	if err != nil {
		return nil, err
	}

	a := &App{
		Paths:       paths,
		Config:      cfg,
		Credentials: creds,
		OS:          system.DetectOS(),
		Interactive: opts.Interactive,
	}

	a.Priv = priv.New(priv.Options{
		Interactive: opts.Interactive,
		OS:          a.OS,
		// Configured dirs for the root side; it only accepts them inside its own allow list (priv.DefaultRoots + the user's home)
		Roots:       priv.RootsFromPatterns(cfg.Nginx.ConfDir, cfg.Nginx.AvailableDir, cfg.Nginx.EnabledDir, cfg.Nginx.SitesDir, cfg.Web.Root),
		LogPatterns: []string{cfg.Logs.AccessPattern, cfg.Logs.ErrorPattern},
	})
	a.History = history.NewService(a.Priv)

	ngx, err := nginx.New(cfg, a.Priv)
	if err != nil {
		return nil, err
	}
	a.Nginx = ngx
	a.Web = ngx

	a.Analyzer = analyze.New(cfg, a.Priv, a.OS)
	a.Logs = logs.NewService(a.Web, a.Priv)
	a.Certs = certs.NewService(cfg, a.Priv, a.Web, a.OS)
	a.DNS = dns.NewService(cfg, creds)
	a.DB = db.NewService(cfg, creds, paths, a.SaveCredentials)
	a.Templates = templates.NewService(cfg, paths, a.Priv, a.OS, builtin.FS, a.SaveConfig)
	a.Update = update.NewService(a.Priv)
	return a, nil
}

// IsConfigured reports whether config.yaml exists (`webman init` has run).
func (a *App) IsConfigured() bool {
	return config.Exists(a.Paths)
}

// SaveConfig writes config.yaml.
func (a *App) SaveConfig() error {
	return config.Save(a.Paths, a.Config)
}

// SaveCredentials writes credentials.yaml (0600).
func (a *App) SaveCredentials() error {
	return config.SaveCredentials(a.Paths, a.Credentials)
}

// Close releases open resources (database connections).
func (a *App) Close() error {
	return a.DB.Close()
}
