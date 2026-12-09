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
	"sort"
	"strings"
	"sync"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/nginx/parser"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/system"
	"github.com/LucasionGS/webman/internal/webserver"
)

// Nginx is the nginx webserver.Server.
type Nginx struct {
	cfg  *config.Config
	exec priv.Executor

	mu     sync.Mutex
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

// Layout returns the active layout strategy. It follows config.Nginx.Layout,
// so a layout changed by `webman init` takes effect without rebuilding the service.
func (n *Nginx) Layout() Layout {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.layout.Name() != n.cfg.Nginx.Layout {
		if l, err := NewLayout(n.cfg); err == nil {
			n.layout = l
		}
	}
	return n.layout
}

// Binary returns the nginx binary path (config, then PATH incl. sbin dirs).
// Fails with apperr.MissingDep and an install hint.
func (n *Nginx) Binary() (string, error) {
	if b := n.cfg.Nginx.Binary; b != "" {
		if p, ok := system.Which(b); ok {
			return p, nil
		}
		return "", apperr.Missing("nginx", "The configured binary "+b+" was not found. Fix it with `webman config set nginx.binary <path>`.")
	}
	if p, ok := system.Which("nginx"); ok {
		return p, nil
	}
	return "", apperr.Missing("nginx", system.DetectOS().InstallHint("nginx"))
}

// Tree parses the full live config: `nginx -T` through priv when possible
// (exact view of what nginx loads), else ParseTree from MainConf via a
// priv-backed parser.Loader.
func (n *Nginx) Tree(ctx context.Context) (*parser.Tree, error) {
	if _, err := n.Binary(); err == nil {
		out, err := n.exec.Run(ctx, priv.Command{Name: "nginx", Args: []string{"-T"}}, nil)
		if err != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil && out.ExitCode == 0 {
			if tree, err := parser.ParseDump([]byte(StripNginxMessages(out.Output))); err == nil {
				return tree, nil
			}
		}
	}
	tree, err := parser.ParseTree(n.cfg.Nginx.MainConf, n.cfg.Nginx.ConfDir, n.Loader(ctx))
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to read the nginx config %s.", n.cfg.Nginx.MainConf).
			WithHint("Check `nginx.main_conf` with `webman config get nginx.main_conf`.")
	}
	return tree, nil
}

// StripNginxMessages removes the `nginx: ...` status lines that `nginx -T`
// prints on stderr, leaving only the dumped config.
func StripNginxMessages(dump string) string {
	lines := strings.Split(dump, "\n")
	kept := lines[:0]
	for _, line := range lines {
		if strings.HasPrefix(line, "nginx: ") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

// privLoader reads include files through the priv executor.
type privLoader struct {
	ctx  context.Context
	exec priv.Executor
}

// ReadFile implements parser.Loader.
func (l privLoader) ReadFile(path string) ([]byte, error) { return l.exec.ReadFile(l.ctx, path) }

// Glob implements parser.Loader.
func (l privLoader) Glob(pattern string) ([]string, error) {
	paths, err := l.exec.Glob(l.ctx, pattern)
	sort.Strings(paths)
	return paths, err
}

// Loader returns a parser.Loader that reads through the priv executor.
func (n *Nginx) Loader(ctx context.Context) parser.Loader {
	return privLoader{ctx: ctx, exec: n.exec}
}

// Validate is the validation command added to every transaction (`nginx -t`).
func (n *Nginx) Validate() priv.Command {
	return priv.Command{Name: "nginx", Args: []string{"-t", "-q"}}
}

// ReloadCommand is the post command added to transactions (`systemctl reload <unit>`, or `nginx -s reload` without systemd).
func (n *Nginx) ReloadCommand() priv.Command {
	if system.Systemd() {
		return priv.Command{Name: "systemctl", Args: []string{"reload", n.unit()}}
	}
	return priv.Command{Name: "nginx", Args: []string{"-s", "reload"}}
}

// unit returns the systemd unit name of nginx.
func (n *Nginx) unit() string {
	if n.cfg.Nginx.Service != "" {
		return n.cfg.Nginx.Service
	}
	return "nginx"
}

// finish adds the validation and reload steps every change shares and applies tx.
func (n *Nginx) finish(ctx context.Context, tx *priv.Transaction) (*priv.Result, error) {
	cmd := n.Validate()
	tx.ValidateWith(cmd.Name, cmd.Args...)
	post := n.ReloadCommand()
	tx.Then(post.Name, post.Args...)
	return n.exec.Apply(ctx, tx)
}

// SetupSitesLayout creates sites-available/sites-enabled and adds
// `include <enabled>/*;` inside http{} of the main config (Arch has neither
// by default). Validated like any other change.
func (n *Nginx) SetupSitesLayout(ctx context.Context) (*priv.Result, error) {
	avail, enabled := n.cfg.Nginx.AvailableDir, n.cfg.Nginx.EnabledDir
	if avail == "" || enabled == "" {
		return nil, apperr.BadArg("The sites layout needs nginx.available_dir and nginx.enabled_dir.").
			WithHint("Set them with `webman config set nginx.available_dir <dir>`.")
	}
	tx := priv.NewTransaction("nginx.setup-sites", "Create "+avail+" and "+enabled+" and include it in nginx.conf")
	tx.Mkdir(avail, 0o755, "", "").Mkdir(enabled, 0o755, "", "")

	main := n.cfg.Nginx.MainConf
	src, err := n.exec.ReadFile(ctx, main)
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to read %s.", main)
	}
	file, err := parser.Parse(main, src)
	if err != nil {
		return nil, apperr.Invalid(err.Error(), "%s has a syntax error, so webman did not change it.", main)
	}
	http := file.Find("http")
	if len(http) == 0 || http[0].Block == nil {
		return nil, apperr.Failed("No http block found in %s.", main).
			WithHint("Add `include %s/*;` inside your http block by hand.", enabled)
	}
	if !includesDir(file, enabled) {
		out, err := parser.NewEditor(file).Append(http[0].Block, "include "+enabled+"/*;").Bytes()
		if err != nil {
			return nil, apperr.Wrap(apperr.General, err, "Failed to add the include to %s.", main)
		}
		tx.Write(main, out, 0)
	}
	return n.finish(ctx, tx)
}

// includesDir reports whether the file already includes files from dir.
func includesDir(file *parser.File, dir string) bool {
	for _, inc := range file.Find("include") {
		if strings.HasPrefix(inc.Arg(0), strings.TrimRight(dir, "/")+"/") {
			return true
		}
	}
	return false
}
