package nginx

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/nginx/parser"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/webserver"
)

// siteEntry is a vhost file together with its parsed summary.
type siteEntry struct {
	file SiteFile
	site webserver.Site
}

// siteNamePattern limits new site names to what is safe as a file name.
var siteNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// markerPattern matches the marker comment on line 1 of sites webman creates.
var markerPattern = regexp.MustCompile(`^# webman: template=(\S+)`)

// entries lists every vhost file with its parsed summary. A file that fails to
// parse is still listed (without server details) so it can be edited and fixed.
func (n *Nginx) entries(ctx context.Context) ([]siteEntry, error) {
	files, err := n.Layout().Files(ctx, n.exec)
	if err != nil {
		return nil, err
	}
	out := make([]siteEntry, 0, len(files))
	for _, f := range files {
		entry := siteEntry{file: f, site: webserver.Site{Name: f.Name, File: f.Path, EnabledPath: f.EnabledPath, Enabled: f.Enabled}}
		if src, err := n.exec.ReadFile(ctx, f.Path); err == nil {
			if parsed, err := parser.Parse(f.Path, src); err == nil {
				entry.site = SiteFromFile(f, parsed)
			}
		}
		if f.Conflict != "" {
			entry.site.Warning = f.ConflictError().Error()
		}
		out = append(out, entry)
	}
	return out, nil
}

// find resolves a site by name, then by server_name, then case-insensitively.
func (n *Nginx) find(ctx context.Context, name string) (*siteEntry, error) {
	entries, err := n.entries(ctx)
	if err != nil {
		return nil, err
	}
	match := func(pred func(e *siteEntry) bool) *siteEntry {
		for i := range entries {
			if pred(&entries[i]) {
				return &entries[i]
			}
		}
		return nil
	}
	if e := match(func(e *siteEntry) bool { return e.file.Name == name }); e != nil {
		return e, nil
	}
	if e := match(func(e *siteEntry) bool {
		for _, sn := range e.site.ServerNames {
			if sn == name {
				return true
			}
		}
		return false
	}); e != nil {
		return e, nil
	}
	if e := match(func(e *siteEntry) bool { return strings.EqualFold(e.file.Name, name) }); e != nil {
		return e, nil
	}
	return nil, apperr.BadArg("Site not found: %s.", name).WithHint("Run `webman site list` to see the available sites.")
}

// Sites implements webserver.Server.
func (n *Nginx) Sites(ctx context.Context) ([]webserver.Site, error) {
	entries, err := n.entries(ctx)
	if err != nil {
		return nil, err
	}
	sites := make([]webserver.Site, len(entries))
	for i, e := range entries {
		sites[i] = e.site
	}
	return sites, nil
}

// Site implements webserver.Server (match by name, then by server_name).
func (n *Nginx) Site(ctx context.Context, name string) (*webserver.Site, error) {
	e, err := n.find(ctx, name)
	if err != nil {
		return nil, err
	}
	return &e.site, nil
}

// ReadSite implements webserver.Server.
func (n *Nginx) ReadSite(ctx context.Context, name string) ([]byte, error) {
	e, err := n.find(ctx, name)
	if err != nil {
		return nil, err
	}
	data, err := n.exec.ReadFile(ctx, e.file.Path)
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to read %s.", e.file.Path)
	}
	return data, nil
}

// checkSyntax parses content and reports a syntax error as apperr.Validation.
func checkSyntax(name string, content []byte) error {
	if _, err := parser.Parse(name, content); err != nil {
		return apperr.Invalid(err.Error(), "The config for %s has a syntax error, so nothing was changed.", name)
	}
	return nil
}

// WriteSite implements webserver.Server. Parses content first and returns
// apperr.Validation with the syntax error before touching sudo.
func (n *Nginx) WriteSite(ctx context.Context, name string, content []byte) (*priv.Result, error) {
	return n.WriteSiteAs(ctx, name, content, "site.write", "")
}

