package priv

import (
	"os"
	"slices"
	"testing"

	"github.com/LucasionGS/webman/internal/history"
	"github.com/LucasionGS/webman/internal/system"
)

func TestPolicyWrite(t *testing.T) {
	pol := newPolicy(
		[]string{"/etc/nginx", "/var/www", "/home/ion/sites", "/var/lib/webman", "/etc", "/home/bob/x", "/opt/sites"},
		[]string{"/var/log/sites/{domain}/access.log", "/var/log/{domain}.log", "/var/log/fixed.log"},
		"ion",
	)
	for p, want := range map[string]bool{
		"/etc/nginx/conf.d/a.conf":             true,
		"/var/www/a/.well-known/acme/x":        true,
		"/home/ion/sites/a/index.html":         true,
		"/var/log/nginx/a.access.log":          true,
		"/var/log/sites/a/access.log":          true,
		"/home/ion/sites/a/.git/config":        false,
		"/var/www/a/.ssh/authorized_keys":      false,
		"/home/ion/.bashrc":                    false,
		"/home/ion/other/x":                    false,
		"/home/bob/x/y":                        false,
		"/opt/sites/a":                         false,
		"/var/lib/webman/history/x/entry.json": false,
		"/etc/webman/helper.yaml":              false,
		"/etc/letsencrypt/renewal/a.conf":      false,
		"/etc/shadow":                          false,
		"/var/log/auth.log":                    false,
		"/var/log/a.log":                       false,
		"/etc/nginx/../shadow":                 false,
		"relative/x":                           false,
	} {
		if got := pol.checkWrite(p) == nil; got != want {
			t.Errorf("checkWrite(%q) allowed = %v, want %v", p, got, want)
		}
	}
	for p, want := range map[string]bool{
		"/etc/letsencrypt/live/a/cert.pem": true,
		"/var/log/auth.log":                true,
		"/etc/shadow":                      false,
		"/var/lib/webman/history/x":        false,
		"/var/log/nginx/.hidden":           false,
	} {
		if got := pol.checkRead(p) == nil; got != want {
			t.Errorf("checkRead(%q) allowed = %v, want %v", p, got, want)
		}
	}
	// No home family without a (valid) sudo user.
	if newPolicy([]string{"/home/ion/sites"}, nil, "").checkWrite("/home/ion/sites/a") == nil {
		t.Error("home roots need SUDO_USER")
	}
	if newPolicy([]string{"/root/sites"}, nil, "root").checkWrite("/root/sites/a") == nil {
		t.Error("root's home must never be a family")
	}
}

func TestOps(t *testing.T) {
	pol := newPolicy(nil, nil, "")
	for _, op := range []Op{
		{Kind: OpSymlink, Path: "/etc/nginx/sites-enabled/a", Target: "/etc/shadow"},
		{Kind: OpWrite, Path: "/etc/nginx/x", Mode: 0o4755},
		{Kind: OpRemove, Path: "/var/www", Recursive: true},
		{Kind: OpRename, Path: "/etc/nginx/a", Target: "/var/www/a"},
	} {
		if pol.checkOp(op) == nil {
			t.Errorf("checkOp(%+v) allowed, want refused", op)
		}
	}
	if err := pol.checkOp(Op{Kind: OpSymlink, Path: "/etc/nginx/sites-enabled/a", Target: "/etc/nginx/sites-available/a"}); err != nil {
		t.Errorf("normal symlink refused: %v", err)
	}
}

