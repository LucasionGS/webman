package analyze

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/nginx"
	"github.com/LucasionGS/webman/internal/nginx/parser"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/system"
	"github.com/LucasionGS/webman/internal/webserver"
)

// block is one server block with the directives the detectors look at.
type block struct {
	ref      ServerRef
	dir      *parser.Directive
	root     *parser.Directive
	access   *parser.Directive
	errorLog *parser.Directive
}

// detectNginx fills r.Nginx and returns the parsed config tree (nil when nginx
// is missing or the config cannot be read), the main config path and the `nginx -V` info (nil when unavailable).
func (a *Analyzer) detectNginx(rd *reader, r *Result) (*parser.Tree, string, *nginx.BuildInfo) {
	n := &r.Nginx
	n.Modules = []string{}
	defaultConf := a.cfg.Nginx.MainConf
	n.Binary = fallback("nginx", "nginx was not found in PATH")
	n.Version = fallback("", "nginx is not installed")
	n.Prefix = fallback("", "nginx is not installed")
	n.ConfPath = fallback(defaultConf, "nginx is not installed")
	n.AccessLog = fallback("/var/log/nginx/access.log", "nginx is not installed")
	n.ErrorLog = fallback("/var/log/nginx/error.log", "nginx is not installed")
	n.Service = fallback(orDefault(a.cfg.Nginx.Service, "nginx"), "no systemd unit found")

	bin := a.cfg.Nginx.Binary
	if bin == "" {
		bin = "nginx"
	}
	path, ok := system.Which(bin)
	if !ok {
		n.InstallHint = a.os.InstallHint("nginx")
		r.Suggestions = append(r.Suggestions, Suggestion{ID: SuggestInstall, Message: "nginx is not installed. Install it with: " + n.InstallHint})
		return nil, defaultConf, nil
	}
	n.Installed = true
	n.Binary = found(path, Evidence{Source: "PATH", Detail: path})

	info, err := nginx.ReadBuildInfo(rd.ctx, path)
	if err != nil {
		r.Warnings = append(r.Warnings, fmt.Sprintf("Could not run `%s -V`: %s", path, err.Error()))
	} else {
		fromV := func(flag, value string) []Evidence {
			return []Evidence{{Source: "nginx -V", Detail: "--" + flag + "=" + value}}
		}
		n.Version = found(info.Version, Evidence{Source: "nginx -V", Detail: "nginx version: nginx/" + info.Version})
		if info.Prefix != "" {
			n.Prefix = found(info.Prefix, fromV("prefix", info.Prefix)...)
		}
		if info.ConfPath != "" {
			n.ConfPath = found(info.ConfPath, fromV("conf-path", info.ConfPath)...)
		}
		if info.AccessLog != "" {
			n.AccessLog = found(info.AccessLog, fromV("http-log-path", info.AccessLog)...)
		}
		if info.ErrorLog != "" {
			n.ErrorLog = found(info.ErrorLog, fromV("error-log-path", info.ErrorLog)...)
		}
		n.Modules = append(n.Modules, info.Modules...)
	}

	mainConf := n.ConfPath.Value
	confDir := filepath.Dir(mainConf)
	tree, err := parser.ParseTree(mainConf, confDir, parser.OSLoader{})
	if needsDump(tree, err) {
		if dump := a.readDump(rd, r); dump != nil {
			tree = dump
			n.UsedDump = true
		} else if err != nil {
			tree = nil
		}
	}
	if tree == nil {
		r.Warnings = append(r.Warnings, fmt.Sprintf("Could not read %s, so the vhost layout was not detected.", mainConf))
		return nil, mainConf, info
	}
	for _, e := range tree.Errors {
		r.Warnings = append(r.Warnings, e.Error())
	}
	return tree, mainConf, info
}

// needsDump reports whether the config could not be read as the current user.
func needsDump(tree *parser.Tree, err error) bool {
	if err != nil || tree == nil {
		return true
	}
	for _, e := range tree.Errors {
		if errors.Is(e, fs.ErrPermission) || strings.Contains(e.Error(), "permission denied") {
			return true
		}
	}
	return false
}

// readDump runs `nginx -T` through priv. Failures become warnings.
func (a *Analyzer) readDump(rd *reader, r *Result) *parser.Tree {
	if !rd.sudo {
		r.Warnings = append(r.Warnings, "Some nginx config files are not readable by this user and sudo is disabled, so the analysis may be incomplete.")
		return nil
	}
	out, err := a.exec.Run(rd.ctx, priv.Command{Name: "nginx", Args: []string{"-T"}}, nil)
	if err != nil {
		reason := err.Error()
		if ae := apperr.As(err); ae != nil && ae.Code == apperr.NeedsSudo {
			reason = "sudo needs a password and no terminal is available"
		}
		r.Warnings = append(r.Warnings, "Could not run `nginx -T` with sudo: "+reason+".")
		return nil
	}
	if out.ExitCode != 0 {
		r.Warnings = append(r.Warnings, "`nginx -T` failed: "+strings.TrimSpace(firstLine(out.Output)))
		return nil
	}
	tree, err := parser.ParseDump([]byte(nginx.StripNginxMessages(out.Output)))
	if err != nil {
		r.Warnings = append(r.Warnings, "Could not parse `nginx -T` output: "+err.Error())
		return nil
	}
	return tree
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// collectBlocks lists every server block of the tree.
func collectBlocks(tree *parser.Tree) []block {
	if tree == nil {
		return nil
	}
	var out []block
	for _, d := range tree.ServerBlocks() {
		if d.Block == nil || d.File == nil {
			continue
		}
		b := block{dir: d, ref: ServerRef{File: d.File.Name, Line: d.Line, ServerNames: []string{}, Listen: []string{}}}
		for _, c := range parser.Directives(d.Block.Children) {
			switch c.Name {
			case "server_name":
				b.ref.ServerNames = append(b.ref.ServerNames, c.Values()...)
			case "listen":
				b.ref.Listen = append(b.ref.Listen, strings.Join(c.Values(), " "))
			}
		}
		if c := d.Child("root"); c != nil {
			b.root = c
		} else if all := d.Find("root"); len(all) > 0 {
			b.root = all[0]
		}
		for _, c := range d.Find("access_log") {
			if c.Arg(0) != "off" {
				b.access = c
				break
			}
		}
		if all := d.Find("error_log"); len(all) > 0 {
			b.errorLog = all[0]
		}
		if b.root != nil {
			b.ref.Root = b.root.Arg(0)
		}
		if b.access != nil {
			b.ref.AccessLog = b.access.Arg(0)
		}
		if b.errorLog != nil {
			b.ref.ErrorLog = b.errorLog.Arg(0)
		}
		out = append(out, b)
	}
	return out
}

// domainsOf returns the plain domains of a block's server_name values.
func domainsOf(b block) []string {
	site := webserver.Site{ServerNames: b.ref.ServerNames}
	return site.Domains()
}
