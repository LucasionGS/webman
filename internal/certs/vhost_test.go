package certs

import (
	"os"
	"strings"
	"testing"

	"github.com/LucasionGS/webman/internal/nginx/parser"
)

const plainVhost = `# webman: template=builtin/static
server {
    listen 80;
    server_name s.test www.s.test;
    root /var/www/s.test;

    location / {
        try_files $uri $uri/ =404;
    }
}
`

const ipv6Vhost = `server {
    listen 80;
    listen [::]:80;
    server_name s.test;
    root /var/www/s.test;
}
`

func opts() vhostOptions {
	return vhostOptions{Lineage: "s.test", Domains: []string{"s.test", "www.s.test"}, Redirect: true, HTTP2On: true}
}

func mustEdit(t *testing.T, src string, o vhostOptions) *vhostEdit {
	t.Helper()
	res, err := editVhost("s.test", []byte(src), o)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// serverBlocks parses out and returns its server blocks.
func serverBlocks(t *testing.T, out []byte) []*parser.Directive {
	t.Helper()
	f, err := parser.Parse("out", out)
	if err != nil {
		t.Fatalf("output does not parse: %v\n%s", err, out)
	}
	return f.ServerBlocks()
}

func listens(d *parser.Directive) []string {
	var out []string
	for _, c := range parser.Directives(d.Block.Children) {
		if c.Name == "listen" {
			out = append(out, strings.Join(c.Values(), " "))
		}
	}
	return out
}

func contains(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
}

func TestEditVhostPlain(t *testing.T) {
	res := mustEdit(t, plainVhost, opts())
	out := string(res.Content)
	if !res.Changed || !res.Redirect {
		t.Fatalf("Changed=%v Redirect=%v", res.Changed, res.Redirect)
	}
	blocks := serverBlocks(t, res.Content)
	if len(blocks) != 2 {
		t.Fatalf("%d server blocks, want 2:\n%s", len(blocks), out)
	}
	if got := listens(blocks[0]); len(got) != 1 || got[0] != "443 ssl" {
		t.Errorf("TLS listens = %v, want only `443 ssl` (no IPv6 listener existed)", got)
	}
	if got := listens(blocks[1]); len(got) != 1 || got[0] != "80" {
		t.Errorf("redirect listens = %v", got)
	}
	contains(t, out,
		"ssl_certificate /etc/letsencrypt/live/s.test/fullchain.pem; "+Marker,
		"ssl_certificate_key /etc/letsencrypt/live/s.test/privkey.pem; "+Marker,
		"http2 on; "+Marker,
		"return 301 https://$host$request_uri;",
		"# webman: template=builtin/static",
		"root /var/www/s.test;",
	)
	if strings.Contains(out, "options-ssl-nginx") || strings.Contains(out, "ssl_dhparam") {
		t.Errorf("TLS include lines added although the files were not reported to exist:\n%s", out)
	}
	if strings.Contains(out, "acme-challenge") {
		t.Errorf("acme location without a webroot:\n%s", out)
	}
	if c := serverNames(blocks[1]); strings.Join(c, " ") != "s.test www.s.test" {
		t.Errorf("redirect server_name = %v", c)
	}
}

func TestEditVhostIPv6AndOldNginx(t *testing.T) {
	o := opts()
	o.HTTP2On = false
	o.Options, o.DHParam = true, true
	res := mustEdit(t, ipv6Vhost, o)
	out := string(res.Content)
	blocks := serverBlocks(t, res.Content)
	if len(blocks) != 2 {
		t.Fatalf("%d blocks:\n%s", len(blocks), out)
	}
	if got := strings.Join(listens(blocks[0]), "|"); got != "443 ssl http2|[::]:443 ssl http2" {
		t.Errorf("TLS listens = %s", got)
	}
	if got := strings.Join(listens(blocks[1]), "|"); got != "80|[::]:80" {
		t.Errorf("redirect listens = %s", got)
	}
	contains(t, out, "include "+OptionsSSLFile+"; "+Marker, "ssl_dhparam "+DHParamFile+"; "+Marker)
	if strings.Contains(out, "http2 on") {
		t.Errorf("`http2 on` for an old nginx:\n%s", out)
	}
}

func TestEditVhostWebrootKeepsAcmePath(t *testing.T) {
	o := opts()
	o.Webroot = "/var/www/s.test"
	out := string(mustEdit(t, plainVhost, o).Content)
	contains(t, out, "location ^~ /.well-known/acme-challenge/ {", "root /var/www/s.test;")
	blocks := serverBlocks(t, []byte(out))
	if len(blocks) != 2 || blocks[1].Child("location") == nil {
		t.Errorf("the redirect server lost its acme location:\n%s", out)
	}
}

func TestEditVhostNoRedirect(t *testing.T) {
	o := opts()
	o.Redirect = false
	res := mustEdit(t, ipv6Vhost, o)
	if res.Redirect {
		t.Error("Redirect set with --no-redirect")
	}
	blocks := serverBlocks(t, res.Content)
	if len(blocks) != 1 {
		t.Fatalf("%d blocks, want 1:\n%s", len(blocks), res.Content)
	}
	if got := strings.Join(listens(blocks[0]), "|"); got != "80|[::]:80|443 ssl|[::]:443 ssl" {
		t.Errorf("listens = %s", got)
	}
	if strings.Contains(string(res.Content), "return 301") {
		t.Errorf("redirect present:\n%s", res.Content)
	}
}

func TestEditVhostIdempotent(t *testing.T) {
	first := mustEdit(t, plainVhost, opts())
	second := mustEdit(t, string(first.Content), opts())
	if second.Changed || len(second.Changes) != 0 || string(second.Content) != string(first.Content) {
		t.Errorf("second run changed the vhost: %v\n%s", second.Changes, second.Content)
	}
}

func TestEditVhostDifferentLineage(t *testing.T) {
	first := mustEdit(t, plainVhost, opts())
	o := opts()
	o.Lineage = "other.test"
	res := mustEdit(t, string(first.Content), o)
	if !res.Changed || res.Redirect || len(res.Changes) != 1 || !strings.Contains(res.Changes[0], "Replaced") {
		t.Fatalf("changes = %v redirect=%v", res.Changes, res.Redirect)
	}
	out := string(res.Content)
	contains(t, out, "live/other.test/fullchain.pem", "live/other.test/privkey.pem")
	if strings.Contains(out, "live/s.test/") {
		t.Errorf("old lineage still referenced:\n%s", out)
	}
	if n := len(serverBlocks(t, res.Content)); n != 2 {
		t.Errorf("%d blocks, want the same 2", n)
	}
}

func TestEditVhostNoMatchingBlock(t *testing.T) {
	o := opts()
	o.Domains = []string{"unrelated.test"}
	if _, err := editVhost("s.test", []byte(plainVhost), o); err == nil {
		t.Error("expected an error when no server block names the certificate's domains")
	}
}

func TestEditVhostOnlyMatchingBlocksAndWildcard(t *testing.T) {
	src := "server {\n    listen 80;\n    server_name a.test;\n}\nserver {\n    listen 80;\n    server_name other.test;\n}\n"
	o := opts()
	o.Domains = []string{"*.test"}
	out := string(mustEdit(t, src, o).Content)
	if got := strings.Count(out, "ssl_certificate "); got != 2 {
		t.Errorf("wildcard cert covers both blocks, got %d TLS blocks:\n%s", got, out)
	}
	o.Domains = []string{"a.test"}
	out = string(mustEdit(t, src, o).Content)
	if strings.Count(out, "ssl_certificate ") != 1 || !strings.Contains(out, "server_name other.test;\n}") {
		t.Errorf("only the matching block may change:\n%s", out)
	}
}

func TestCoveredBy(t *testing.T) {
	tests := []struct {
		cert, name string
		want       bool
	}{
		{"a.test", "A.test", true},
		{"*.a.test", "x.a.test", true},
		{"*.a.test", "x.y.a.test", false},
		{"*.a.test", "a.test", false},
		{"a.test", "b.test", false},
	}
	for _, tt := range tests {
		if got := coveredBy(tt.cert, tt.name); got != tt.want {
			t.Errorf("coveredBy(%q, %q) = %v", tt.cert, tt.name, got)
		}
	}
}

// certbotVhost is the layout `certbot --nginx` produces (a copy of the parser's testdata).
func certbotVhost(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../nginx/parser/testdata/vhosts/certbot.conf")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestEditVhostCertbotLayoutSameLineage(t *testing.T) {
	src := certbotVhost(t)
	o := vhostOptions{Lineage: "blog.example.com", Domains: []string{"blog.example.com", "www.blog.example.com"}, Redirect: true, HTTP2On: true}
	res := mustEdit(t, src, o)
	if res.Changed || string(res.Content) != src {
		t.Fatalf("certbot's own layout was changed: %v\n%s", res.Changes, res.Content)
	}
}

func TestEditVhostCertbotLayoutOtherLineage(t *testing.T) {
	src := certbotVhost(t)
	o := vhostOptions{Lineage: "blog2", Domains: []string{"blog.example.com", "www.blog.example.com"}, Redirect: true, HTTP2On: true}
	res := mustEdit(t, src, o)
	if !res.Changed || res.Redirect || len(res.Changes) != 1 || !strings.Contains(res.Changes[0], "Replaced") {
		t.Fatalf("changes = %v redirect = %v", res.Changes, res.Redirect)
	}
	out := string(res.Content)
	contains(t, out, "live/blog2/fullchain.pem", "live/blog2/privkey.pem", "if ($host = blog.example.com)")
	if strings.Contains(out, "live/blog.example.com/") || strings.Count(out, "server {") != 2 || strings.Count(out, "listen 443") != 1 {
		t.Errorf("unexpected layout:\n%s", out)
	}
}

func TestEditVhostHTTPBlockServedElsewhere(t *testing.T) {
	// A plain HTTP block for names that another block already serves over TLS is the HTTP side, not a new site.
	src := "server {\n    listen 443 ssl;\n    ssl_certificate /x.pem;\n    ssl_certificate_key /x.key;\n    server_name a.test;\n}\nserver {\n    listen 80;\n    server_name a.test;\n    root /var/www;\n}\n"
	o := vhostOptions{Lineage: "a.test", Domains: []string{"a.test"}, Redirect: true, HTTP2On: true}
	res := mustEdit(t, src, o)
	if len(serverBlocks(t, res.Content)) != 2 || res.Redirect || strings.Count(string(res.Content), "listen 443") != 1 {
		t.Errorf("duplicated blocks:\n%s", res.Content)
	}
}

func TestEditVhostListens443WithoutOwnCertificate(t *testing.T) {
	src := "server {\n    listen 80;\n    listen 443 ssl;\n    include snippets/snakeoil.conf;\n    server_name a.test;\n}\n"
	o := vhostOptions{Lineage: "a.test", Domains: []string{"a.test"}, Redirect: true, HTTP2On: true, Inherited: "/etc/ssl/certs/ssl-cert-snakeoil.pem"}
	res := mustEdit(t, src, o)
	blocks := serverBlocks(t, res.Content)
	if len(blocks) != 2 || !res.Redirect {
		t.Fatalf("blocks = %d redirect = %v:\n%s", len(blocks), res.Redirect, res.Content)
	}
	if got := strings.Join(listens(blocks[0]), "|"); got != "443 ssl" {
		t.Errorf("TLS block listens = %s, want the :80 listener moved out", got)
	}
	if got := strings.Join(listens(blocks[1]), "|"); got != "80" {
		t.Errorf("redirect listens = %s", got)
	}
	contains(t, string(res.Content), "ssl_certificate /etc/letsencrypt/live/a.test/fullchain.pem;")
	if !strings.Contains(strings.Join(res.Changes, "\n"), "Warning: a.test includes a file that sets ssl_certificate") {
		t.Errorf("no warning about the included certificate: %v", res.Changes)
	}

	// Inherited from http{} instead: the local lines override it.
	src = "server {\n    listen 80;\n    listen 443 ssl;\n    server_name a.test;\n}\n"
	res = mustEdit(t, src, o)
	if !strings.Contains(strings.Join(res.Changes, "\n"), "Overrode the certificate") {
		t.Errorf("changes = %v", res.Changes)
	}
}
