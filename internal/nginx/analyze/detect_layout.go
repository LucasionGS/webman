package analyze

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/LucasionGS/webman/internal/config"
	"github.com/LucasionGS/webman/internal/nginx/parser"
)

// httpIncludes returns the include directives that sit directly in http{}.
func httpIncludes(tree *parser.Tree) []parser.Include {
	var out []parser.Include
	if tree == nil {
		return out
	}
	for _, inc := range tree.Includes {
		if len(inc.Context) == 1 && inc.Context[0] == "http" {
			out = append(out, inc)
		}
	}
	return out
}

func includeEvidence(inc parser.Include) Evidence {
	return Evidence{Source: inc.From, Line: inc.Line, Detail: "include " + inc.Pattern + ";"}
}

// dirCounts counts vhost server blocks per directory, ignoring the main config.
type dirCount struct {
	dir    string
	count  int
	blocks []block
}

func countDirs(blocks []block, mainConf string) []dirCount {
	idx := map[string]*dirCount{}
	var order []string
	for _, b := range blocks {
		if b.ref.File == mainConf {
			continue
		}
		dir := filepath.Dir(b.ref.File)
		dc, ok := idx[dir]
		if !ok {
			dc = &dirCount{dir: dir}
			idx[dir] = dc
			order = append(order, dir)
		}
		dc.count++
		dc.blocks = append(dc.blocks, b)
	}
	out := make([]dirCount, 0, len(order))
	for _, d := range order {
		out = append(out, *idx[d])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].count > out[j].count })
	return out
}

// detectLayout works out where vhosts live: sites-available/enabled, conf.d or a custom include dir.
func (a *Analyzer) detectLayout(rd *reader, r *Result, tree *parser.Tree, blocks []block, mainConf string) {
	confDir := filepath.Dir(mainConf)
	defAvail, defEnabled, defSites := filepath.Join(confDir, "sites-available"), filepath.Join(confDir, "sites-enabled"), filepath.Join(confDir, "conf.d")
	l := &r.Layout
	l.Layout = fallback(config.LayoutSites, "no vhost layout found in the config")
	l.AvailableDir = fallback(defAvail, "default")
	l.EnabledDir = fallback(defEnabled, "default")
	l.SitesDir = fallback(defSites, "default")
	l.Included = fallback(false, "no include of a vhost directory found in http{}")
	l.Naming = fallback("{domain}", "default")

	dirs := countDirs(blocks, mainConf)
	includes := httpIncludes(tree)

	// includeFor returns the http{} include whose directory matches the predicate.
	includeFor := func(match func(dir string) bool) *parser.Include {
		for i := range includes {
			if match(filepath.Dir(includes[i].Pattern)) {
				return &includes[i]
			}
		}
		return nil
	}
	dirWith := func(match func(dir string) bool) *dirCount {
		for i := range dirs {
			if match(dirs[i].dir) {
				return &dirs[i]
			}
		}
		return nil
	}
	isBase := func(name string) func(string) bool {
		return func(dir string) bool { return filepath.Base(dir) == name }
	}

	blockEvidence := func(dc *dirCount) Evidence {
		b := dc.blocks[0]
		return Evidence{Source: b.ref.File, Line: b.ref.Line, Detail: fmt.Sprintf("%d server block(s) in %s", dc.count, dc.dir)}
	}

	var sitesDir string // the dir whose files hold the live vhosts
	switch {
	case dirWith(isBase("sites-enabled")) != nil || includeFor(isBase("sites-enabled")) != nil:
		dc, inc := dirWith(isBase("sites-enabled")), includeFor(isBase("sites-enabled"))
		enabled := defEnabled
		var ev []Evidence
		if dc != nil {
			enabled = dc.dir
			ev = append(ev, blockEvidence(dc))
		}
		if inc != nil {
			if dc == nil {
				enabled = filepath.Dir(inc.Pattern)
			}
			ev = append(ev, includeEvidence(*inc))
		}
		l.Layout = found(config.LayoutSites, ev...)
		l.EnabledDir = found(enabled, ev...)
		avail := filepath.Join(filepath.Dir(enabled), "sites-available")
		if rd.isDir(avail) {
			l.AvailableDir = found(avail, Evidence{Source: avail, Detail: "directory exists next to " + filepath.Base(enabled)})
		} else {
			l.AvailableDir = fallback(avail, "no sites-available directory next to "+filepath.Base(enabled))
		}
		l.Included = found(true, ev...)
		sitesDir = enabled
	case dirWith(isBase("conf.d")) != nil || includeFor(isBase("conf.d")) != nil:
		dc, inc := dirWith(isBase("conf.d")), includeFor(isBase("conf.d"))
		dir := defSites
		var ev []Evidence
		if dc != nil {
			dir = dc.dir
			ev = append(ev, blockEvidence(dc))
		}
		if inc != nil {
			if dc == nil {
				dir = filepath.Dir(inc.Pattern)
			}
			ev = append(ev, includeEvidence(*inc))
		}
		l.Layout = found(config.LayoutConfD, ev...)
		l.SitesDir = found(dir, ev...)
		l.Included = found(true, ev...)
		sitesDir = dir
	case len(dirs) > 0:
		dc := &dirs[0]
		ev := []Evidence{blockEvidence(dc)}
		if inc := includeFor(func(dir string) bool { return dir == dc.dir }); inc != nil {
			ev = append(ev, includeEvidence(*inc))
		}
		l.Layout = found(config.LayoutCustom, ev...)
		l.SitesDir = found(dc.dir, ev...)
		l.Included = found(true, ev...)
		sitesDir = dc.dir
	case rd.isDir(defEnabled):
		ev := Evidence{Source: defEnabled, Detail: "directory exists but no include of it was found in http{}"}
		l.Layout = found(config.LayoutSites, ev)
		l.EnabledDir = found(defEnabled, ev)
		if rd.isDir(defAvail) {
			l.AvailableDir = found(defAvail, Evidence{Source: defAvail, Detail: "directory exists"})
		}
		l.Included = fallback(false, "sites-enabled exists but nginx.conf does not include it")
		sitesDir = defEnabled
	}

	a.detectNaming(rd, r, includes, blocks, sitesDir)
	a.suggestLayout(r, tree)
}

