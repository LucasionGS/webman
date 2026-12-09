package analyze

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/LucasionGS/webman/internal/nginx/parser"
	"github.com/LucasionGS/webman/internal/system"
)

var (
	phpVersionPattern = regexp.MustCompile(`php(\d+(?:\.\d+)*)`)
	mailtoPattern     = regexp.MustCompile(`mailto:([^"\s,\]]+)`)
)

// detectService looks for the nginx systemd unit.
func (a *Analyzer) detectService(rd *reader, r *Result) {
	unit := orDefault(a.cfg.Nginx.Service, "nginx")
	if !system.Systemd() {
		r.Nginx.Service = fallback(unit, "systemd is not running on this host")
		return
	}
	st, err := system.UnitState(rd.ctx, unit)
	if err != nil || !st.Exists {
		r.Nginx.Service = fallback(unit, "no systemd unit named "+unit)
		return
	}
	r.Nginx.Service = found(unit, Evidence{Source: "systemctl show " + unit, Detail: fmt.Sprintf("%s (%s), enabled at boot: %t", st.State, st.SubState, st.Enabled)})
}

// versionLess compares dotted versions such as "8.3" and "8.10" numerically.
func versionLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// detectPHP finds PHP-FPM sockets and versions, from the filesystem and from fastcgi_pass directives.
func (a *Analyzer) detectPHP(rd *reader, r *Result, tree *parser.Tree) {
	p := &r.PHP
	p.Sockets = []PHPSocket{}
	defPattern := a.cfg.PHP.SocketPattern
	if a.os.Family == system.FamilyArch {
		defPattern = "/run/php-fpm/php-fpm.sock"
	}
	p.Latest = fallback("", "no PHP-FPM found")
	p.SocketPattern = fallback(defPattern, "no PHP-FPM socket found")

	seen := map[string]bool{}
	var evidence []Evidence
	add := func(path string, ev Evidence) {
		// /var/run is a link to /run, and php-fpm.sock a link to the versioned socket: count each socket once.
		key := path
		if real, err := filepath.EvalSymlinks(path); err == nil {
			key = real
		}
		if seen[key] {
			return
		}
		seen[key] = true
		sock := PHPSocket{Path: path}
		if m := phpVersionPattern.FindStringSubmatch(path); m != nil {
			sock.Version = m[1]
		}
		p.Sockets = append(p.Sockets, sock)
		evidence = append(evidence, ev)
	}
	var candidates []string
	for _, pattern := range []string{"/run/php/php*-fpm.sock", "/run/php-fpm/*.sock", "/run/php*-fpm/*.sock"} {
		for _, path := range rd.glob(pattern) {
			if rd.isSocket(path) {
				candidates = append(candidates, path)
			}
		}
	}
	// Versioned names first, so a versionless link never hides the real socket's version.
	sort.SliceStable(candidates, func(i, j int) bool {
		return phpVersionPattern.MatchString(candidates[i]) && !phpVersionPattern.MatchString(candidates[j])
	})
	for _, path := range candidates {
		add(path, Evidence{Source: path, Detail: "socket exists"})
	}
	if tree != nil {
		for _, path := range tree.Order {
			file := tree.Files[path]
			if file == nil {
				continue
			}
			for _, d := range file.Find("fastcgi_pass") {
				if sock, ok := strings.CutPrefix(d.Arg(0), "unix:"); ok && strings.Contains(filepath.Base(sock), "fpm") {
					add(sock, directiveEvidence(d))
				}
			}
		}
	}

	// A versionless php-fpm.sock next to versioned sockets is just a symlink to one of them.
	versioned := false
	for _, s := range p.Sockets {
		versioned = versioned || s.Version != ""
	}
	if versioned {
		kept := p.Sockets[:0]
		for _, s := range p.Sockets {
			if s.Version != "" || filepath.Base(s.Path) != "php-fpm.sock" {
				kept = append(kept, s)
			}
		}
		p.Sockets = kept
	}

	latest := ""
	for _, s := range p.Sockets {
		if s.Version != "" && (latest == "" || versionLess(latest, s.Version)) {
			latest = s.Version
		}
	}
	// php-fpm installed but not running: the binary name carries the version (Debian).
	for _, bin := range rd.glob("/usr/sbin/php-fpm*") {
		if m := phpVersionPattern.FindStringSubmatch(filepath.Base(bin)); m != nil && (latest == "" || versionLess(latest, m[1])) {
			latest = m[1]
			evidence = append(evidence, Evidence{Source: bin, Detail: "php-fpm binary"})
		}
	}
	if latest != "" {
		p.Latest = found(latest, firstEvidence(evidence, 3)...)
	}
	if len(p.Sockets) > 0 {
		s := p.Sockets[0]
		for _, c := range p.Sockets {
			if c.Version == latest && latest != "" {
				s = c
			}
		}
		pattern := s.Path
		if s.Version != "" {
			pattern = strings.Replace(s.Path, "php"+s.Version, "php{version}", 1)
		}
		p.SocketPattern = found(pattern, Evidence{Source: s.Path, Detail: "FPM socket"})
	}
}

