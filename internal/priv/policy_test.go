package priv

import (
	"slices"
	"testing"

	"github.com/LucasionGS/webman/internal/system"
)

func TestCheckSafe(t *testing.T) {
	ok := []string{"/etc/nginx/sites-available/a.conf", "/var/www/a/.well-known/x", "/home/ion/sites/a/index.html", "/var/lib/webman/history", "/opt/sites/a"}
	bad := []string{"", "relative/x", "/etc/nginx/../shadow", "/etc/nginx/./x", "/etc/nginx/", "/", "/etc/shadow", "/etc/sudoers.d/x",
		"/usr/bin/nginx", "/root/x", "/tmp/x", "/home/ion/.bashrc", "/var/www/a/.ssh/authorized_keys", "/var/lib/dpkg/x", "/bin/sh"}
	for _, p := range ok {
		if err := checkSafe(p); err != nil {
			t.Errorf("checkSafe(%q) = %v, want ok", p, err)
		}
	}
	for _, p := range bad {
		if checkSafe(p) == nil {
			t.Errorf("checkSafe(%q) = ok, want refused", p)
		}
	}
}

func TestPolicyRoots(t *testing.T) {
	pol := newPolicy([]string{"/home/ion/sites"}, "/var/lib/webman/history")
	if pol.err != nil {
		t.Fatal(pol.err)
	}
	for p, want := range map[string]bool{
		"/etc/nginx/conf.d/a.conf":        true,
		"/home/ion/sites/a/index.html":    true,
		"/opt/other/x":                    false,
		"/var/lib/webman/history/x":       false,
		"/etc/letsencrypt/renewal/a.conf": true,
		"/home/ion/other/x":               false,
		"/var/log/nginx/a.access.log":     true,
		"/var/log/auth.log":               false,
	} {
		if got := pol.checkWrite(p) == nil; got != want {
			t.Errorf("checkWrite(%q) allowed = %v, want %v", p, got, want)
		}
	}
	if newPolicy([]string{"/etc"}, "/var/lib/webman/history").err == nil {
		t.Error("a root of /etc must be refused")
	}
	if newPolicy([]string{"/opt"}, "/var/lib/webman/history").err == nil {
		t.Error("a one-level root must be refused")
	}
	if newPolicy(nil, "/home/ion/.webman").err == nil {
		t.Error("a history dir in a home dotfile must be refused")
	}
}

func TestArgRules(t *testing.T) {
	allowed := []Command{
		{Name: "nginx", Args: []string{"-t"}},
		{Name: "nginx", Args: []string{"-tq"}},
		{Name: "nginx", Args: []string{"-T"}},
		{Name: "nginx", Args: []string{"-s", "reload"}},
		{Name: "systemctl", Args: []string{"reload", "nginx"}},
		{Name: "systemctl", Args: []string{"is-active", "--quiet", "nginx"}},
		{Name: "certbot", Args: []string{"certonly", "--nginx", "-d", "a.com", "--non-interactive"}},
		{Name: "journalctl", Args: []string{"-u", "nginx", "-n", "50", "--no-pager"}},
	}
	refused := []Command{
		{Name: "bash", Args: []string{"-c", "id"}},
		{Name: "nginx", Args: []string{"-g", "load_module /tmp/x.so;"}},
		{Name: "nginx", Args: []string{"-tg", "daemon off;"}},
		{Name: "nginx", Args: []string{"-c", "/tmp/evil.conf"}},
		{Name: "nginx", Args: []string{"-s", "bogus"}},
		{Name: "systemctl", Args: []string{"link", "/tmp/evil.service"}},
		{Name: "systemctl", Args: []string{"enable", "/tmp/evil.service"}},
		{Name: "systemctl", Args: []string{"-H", "host", "reload", "nginx"}},
		{Name: "certbot", Args: []string{"renew", "--deploy-hook", "id"}},
		{Name: "certbot", Args: []string{"renew", "--pre-hook=id"}},
		{Name: "certbot", Args: []string{"--nginx", "--nginx-ctl", "/tmp/x"}},
		{Name: "certbot", Args: []string{"--config-dir", "/tmp/le"}},
		{Name: "journalctl", Args: []string{"--vacuum-time=1s"}},
	}
	for _, c := range allowed {
		check := argRules[c.Name]
		if err := check(c.Args); err != nil {
			t.Errorf("%v refused: %v", c.Argv(), err)
		}
	}
	for _, c := range refused {
		if _, err := resolveCommand(c, system.OSInfo{}); err == nil {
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