// detectNaming decides between "{domain}" and "{domain}.conf" from the include pattern and the existing file names.
func (a *Analyzer) detectNaming(rd *reader, r *Result, includes []parser.Include, blocks []block, sitesDir string) {
	l := &r.Layout
	defaultNaming := "{domain}"
	if l.Layout.Value != config.LayoutSites {
		defaultNaming = "{domain}.conf"
	}
	l.Naming = fallback(defaultNaming, "no existing vhost files to learn the naming from")
	if sitesDir == "" {
		return
	}
	// An include like `conf.d/*.conf` fixes the suffix.
	for _, inc := range includes {
		if filepath.Dir(inc.Pattern) != sitesDir {
			continue
		}
		if base := filepath.Base(inc.Pattern); strings.HasPrefix(base, "*.") {
			l.Naming = found("{domain}"+strings.TrimPrefix(base, "*"), includeEvidence(inc))
			return
		}
	}
	names := map[string]bool{}
	scan := []string{sitesDir}
	if l.Layout.Value == config.LayoutSites && l.AvailableDir.Found {
		scan = append(scan, l.AvailableDir.Value)
	}
	for _, dir := range scan {
		for _, n := range rd.fileNames(dir) {
			names[strings.TrimSuffix(n, ".disabled")] = true
		}
	}
	for _, b := range blocks {
		if filepath.Dir(b.ref.File) == sitesDir {
			names[filepath.Base(b.ref.File)] = true
		}
	}
	withConf, plain := 0, 0
	var sample string
	for n := range names {
		if n == "default" || n == "default.conf" || strings.HasPrefix(n, ".") {
			continue
		}
		if strings.HasSuffix(n, ".conf") {
			withConf++
		} else {
			plain++
		}
		if sample == "" || n < sample {
			sample = n
		}
	}
	total := withConf + plain
	switch {
	case total == 0:
	case withConf > plain:
		l.Naming = found("{domain}.conf", Evidence{Source: sitesDir, Detail: fmt.Sprintf("%d of %d vhost files end in .conf (e.g. %s)", withConf, total, sample)})
	default:
		l.Naming = found("{domain}", Evidence{Source: sitesDir, Detail: fmt.Sprintf("%d of %d vhost files have no .conf suffix (e.g. %s)", plain, total, sample)})
	}
}

// suggestLayout offers to create the sites layout when none is wired into http{}.
func (a *Analyzer) suggestLayout(r *Result, tree *parser.Tree) {
	if tree == nil || !r.Nginx.Installed {
		return
	}
	l := r.Layout
	switch {
	case !l.Layout.Found:
	case l.Layout.Value == config.LayoutSites && !l.Included.Value:
	default:
		return
	}
	dirs := l.AvailableDir.Value + " and " + l.EnabledDir.Value
	r.Suggestions = append(r.Suggestions, Suggestion{
		ID:      SuggestSitesLayout,
		Message: fmt.Sprintf("No sites-available/sites-enabled layout is included in nginx.conf. Create %s and include the enabled directory in http{}?", dirs),
	})
}