// detectCertbot looks for certbot, its lineages, the renewal timer and the account email.
func (a *Analyzer) detectCertbot(rd *reader, r *Result) {
	c := &r.Certbot
	c.Binary = fallback("certbot", "certbot was not found in PATH")
	c.RenewTimer = fallback(false, "no certbot timer or cron job found")
	c.Email = fallback("", "no Let's Encrypt account found")

	bin := a.cfg.Certbot.Binary
	if bin == "" {
		bin = "certbot"
	}
	if path, ok := system.Which(bin); ok {
		c.Installed = true
		c.Binary = found(path, Evidence{Source: "PATH", Detail: path})
	} else {
		c.InstallHint = a.os.InstallHint("certbot")
	}

	const live = "/etc/letsencrypt/live"
	if entries, err := rd.readDir(live); err == nil {
		for _, e := range entries {
			if e.IsDir {
				c.Certs++
			}
		}
	}

	for _, unit := range []string{"certbot.timer", "snap.certbot.renew.timer", "certbot-renew.timer"} {
		if !system.Systemd() {
			break
		}
		if st, err := system.UnitState(rd.ctx, unit); err == nil && st.Exists {
			c.RenewTimer = found(st.Active, Evidence{Source: "systemctl show " + unit, Detail: st.State})
			break
		}
	}
	if !c.RenewTimer.Found {
		for _, cron := range []string{"/etc/cron.d/certbot", "/etc/cron.daily/certbot"} {
			if _, err := os.Stat(cron); err == nil {
				c.RenewTimer = found(true, Evidence{Source: cron, Detail: "cron job"})
				break
			}
		}
	}

	for _, path := range rd.glob("/etc/letsencrypt/accounts/*/directory/*/regr.json") {
		data, err := rd.readFile(path)
		if err != nil {
			continue
		}
		if m := mailtoPattern.FindSubmatch(data); m != nil {
			c.Email = found(string(m[1]), Evidence{Source: path, Detail: "contact mailto:" + string(m[1])})
			break
		}
	}
}

// detectMySQL looks for a MariaDB/MySQL socket and the client tools.
func (a *Analyzer) detectMySQL(rd *reader, r *Result) {
	m := &r.MySQL
	m.Running = fallback(false, "no MariaDB/MySQL socket found")
	m.Socket = fallback("", "no MariaDB/MySQL socket found")
	m.Client = fallback("", "mariadb/mysql client not found in PATH")
	m.DumpTool = fallback("", "mariadb-dump/mysqldump not found in PATH")

	sockets := []string{"/run/mysqld/mysqld.sock", "/var/run/mysqld/mysqld.sock", "/run/mariadb/mariadb.sock", "/var/lib/mysql/mysql.sock", "/tmp/mysql.sock"}
	for _, s := range sockets {
		if rd.isSocket(s) {
			m.Socket = found(s, Evidence{Source: s, Detail: "socket exists"})
			m.Running = found(true, Evidence{Source: s, Detail: "socket exists"})
			break
		}
	}
	if !m.Running.Found && system.Systemd() {
		for _, unit := range []string{"mariadb", "mysql", "mysqld"} {
			if st, err := system.UnitState(rd.ctx, unit); err == nil && st.Exists {
				m.Running = found(st.Active, Evidence{Source: "systemctl show " + unit, Detail: st.State})
				break
			}
		}
	}
	for _, bin := range system.Deps["mariadb"].Binaries {
		if path, ok := system.Which(bin); ok {
			m.Client = found(path, Evidence{Source: "PATH", Detail: path})
			break
		}
	}
	for _, bin := range system.Deps["mysqldump"].Binaries {
		if path, ok := system.Which(bin); ok {
			m.DumpTool = found(path, Evidence{Source: "PATH", Detail: path})
			break
		}
	}
}
