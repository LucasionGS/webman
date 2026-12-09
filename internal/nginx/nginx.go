// Package nginx implements webserver.Server for nginx: vhost CRUD through a
// Layout strategy, config test and service control. Reads of root-owned
// config go through priv.Executor; every change is a priv.Transaction with
// `nginx -t` as validation and a reload as post step.
//
// nginx imports nginx/parser, webserver, priv, system, config and apperr. It
// never imports other domain packages.
package nginx

import (
	"context"

	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/nginx/parser"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/webserver"
)

// Nginx is the nginx webserver.Server.
type Nginx struct {
	cfg    *config.Config
	exec   priv.Executor
	layout Layout
}

var _ webserver.Server = (*Nginx)(nil)

// New creates the nginx server from config. Fails with apperr.BadArgs when
// config.Nginx.Layout is unknown.
func New(cfg *config.Config, exec priv.Executor) (*Nginx, error) {
	layout, err := NewLayout(cfg)
	if err != nil {
		return nil, err
	}
	return &Nginx{cfg: cfg, exec: exec, layout: layout}, nil
}

// Name implements webserver.Server.
func (n *Nginx) Name() string { return "nginx" }

// Layout returns the active layout strategy.
func (n *Nginx) Layout() Layout { return n.layout }

// Binary returns the nginx binary path (config, then PATH incl. sbin dirs).
// Fails with apperr.MissingDep and an install hint.
func (n *Nginx) Binary() (string, error) {
	// TODO(builder)
	panic("not implemented")
}

// Tree parses the full live config: `nginx -T` through priv when possible
// (exact view of what nginx loads), else ParseTree from MainConf via a
// priv-backed parser.Loader.
func (n *Nginx) Tree(ctx context.Context) (*parser.Tree, error) {
	// TODO(builder)
	panic("not implemented")
}

// Loader returns a parser.Loader that reads through the priv executor.
func (n *Nginx) Loader(ctx context.Context) parser.Loader {
	// TODO(builder): adapter over n.exec.ReadFile / n.exec.Glob.
	panic("not implemented")
}

// Validate is the validation command added to every transaction (`nginx -t`).
func (n *Nginx) Validate() priv.Command {
	// TODO(builder): resolved binary name "nginx" (helper resolves the path) + ["-t", "-q"].
	panic("not implemented")
}

// ReloadCommand is the post command added to transactions (`systemctl reload <unit>`, or `nginx -s reload` without systemd).
func (n *Nginx) ReloadCommand() priv.Command {
	// TODO(builder)
	panic("not implemented")
}

// SetupSitesLayout creates sites-available/sites-enabled and adds
// `include <enabled>/*;` inside http{} of the main config (Arch has neither
// by default). Validated like any other change.
func (n *Nginx) SetupSitesLayout(ctx context.Context) (*priv.Result, error) {
	// TODO(builder): mkdirs + parser.Editor.Append(http block, include ...).
	panic("not implemented")
}