func TestArgRules(t *testing.T) {
	pol := newPolicy(nil, nil, "")
	allowed := []Command{
		{Name: "nginx", Args: []string{"-t"}},
		{Name: "nginx", Args: []string{"-tq"}},
		{Name: "nginx", Args: []string{"-s", "reload"}},
		{Name: "systemctl", Args: []string{"reload", "nginx"}},
		{Name: "systemctl", Args: []string{"is-active", "--quiet", "php8.4-fpm.service"}},
		{Name: "systemctl", Args: []string{"show", "-p", "ActiveState", "certbot.timer"}},
		{Name: "certbot", Args: []string{"certonly", "--nginx", "-d", "a.com", "-d", "www.a.com", "--non-interactive", "--agree-tos", "-m", "me@a.com"}},
		{Name: "certbot", Args: []string{"certonly", "--webroot", "-w", "/var/www/a", "--domains=a.com,b.com", "--cert-name", "a.com"}},
		{Name: "certbot", Args: []string{"renew", "--dry-run", "--quiet"}},
		{Name: "certbot", Args: []string{"renew", "--no-random-sleep-on-renew", "--cert-name", "s.test", "--dry-run"}},
		{Name: "certbot", Args: []string{"delete", "--cert-name", "a.com", "-n"}},
		{Name: "journalctl", Args: []string{"-u", "nginx", "-n", "50", "--no-pager"}},
	}
	refused := []Command{
		{Name: "bash", Args: []string{"-c", "id"}},
		{Name: "nginx", Args: []string{"-g", "load_module /tmp/x.so;"}},
		{Name: "nginx", Args: []string{"-tg", "daemon off;"}},
		{Name: "nginx", Args: []string{"-c", "/tmp/evil.conf"}},
		{Name: "systemctl", Args: []string{"start", "debug-shell"}},
		{Name: "systemctl", Args: []string{"start", "debug-shell.service"}},
		{Name: "systemctl", Args: []string{"enable", "nginx"}},
		{Name: "systemctl", Args: []string{"start", "multi-user.target"}},
		{Name: "systemctl", Args: []string{"-H", "host", "reload", "nginx"}},
		{Name: "systemctl", Args: []string{"reload"}},
		{Name: "certbot", Args: []string{"renew", "--pre-h", "id"}},
		{Name: "certbot", Args: []string{"renew", "--deploy-hook", "id"}},
		{Name: "certbot", Args: []string{"renew", "--pre-hook=id"}},
		{Name: "certbot", Args: []string{"--nginx", "-d", "a.com"}},
		{Name: "certbot", Args: []string{"certonly", "--config-dir", "/tmp/le"}},
		{Name: "certbot", Args: []string{"certonly", "--webroot", "-w", "/etc"}},
		{Name: "certbot", Args: []string{"certonly", "-d", "-a.com"}},
		{Name: "certbot", Args: []string{"certonly", "-d=a.com"}},
		{Name: "journalctl", Args: []string{"--vacuum-time=1s"}},
	}
	for _, c := range allowed {
		if err := pol.argRules(c.Name)(c.Args); err != nil {
			t.Errorf("%v refused: %v", c.Argv(), err)
		}
	}
	for _, c := range refused {
		if _, err := pol.resolveCommand(c, system.OSInfo{}); err == nil {
			t.Errorf("%v allowed, want refused", c.Argv())
		}
	}
}

func TestRootsFromPatterns(t *testing.T) {
	got := RootsFromPatterns("/etc/nginx", "/var/www/{domain}", "/var/www", "/var/log/nginx/{domain}.access.log", "", "rel/x", "/srv/{domain}/public")
	want := []string{"/etc/nginx", "/var/www", "/var/log/nginx", "/srv"}
	if !slices.Equal(got, want) {
		t.Errorf("RootsFromPatterns = %v, want %v", got, want)
	}
}

func TestNoSymlinkResolution(t *testing.T) {
	dir := t.TempDir()
	real := dir + "/real/sub"
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir+"/real", dir+"/link"); err != nil {
		t.Fatal(err)
	}
	if f, err := openDirNoFollow(real); err != nil {
		t.Fatalf("plain dir refused: %v", err)
	} else {
		_ = f.Close()
	}
	// An anchor (e.g. a home root) with a symlink element is refused.
	if _, err := openDirNoFollow(dir + "/link/sub"); err == nil {
		t.Error("a symlink element in an anchor must be refused")
	}
	// Below an anchor: both openat2 and the O_NOFOLLOW walk (create) refuse an in-root symlink.
	base, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	for _, create := range []bool{false, true} {
		if _, err := history.NewLoc(base, dir, "link/sub/file", create); err == nil {
			t.Errorf("NewLoc through an in-root symlink (create=%v) must be refused", create)
		}
		loc, err := history.NewLoc(base, dir, "real/sub/file", create)
		if err != nil {
			t.Errorf("NewLoc on a plain path (create=%v): %v", create, err)
		} else {
			_ = loc.Close()
		}
	}
}

func TestWriteFamilies(t *testing.T) {
	pol := newPolicy(nil, nil, "ion")
	for _, r := range pol.writeReal {
		if within(r, "/etc/letsencrypt") {
			t.Errorf("write anchors may resolve into the read-only root %s", r)
		}
	}
	if !inRoots("/etc/letsencrypt/renewal-hooks/x", pol.readReal) || inRoots("/etc/letsencrypt/renewal-hooks/x", pol.writeReal) {
		t.Error("/etc/letsencrypt must be readable but never a write target")
	}
	pol = newPolicy(nil, []string{"/var/log/sites/{domain}/access.log", "/var/log/proc/{domain}.log"}, "")
	if a, kind := pol.anchor("/var/log/sites/a.com/access.log", true); a != "/var/log/sites/a.com" || kind != anchorLog {
		t.Errorf("template anchor = %q (%d)", a, kind)
	}
	if a, _ := pol.anchor("/var/log/sites/../x", true); a != "" {
		t.Errorf("unclean path anchored at %q", a)
	}
}