// WriteSiteAs is WriteSite with its own history operation and summary, for
// workflows (certificate install) that should appear as their own entry. An empty summary is "Edit site <name>".
func (n *Nginx) WriteSiteAs(ctx context.Context, name string, content []byte, op, summary string) (*priv.Result, error) {
	e, err := n.find(ctx, name)
	if err != nil {
		return nil, err
	}
	if err := checkSyntax(e.file.Name, content); err != nil {
		return nil, err
	}
	if summary == "" {
		summary = "Edit site " + e.file.Name
	}
	tx := priv.NewTransaction(op, summary)
	tx.Write(e.file.Path, content, 0)
	return n.finish(ctx, tx)
}

// CreateSite implements webserver.Server.
func (n *Nginx) CreateSite(ctx context.Context, req webserver.CreateRequest) (*webserver.Site, *priv.Result, error) {
	if !siteNamePattern.MatchString(req.Name) {
		return nil, nil, apperr.BadArg("Invalid site name: %q.", req.Name).
			WithHint("Use the domain, e.g. example.com (letters, digits, dots, dashes).")
	}
	entries, err := n.entries(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		if e.file.Name == req.Name {
			return nil, nil, apperr.BadArg("Site already exists: %s.", req.Name).
				WithHint("Edit it with `webman site edit %s`.", req.Name)
		}
	}
	if err := checkSyntax(req.Name, req.Content); err != nil {
		return nil, nil, err
	}
	tx := priv.NewTransaction("site.create", "Create site "+req.Name)
	// Extra ops (web root, log dir) come first: nginx -t fails when a log directory is missing.
	tx.Ops = append(tx.Ops, req.Extra...)
	n.Layout().Create(tx, req.Name, req.Content, req.Enable)
	res, err := n.finish(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	site, err := n.Site(ctx, req.Name)
	if err != nil {
		return nil, res, nil
	}
	return site, res, nil
}

// EnableSite implements webserver.Server.
func (n *Nginx) EnableSite(ctx context.Context, name string) (*priv.Result, error) {
	e, err := n.find(ctx, name)
	if err != nil {
		return nil, err
	}
	if e.file.Conflict != "" {
		return nil, e.file.ConflictError()
	}
	if e.file.Enabled {
		return nil, nil
	}
	tx := priv.NewTransaction("site.enable", "Enable site "+e.file.Name)
	n.Layout().Enable(tx, e.file)
	return n.finish(ctx, tx)
}

// DisableSite implements webserver.Server.
func (n *Nginx) DisableSite(ctx context.Context, name string) (*priv.Result, error) {
	e, err := n.find(ctx, name)
	if err != nil {
		return nil, err
	}
	if e.file.Conflict != "" {
		return nil, e.file.ConflictError()
	}
	if !e.file.Enabled {
		return nil, nil
	}
	tx := priv.NewTransaction("site.disable", "Disable site "+e.file.Name)
	n.Layout().Disable(tx, e.file)
	return n.finish(ctx, tx)
}

// RemoveSite implements webserver.Server.
func (n *Nginx) RemoveSite(ctx context.Context, name string, opts webserver.RemoveOptions) (*priv.Result, error) {
	e, err := n.find(ctx, name)
	if err != nil {
		return nil, err
	}
	tx := priv.NewTransaction("site.remove", "Remove site "+e.file.Name)
	n.Layout().Remove(tx, e.file)
	if !opts.KeepLogs {
		n.removeLogOps(ctx, tx, e)
	}
	return n.finish(ctx, tx)
}

// LogRemovals lists the log files and directories RemoveSite deletes for a
// site (without KeepLogs). Logs are not config, so they are removed without a history snapshot.
func (n *Nginx) LogRemovals(ctx context.Context, name string) ([]string, error) {
	e, err := n.find(ctx, name)
	if err != nil {
		return nil, err
	}
	tx := priv.NewTransaction("site.remove", "")
	n.removeLogOps(ctx, tx, e)
	paths := []string{}
	for _, op := range tx.Ops {
		paths = append(paths, op.Path)
	}
	return paths, nil
}

// removeLogOps adds ops deleting the site's own logs. A whole directory is
// removed only when it is the per-site log dir of the configured log pattern
// (the pattern's `{domain}` directory, e.g. /var/www/log/{domain}/) and it
// neither contains, equals nor lies inside the site's root. Every other log
// that belongs to the site (its path contains the site name) is removed as an
// individual file together with its rotated copies. Shared logs are never touched.
// Every removal is marked SkipSnapshot: logs are not config and can be many gigabytes.
func (n *Nginx) removeLogOps(ctx context.Context, tx *priv.Transaction, e *siteEntry) {
	name := e.file.Name
	roots := []string{e.site.Root, n.cfg.SiteRoot(name)}
	siteLogDirs := n.perSiteLogDirs(name)
	var logs []string
	for _, l := range append(append([]webserver.LogRef{}, e.site.AccessLogs...), e.site.ErrorLogs...) {
		if filepath.IsAbs(l.Path) {
			logs = append(logs, l.Path)
		}
	}
	removed := map[string]bool{}
	for _, path := range logs {
		dir := filepath.Dir(path)
		if siteLogDirs[dir] && !overlapsAny(dir, roots) {
			if !removed[dir] && n.exists(ctx, dir) {
				tx.Remove(dir, true)
				tx.Ops[len(tx.Ops)-1].SkipSnapshot = true
				removed[dir] = true
			}
			continue
		}
		if !pathBelongsTo(path, name) {
			continue
		}
		candidates := []string{path}
		if rotated, err := n.exec.Glob(ctx, path+".*"); err == nil {
			candidates = append(candidates, rotated...)
		}
		for _, c := range candidates {
			if !removed[c] && !removed[filepath.Dir(c)] && n.exists(ctx, c) {
				tx.Remove(c, false)
				tx.Ops[len(tx.Ops)-1].SkipSnapshot = true
				removed[c] = true
			}
		}
	}
}

// pathBelongsTo reports whether a log path is named after the site: some path
// element is the site name, or starts with it followed by `.`, `-` or `_`
// (example.com.access.log). A mere substring does not count, so site a.com
// never claims data.com.access.log.
func pathBelongsTo(path, name string) bool {
	for _, element := range strings.Split(path, "/") {
		rest, ok := strings.CutPrefix(element, name)
		if ok && (rest == "" || strings.ContainsRune(".-_", rune(rest[0]))) {
			return true
		}
	}
	return false
}

// perSiteLogDirs returns the directories the configured log patterns give this
// site alone: the pattern's parent dir when its last component is `{domain}`.
func (n *Nginx) perSiteLogDirs(name string) map[string]bool {
	dirs := map[string]bool{}
	for _, pattern := range []string{n.cfg.Logs.AccessPattern, n.cfg.Logs.ErrorPattern} {
		parent := filepath.Dir(pattern)
		if filepath.Base(parent) != "{domain}" {
			continue
		}
		dir := filepath.Clean(strings.ReplaceAll(parent, "{domain}", name))
		// Never a dir this close to the filesystem root, whatever the pattern says.
		if filepath.IsAbs(dir) && strings.Count(dir, "/") >= 3 {
			dirs[dir] = true
		}
	}
	return dirs
}

// overlapsAny reports whether dir equals, contains or lies inside any of the paths.
func overlapsAny(dir string, paths []string) bool {
	for _, p := range paths {
		if p == "" || !filepath.IsAbs(p) {
			continue
		}
		p = filepath.Clean(p)
		if dir == p || strings.HasPrefix(dir, p+"/") || strings.HasPrefix(p, dir+"/") {
			return true
		}
	}
	return false
}

// exists reports whether path exists (lstat).
func (n *Nginx) exists(ctx context.Context, path string) bool {
	_, err := n.exec.Stat(ctx, path)
	return err == nil || !errors.Is(err, fs.ErrNotExist)
}

// combinedFormat is nginx's built-in `combined` log format.
const combinedFormat = `$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent"`

// LogFormats implements webserver.Server (all `log_format` directives in the tree plus built-in "combined").
func (n *Nginx) LogFormats(ctx context.Context) (map[string]string, error) {
	tree, err := n.Tree(ctx)
	if err != nil {
		return nil, err
	}
	formats := map[string]string{"combined": combinedFormat}
	for _, path := range tree.Order {
		file := tree.Files[path]
		if file == nil {
			continue
		}
		for _, d := range file.Find("log_format") {
			if len(d.Args) < 2 {
				continue
			}
			var b strings.Builder
			for _, a := range d.Args[1:] {
				if strings.HasPrefix(a.Value, "escape=") {
					continue
				}
				b.WriteString(a.Value)
			}
			formats[d.Arg(0)] = b.String()
		}
	}
	return formats, nil
}

// DefaultLogs implements webserver.Server (http-level access_log/error_log, else the compiled-in paths from `nginx -V`).
func (n *Nginx) DefaultLogs(ctx context.Context) ([]webserver.LogRef, []webserver.LogRef, error) {
	tree, err := n.Tree(ctx)
	if err != nil {
		return nil, nil, err
	}
	var access, errs []webserver.LogRef
	var accessOff bool
	for _, path := range tree.Order {
		file := tree.Files[path]
		if file == nil {
			continue
		}
		for _, d := range file.Find("access_log") {
			if ctxIs(d, "http") {
				if d.Arg(0) == "off" {
					accessOff = true
				} else {
					access = append(access, logRef(d))
				}
			}
		}
		for _, d := range file.Find("error_log") {
			if len(d.Context()) == 0 || ctxIs(d, "http") {
				errs = append(errs, logRef(d))
			}
		}
	}
	if len(access) == 0 || len(errs) == 0 {
		if info, err := n.BuildInfo(ctx); err == nil {
			if len(access) == 0 && !accessOff && info.AccessLog != "" {
				access = append(access, webserver.LogRef{Path: info.AccessLog})
			}
			if len(errs) == 0 && info.ErrorLog != "" {
				errs = append(errs, webserver.LogRef{Path: info.ErrorLog})
			}
		}
	}
	return access, errs, nil
}

// ctxIs reports whether d sits exactly in the given block context.
func ctxIs(d *parser.Directive, want ...string) bool {
	got := d.Context()
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func logRef(d *parser.Directive) webserver.LogRef {
	return webserver.LogRef{Path: d.Arg(0), Format: d.Arg(1)}
}

// SiteFromFile extracts a webserver.Site from a parsed vhost file. Exported
// for analyze and tests.
func SiteFromFile(f SiteFile, file *parser.File) webserver.Site {
	site := webserver.Site{
		Name:        f.Name,
		File:        f.Path,
		EnabledPath: f.EnabledPath,
		Enabled:     f.Enabled,
		ServerNames: []string{},
		Listen:      []string{},
		AccessLogs:  []webserver.LogRef{},
		ErrorLogs:   []webserver.LogRef{},
	}
	if first, _, _ := strings.Cut(string(file.Src), "\n"); first != "" {
		if m := markerPattern.FindStringSubmatch(strings.TrimRight(first, "\r")); m != nil {
			site.Template = m[1]
		}
	}
	seenNames, seenProxy := map[string]bool{}, map[string]bool{}
	for _, server := range file.ServerBlocks() {
		for _, d := range parser.Directives(server.Block.Children) {
			if d.Name != "server_name" {
				continue
			}
			for _, v := range d.Values() {
				if !seenNames[v] {
					seenNames[v] = true
					site.ServerNames = append(site.ServerNames, v)
				}
			}
		}
		for _, d := range server.Find("listen") {
			site.Listen = append(site.Listen, strings.Join(d.Values(), " "))
			for _, v := range d.Values() {
				if v == "ssl" {
					site.SSL = true
				}
			}
		}
		if site.Root == "" {
			if d := server.Child("root"); d != nil {
				site.Root = d.Arg(0)
			} else if all := server.Find("root"); len(all) > 0 {
				site.Root = all[0].Arg(0)
			}
		}
		if d := server.Child("ssl_certificate"); d != nil && site.SSLCertificate == "" {
			site.SSL = true
			site.SSLCertificate = d.Arg(0)
			if k := server.Child("ssl_certificate_key"); k != nil {
				site.SSLCertificateKey = k.Arg(0)
			}
		}
		for _, d := range server.Find("access_log") {
			if d.Arg(0) != "off" {
				site.AccessLogs = append(site.AccessLogs, logRef(d))
			}
		}
		for _, d := range server.Find("error_log") {
			site.ErrorLogs = append(site.ErrorLogs, logRef(d))
		}
		for _, d := range server.Find("proxy_pass") {
			if v := d.Arg(0); !seenProxy[v] {
				seenProxy[v] = true
				site.ProxyPass = append(site.ProxyPass, v)
			}
		}
		if len(server.Find("fastcgi_pass")) > 0 {
			site.PHP = true
		}
	}
	return site
}
