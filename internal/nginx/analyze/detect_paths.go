package analyze

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/LucasionGS/webman/internal/nginx"
	"github.com/LucasionGS/webman/internal/nginx/parser"
	"github.com/LucasionGS/webman/internal/system"
)

// tally counts pattern occurrences, remembering the evidence of each and the first-seen order.
type tally struct {
	counts   map[string]int
	evidence map[string][]Evidence
	order    []string
}

func newTally() *tally {
	return &tally{counts: map[string]int{}, evidence: map[string][]Evidence{}}
}

func (t *tally) add(pattern string, ev Evidence) {
	if _, ok := t.counts[pattern]; !ok {
		t.order = append(t.order, pattern)
	}
	t.counts[pattern]++
	t.evidence[pattern] = append(t.evidence[pattern], ev)
}

// best returns the most common pattern (first seen wins ties) and its evidence.
func (t *tally) best() (pattern string, ev []Evidence, total int, ok bool) {
	for _, p := range t.order {
		total += t.counts[p]
		if !ok || t.counts[p] > t.counts[pattern] {
			pattern, ok = p, true
		}
	}
	if !ok {
		return "", nil, 0, false
	}
	return pattern, t.evidence[pattern], total, true
}

// commonSubdirs are directories inside a site root that are not the site's own folder.
var commonSubdirs = map[string]bool{"public": true, "public_html": true, "html": true, "dist": true, "build": true, "web": true, "www": true, "htdocs": true}

// skipRoot reports whether a root is nginx's packaged default rather than a site root.
func skipRoot(root string) bool {
	return !filepath.IsAbs(root) || strings.HasPrefix(root, "/usr/share/nginx") || root == "/var/www/html" || strings.Contains(root, "$")
}

// rootPattern turns a site's root into a web-root pattern: the part up to the
// domain directory with the domain replaced by {domain}, else its parent dir.
func rootPattern(root string, domains []string) string {
	parts := strings.Split(strings.Trim(root, "/"), "/")
	for i, part := range parts {
		for _, d := range domains {
			if part == d {
				return "/" + strings.Join(append(append([]string{}, parts[:i]...), "{domain}"), "/")
			}
		}
	}
	dir := filepath.Dir(root)
	if commonSubdirs[filepath.Base(root)] {
		dir = filepath.Dir(dir)
	}
	if dir == "/" || dir == "." {
		return ""
	}
	return dir
}

// detectWebRoot finds the common parent of the sites' root directives.
func (a *Analyzer) detectWebRoot(r *Result, blocks []block, mainConf string) {
	def := "/var/www/{domain}"
	if a.os.Family == system.FamilyArch {
		def = "/srv/http/{domain}"
	}
	r.WebRoot = fallback(def, "no site root directives found")
	t := newTally()
	for _, b := range blocks {
		if b.root == nil || b.ref.File == mainConf {
			continue
		}
		root := b.root.Arg(0)
		if skipRoot(root) {
			continue
		}
		if p := rootPattern(root, domainsOf(b)); p != "" {
			t.add(p, directiveEvidence(b.root))
		}
	}
	if p, ev, total, ok := t.best(); ok {
		ev = append([]Evidence{{Source: "root directives", Detail: fmt.Sprintf("%d of %d site roots share %s", len(ev), total, p)}}, firstEvidence(ev, 3)...)
		r.WebRoot = found(p, ev...)
	}
}

// logPattern replaces the domain (or $host/$server_name) in a log path with {domain}.
func logPattern(path string, domains []string) string {
	if path == "" || path == "off" || strings.HasPrefix(path, "syslog:") || strings.HasPrefix(path, "memory:") || strings.HasPrefix(path, "stderr") {
		return ""
	}
	sorted := append([]string{}, domains...)
	sort.Slice(sorted, func(i, j int) bool { return len(sorted[i]) > len(sorted[j]) })
	for _, d := range sorted {
		if strings.Contains(path, d) {
			return strings.ReplaceAll(path, d, "{domain}")
		}
	}
	for _, v := range []string{"$host", "$server_name", "${host}", "${server_name}"} {
		if strings.Contains(path, v) {
			return strings.ReplaceAll(path, v, "{domain}")
		}
	}
	return ""
}

// detectLogs derives per-site access/error log patterns from the sites' own log directives.
func (a *Analyzer) detectLogs(r *Result, blocks []block) {
	r.AccessPattern = fallback(a.cfg.Logs.AccessPattern, "no per-site access_log found")
	r.ErrorPattern = fallback(a.cfg.Logs.ErrorPattern, "no per-site error_log found")
	access, errs := newTally(), newTally()
	for _, b := range blocks {
		domains := domainsOf(b)
		if b.access != nil {
			if p := logPattern(b.access.Arg(0), domains); p != "" {
				access.add(p, directiveEvidence(b.access))
			}
		}
		if b.errorLog != nil {
			if p := logPattern(b.errorLog.Arg(0), domains); p != "" {
				errs.add(p, directiveEvidence(b.errorLog))
			}
		}
	}
	if p, ev, total, ok := access.best(); ok {
		r.AccessPattern = found(p, firstEvidence(append([]Evidence{{Source: "access_log directives", Detail: fmt.Sprintf("%d of %d use %s", len(ev), total, p)}}, ev...), 4)...)
	}
	if p, ev, total, ok := errs.best(); ok {
		r.ErrorPattern = found(p, firstEvidence(append([]Evidence{{Source: "error_log directives", Detail: fmt.Sprintf("%d of %d use %s", len(ev), total, p)}}, ev...), 4)...)
	}
}

// detectOwnership reads the nginx `user` directive, falling back to the
// compiled-in user from `nginx -V` and then to the accounts on the host.
func (a *Analyzer) detectOwnership(r *Result, tree *parser.Tree, info *nginx.BuildInfo) {
	acctUser, acctGroup := system.DetectWebAccount()
	r.User = fallback(orDefault(acctUser, "www-data"), "no `user` directive; guessed from the accounts on this host")
	r.Group = fallback(orDefault(acctGroup, "www-data"), "no `user` directive; guessed from the accounts on this host")
	if acctUser != "" {
		r.User.Evidence = []Evidence{{Source: "/etc/passwd", Detail: "account " + acctUser + " exists"}}
	}
	if acctGroup != "" {
		r.Group.Evidence = []Evidence{{Source: "/etc/group", Detail: "group " + acctGroup + " exists"}}
	}

	if info != nil && info.User != "" {
		ev := Evidence{Source: "nginx -V", Detail: "--user=" + info.User}
		r.User = found(info.User, ev)
		r.Group = found(info.User, ev)
		if info.Group != "" {
			r.Group = found(info.Group, Evidence{Source: "nginx -V", Detail: "--group=" + info.Group})
		}
	}
	if tree == nil || tree.Root == nil {
		return
	}
	for _, d := range parser.Directives(tree.Root.Children) {
		if d.Name != "user" || len(d.Args) == 0 {
			continue
		}
		ev := directiveEvidence(d)
		r.User = found(d.Arg(0), ev)
		if len(d.Args) > 1 {
			r.Group = found(d.Arg(1), ev)
		} else if system.GroupExists(d.Arg(0)) {
			r.Group = found(d.Arg(0), ev)
		}
		return
	}
}
